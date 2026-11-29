package analysis

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/sethunath/ocpp-lens/internal/timeline"
)

type Rule string

const (
	RuleNoResponse   Rule = "no-response"
	RuleRefused      Rule = "refused" // a CALLERROR, or a reply that refused the request
	RuleMeterBack    Rule = "meter-backwards"
	RuleTxNoStop     Rule = "tx-no-stop"
	RuleClockSkew    Rule = "clock-skew"
	RuleHeartbeatGap Rule = "heartbeat-gap"
	RuleBootLoop     Rule = "boot-loop"
	RuleStatusStuck  Rule = "status-stuck"
	RuleStopLost     Rule = "stop-lost" // a StopTransaction the CSMS did not record
)

// Anomaly is one finding. Seq names the row it points at (the request's seq, or the reply's
// for an orphan). Repeats of the same finding are grouped across the whole range: Count says
// how many, Until is the last one's time, and Seqs lists them so the UI can step through.
type Anomaly struct {
	Rule      Rule      `json:"rule"`
	At        time.Time `json:"at"`
	Until     time.Time `json:"until,omitzero"`
	Seq       int64     `json:"seq"`
	Connector *int      `json:"connector,omitempty"`
	TxID      *int      `json:"txId,omitempty"`
	Message   string    `json:"message"`
	Count     int       `json:"count"`
	Seqs      []int64   `json:"seqs"`
}

// maxSeqs caps Seqs; Count stays the true total.
const maxSeqs = 1000

type ruleFunc func(Input, Tracks, Thresholds) []Anomaly

var rules = []ruleFunc{noResponse, refused, stopLost, meterBackwards, txNoStop, clockSkew, heartbeatGap, bootLoop, statusStuck}

// Detect runs every rule and returns the findings sorted by time, then seq.
func Detect(in Input, t Tracks, th Thresholds) []Anomaly {
	out := []Anomaly{}
	for _, r := range rules {
		for _, a := range r(in, t, th) {
			if a.Seqs == nil {
				a.Seqs = []int64{a.Seq}
			}
			out = append(out, a)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.Before(out[j].At)
		}
		return out[i].Seq < out[j].Seq
	})
	return out
}

func ptr(n int) *int { return &n }

func rowSeq(r timeline.Row) int64 {
	if r.Request != nil {
		return r.Request.Seq
	}
	return r.Response.Seq
}

// group folds findings with the same message on the same connector into one, however far
// apart they are, keeping the first one's place in the list.
func group(list []Anomaly) []Anomaly {
	out := []Anomaly{}
	for _, a := range list {
		found := false
		for i := range out {
			g := &out[i]
			if g.Message == a.Message && sameConnector(g.Connector, a.Connector) {
				g.Count++
				g.Until = a.At
				if len(g.Seqs) < maxSeqs {
					g.Seqs = append(g.Seqs, a.Seq)
				}
				found = true
				break
			}
		}
		if !found {
			a.Count = 1
			a.Seqs = []int64{a.Seq}
			out = append(out, a)
		}
	}
	return out
}

func sameConnector(a, b *int) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

func noResponse(in Input, _ Tracks, _ Thresholds) []Anomaly {
	var list []Anomaly
	for _, r := range in.Rows {
		if r.Status == timeline.StatusUnanswered && r.Action != "StopTransaction" {
			list = append(list, Anomaly{Rule: RuleNoResponse, At: r.At, Seq: rowSeq(r), Connector: r.Connector,
				Message: fmt.Sprintf("%s got no reply within %d s", r.Action, int(timeline.UnansweredAfter.Seconds()))})
		}
	}
	return group(list)
}

func refused(in Input, _ Tracks, _ Thresholds) []Anomaly {
	var list []Anomaly
	for _, r := range in.Rows {
		if r.Action == "StopTransaction" {
			continue // stopLost reports these
		}
		var msg string
		switch r.Status {
		case timeline.StatusError:
			msg = fmt.Sprintf("%s answered with CALLERROR %s", r.Action, r.Response.ErrorCode)
		case timeline.StatusRejected:
			f := fieldsOf(r)
			st := f["res.idTagInfo.status"]
			if st == "" || st == "Accepted" {
				st = f["res.status"]
			}
			msg = fmt.Sprintf("%s refused: %s", r.Action, st)
		default:
			continue
		}
		list = append(list, Anomaly{Rule: RuleRefused, At: r.At, Seq: rowSeq(r), Connector: r.Connector, Message: msg})
	}
	return group(list)
}

