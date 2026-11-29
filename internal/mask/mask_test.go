package mask

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sethunath/ocpp-lens/internal/ocpp"
	"github.com/sethunath/ocpp-lens/internal/reader"
)

var key = []byte("test key")

func TestTagStableAndDistinct(t *testing.T) {
	a, b, c := Tag(key, "CARD-1"), Tag(key, "CARD-1"), Tag(key, "CARD-2")
	if a != b || a == c {
		t.Fatalf("%s %s %s", a, b, c)
	}
	if !regexp.MustCompile(`^tag#[0-9a-f]{6}$`).MatchString(a) {
		t.Fatalf("format %q", a)
	}
	if Tag([]byte("other"), "CARD-1") == a {
		t.Fatal("key ignored")
	}
}

type stub struct{ msgs []ocpp.Message }

func (s stub) Stations(context.Context) ([]reader.Station, error) { return nil, nil }
func (s stub) Bounds(context.Context, string) (reader.Bounds, error) {
	return reader.Bounds{}, nil
}
func (s stub) Messages(context.Context, reader.Query) ([]ocpp.Message, error) {
	out := make([]ocpp.Message, len(s.msgs))
	copy(out, s.msgs)
	return out, nil
}
func (s stub) ActionCounts(context.Context, string, time.Time, time.Time) (map[string]int, error) {
	return nil, nil
}

type snapStub struct{ stub }

func (s snapStub) Snapshot(ctx context.Context, station string, actions []string, limit int,
	window func(reader.Bounds) (time.Time, time.Time, error)) (reader.Snapshot, error) {
	m, _ := s.Messages(ctx, reader.Query{})
	return reader.Snapshot{Messages: m}, nil
}

func msg(seq int64, action string, kind ocpp.Kind, payload string) ocpp.Message {
	return ocpp.Message{Seq: seq, Station: "CP", Action: action, Kind: kind, Payload: json.RawMessage(payload)}
}

const meter = `{"connectorId":1,"meterValue":[{"timestamp":"2026-11-08T10:00:00Z","sampledValue":[{"value":"30989020.0"}]}]}`

var secrets = []string{"CARD-START", "PARENT-1", "CARD-LIST", "PARENT-LIST", "AA:BB:CC:DD:EE:FF", "CARD-REMOTE"}

func fixture() []ocpp.Message {
	return []ocpp.Message{
		msg(1, "StartTransaction", ocpp.KindCall, `{"connectorId":1,"idTag":"CARD-START","meterStart":0}`),
		msg(2, "", ocpp.KindResult, `{"idTagInfo":{"status":"Accepted","parentIdTag":"PARENT-1"},"transactionId":7}`),
		msg(3, "SendLocalList", ocpp.KindCall, `{"listVersion":2,"updateType":"Full","localAuthorizationList":[{"idTag":"CARD-LIST","idTagInfo":{"status":"Accepted","parentIdTag":"PARENT-LIST"}}]}`),
		msg(4, "DataTransfer", ocpp.KindCall, `{"vendorId":"x","messageId":"mac","data":"AA:BB:CC:DD:EE:FF"}`),
		msg(5, "RemoteStartTransaction", ocpp.KindCall, `{"idTag":"CARD-REMOTE"}`),
		msg(6, "MeterValues", ocpp.KindCall, meter),
	}
}

func checkMasked(t *testing.T, got []ocpp.Message) {
	t.Helper()
	for _, m := range got {
		for _, s := range secrets {
			if strings.Contains(string(m.Payload), s) {
				t.Errorf("seq %d leaks %q: %s", m.Seq, s, m.Payload)
			}
		}
	}
	if !strings.Contains(string(got[0].Payload), `"idTag":"`+Tag(key, "CARD-START")+`"`) {
		t.Errorf("start not tagged: %s", got[0].Payload)
	}
	if !strings.Contains(string(got[3].Payload), `"data":"REDACTED"`) {
		t.Errorf("data not redacted: %s", got[3].Payload)
	}
	if string(got[5].Payload) != meter {
		t.Errorf("meter changed: %s", got[5].Payload)
	}
}

func TestWrapRewritesEveryTag(t *testing.T) {
	src := stub{fixture()}
	got, err := Wrap(src, key).Messages(context.Background(), reader.Query{})
	if err != nil {
		t.Fatal(err)
	}
	checkMasked(t, got)
	if strings.Contains(string(src.msgs[0].Payload), "tag#") {
		t.Error("inner source's messages were modified")
	}
}

func TestWrapKeepsSnapshotter(t *testing.T) {
	if _, ok := Wrap(stub{fixture()}, key).(reader.Snapshotter); ok {
		t.Fatal("plain source gained Snapshot")
	}
	sn, ok := Wrap(snapStub{stub{fixture()}}, key).(reader.Snapshotter)
	if !ok {
		t.Fatal("Snapshotter lost")
	}
	snap, err := sn.Snapshot(context.Background(), "CP", nil, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	checkMasked(t, snap.Messages)
}

func TestUnparsablePayloadDropped(t *testing.T) {
	got, err := Wrap(stub{[]ocpp.Message{msg(1, "Authorize", ocpp.KindCall, `{"idTag":"CARD-START"`)}}, key).
		Messages(context.Background(), reader.Query{})
	if err != nil {
		t.Fatal(err)
	}
	if string(got[0].Payload) != "null" {
		t.Fatalf("payload %s", got[0].Payload)
	}
}

func TestNumericTagMasked(t *testing.T) {
	got, _ := Wrap(stub{[]ocpp.Message{msg(1, "Authorize", ocpp.KindCall, `{"idTag":12345678}`)}}, key).
		Messages(context.Background(), reader.Query{})
	if strings.Contains(string(got[0].Payload), "12345678") || !strings.Contains(string(got[0].Payload), "tag#") {
		t.Fatalf("payload %s", got[0].Payload)
	}
}
