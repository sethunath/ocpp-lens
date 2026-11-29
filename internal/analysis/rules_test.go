package analysis

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func detect(in Input) []Anomaly { return Detect(in, BuildTracks(in), DefaultThresholds()) }

func only(t *testing.T, got []Anomaly, rule Rule) []Anomaly {
	t.Helper()
	var out []Anomaly
	for _, a := range got {
		if a.Rule == rule {
			out = append(out, a)
		}
	}
	return out
}

const startOK = `{"connectorId":1,"idTag":"T","meterStart":0,"timestamp":"2026-11-01T10:00:00Z"}`

func start(id string) string { return `{"transactionId":` + id + `,"idTagInfo":{"status":"Accepted"}}` }

func TestRuleNoResponse(t *testing.T) {
	s := (&script{}).call(mins(0), "Heartbeat", `{}`, "")
	a := only(t, detect(s.input(mins(0), mins(5))), RuleNoResponse)
	if len(a) != 1 || a[0].Seq != 1 || !strings.Contains(a[0].Message, "Heartbeat") {
		t.Fatalf("anomalies %+v", a)
	}
	// Still within 30 s of the window's end: pending, not a problem.
	s = (&script{}).call(mins(0), "Heartbeat", `{}`, "")
	if a := only(t, detect(s.input(mins(0), mins(0).Add(10*time.Second))), RuleNoResponse); len(a) != 0 {
		t.Fatalf("pending flagged: %+v", a)
	}
}

func TestRuleRefusedErrorAndRejected(t *testing.T) {
	s := (&script{}).
		call(mins(0), "StartTransaction", startOK, `{"transactionId":0,"idTagInfo":{"status":"ConcurrentTx"}}`).
		callErr(mins(1), "MeterValues", mv(entry(mins(1), `{"value":"1"}`)), "InternalError")
	a := only(t, detect(s.input(mins(0), mins(5))), RuleRefused)
	if len(a) != 2 || !strings.Contains(a[0].Message, "ConcurrentTx") || !strings.Contains(a[1].Message, "InternalError") {
		t.Fatalf("anomalies %+v", a)
	}
}

func TestRuleRefusedMergesRepeats(t *testing.T) {
	s := &script{}
	for i := 0; i < 4; i++ {
		s.call(mins(float64(i)), "StartTransaction", startOK, `{"transactionId":0,"idTagInfo":{"status":"ConcurrentTx"}}`)
	}
	a := only(t, detect(s.input(mins(0), mins(10))), RuleRefused)
	if len(a) != 1 || a[0].Count != 4 || !a[0].Until.Equal(mins(3)) {
		t.Fatalf("anomalies %+v", a)
	}
}

func TestRuleMeterBackwardsSameTxOnly(t *testing.T) {
	reading := func(tx, wh string) string {
		return `{"connectorId":1,"transactionId":` + tx + `,"meterValue":[{"timestamp":"2026-11-01T10:00:00Z","sampledValue":[{"value":"` + wh + `"}]}]}`
	}
	s := (&script{}).
		call(mins(0), "MeterValues", reading("1", "5000"), "{}").
		call(mins(1), "MeterValues", reading("1", "4000"), "{}").
		call(mins(2), "MeterValues", reading("2", "100"), "{}")
	a := only(t, detect(s.input(mins(0), mins(5))), RuleMeterBack)
	if len(a) != 1 || a[0].Seq != 3 || a[0].TxID == nil || *a[0].TxID != 1 || !strings.Contains(a[0].Message, "5 kWh to 4 kWh") {
		t.Fatalf("anomalies %+v", a)
	}
}

func TestRuleTxNoStopOnNextStart(t *testing.T) {
	s := (&script{}).
		call(mins(0), "StartTransaction", startOK, start("1")).
		call(mins(10), "StartTransaction", startOK, start("2"))
	a := only(t, detect(s.input(mins(0), mins(20))), RuleTxNoStop)
	if len(a) != 1 || a[0].TxID == nil || *a[0].TxID != 1 || !a[0].At.Equal(mins(10)) {
		t.Fatalf("anomalies %+v", a)
	}
	s = (&script{}).call(mins(0), "StartTransaction", startOK, start("1"))
	if a := only(t, detect(s.input(mins(0), mins(20))), RuleTxNoStop); len(a) != 0 {
		t.Fatalf("an open transaction alone is not a fault: %+v", a)
	}
}

func TestRuleClockSkewOncePerRun(t *testing.T) {
	s := &script{}
	for i := 0; i < 69; i++ {
		at := mins(float64(i))
		s.call(at, "MeterValues", mv(entry(at.Add(5*time.Hour+29*time.Minute+58*time.Second), `{"value":"1"}`)), "{}")
	}
	a := only(t, detect(s.input(mins(0), mins(80))), RuleClockSkew)
	if len(a) != 1 || a[0].Message != "Charger clock is +5 h 30 m off" || a[0].Count != 69 {
		t.Fatalf("anomalies %+v", a)
	}
}

