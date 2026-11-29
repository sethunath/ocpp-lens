package timeline

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/sethunath/ocpp-lens/internal/ocpp"
)

var t0 = time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)

func call(at time.Duration, dir ocpp.Direction, id, action string) ocpp.Message {
	return ocpp.Message{ReceivedAt: t0.Add(at), Direction: dir, Kind: ocpp.KindCall, MessageID: id, Action: action, Payload: json.RawMessage(`{}`)}
}

func reply(at time.Duration, dir ocpp.Direction, id string) ocpp.Message {
	return ocpp.Message{ReceivedAt: t0.Add(at), Direction: dir, Kind: ocpp.KindResult, MessageID: id, Payload: json.RawMessage(`{}`)}
}

const cp, cs = ocpp.ChargerToCSMS, ocpp.CSMSToCharger

func TestPairBasic(t *testing.T) {
	rows := Pair([]ocpp.Message{
		call(0, cp, "1", "StartTransaction"),
		reply(340*time.Millisecond, cs, "1"),
	}, t0.Add(time.Hour))
	if len(rows) != 1 || rows[0].Status != StatusOK || rows[0].LatencyMs == nil || *rows[0].LatencyMs != 340 {
		t.Fatalf("rows %+v", rows)
	}
	if rows[0].Response.Action != "StartTransaction" || rows[0].Action != "StartTransaction" || rows[0].Type != "exchange" {
		t.Fatalf("row %+v", rows[0])
	}
}

func TestPairBothDirections(t *testing.T) {
	rows := Pair([]ocpp.Message{
		call(0, cs, "r1", "RemoteStopTransaction"),
		reply(time.Second, cp, "r1"),
	}, t0.Add(time.Hour))
	if len(rows) != 1 || rows[0].Status != StatusOK || rows[0].Direction != ocpp.CSMSToCharger {
		t.Fatalf("rows %+v", rows)
	}
}

func TestPairError(t *testing.T) {
	r := reply(time.Second, cs, "1")
	r.Kind = ocpp.KindError
	rows := Pair([]ocpp.Message{call(0, cp, "1", "StopTransaction"), r}, t0.Add(time.Hour))
	if len(rows) != 1 || rows[0].Status != StatusError {
		t.Fatalf("rows %+v", rows)
	}
}

func TestPairUnansweredVsPending(t *testing.T) {
	msgs := []ocpp.Message{call(0, cp, "1", "StopTransaction")}
	if rows := Pair(msgs, t0.Add(60*time.Second)); rows[0].Status != StatusUnanswered {
		t.Fatalf("got %s", rows[0].Status)
	}
	if rows := Pair(msgs, t0.Add(10*time.Second)); rows[0].Status != StatusPending {
		t.Fatalf("got %s", rows[0].Status)
	}
}

func TestPairLate(t *testing.T) {
	rows := Pair([]ocpp.Message{call(0, cp, "1", "MeterValues"), reply(31*time.Second, cs, "1")}, t0.Add(time.Hour))
	if len(rows) != 1 || rows[0].Status != StatusLate || rows[0].Response == nil {
		t.Fatalf("rows %+v", rows)
	}
}

func TestPairIDReuse(t *testing.T) {
	rows := Pair([]ocpp.Message{
		call(0, cp, "1", "Heartbeat"),
		call(5*time.Second, cp, "1", "Heartbeat"),
		reply(5200*time.Millisecond, cs, "1"),
	}, t0.Add(time.Hour))
	if len(rows) != 2 || rows[0].Status != StatusUnanswered || rows[0].Response != nil {
		t.Fatalf("rows %+v", rows)
	}
	if rows[1].Status != StatusOK || *rows[1].LatencyMs != 200 {
		t.Fatalf("row 1 %+v", rows[1])
	}
}

func TestPairSameTimestamp(t *testing.T) {
	rows := Pair([]ocpp.Message{call(0, cp, "1", "Heartbeat"), reply(0, cs, "1")}, t0.Add(time.Hour))
	if len(rows) != 1 || rows[0].Status != StatusOK || *rows[0].LatencyMs != 0 {
		t.Fatalf("rows %+v", rows)
	}
}

func TestPairOrphanResponse(t *testing.T) {
	rows := Pair([]ocpp.Message{reply(0, cs, "9")}, t0.Add(time.Hour))
	if len(rows) != 1 || rows[0].Status != StatusOrphan || rows[0].Response == nil || rows[0].Request != nil {
		t.Fatalf("rows %+v", rows)
	}
	if rows[0].Direction != cp {
		t.Fatalf("orphan direction should be the request's (charger_to_csms), got %s", rows[0].Direction)
	}
}

func TestPairDuplicateReplyLogged(t *testing.T) {
	rows := Pair([]ocpp.Message{
		call(0, cp, "1", "StatusNotification"),
		reply(25*time.Millisecond, cs, "1"),
		reply(25*time.Millisecond, cs, "1"),
		reply(25*time.Millisecond, cs, "1"),
	}, t0.Add(time.Hour))
	if len(rows) != 1 || rows[0].Status != StatusOK || rows[0].DuplicateReplies != 2 {
		t.Fatalf("rows %+v", rows)
	}
}