// stopLost reports a StopTransaction that got a CALLERROR or no reply. The CSMS may then still
// hold the transaction open, which locks the idTag and refuses the next start with
// ConcurrentTx.
func stopLost(in Input, _ Tracks, _ Thresholds) []Anomaly {
	var list []Anomaly
	for _, r := range in.Rows {
		if r.Action != "StopTransaction" || r.Request == nil {
			continue
		}
		var why string
		switch r.Status {
		case timeline.StatusError:
			why = "CALLERROR " + r.Response.ErrorCode
		case timeline.StatusUnanswered:
			why = "no reply"
		default:
			continue
		}
		what := "an unknown transaction"
		var tx *int
		if id, ok := atoi(fieldsOf(r)["transactionId"]); ok {
			what = fmt.Sprintf("transaction %d", id)
			tx = ptr(id)
		}
		list = append(list, Anomaly{Rule: RuleStopLost, At: r.At, Seq: r.Request.Seq, Connector: r.Connector, TxID: tx,
			Message: fmt.Sprintf("Stop for %s was not recorded (%s); the CSMS may still have it open", what, why)})
	}
	return group(list)
}

// meterTolerance absorbs rounding: chargers report the register at 100 Wh resolution, or switch
// between Wh and one-decimal kWh within a transaction.
const meterTolerance = 0.1 // kWh

func meterBackwards(_ Input, t Tracks, _ Thresholds) []Anomaly {
	var out []Anomaly
	last := map[int]float64{}
	for _, p := range t.Energy {
		if p.TxID == 0 || p.KWh == nil {
			continue
		}
		if prev, ok := last[p.TxID]; ok && *p.KWh < prev-meterTolerance {
			out = append(out, Anomaly{Rule: RuleMeterBack, At: p.At, Seq: p.Seq, Connector: ptr(p.Connector), TxID: ptr(p.TxID), Count: 1,
				Message: fmt.Sprintf("Meter register fell from %g kWh to %g kWh in transaction %d", prev, *p.KWh, p.TxID)})
		}
		last[p.TxID] = *p.KWh
	}
	return out
}

func txNoStop(_ Input, t Tracks, _ Thresholds) []Anomaly {
	var out []Anomaly
	prev := map[int]TxBand{} // connector → its latest band
	for _, b := range t.Transactions {
		if b.Connector < 0 || !b.StartInWindow {
			continue
		}
		if p, ok := prev[b.Connector]; ok && p.To.After(b.From) {
			out = append(out, Anomaly{Rule: RuleTxNoStop, At: b.From, Seq: b.StartSeq, Connector: ptr(b.Connector), TxID: ptr(p.ID), Count: 1,
				Message: fmt.Sprintf("Transaction %d on connector %d never stopped before transaction %d started", p.ID, b.Connector, b.ID)})
		}
		prev[b.Connector] = b
	}
	return out
}

// clockSkew reports each unbroken run of skewed messages once.
func clockSkew(_ Input, t Tracks, th Thresholds) []Anomaly {
	var out []Anomaly
	var run []SkewPoint
	flush := func() {
		if len(run) == 0 {
			return
		}
		worst, same := run[0].Seconds, true
		for _, p := range run {
			if math.Abs(p.Seconds) > math.Abs(worst) {
				worst = p.Seconds
			}
			same = same && math.Round(p.Seconds/60) == math.Round(run[0].Seconds/60)
		}
		msg := "Charger clock is " + signed(worst) + " off"
		if !same {
			msg = "Charger clock up to " + signed(worst) + " off"
		}
		a := Anomaly{Rule: RuleClockSkew, At: run[0].At, Seq: run[0].Seq, Message: msg, Count: len(run)}
		if len(run) > 1 {
			a.Until = run[len(run)-1].At
		}
		out = append(out, a)
		run = nil
	}
	for _, p := range t.Skew {
		if math.Abs(p.Seconds) > th.SkewSeconds {
			run = append(run, p)
		} else {
			flush()
		}
	}
	flush()
	return out
}

