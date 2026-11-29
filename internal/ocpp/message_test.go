package ocpp

import (
	"encoding/json"
	"testing"
)

func TestParseFrameCall(t *testing.T) {
	m, err := ParseFrame(json.RawMessage(`[2,"m1","Heartbeat",{}]`))
	if err != nil {
		t.Fatal(err)
	}
	if m.Kind != KindCall || m.MessageID != "m1" || m.Action != "Heartbeat" || string(m.Payload) != "{}" {
		t.Fatalf("got %+v", m)
	}
}

func TestParseFrameResult(t *testing.T) {
	m, err := ParseFrame(json.RawMessage(`[3,"m1",{"currentTime":"2026-11-08T10:00:00Z"}]`))
	if err != nil {
		t.Fatal(err)
	}
	if m.Kind != KindResult || m.MessageID != "m1" || m.Action != "" {
		t.Fatalf("got %+v", m)
	}
	if string(m.Payload) != `{"currentTime":"2026-11-08T10:00:00Z"}` {
		t.Fatalf("payload %s", m.Payload)
	}
}

func TestParseFrameError(t *testing.T) {
	m, err := ParseFrame(json.RawMessage(`[4,"m1","InternalError","boom",{}]`))
	if err != nil {
		t.Fatal(err)
	}
	if m.Kind != KindError || m.ErrorCode != "InternalError" || m.ErrorDesc != "boom" {
		t.Fatalf("got %+v", m)
	}
}

func TestParseFrameStringWrapped(t *testing.T) {
	m, err := ParseFrame(json.RawMessage(`"[2,\"m1\",\"Heartbeat\",{}]"`))
	if err != nil {
		t.Fatal(err)
	}
	if m.Kind != KindCall || m.MessageID != "m1" || m.Action != "Heartbeat" || string(m.Payload) != "{}" {
		t.Fatalf("got %+v", m)
	}
}

func TestParseFrameRejects(t *testing.T) {
	for _, in := range []string{`{}`, `[]`, `[9,"x"]`, `[2,"m1"]`, `"not json"`} {
		if _, err := ParseFrame(json.RawMessage(in)); err == nil {
			t.Errorf("%s: expected error", in)
		}
	}
}

func TestDirectionFromOrigin(t *testing.T) {
	if d, err := DirectionFromOrigin("cs"); err != nil || d != ChargerToCSMS {
		t.Errorf("cs: %v %v", d, err)
	}
	if d, err := DirectionFromOrigin("csms"); err != nil || d != CSMSToCharger {
		t.Errorf("csms: %v %v", d, err)
	}
	if _, err := DirectionFromOrigin("other"); err == nil {
		t.Error("other: expected error")
	}
}