func TestRuleHeartbeatGap(t *testing.T) {
	s := (&script{}).call(mins(0), "BootNotification", `{}`, `{"status":"Accepted","interval":60,"currentTime":"2026-11-01T10:00:00Z"}`)
	heartbeats(s, 1, 2, 12)
	a := only(t, detect(s.input(mins(0), mins(13))), RuleHeartbeatGap)
	if len(a) != 1 || !a[0].At.Equal(mins(2)) || a[0].Message != "No message from the charger for 10 m (heartbeat interval 60 s)" {
		t.Fatalf("anomalies %+v", a)
	}
}

func boots(at ...float64) *script {
	s := &script{}
	for _, m := range at {
		s.call(mins(m), "BootNotification", `{}`, `{"status":"Accepted","interval":60,"currentTime":"2026-11-01T10:00:00Z"}`)
	}
	return s
}

func TestRuleBootLoop(t *testing.T) {
	a := only(t, detect(boots(0, 20, 40, 59).input(mins(0), mins(60))), RuleBootLoop)
	if len(a) != 1 || !a[0].At.Equal(mins(59)) || a[0].Message != "4 boots within an hour" || a[0].Count != 1 {
		t.Fatalf("anomalies %+v", a)
	}
	if a := only(t, detect(boots(0, 20, 40).input(mins(0), mins(60))), RuleBootLoop); len(a) != 0 {
		t.Fatalf("3 boots flagged: %+v", a)
	}
}

func TestRuleStatusStuck(t *testing.T) {
	s := (&script{}).
		call(mins(0), "StartTransaction", startOK, start("7")).
		call(mins(1), "StatusNotification", status(1, "Charging"), "{}")
	a := only(t, detect(s.input(mins(0), mins(7*60+2))), RuleStatusStuck)
	if len(a) != 1 || a[0].TxID == nil || *a[0].TxID != 7 || !strings.Contains(a[0].Message, "Charging") {
		t.Fatalf("anomalies %+v", a)
	}
	s = (&script{}).call(mins(0), "StatusNotification", status(1, "Available"), "{}")
	if a := only(t, detect(s.input(mins(0), mins(7*60))), RuleStatusStuck); len(a) != 0 {
		t.Fatalf("no transaction, flagged: %+v", a)
	}
}

func TestDetectSorted(t *testing.T) {
	s := (&script{}).call(mins(5), "Heartbeat", `{}`, "").call(mins(1), "StartTransaction", startOK, `{"transactionId":0,"idTagInfo":{"status":"Blocked"}}`)
	a := detect(s.input(mins(0), mins(10)))
	for i := 1; i < len(a); i++ {
		if a[i].At.Before(a[i-1].At) {
			t.Fatalf("unsorted %+v", a)
		}
	}
}

