package analysis

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/sethunath/ocpp-lens/internal/ocpp"
	"github.com/sethunath/ocpp-lens/internal/reader"
	"github.com/sethunath/ocpp-lens/internal/timeline"
)

var t0 = time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)

func mins(n float64) time.Time { return t0.Add(time.Duration(n * float64(time.Minute))) }

// script builds a station's traffic: each step is a charger CALL and, unless reply is "",
// the CSMS's answer 100 ms later.
type script struct {
	msgs []ocpp.Message
	n    int
}

func (s *script) call(at time.Time, action, payload, reply string) *script {
	s.n++
	id := fmt.Sprint(s.n)
	s.msgs = append(s.msgs, ocpp.Message{Seq: int64(len(s.msgs) + 1), Station: "CP", ReceivedAt: at, Direction: ocpp.ChargerToCSMS,
		Kind: ocpp.KindCall, MessageID: id, Action: action, Payload: json.RawMessage(payload)})
	if reply != "" {
		s.msgs = append(s.msgs, ocpp.Message{Seq: int64(len(s.msgs) + 1), Station: "CP", ReceivedAt: at.Add(100 * time.Millisecond),
			Direction: ocpp.CSMSToCharger, Kind: ocpp.KindResult, MessageID: id, Payload: json.RawMessage(reply)})
	}
	return s
}

// callErr is call answered by a CALLERROR with code.
func (s *script) callErr(at time.Time, action, payload, code string) *script {
	s.call(at, action, payload, "")
	s.msgs = append(s.msgs, ocpp.Message{Seq: int64(len(s.msgs) + 1), Station: "CP", ReceivedAt: at.Add(100 * time.Millisecond),
		Direction: ocpp.CSMSToCharger, Kind: ocpp.KindError, MessageID: fmt.Sprint(s.n), ErrorCode: code, ErrorDesc: "boom"})
	return s
}

func (s *script) input(from, to time.Time) Input {
	return Input{Messages: s.msgs, Rows: timeline.Pair(s.msgs, to), From: from, To: to}
}

func status(c int, st string) string {
	return fmt.Sprintf(`{"connectorId":%d,"status":%q,"errorCode":"NoError"}`, c, st)
}

// sample loads one anonymised incident over its full span.
func sample(t *testing.T, station string) Input {
	t.Helper()
	r, errs, err := reader.LoadDir("../../testdata/samples")
	if err != nil || len(errs) > 0 {
		t.Fatalf("load: %v %v", err, errs)
	}
	b, err := r.Bounds(context.Background(), station)
	if err != nil {
		t.Fatal(err)
	}
	to := b.Newest.Add(time.Millisecond)
	msgs, err := r.Messages(context.Background(), reader.Query{Station: station, From: b.Oldest, To: to, Limit: 1 << 30})
	if err != nil {
		t.Fatal(err)
	}
	return Input{Messages: msgs, Rows: timeline.Pair(msgs, to), From: b.Oldest, To: to}
}