func heartbeatGap(in Input, _ Tracks, th Thresholds) []Anomaly {
	c := connectivity(in, th.GapFactor)
	var out []Anomaly
	for _, g := range c.Gaps {
		iv := int(math.Round(c.IntervalSeconds))
		msg := fmt.Sprintf("No message from the charger for %s (heartbeat interval %d s)", duration(g.Seconds), iv)
		switch {
		case g.ToNow:
			msg = fmt.Sprintf("No message from the charger since this one: %s so far (heartbeat interval %d s)", duration(g.Seconds), iv)
		case g.Open:
			msg = fmt.Sprintf("No message from the charger for at least %s, to the end of the range (heartbeat interval %d s)", duration(g.Seconds), iv)
		}
		out = append(out, Anomaly{Rule: RuleHeartbeatGap, At: g.From, Seq: g.Seq, Count: 1, Message: msg})
	}
	return out
}

// bootLoop reports each burst once, at the boot that pushed an hour over the limit. The
// message carries the most boots seen in one hour of the burst; Count stays 1, as the burst is
// one finding.
func bootLoop(in Input, _ Tracks, th Thresholds) []Anomaly {
	var out []Anomaly
	var most []int
	boots := calls(in, "BootNotification")
	active := false
	for i, b := range boots {
		n := 0
		for j := i; j >= 0 && b.At.Sub(boots[j].At) < time.Hour; j-- {
			n++
		}
		switch {
		case n > th.BootsPerHour && !active:
			active = true
			out = append(out, Anomaly{Rule: RuleBootLoop, At: b.At, Seq: b.Request.Seq, Count: 1})
			most = append(most, n)
		case n > th.BootsPerHour:
			out[len(out)-1].Until = b.At
			most[len(most)-1] = max(most[len(most)-1], n)
		default:
			active = false
		}
	}
	for i := range out {
		out[i].Message = fmt.Sprintf("%d boots within an hour", most[i])
	}
	return out
}

func statusStuck(_ Input, t Tracks, th Thresholds) []Anomaly {
	var out []Anomaly
	limit := time.Duration(th.StuckHours * float64(time.Hour))
	for _, b := range t.Transactions {
		if b.Connector < 1 {
			continue
		}
		for _, s := range t.Status {
			if s.Connector != b.Connector {
				continue
			}
			from, to := later(s.From, b.From), earlier(s.To, b.To)
			if to.Sub(from) > limit {
				out = append(out, Anomaly{Rule: RuleStatusStuck, At: from, Seq: s.Seq, Connector: ptr(b.Connector), TxID: ptr(b.ID), Count: 1,
					Message: fmt.Sprintf("Connector %d reported %s for %s without change during transaction %d", b.Connector, s.Status, duration(to.Sub(from).Seconds()), b.ID)})
			}
		}
	}
	return out
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// duration writes seconds as "45 s", "10 m" or "5 h 30 m".
func duration(sec float64) string {
	if sec < 60 {
		return fmt.Sprintf("%d s", int(math.Round(sec)))
	}
	m := int(math.Round(sec / 60))
	if m < 60 {
		return fmt.Sprintf("%d m", m)
	}
	if m < 24*60 {
		if m%60 == 0 {
			return fmt.Sprintf("%d h", m/60)
		}
		return fmt.Sprintf("%d h %d m", m/60, m%60)
	}
	// Past a day, minutes are noise.
	h := int(math.Round(sec / 3600))
	if h%24 == 0 {
		return fmt.Sprintf("%d d", h/24)
	}
	return fmt.Sprintf("%d d %d h", h/24, h%24)
}

func signed(sec float64) string {
	if sec < 0 {
		return "-" + duration(-sec)
	}
	return "+" + duration(sec)
}
