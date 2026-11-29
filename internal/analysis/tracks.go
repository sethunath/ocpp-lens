package analysis

import (
	"encoding/json"
	"sort"
	"strconv"
	"time"

	"github.com/sethunath/ocpp-lens/internal/ocpp"
)

// StatusSpan is one connector's reported status from one StatusNotification until the next
// for that connector, or the window's end. Connector 0 is the charge point itself.
type StatusSpan struct {
	Connector int       `json:"connector"`
	Status    string    `json:"status"`
	ErrorCode string    `json:"errorCode,omitempty"`
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	Seq       int64     `json:"seq"`
}

// TxBand is one transaction from its start to its stop, cut to the window.
type TxBand struct {
	ID        int       `json:"id"`
	Connector int       `json:"connector"`
	IDTag     string    `json:"idTag,omitempty"`
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	// StartInWindow is false for a stop whose start is before the window; Open is true for a
	// start with no stop in the window. Neither is a fault in itself.
	StartInWindow bool  `json:"startInWindow"`
	Open          bool  `json:"open"`
	StartSeq      int64 `json:"startSeq,omitempty"`
	StopSeq       int64 `json:"stopSeq,omitempty"`
}

// EnergyPoint is one meterValue entry's register and power, plotted at the time the CSMS
// received it; a backdated entry shows on the clock-skew track instead.
type EnergyPoint struct {
	At        time.Time `json:"at"`
	Connector int       `json:"connector"`
	TxID      int       `json:"txId,omitempty"`
	KWh       *float64  `json:"kWh,omitempty"`
	KW        *float64  `json:"kW,omitempty"`
	Seq       int64     `json:"seq"`
}

// SkewPoint is a payload timestamp minus the time the message was received.
type SkewPoint struct {
	At      time.Time `json:"at"`
	Seconds float64   `json:"seconds"`
	Action  string    `json:"action"`
	Seq     int64     `json:"seq"`
}

type Gap struct {
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Seconds float64   `json:"seconds"`
	Seq     int64     `json:"seq"` // the message that ended the silence, or the last one when Open
	// Open: nothing in the range ended the silence. ToNow: it reaches the present (To is now),
	// otherwise To is the range's end and the charger spoke again after it.
	Open  bool `json:"open,omitempty"`
	ToNow bool `json:"toNow,omitempty"`
}

type Connectivity struct {
	Boots []time.Time `json:"boots"`
	// IntervalSeconds is the heartbeat interval: from the latest accepted BootNotification
	// reply ("boot"), else the median gap between heartbeats ("median"), else 0 ("").
	IntervalSeconds float64 `json:"intervalSeconds"`
	IntervalSource  string  `json:"intervalSource"`
	Gaps            []Gap   `json:"gaps"`
}

type Tracks struct {
	Status       []StatusSpan  `json:"status"`
	Transactions []TxBand      `json:"transactions"`
	Energy       []EnergyPoint `json:"energy"`
	Skew         []SkewPoint   `json:"skew"`
	Connectivity Connectivity  `json:"connectivity"`
}

// BuildTracks is BuildTracksWith the default thresholds.
func BuildTracks(in Input) Tracks { return BuildTracksWith(in, DefaultThresholds()) }

// BuildTracksWith builds the tracks; th sets which silences count as connectivity gaps.
func BuildTracksWith(in Input, th Thresholds) Tracks {
	energy, skew := meterTracks(in)
	return Tracks{Status: statusSpans(in), Transactions: txBands(in), Energy: energy, Skew: skew, Connectivity: connectivity(in, th.GapFactor)}
}

func statusSpans(in Input) []StatusSpan {
	out := []StatusSpan{}
	last := map[int]int{} // connector → index of its current span
	for _, r := range calls(in, "StatusNotification") {
		f := fieldsOf(r)
		c, ok := atoi(f["connectorId"])
		if !ok || f["status"] == "" {
			continue
		}
		if i, ok := last[c]; ok {
			out[i].To = r.At
		}
		ec := f["errorCode"]
		if ec == "NoError" {
			ec = ""
		}
		out = append(out, StatusSpan{Connector: c, Status: f["status"], ErrorCode: ec, From: r.At, To: in.To, Seq: r.Request.Seq})
		last[c] = len(out) - 1
	}
	return out
}

func txBands(in Input) []TxBand {
	out := []TxBand{}
	open := map[int]int{} // transaction id → index in out
	for _, r := range in.Rows {
		if r.Request == nil {
			continue
		}
		f := fieldsOf(r)
		switch r.Action {
		case "StartTransaction":
			id, ok := atoi(f["res.transactionId"])
			// A refused start (ConcurrentTx, Blocked, …) opens nothing; the CSMS answers it with
			// a placeholder id, often 0. Rule "refused" reports it.
			if !ok || f["res.idTagInfo.status"] != "Accepted" {
				continue
			}
			c, _ := atoi(f["connectorId"])
			out = append(out, TxBand{ID: id, Connector: c, IDTag: f["idTag"], From: r.At, To: in.To, StartInWindow: true, Open: true, StartSeq: r.Request.Seq})
			open[id] = len(out) - 1
		case "StopTransaction":
			id, ok := atoi(f["transactionId"])
			if !ok {
				continue
			}
			i, started := open[id]
			if !started {
				out = append(out, TxBand{ID: id, Connector: -1, From: in.From})
				i = len(out) - 1
			}
			delete(open, id)
			out[i].To, out[i].Open, out[i].StopSeq = r.At, false, r.Request.Seq
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].From.Before(out[j].From) })
	return out
}

