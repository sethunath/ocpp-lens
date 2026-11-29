// Package citrine knows the CitrineOS OCPPMessages table: which columns each version has and
// how ocpp-lens reads them. The backends that reach the table (Postgres, GraphQL) live below it.
package citrine

import (
	"fmt"
	"sort"
	"strings"
)

// Column is one table column. Type is as Postgres names it ("timestamp with time zone");
// the short forms Hasura reports ("timestamptz") are accepted too.
type Column struct{ Name, Type string }

type Schema struct {
	HasID       bool   // "id" exists and orders rows logged in the same instant
	FrameColumn string // "message", else "raw"
	TimestampTZ bool   // false: "timestamp" has no zone and is read as UTC
}

// SetupSQL is the read-only role ocpp-lens expects, from the design doc.
const SetupSQL = `CREATE ROLE ocpp_lens LOGIN PASSWORD '...';
GRANT USAGE ON SCHEMA public TO ocpp_lens;
GRANT SELECT ON "OCPPMessages" TO ocpp_lens;
-- optional, for the version check and station picker:
GRANT SELECT ON "ChargingStations" TO ocpp_lens;`

// FromColumns decides how to read the table from its columns. It fails when a column every
// query needs is missing, naming the columns it found.
func FromColumns(cols []Column) (Schema, []string, error) {
	if len(cols) == 0 {
		return Schema{}, nil, fmt.Errorf(`table "OCPPMessages" not found, or this role cannot read it. Create a read-only role:%s%s`, "\n", SetupSQL)
	}
	types := map[string]string{}
	for _, c := range cols {
		types[c.Name] = strings.ToLower(c.Type)
	}
	var s Schema
	switch {
	case types["message"] != "":
		s.FrameColumn = "message"
	case types["raw"] != "":
		s.FrameColumn = "raw"
	}
	var missing []string
	for _, name := range []string{"stationId", "correlationId", "origin", "protocol", "timestamp"} {
		if types[name] == "" {
			missing = append(missing, name)
		}
	}
	if s.FrameColumn == "" {
		missing = append(missing, "message (or raw)")
	}
	if len(missing) > 0 {
		found := make([]string, 0, len(types))
		for n := range types {
			found = append(found, n)
		}
		sort.Strings(found)
		return Schema{}, nil, fmt.Errorf(`"OCPPMessages" is not a CitrineOS table ocpp-lens knows: missing %s; found %s`, strings.Join(missing, ", "), strings.Join(found, ", "))
	}
	s.HasID = types["id"] != ""
	var warns []string
	switch types["timestamp"] {
	case "timestamp with time zone", "timestamptz":
		s.TimestampTZ = true
	default:
		warns = append(warns, `"OCPPMessages"."timestamp" has no time zone; reading it as UTC.`)
	}
	return s, warns, nil
}
