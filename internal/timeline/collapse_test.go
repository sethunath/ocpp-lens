package timeline

import (
	"testing"
	"time"
)

func ex(i int, action string, st Status) Row {
	return Row{Type: "exchange", At: t0.Add(time.Duration(i) * time.Minute), Action: action, Status: st}
}

func types(rows []Row) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Type
	}
	return out
}

func TestCollapseRunOfFive(t *testing.T) {
	var in []Row
	for i := 0; i < 5; i++ {
		in = append(in, ex(i, "Heartbeat", StatusOK))
	}
	out := Collapse(in)
	if len(out) != 1 || out[0].Type != "group" || out[0].Count != 5 || len(out[0].Children) != 5 {
		t.Fatalf("out %+v", out)
	}
	if !out[0].At.Equal(t0) || out[0].Action != "Heartbeat" || out[0].Status != StatusOK {
		t.Fatalf("group %+v", out[0])
	}
}

func TestCollapseShortRunKept(t *testing.T) {
	out := Collapse([]Row{ex(0, "Heartbeat", StatusOK), ex(1, "Heartbeat", StatusOK)})
	if len(out) != 2 || out[0].Type != "exchange" {
		t.Fatalf("out %v", types(out))
	}
}

func TestCollapseBrokenByOtherAction(t *testing.T) {
	in := []Row{
		ex(0, "Heartbeat", StatusOK), ex(1, "Heartbeat", StatusOK), ex(2, "Heartbeat", StatusOK),
		ex(3, "StatusNotification", StatusOK),
		ex(4, "Heartbeat", StatusOK), ex(5, "Heartbeat", StatusOK), ex(6, "Heartbeat", StatusOK),
	}
	out := Collapse(in)
	if len(out) != 3 || out[0].Type != "group" || out[0].Count != 3 || out[1].Type != "exchange" || out[2].Type != "group" || out[2].Count != 3 {
		t.Fatalf("out %v", types(out))
	}
}

func TestCollapseNotOk(t *testing.T) {
	out := Collapse([]Row{ex(0, "Heartbeat", StatusOK), ex(1, "Heartbeat", StatusUnanswered), ex(2, "Heartbeat", StatusOK)})
	if len(out) != 3 {
		t.Fatalf("out %v", types(out))
	}
}

func TestCollapseOtherActionsNever(t *testing.T) {
	var in []Row
	for i := 0; i < 4; i++ {
		in = append(in, ex(i, "StatusNotification", StatusOK))
	}
	if out := Collapse(in); len(out) != 4 {
		t.Fatalf("out %v", types(out))
	}
}

func TestCollapseMeterValues(t *testing.T) {
	var in []Row
	for i := 0; i < 3; i++ {
		in = append(in, ex(i, "MeterValues", StatusOK))
	}
	if out := Collapse(in); len(out) != 1 || out[0].Count != 3 {
		t.Fatalf("out %v", types(out))
	}
}

func TestCollapseSkipsProblemStatuses(t *testing.T) {
	rows := Collapse([]Row{ex(0, "MeterValues", StatusFault), ex(1, "MeterValues", StatusFault), ex(2, "MeterValues", StatusRejected)})
	if len(rows) != 3 {
		t.Fatalf("types %v", types(rows))
	}
}

func TestCollapseAlternatingBackground(t *testing.T) {
	var in []Row
	for i, a := range []string{"Heartbeat", "MeterValues", "Heartbeat", "MeterValues", "Heartbeat"} {
		in = append(in, ex(i, a, StatusOK))
	}
	out := Collapse(in)
	if len(out) != 1 || out[0].Action != "Heartbeat + MeterValues" || out[0].Count != 5 {
		t.Fatalf("out %+v", out)
	}
}

func TestCollapseBackgroundBrokenByForeground(t *testing.T) {
	var in []Row
	for i, a := range []string{"Heartbeat", "MeterValues", "StatusNotification", "Heartbeat", "MeterValues", "Heartbeat"} {
		in = append(in, ex(i, a, StatusOK))
	}
	out := Collapse(in)
	if len(out) != 4 || out[0].Action != "Heartbeat" || out[1].Action != "MeterValues" || out[2].Action != "StatusNotification" ||
		out[3].Type != "group" || out[3].Count != 3 {
		t.Fatalf("out %v %+v", types(out), out)
	}
}
