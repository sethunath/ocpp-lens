package timeline

import (
	"strings"
	"time"

	"github.com/sethunath/ocpp-lens/internal/ocpp"
)

const minRun = 3

var collapsible = map[string]bool{"Heartbeat": true, "MeterValues": true}

func groupable(r Row) bool {
	return r.Type == "exchange" && r.Status == StatusOK && collapsible[r.Action]
}

// Collapse folds runs of minRun or more consecutive successful Heartbeat or MeterValues
// exchanges into one group row. The two may alternate within a run: during a session they
// interleave, and a run of one type alone would never form. A row with any problem is never
// folded away.
func Collapse(rows []Row) []Row {
	out := make([]Row, 0, len(rows))
	for i := 0; i < len(rows); {
		j := i
		for j < len(rows) && groupable(rows[j]) {
			j++
		}
		if j-i >= minRun {
			children := append([]Row(nil), rows[i:j]...)
			out = append(out, Row{Type: "group", At: rows[i].At, Direction: rows[i].Direction, Action: groupAction(children), Status: StatusOK, Count: j - i, Children: children})
			i = j
			continue
		}
		out = append(out, rows[i])
		i++
	}
	return out
}

// groupAction names a group by its distinct actions in first-seen order: "Heartbeat + MeterValues".
func groupAction(rows []Row) string {
	var names []string
	seen := map[string]bool{}
	for _, r := range rows {
		if !seen[r.Action] {
			seen[r.Action] = true
			names = append(names, r.Action)
		}
	}
	return strings.Join(names, " + ")
}

func Build(msgs []ocpp.Message, windowEnd time.Time) []Row {
	return Collapse(Pair(msgs, windowEnd))
}
