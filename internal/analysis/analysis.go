// Package analysis derives the tracks and anomalies of one station's time window. It is pure:
// it reads the messages and their paired rows and does no I/O.
package analysis

import (
	"strconv"
	"time"

	"github.com/sethunath/ocpp-lens/internal/ocpp"
	"github.com/sethunath/ocpp-lens/internal/timeline"
)

// Input is one window of a station's traffic. Messages are sorted as reader.SortMessages
// leaves them; Rows are timeline.Pair's output for them, before any filter or collapse.
type Input struct {
	Messages []ocpp.Message
	Rows     []timeline.Row
	From, To time.Time
	// Newest is the station's newest message, inside the range or not. Now is the current
	// time for a live source and zero for files, which have no "now": when the range reaches
	// the newest message, a silence still going on is measured up to Now.
	Newest, Now time.Time
}

// fieldsOf indexes a row's flattened fields by name.
func fieldsOf(r timeline.Row) map[string]string {
	f := make(map[string]string, len(r.Fields))
	for _, x := range r.Fields {
		f[x.Name] = x.Value
	}
	return f
}

func atoi(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// calls returns the charger-initiated exchanges with a request, in time order.
func calls(in Input, action string) []timeline.Row {
	var out []timeline.Row
	for _, r := range in.Rows {
		if r.Request != nil && r.Direction == ocpp.ChargerToCSMS && r.Action == action {
			out = append(out, r)
		}
	}
	return out
}