func TestPairLateIdenticalReplyIsOrphan(t *testing.T) {
	rows := Pair([]ocpp.Message{
		call(0, cp, "5", "StatusNotification"),
		reply(100*time.Millisecond, cs, "5"),
		reply(2*time.Hour, cs, "5"),
	}, t0.Add(3*time.Hour))
	if len(rows) != 2 || rows[0].DuplicateReplies != 0 || rows[1].Status != StatusOrphan {
		t.Fatalf("rows %+v", rows)
	}
}

func TestPairDifferentSecondReplyIsOrphan(t *testing.T) {
	second := reply(time.Second, cs, "1")
	second.Payload = json.RawMessage(`{"status":"Rejected"}`)
	rows := Pair([]ocpp.Message{call(0, cp, "1", "Authorize"), reply(100*time.Millisecond, cs, "1"), second}, t0.Add(time.Hour))
	if len(rows) != 2 || rows[1].Status != StatusOrphan || rows[0].DuplicateReplies != 0 {
		t.Fatalf("rows %+v", rows)
	}
}

func TestPairSameIDOtherDirection(t *testing.T) {
	rows := Pair([]ocpp.Message{
		call(0, cp, "7", "Heartbeat"),
		call(100*time.Millisecond, cs, "7", "GetConfiguration"),
		reply(200*time.Millisecond, cs, "7"),
		reply(300*time.Millisecond, cp, "7"),
	}, t0.Add(time.Hour))
	if len(rows) != 2 || rows[0].Status != StatusOK || rows[1].Status != StatusOK {
		t.Fatalf("rows %+v", rows)
	}
	if rows[0].Action != "Heartbeat" || *rows[0].LatencyMs != 200 || rows[1].Action != "GetConfiguration" || *rows[1].LatencyMs != 200 {
		t.Fatalf("rows %+v %+v", rows[0], rows[1])
	}
}

func withPayload(m ocpp.Message, p string) ocpp.Message {
	m.Payload = json.RawMessage(p)
	return m
}

func fieldMap(r Row) map[string]string {
	m := map[string]string{}
	for _, f := range r.Fields {
		m[f.Name] = f.Value
	}
	return m
}

func TestPairFields(t *testing.T) {
	rows := Pair([]ocpp.Message{
		withPayload(call(0, cp, "1", "StartTransaction"), `{"connectorId":2,"idTag":"T"}`),
		withPayload(reply(time.Second, cs, "1"), `{"transactionId":9,"idTagInfo":{"status":"Accepted"}}`),
	}, t0.Add(time.Hour))
	f := fieldMap(rows[0])
	if f["connectorId"] != "2" || f["res.transactionId"] != "9" || rows[0].Connector == nil || *rows[0].Connector != 2 || rows[0].Status != StatusOK {
		t.Fatalf("row %+v fields %v", rows[0], f)
	}
}

func TestPairRejected(t *testing.T) {
	rows := Pair([]ocpp.Message{
		withPayload(call(0, cp, "1", "StartTransaction"), `{"connectorId":2,"idTag":"T"}`),
		withPayload(reply(time.Second, cs, "1"), `{"transactionId":0,"idTagInfo":{"status":"ConcurrentTx"}}`),
		call(2*time.Second, cs, "r", "RemoteStartTransaction"),
		withPayload(reply(3*time.Second, cp, "r"), `{"status":"Rejected"}`),
	}, t0.Add(time.Hour))
	if rows[0].Status != StatusRejected || rows[1].Status != StatusRejected {
		t.Fatalf("statuses %s %s", rows[0].Status, rows[1].Status)
	}
}

func TestPairFault(t *testing.T) {
	sn := func(id, p string) ocpp.Message { return withPayload(call(0, cp, id, "StatusNotification"), p) }
	rows := Pair([]ocpp.Message{
		sn("1", `{"connectorId":1,"status":"Faulted","errorCode":"NoError"}`), reply(time.Second, cs, "1"),
		sn("2", `{"connectorId":1,"status":"Available","errorCode":"GroundFailure"}`), reply(time.Second, cs, "2"),
		sn("3", `{"connectorId":1,"status":"Charging","errorCode":"NoError"}`), reply(time.Second, cs, "3"),
	}, t0.Add(time.Hour))
	if rows[0].Status != StatusFault || rows[1].Status != StatusFault || rows[2].Status != StatusOK {
		t.Fatalf("statuses %s %s %s", rows[0].Status, rows[1].Status, rows[2].Status)
	}
}

func TestPairErrorBeatsRejected(t *testing.T) {
	e := reply(time.Second, cs, "1")
	e.Kind, e.ErrorCode = ocpp.KindError, "InternalError"
	rows := Pair([]ocpp.Message{withPayload(call(0, cp, "1", "StatusNotification"), `{"connectorId":1,"status":"Faulted","errorCode":"NoError"}`), e}, t0.Add(time.Hour))
	if rows[0].Status != StatusError {
		t.Fatalf("status %s", rows[0].Status)
	}
}
