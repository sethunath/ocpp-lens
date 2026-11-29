package citrine

import (
	"strings"
	"testing"
)

const tz, naive = "timestamp with time zone", "timestamp without time zone"

func cols(extra ...string) []Column {
	out := []Column{
		{"id", "integer"}, {"stationId", "character varying"}, {"correlationId", "character varying"},
		{"origin", "character varying"}, {"protocol", "character varying"}, {"action", "character varying"},
		{"message", "jsonb"}, {"timestamp", tz}, {"tenantId", "integer"}, {"createdAt", tz}, {"updatedAt", tz},
	}
	for _, e := range extra {
		out = append(out, Column{e, "character varying"})
	}
	return out
}

func TestFromColumnsVersions(t *testing.T) {
	for name, c := range map[string][]Column{
		"v1.7": cols(),
		"v1.9": cols("state", "requestMessageId", "stationPkId"),
		"v2.0": cols("state", "requestMessageId", "stationPkId", "type", "payload", "raw", "ocppConnectionName"),
	} {
		s, warns, err := FromColumns(c)
		if err != nil || len(warns) != 0 || s != (Schema{HasID: true, FrameColumn: "message", TimestampTZ: true}) {
			t.Errorf("%s: %+v %v %v", name, s, warns, err)
		}
	}
}

func TestFromColumnsRawOnly(t *testing.T) {
	c := []Column{{"stationId", "text"}, {"correlationId", "text"}, {"origin", "text"}, {"protocol", "text"}, {"raw", "jsonb"}, {"timestamp", tz}}
	s, _, err := FromColumns(c)
	if err != nil || s.FrameColumn != "raw" || s.HasID {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestFromColumnsUnknownListsColumns(t *testing.T) {
	_, _, err := FromColumns([]Column{{"stationId", "text"}, {"body", "jsonb"}})
	if err == nil || !strings.Contains(err.Error(), "stationId") || !strings.Contains(err.Error(), "body") {
		t.Fatalf("err %v", err)
	}
}

func TestFromColumnsNaiveTimestampWarns(t *testing.T) {
	c := cols()
	for i := range c {
		if c[i].Name == "timestamp" {
			c[i].Type = naive
		}
	}
	s, warns, err := FromColumns(c)
	if err != nil || s.TimestampTZ || len(warns) != 1 || !strings.Contains(warns[0], "UTC") {
		t.Fatalf("%+v %v %v", s, warns, err)
	}
}

func TestFromColumnsEmpty(t *testing.T) {
	_, _, err := FromColumns(nil)
	if err == nil || !strings.Contains(err.Error(), "not found") || !strings.Contains(err.Error(), `GRANT SELECT ON "OCPPMessages"`) {
		t.Fatalf("err %v", err)
	}
}
