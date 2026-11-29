package analysis

import (
	"strings"
	"testing"
	"time"
)

func bootThenSilent() *script {
	s := (&script{}).call(mins(0), "BootNotification", `{}`, `{"status":"Accepted","interval":60,"currentTime":"2026-11-01T10:00:00Z"}`)
	return heartbeats(s, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10)
}

func TestOpenGapToNow(t *testing.T) {
	s := bootThenSilent()
	in := s.input(mins(0), mins(10).Add(time.Millisecond))
	in.Newest, in.Now = mins(10), mins(60)
	gaps := BuildTracks(in).Connectivity.Gaps
	if len(gaps) != 1 || !gaps[0].Open || !gaps[0].From.Equal(mins(10)) || !gaps[0].To.Equal(mins(60)) {
		t.Fatalf("gaps %+v", gaps)
	}
	a := only(t, detect(in), RuleHeartbeatGap)
	want := "No message from the charger since this one: 50 m so far (heartbeat interval 60 s)"
	if len(a) != 1 || a[0].Message != want || !a[0].At.Equal(mins(10)) {
		t.Fatalf("anomalies %+v", a)
	}

	// The range ends before the newest message: silence runs to the range's end, not to now.
	in = s.input(mins(0), mins(30))
	in.Newest, in.Now = mins(50), mins(60)
	gaps = BuildTracks(in).Connectivity.Gaps
	if len(gaps) != 1 || !gaps[0].Open || !gaps[0].To.Equal(mins(30)) {
		t.Fatalf("gaps %+v", gaps)
	}
	// The charger spoke again after the range, so "so far" would be false.
	a = only(t, detect(in), RuleHeartbeatGap)
	want = "No message from the charger for at least 20 m, to the end of the range (heartbeat interval 60 s)"
	if len(a) != 1 || a[0].Message != want {
		t.Fatalf("anomalies %+v", a)
	}
	in.Now = time.Time{} // a file source: same answer, the range still ends before the data does
	if a = only(t, detect(in), RuleHeartbeatGap); len(a) != 1 || a[0].Message != want {
		t.Fatalf("file source: %+v", a)
	}
}

func TestNoOpenGapWithoutNow(t *testing.T) {
	// A file's data just ends: a range reaching past its newest message shows no silence.
	for _, to := range []time.Time{mins(10).Add(time.Millisecond), mins(60)} {
		in := bootThenSilent().input(mins(0), to)
		in.Newest = mins(10)
		if gaps := BuildTracks(in).Connectivity.Gaps; len(gaps) != 0 {
			t.Fatalf("to %v: gaps %+v", to, gaps)
		}
	}
}

func TestDurationDays(t *testing.T) {
	if d := duration(273600); d != "3 d 4 h" {
		t.Fatalf("%q", d)
	}
	if d := duration(2 * 86400); d != "2 d" {
		t.Fatalf("%q", d)
	}
}

func TestThinKeepsExtremes(t *testing.T) {
	from := mins(0)
	var pts []EnergyPoint
	for i := 0; i < 10000; i++ {
		v := float64(i) * 0.01
		if i == 5000 {
			v = -5
		}
		pts = append(pts, EnergyPoint{At: from.Add(time.Duration(i) * time.Second), Connector: 1, TxID: 9, KWh: &v, Seq: int64(i)})
	}
	to := from.Add(10000 * time.Second)
	got := Thin(Tracks{Energy: pts}, from, to, 600).Energy
	if len(got) > 1800 || len(got) < 600 {
		t.Fatalf("%d points", len(got))
	}
	seen := map[int64]bool{}
	for i, p := range got {
		if i > 0 && p.At.Before(got[i-1].At) {
			t.Fatalf("unsorted at %d", i)
		}
		seen[p.Seq] = true
	}
	if !seen[0] || !seen[9999] || !seen[5000] {
		t.Fatalf("first %v last %v dip %v", seen[0], seen[9999], seen[5000])
	}
	small := Thin(Tracks{Energy: pts[:500]}, from, to, 600).Energy
	if len(small) != 500 {
		t.Fatalf("small series changed: %d", len(small))
	}
}

func TestThinSeriesApart(t *testing.T) {
	from := mins(0)
	var pts []EnergyPoint
	for i := 0; i < 4000; i++ {
		v := float64(i)
		pts = append(pts, EnergyPoint{At: from.Add(time.Duration(i) * time.Second), Connector: 1 + i%2, KWh: &v, Seq: int64(i)})
	}
	got := Thin(Tracks{Energy: pts}, from, from.Add(4000*time.Second), 600).Energy
	conns := map[int]int{}
	for _, p := range got {
		conns[p.Connector]++
	}
	if conns[1] == 0 || conns[2] == 0 || len(got) >= 4000 {
		t.Fatalf("%v of %d", conns, len(got))
	}
}

func TestThinSkew(t *testing.T) {
	from := mins(0)
	var pts []SkewPoint
	for i := 0; i < 5000; i++ {
		sec := 1.0
		if i == 2500 {
			sec = 9000
		}
		pts = append(pts, SkewPoint{At: from.Add(time.Duration(i) * time.Second), Seconds: sec, Action: "MeterValues", Seq: int64(i)})
	}
	got := Thin(Tracks{Skew: pts}, from, from.Add(5000*time.Second), 600).Skew
	spike := false
	for _, p := range got {
		spike = spike || p.Seq == 2500
	}
	if len(got) > 1800 || !spike || !strings.Contains(got[0].Action, "Meter") {
		t.Fatalf("%d points, spike %v", len(got), spike)
	}
}