type meterPayload struct {
	ConnectorID   int    `json:"connectorId"`
	TransactionID int    `json:"transactionId"`
	Timestamp     string `json:"timestamp"`
	MeterValue    []struct {
		Timestamp    string `json:"timestamp"`
		SampledValue []struct {
			Value     string `json:"value"`
			Measurand string `json:"measurand"`
			Unit      string `json:"unit"`
			Phase     string `json:"phase"`
			Context   string `json:"context"`
		} `json:"sampledValue"`
	} `json:"meterValue"`
}

// timestamped are the charger messages whose payload carries the charger's own clock.
var timestamped = map[string]bool{"StatusNotification": true, "StartTransaction": true, "StopTransaction": true}

func meterTracks(in Input) ([]EnergyPoint, []SkewPoint) {
	energy, skew := []EnergyPoint{}, []SkewPoint{}
	for _, m := range in.Messages {
		if m.Kind != ocpp.KindCall || m.Direction != ocpp.ChargerToCSMS || !(m.Action == "MeterValues" || timestamped[m.Action]) {
			continue
		}
		var p meterPayload
		if json.Unmarshal(m.Payload, &p) != nil {
			continue
		}
		addSkew := func(ts string) {
			if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
				skew = append(skew, SkewPoint{At: m.ReceivedAt, Seconds: t.Sub(m.ReceivedAt).Seconds(), Action: m.Action, Seq: m.Seq})
			}
		}
		if m.Action != "MeterValues" {
			addSkew(p.Timestamp)
			continue
		}
		for _, e := range p.MeterValue {
			pt := EnergyPoint{At: m.ReceivedAt, Connector: p.ConnectorID, TxID: p.TransactionID, Seq: m.Seq}
			fresh := false
			for _, v := range e.SampledValue {
				// Some chargers repeat the transaction's opening (or closing) reading, stamped
				// when it was taken, in later MeterValues: not a new reading, not the clock now.
				if v.Context == "Transaction.Begin" || v.Context == "Transaction.End" {
					continue
				}
				fresh = true
				if v.Phase != "" {
					continue
				}
				x, err := strconv.ParseFloat(v.Value, 64)
				if err != nil {
					continue
				}
				// OCPP 1.6 defaults: measurand is the import register, unit Wh (W for power).
				switch v.Measurand {
				case "", "Energy.Active.Import.Register":
					if v.Unit != "kWh" {
						x /= 1000
					}
					pt.KWh = &x
				case "Power.Active.Import":
					if v.Unit != "kW" {
						x /= 1000
					}
					pt.KW = &x
				}
			}
			if fresh {
				addSkew(e.Timestamp)
			}
			if pt.KWh != nil || pt.KW != nil {
				energy = append(energy, pt)
			}
		}
	}
	return energy, skew
}

func connectivity(in Input, factor float64) Connectivity {
	c := Connectivity{Boots: []time.Time{}, Gaps: []Gap{}}
	for _, r := range calls(in, "BootNotification") {
		c.Boots = append(c.Boots, r.At)
		f := fieldsOf(r)
		if n, ok := atoi(f["res.interval"]); ok && n > 0 && f["res.status"] == "Accepted" {
			c.IntervalSeconds, c.IntervalSource = float64(n), "boot"
		}
	}
	if c.IntervalSource == "" {
		hb := calls(in, "Heartbeat")
		if len(hb) >= 3 {
			d := make([]float64, 0, len(hb)-1)
			for i := 1; i < len(hb); i++ {
				d = append(d, hb[i].At.Sub(hb[i-1].At).Seconds())
			}
			sort.Float64s(d)
			c.IntervalSeconds, c.IntervalSource = d[len(d)/2], "median"
		}
	}
	if c.IntervalSeconds == 0 {
		return c
	}
	// Any charger message counts: OCPP 1.6 lets a charger skip Heartbeat while other messages
	// flow, and most prod chargers do. A reboot loop shows on the boot-loop rule instead.
	var prev *ocpp.Message
	for i := range in.Messages {
		m := &in.Messages[i]
		if m.Kind != ocpp.KindCall || m.Direction != ocpp.ChargerToCSMS {
			continue
		}
		if prev != nil {
			if d := m.ReceivedAt.Sub(prev.ReceivedAt).Seconds(); d > factor*c.IntervalSeconds {
				c.Gaps = append(c.Gaps, Gap{From: prev.ReceivedAt, To: m.ReceivedAt, Seconds: d, Seq: m.Seq})
			}
		}
		prev = m
	}
	if prev != nil {
		// Past the newest message, only a live source knows the charger is still silent; a
		// file's data just ends there.
		end, toNow := in.To, false
		if !in.To.Before(in.Newest) {
			end, toNow = in.Now, true
		}
		if !end.IsZero() {
			if d := end.Sub(prev.ReceivedAt).Seconds(); d > factor*c.IntervalSeconds {
				c.Gaps = append(c.Gaps, Gap{From: prev.ReceivedAt, To: end, Seconds: d, Seq: prev.Seq, Open: true, ToNow: toNow})
			}
		}
	}
	return c
}
