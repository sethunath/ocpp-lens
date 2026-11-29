// Package timeline turns a station's messages into display rows.
package timeline

import (
	"bytes"
	"strconv"
	"time"

	"github.com/sethunath/ocpp-lens/internal/fields"
	"github.com/sethunath/ocpp-lens/internal/ocpp"
)

type Status string

const (
	StatusOK         Status = "ok"
	StatusError      Status = "error"
	StatusLate       Status = "late"
	StatusUnanswered Status = "unanswered"
	StatusPending    Status = "pending"
	StatusOrphan     Status = "orphan"
	// StatusRejected: the reply refused the request (e.g. StartTransaction → ConcurrentTx).
	StatusRejected Status = "rejected"
	// StatusFault: the charger reported a fault in a StatusNotification.
	StatusFault Status = "fault"
)

type Row struct {
	Type      string         `json:"type"`
	At        time.Time      `json:"at"`
	Direction ocpp.Direction `json:"direction"`
	Action    string         `json:"action"`
	Status    Status         `json:"status"`
	Request   *ocpp.Message  `json:"request,omitempty"`
	Response  *ocpp.Message  `json:"response,omitempty"`
	LatencyMs *int64         `json:"latencyMs,omitempty"`
	// DuplicateReplies counts extra, byte-identical copies of the reply. CitrineOS logs many
	// CSMS replies two or three times in OCPPMessages; showing each copy as an orphan would
	// bury real problems.
	DuplicateReplies int            `json:"duplicateReplies,omitempty"`
	Fields           []fields.Field `json:"fields,omitempty"`
	Connector        *int           `json:"connector,omitempty"`
	Count            int            `json:"count,omitempty"`
	Children         []Row          `json:"children,omitempty"`
}

const UnansweredAfter = 30 * time.Second

// duplicateWindow bounds how late an identical reply may arrive and still count as a
// logging duplicate. CitrineOS copies land within 0.6 s in real data; a later identical
// reply is a real event (often an empty {} to a reused ID) and must stay visible.
const duplicateWindow = 5 * time.Second

type openKey struct {
	dir ocpp.Direction
	id  string
}

// Pair joins each CALL with its RESULT or CALLERROR. msgs must already be sorted by
// (ReceivedAt, Kind, Seq). The key includes the call's direction, because the charger and
// the CSMS number their own calls independently. A new CALL with an ID that is still open
// closes the old one as unanswered: chargers often reuse small counters, and a reply must
// never be attached to a stale call.
func Pair(msgs []ocpp.Message, windowEnd time.Time) []Row {
	rows := make([]Row, 0, len(msgs))
	open := map[openKey]int{}
	closed := map[openKey]int{} // last answered row per key, to recognise duplicate replies
	for i := range msgs {
		m := msgs[i] // copy: rows must not alias the reader's slice
		switch m.Kind {
		case ocpp.KindCall:
			k := openKey{m.Direction, m.MessageID}
			if idx, ok := open[k]; ok {
				rows[idx].Status = StatusUnanswered
			}
			rows = append(rows, Row{Type: "exchange", At: m.ReceivedAt, Direction: m.Direction, Action: m.Action, Status: StatusPending, Request: &m})
			open[k] = len(rows) - 1
		default:
			k := openKey{m.Direction.Opposite(), m.MessageID}
			idx, ok := open[k]
			if !ok {
				if c, seen := closed[k]; seen && sameReply(rows[c].Response, &m) && m.ReceivedAt.Sub(rows[c].Response.ReceivedAt) <= duplicateWindow {
					rows[c].DuplicateReplies++
					continue
				}
				rows = append(rows, Row{Type: "exchange", At: m.ReceivedAt, Direction: m.Direction.Opposite(), Status: StatusOrphan, Response: &m})
				continue
			}
			delete(open, k)
			closed[k] = idx
			r := &rows[idx]
			m.Action = r.Action
			r.Response = &m
			lat := m.ReceivedAt.Sub(r.At)
			ms := lat.Milliseconds()
			r.LatencyMs = &ms
			switch {
			case m.Kind == ocpp.KindError:
				r.Status = StatusError
			case lat > UnansweredAfter:
				r.Status = StatusLate
			default:
				r.Status = StatusOK
			}
		}
	}
	for _, idx := range open {
		if windowEnd.Sub(rows[idx].At) < UnansweredAfter {
			rows[idx].Status = StatusPending
		} else {
			rows[idx].Status = StatusUnanswered
		}
	}
	for i := range rows {
		annotate(&rows[i])
	}
	return rows
}

var refusals = map[string]bool{"Rejected": true, "Blocked": true, "Expired": true, "Invalid": true, "ConcurrentTx": true}

// annotate sets the row's readable fields and connector, and marks refused replies and
// reported faults. error, late, unanswered and orphan keep priority: they say more about
// the exchange than the payload does.
func annotate(r *Row) {
	if r.Request != nil {
		r.Fields = fields.Flatten(r.Action, r.Request.Payload, "")
	}
	if r.Response != nil && r.Response.Kind == ocpp.KindResult {
		r.Fields = append(r.Fields, fields.Flatten(r.Action, r.Response.Payload, "res.")...)
	}
	f := map[string]string{}
	for _, x := range r.Fields {
		f[x.Name] = x.Value
	}
	if r.Request != nil {
		if n, err := strconv.Atoi(f["connectorId"]); err == nil {
			r.Connector = &n
		}
	}
	switch {
	case r.Status == StatusOK && (refusals[f["res.status"]] || refusals[f["res.idTagInfo.status"]]):
		r.Status = StatusRejected
	case (r.Status == StatusOK || r.Status == StatusPending) && r.Action == "StatusNotification" &&
		(f["status"] == "Faulted" || (f["errorCode"] != "" && f["errorCode"] != "NoError")):
		r.Status = StatusFault
	}
}

func sameReply(a, b *ocpp.Message) bool {
	return a != nil && a.Kind == b.Kind && a.ErrorCode == b.ErrorCode && bytes.Equal(a.Payload, b.Payload)
}
