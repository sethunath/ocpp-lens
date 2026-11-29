package anonymize

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

func row(frame string) []byte {
	return []byte(`{"id":7,"stationId":"STATION-42","correlationId":"c-1","origin":"cs","protocol":"ocpp1.6","message":` + frame + `,"timestamp":"2026-11-08T10:00:00.123Z"}`)
}

func scrub(t *testing.T, s Scrubber, in []byte) string {
	t.Helper()
	out, err := s.Line(in)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

var tagRe = regexp.MustCompile(`TAG-[0-9a-f]{6}`)

func TestScrubIdTagStable(t *testing.T) {
	s := Scrubber{Salt: "salt"}
	a := scrub(t, s, row(`[2,"1","Authorize",{"idTag":"ABC123"}]`))
	b := scrub(t, s, row(`[2,"2","StartTransaction",{"connectorId":1,"idTag":"ABC123","meterStart":0,"timestamp":"2026-11-08T10:00:00Z"}]`))
	if strings.Contains(a+b, "ABC123") {
		t.Fatalf("idTag leaked: %s %s", a, b)
	}
	ta, tb := tagRe.FindString(a), tagRe.FindString(b)
	if ta == "" || ta != tb {
		t.Fatalf("tags %q %q", ta, tb)
	}
	if c := scrub(t, s, row(`[2,"3","Authorize",{"idTag":"OTHER"}]`)); tagRe.FindString(c) == ta {
		t.Fatal("different idTags mapped to the same value")
	}
}

func TestScrubNested(t *testing.T) {
	s := Scrubber{Salt: "salt"}
	out := scrub(t, s, row(`[2,"1","StopTransaction",{"idTag":"SECRET","transactionId":5,"meterStop":5000,"transactionData":[{"timestamp":"2026-11-08T10:00:00Z","sampledValue":[{"value":"5000","measurand":"Energy.Active.Import.Register"}]}],"idTagInfo":{"parentIdTag":"PARENT"}}]`))
	if strings.Contains(out, "SECRET") || strings.Contains(out, "PARENT") {
		t.Fatalf("leak: %s", out)
	}
	if !strings.Contains(out, `"sampledValue":[{"measurand":"Energy.Active.Import.Register","value":"5000"}]`) {
		t.Fatalf("meter values changed: %s", out)
	}
}

func TestScrubBootSerials(t *testing.T) {
	out := scrub(t, Scrubber{Salt: "s"}, row(`[2,"1","BootNotification",{"chargePointVendor":"V","chargePointSerialNumber":"SN1","chargeBoxSerialNumber":"SN2","meterSerialNumber":"SN3","iccid":"8991","imsi":"4040"}]`))
	for _, leak := range []string{"SN1", "SN2", "SN3", "8991", "4040"} {
		if strings.Contains(out, leak) {
			t.Fatalf("%s leaked: %s", leak, out)
		}
	}
	if !strings.Contains(out, `"chargePointVendor":"V"`) {
		t.Fatalf("vendor changed: %s", out)
	}
}

func TestScrubDataTransfer(t *testing.T) {
	out := scrub(t, Scrubber{Salt: "s"}, row(`[2,"1","DataTransfer",{"vendorId":"AcmeEV","messageId":"mac","data":"AA:BB:CC:DD:EE:FF"}]`))
	if strings.Contains(out, "AA:BB") || !strings.Contains(out, `"data":"REDACTED"`) || !strings.Contains(out, `"vendorId":"AcmeEV"`) {
		t.Fatalf("got %s", out)
	}
}

func TestScrubStationRename(t *testing.T) {
	out := scrub(t, Scrubber{Salt: "s", Station: "CP-X"}, row(`[2,"1","Heartbeat",{}]`))
	if !strings.Contains(out, `"stationId":"CP-X"`) || strings.Contains(out, "STATION-42") {
		t.Fatalf("got %s", out)
	}
}

func TestScrubKeepsOrderAndTimes(t *testing.T) {
	out := scrub(t, Scrubber{Salt: "s"}, row(`"[2,\"1\",\"Heartbeat\",{}]"`))
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatal(err)
	}
	if string(m["timestamp"]) != `"2026-11-08T10:00:00.123Z"` || string(m["id"]) != "7" || string(m["correlationId"]) != `"c-1"` {
		t.Fatalf("got %s", out)
	}
	if string(m["message"]) != `[2,"1","Heartbeat",{}]` {
		t.Fatalf("message should be written as an array: %s", m["message"])
	}
}
