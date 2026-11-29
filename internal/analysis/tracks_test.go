package analysis

import (
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestStatusSpansPerConnector(t *testing.T) {
	s := (&script{}).
		call(mins(0), "StatusNotification", status(1, "Available"), "{}").
		call(mins(1), "StatusNotification", status(2, "Charging"), "{}").
		call(mins(2), "StatusNotification", status(1, "Preparing"), "{}")
	tr := BuildTracks(s.input(mins(0), mins(10)))
	type span struct {
		c        int
		st       string
		from, to float64
	}
	want := []span{{1, "Available", 0, 2}, {2, "Charging", 1, 10}, {1, "Preparing", 2, 10}}
	if len(tr.Status) != len(want) {
		t.Fatalf("spans %+v", tr.Status)
	}
	for i, w := range want {
		g := tr.Status[i]
		if g.Connector != w.c || g.Status != w.st || !g.From.Equal(mins(w.from)) || !g.To.Equal(mins(w.to)) {
			t.Errorf("span %d: %+v, want %+v", i, g, w)
		}
	}
}

func TestTxBandFromStartToStop(t *testing.T) {
	s := (&script{}).
		call(mins(0), "StartTransaction", `{"connectorId":1,"idTag":"T1","meterStart":0,"timestamp":"2026-11-01T10:00:00Z"}`, `{"transactionId":7,"idTagInfo":{"status":"Accepted"}}`).
		call(mins(30), "StopTransaction", `{"transactionId":7,"meterStop":5000,"timestamp":"2026-11-01T10:30:00Z"}`, `{"idTagInfo":{"status":"Accepted"}}`)
	tr := BuildTracks(s.input(mins(0), mins(60)))
	if len(tr.Transactions) != 1 {
		t.Fatalf("bands %+v", tr.Transactions)
	}
	b := tr.Transactions[0]
	if b.ID != 7 || b.Connector != 1 || b.IDTag != "T1" || !b.StartInWindow || b.Open || !b.From.Equal(mins(0)) || !b.To.Equal(mins(30)) || b.StartSeq == 0 || b.StopSeq == 0 {
		t.Fatalf("band %+v", b)
	}
}

func TestTxBandRefusedStartIgnored(t *testing.T) {
	s := (&script{}).call(mins(0), "StartTransaction", `{"connectorId":1,"idTag":"T1","meterStart":0,"timestamp":"2026-11-01T10:00:00Z"}`, `{"transactionId":0,"idTagInfo":{"status":"ConcurrentTx"}}`)
	if tr := BuildTracks(s.input(mins(0), mins(60))); len(tr.Transactions) != 0 {
		t.Fatalf("bands %+v", tr.Transactions)
	}
}

func TestTxBandEdges(t *testing.T) {
	s := (&script{}).
		call(mins(5), "StopTransaction", `{"transactionId":3,"meterStop":10,"timestamp":"2026-11-01T10:05:00Z"}`, `{}`).
		call(mins(10), "StartTransaction", `{"connectorId":2,"idTag":"T","meterStart":0,"timestamp":"2026-11-01T10:10:00Z"}`, `{"transactionId":4,"idTagInfo":{"status":"Accepted"}}`)
	tr := BuildTracks(s.input(mins(0), mins(60)))
	if len(tr.Transactions) != 2 {
		t.Fatalf("bands %+v", tr.Transactions)
	}
	a, b := tr.Transactions[0], tr.Transactions[1]
	if a.ID != 3 || a.StartInWindow || !a.From.Equal(mins(0)) || a.Open || a.StartSeq != 0 {
		t.Errorf("stop-only band %+v", a)
	}
	if b.ID != 4 || !b.Open || !b.To.Equal(mins(60)) || b.StopSeq != 0 {
		t.Errorf("open band %+v", b)
	}
}

func TestStatusConnectorZeroKept(t *testing.T) {
	s := (&script{}).call(mins(0), "StatusNotification", status(0, "Available"), "{}")
	tr := BuildTracks(s.input(mins(0), mins(10)))
	if len(tr.Status) != 1 || tr.Status[0].Connector != 0 {
		t.Fatalf("spans %+v", tr.Status)
	}
}

func TestSamplesTransactions(t *testing.T) {
	ids := func(in Input) []TxBand { return BuildTracks(in).Transactions }
	clean := ids(sample(t, "CP-CLEAN-SESSION"))
	if len(clean) != 3 || clean[0].ID != 353 || clean[0].StartInWindow || clean[1].ID != 354 || clean[1].Open || clean[2].ID != 355 || !clean[2].Open {
		t.Fatalf("clean %+v", clean)
	}
	orphan := ids(sample(t, "CP-ORPHAN-STOP"))
	if len(orphan) != 2 || orphan[0].ID != 925 || orphan[1].ID != 926 || orphan[0].Open || orphan[1].Open {
		t.Fatalf("orphan %+v", orphan)
	}
}

func mv(entries ...string) string {
	return `{"connectorId":1,"transactionId":9,"meterValue":[` + strings.Join(entries, ",") + `]}`
}

func entry(ts time.Time, sampled ...string) string {
	return fmt.Sprintf(`{"timestamp":%q,"sampledValue":[%s]}`, ts.Format(time.RFC3339), strings.Join(sampled, ","))
}

func TestEnergyUnits(t *testing.T) {
	s := (&script{}).
		call(mins(0), "MeterValues", mv(entry(mins(0), `{"value":"1500"}`)), "{}").
		call(mins(1), "MeterValues", mv(entry(mins(1), `{"value":"1.6","measurand":"Energy.Active.Import.Register","unit":"kWh"}`)), "{}")
	e := BuildTracks(s.input(mins(0), mins(10))).Energy
	if len(e) != 2 || e[0].KWh == nil || *e[0].KWh != 1.5 || e[1].KWh == nil || *e[1].KWh != 1.6 || e[0].TxID != 9 || e[0].Connector != 1 {
		t.Fatalf("energy %+v", e)
	}
}

func TestEnergyPower(t *testing.T) {
	s := (&script{}).call(mins(0), "MeterValues", mv(entry(mins(0), `{"value":"1000"}`, `{"value":"7200","measurand":"Power.Active.Import","unit":"W"}`)), "{}")
	e := BuildTracks(s.input(mins(0), mins(10))).Energy
	if len(e) != 1 || e[0].KW == nil || *e[0].KW != 7.2 || *e[0].KWh != 1 {
		t.Fatalf("energy %+v", e)
	}
}

func TestEnergyIgnoresPhaseValues(t *testing.T) {
	s := (&script{}).call(mins(0), "MeterValues", mv(entry(mins(0), `{"value":"1000"}`, `{"value":"99","measurand":"Power.Active.Import","phase":"L1","unit":"W"}`)), "{}")
	if e := BuildTracks(s.input(mins(0), mins(10))).Energy; len(e) != 1 || e[0].KW != nil {
		t.Fatalf("energy %+v", e)
	}
}

func TestSkewPerMeterValueEntry(t *testing.T) {
	s := (&script{}).call(mins(120), "MeterValues", mv(entry(mins(0), `{"value":"1"}`), entry(mins(60), `{"value":"2"}`)), "{}")
	k := BuildTracks(s.input(mins(0), mins(200))).Skew
	if len(k) != 2 || k[0].Seconds != -7200 || k[1].Seconds != -3600 || k[0].Action != "MeterValues" || !k[0].At.Equal(mins(120)) {
		t.Fatalf("skew %+v", k)
	}
}

func TestSkewSources(t *testing.T) {
	ts := func(m float64) string {
		return fmt.Sprintf(`{"connectorId":1,"status":"Available","errorCode":"NoError","timestamp":%q}`, mins(m).Format(time.RFC3339))
	}
	s := (&script{}).
		call(mins(0), "Heartbeat", `{}`, `{"currentTime":"2026-11-01T10:00:00Z"}`).
		call(mins(1), "StatusNotification", ts(6), "{}").
		call(mins(2), "StartTransaction", `{"connectorId":1,"idTag":"T","meterStart":0,"timestamp":"2026-11-01T10:02:30Z"}`, `{"transactionId":1,"idTagInfo":{"status":"Accepted"}}`).
		call(mins(3), "StopTransaction", `{"transactionId":1,"meterStop":0,"timestamp":"2026-11-01T10:03:00Z"}`, `{}`)
	k := BuildTracks(s.input(mins(0), mins(10))).Skew
	if len(k) != 3 || k[0].Seconds != 300 || k[1].Seconds != 30 || k[2].Seconds != 0 {
		t.Fatalf("skew %+v", k)
	}
}

func heartbeats(s *script, at ...float64) *script {
	for _, m := range at {
		s.call(mins(m), "Heartbeat", `{}`, `{"currentTime":"2026-11-01T10:00:00Z"}`)
	}
	return s
}

func TestHeartbeatIntervalFromBoot(t *testing.T) {
	s := (&script{}).call(mins(0), "BootNotification", `{"chargePointVendor":"V","chargePointModel":"M"}`, `{"status":"Accepted","interval":60,"currentTime":"2026-11-01T10:00:00Z"}`)
	c := BuildTracks(s.input(mins(0), mins(10))).Connectivity
	if c.IntervalSeconds != 60 || c.IntervalSource != "boot" || len(c.Boots) != 1 || !c.Boots[0].Equal(mins(0)) {
		t.Fatalf("connectivity %+v", c)
	}
}

func TestHeartbeatIntervalMedian(t *testing.T) {
	c := BuildTracks(heartbeats(&script{}, 0, 1, 2, 3).input(mins(0), mins(5))).Connectivity
	if c.IntervalSeconds != 60 || c.IntervalSource != "median" {
		t.Fatalf("connectivity %+v", c)
	}
	c = BuildTracks(heartbeats(&script{}, 0, 1).input(mins(0), mins(5))).Connectivity
	if c.IntervalSeconds != 0 || c.IntervalSource != "" || len(c.Gaps) != 0 {
		t.Fatalf("two heartbeats: %+v", c)
	}
}

func TestGapsOverThreeIntervals(t *testing.T) {
	s := (&script{}).call(mins(0), "BootNotification", `{}`, `{"status":"Accepted","interval":60,"currentTime":"2026-11-01T10:00:00Z"}`)
	heartbeats(s, 1, 5)
	c := BuildTracks(s.input(mins(0), mins(6))).Connectivity
	if len(c.Gaps) != 1 || !c.Gaps[0].From.Equal(mins(1)) || !c.Gaps[0].To.Equal(mins(5)) || c.Gaps[0].Seconds != 240 {
		t.Fatalf("gaps %+v", c.Gaps)
	}
}

func TestEmptyWindowTracks(t *testing.T) {
	tr := BuildTracks(Input{From: mins(0), To: mins(1)})
	if tr.Status == nil || tr.Transactions == nil || tr.Energy == nil || tr.Skew == nil || tr.Connectivity.Boots == nil || tr.Connectivity.Gaps == nil {
		t.Fatalf("nil slices: %+v", tr)
	}
}

func TestSamplesSkewAndConnectivity(t *testing.T) {
	k := BuildTracks(sample(t, "CP-CLOCK-SKEW")).Skew
	secs := make([]float64, len(k))
	for i, p := range k {
		secs[i] = p.Seconds
	}
	sort.Float64s(secs)
	if m := secs[len(secs)/2]; m < 19790 || m > 19800 {
		t.Fatalf("clock-skew median %v", m)
	}
	if b := BuildTracks(sample(t, "CP-RECONNECT-LOOP")).Connectivity.Boots; len(b) != 111 {
		t.Fatalf("boots %d", len(b))
	}
	clean := BuildTracks(sample(t, "CP-CLEAN-SESSION"))
	if len(clean.Connectivity.Gaps) != 0 {
		t.Fatalf("clean gaps %+v", clean.Connectivity.Gaps)
	}
	for _, p := range clean.Skew {
		if p.Seconds > 300 || p.Seconds < -300 {
			t.Fatalf("clean skew %+v", p)
		}
	}
}

// Chargers may skip Heartbeat while other messages flow (OCPP 1.6), so any charger message
// ends a gap. Seen on most prod chargers: 49 of 51 Heartbeat-only gaps had other traffic.
func TestGapEndedByOtherTraffic(t *testing.T) {
	s := (&script{}).call(mins(0), "BootNotification", `{}`, `{"status":"Accepted","interval":60,"currentTime":"2026-11-01T10:00:00Z"}`)
	heartbeats(s, 1)
	for _, m := range []float64{2, 3, 4, 5, 6} {
		s.call(mins(m), "StatusNotification", `{"connectorId":1,"status":"Charging","errorCode":"NoError"}`, "{}")
	}
	heartbeats(s, 7)
	if c := BuildTracks(s.input(mins(0), mins(8))).Connectivity; len(c.Gaps) != 0 {
		t.Fatalf("gaps %+v", c.Gaps)
	}
}

// Some chargers repeat the transaction's opening reading (context Transaction.Begin, stamped at the
// start) in every MeterValues. It is neither a new reading nor the charger's clock.
func TestTransactionBeginEntryIgnored(t *testing.T) {
	mv := func(now, start time.Time, kwh string) string {
		return `{"connectorId":1,"transactionId":4,"meterValue":[` +
			`{"timestamp":"` + now.Format(time.RFC3339) + `","sampledValue":[{"unit":"kWh","value":"` + kwh + `","measurand":"Energy.Active.Import.Register"}]},` +
			`{"timestamp":"` + start.Format(time.RFC3339) + `","sampledValue":[{"unit":"kWh","value":"693.864","context":"Transaction.Begin","measurand":"Energy.Active.Import.Register"}]}]}`
	}
	s := (&script{}).
		call(mins(30), "MeterValues", mv(mins(30), mins(0), "694.299"), "{}").
		call(mins(31), "MeterValues", mv(mins(31), mins(0), "694.799"), "{}")
	in := s.input(mins(0), mins(40))
	tr := BuildTracks(in)
	if len(tr.Energy) != 2 || len(tr.Skew) != 2 {
		t.Fatalf("energy %d skew %d, want 2 and 2", len(tr.Energy), len(tr.Skew))
	}
	for _, a := range Detect(in, tr, DefaultThresholds()) {
		t.Errorf("unexpected %s: %s", a.Rule, a.Message)
	}
}