func TestLoadThresholdsPartial(t *testing.T) {
	p := filepath.Join(t.TempDir(), "rules.json")
	if err := os.WriteFile(p, []byte(`{"bootsPerHour": 10, "x": 1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	th, warns, err := LoadThresholds(p)
	d := DefaultThresholds()
	if err != nil || th.BootsPerHour != 10 || th.SkewSeconds != d.SkewSeconds || th.GapFactor != d.GapFactor || th.StuckHours != d.StuckHours ||
		len(warns) != 1 || !strings.Contains(warns[0], `"x"`) {
		t.Fatalf("%+v %v %v", th, warns, err)
	}
	if err := os.WriteFile(p, []byte(`{"statusStuckHours": 0}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadThresholds(p); err == nil {
		t.Fatal("zero threshold accepted")
	}
}

func TestDefaultThresholds(t *testing.T) {
	if d := DefaultThresholds(); d.SkewSeconds != 300 || d.GapFactor != 3 || d.BootsPerHour != 3 || d.StuckHours != 6 {
		t.Fatalf("%+v", d)
	}
}

func TestGroupKeepsConnectorsApart(t *testing.T) {
	onConn := func(c string) string {
		return `{"connectorId":` + c + `,"idTag":"T","meterStart":0,"timestamp":"2026-11-01T10:00:00Z"}`
	}
	refusal := `{"transactionId":0,"idTagInfo":{"status":"ConcurrentTx"}}`
	s := (&script{}).
		call(mins(0), "StartTransaction", onConn("1"), refusal).
		call(mins(360), "StartTransaction", onConn("2"), refusal).
		call(mins(361), "StartTransaction", onConn("2"), refusal)
	a := only(t, detect(s.input(mins(0), mins(400))), RuleRefused)
	if len(a) != 2 || a[0].Count != 1 || *a[0].Connector != 1 || a[1].Count != 2 || *a[1].Connector != 2 ||
		len(a[0].Seqs) != 1 || len(a[1].Seqs) != 2 || a[1].Seqs[0] != a[1].Seq {
		t.Fatalf("anomalies %+v", a)
	}
}

func TestRuleRefusedGroupsAcrossRange(t *testing.T) {
	s := (&script{}).
		callErr(mins(0), "MeterValues", mv(entry(mins(0), `{"value":"1"}`)), "InternalError").
		callErr(mins(1), "Heartbeat", `{}`, "InternalError").
		callErr(mins(400), "MeterValues", mv(entry(mins(400), `{"value":"2"}`)), "InternalError")
	a := only(t, detect(s.input(mins(0), mins(410))), RuleRefused)
	if len(a) != 2 {
		t.Fatalf("anomalies %+v", a)
	}
	mvs, hb := a[0], a[1]
	if !strings.Contains(mvs.Message, "MeterValues") || mvs.Count != 2 || len(mvs.Seqs) != 2 || !mvs.Until.Equal(mins(400)) || !mvs.At.Equal(mins(0)) {
		t.Fatalf("meter values %+v", mvs)
	}
	if !strings.Contains(hb.Message, "Heartbeat") || hb.Count != 1 || len(hb.Seqs) != 1 {
		t.Fatalf("heartbeat %+v", hb)
	}
}

func TestSeqsCapped(t *testing.T) {
	s := &script{}
	for i := 0; i < 1200; i++ {
		s.callErr(mins(0).Add(time.Duration(i)*time.Second), "Heartbeat", `{}`, "InternalError")
	}
	a := only(t, detect(s.input(mins(0), mins(30))), RuleRefused)
	if len(a) != 1 || a[0].Count != 1200 || len(a[0].Seqs) != 1000 {
		t.Fatalf("count %d seqs %d", a[0].Count, len(a[0].Seqs))
	}
}

func TestEveryFindingHasSeqs(t *testing.T) {
	s := (&script{}).call(mins(0), "Heartbeat", `{}`, "")
	for _, a := range detect(s.input(mins(0), mins(5))) {
		if len(a.Seqs) == 0 || a.Seqs[0] != a.Seq {
			t.Fatalf("%+v", a)
		}
	}
}

func TestRuleMeterBackwardsIgnoresUnitRounding(t *testing.T) {
	reading := func(v, unit string) string {
		return `{"connectorId":1,"transactionId":1,"meterValue":[{"timestamp":"2026-11-01T10:00:00Z","sampledValue":[{"value":"` + v + `"` + unit + `}]}]}`
	}
	s := (&script{}).
		call(mins(0), "MeterValues", reading("12345", ""), "{}").
		call(mins(1), "MeterValues", reading("12.3", `,"unit":"kWh"`), "{}")
	if a := only(t, detect(s.input(mins(0), mins(5))), RuleMeterBack); len(a) != 0 {
		t.Fatalf("anomalies %+v", a)
	}
}

const stop925 = `{"transactionId":925,"idTag":"T","meterStop":10,"timestamp":"2026-11-01T10:00:00Z","reason":"Remote"}`

func TestRuleStopLostOnCallError(t *testing.T) {
	s := (&script{}).callErr(mins(0), "StopTransaction", stop925, "RpcFrameworkError")
	a := only(t, detect(s.input(mins(0), mins(5))), RuleStopLost)
	want := "Stop for transaction 925 was not recorded (CALLERROR RpcFrameworkError); the CSMS may still have it open"
	if len(a) != 1 || a[0].Message != want || a[0].Seq != 1 || a[0].TxID == nil || *a[0].TxID != 925 {
		t.Fatalf("anomalies %+v", a)
	}
}

func TestRuleStopLostOnNoReply(t *testing.T) {
	s := (&script{}).call(mins(0), "StopTransaction", `{"idTag":"T","meterStop":10,"timestamp":"2026-11-01T10:00:00Z"}`, "")
	a := only(t, detect(s.input(mins(0), mins(5))), RuleStopLost)
	want := "Stop for an unknown transaction was not recorded (no reply); the CSMS may still have it open"
	if len(a) != 1 || a[0].Message != want {
		t.Fatalf("anomalies %+v", a)
	}
	if n := only(t, detect(s.input(mins(0), mins(5))), RuleNoResponse); len(n) != 0 {
		t.Fatalf("also no-response: %+v", n)
	}
}

func TestRefusedSkipsStop(t *testing.T) {
	s := (&script{}).callErr(mins(0), "StopTransaction", stop925, "RpcFrameworkError")
	got := detect(s.input(mins(0), mins(5)))
	if len(only(t, got, RuleRefused)) != 0 || len(only(t, got, RuleStopLost)) != 1 {
		t.Fatalf("anomalies %+v", got)
	}
}
