// Package hasura reads a CitrineOS OCPPMessages table through the Hasura GraphQL endpoint
// CitrineOS ships with. It sends only queries, never mutations.
package hasura

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/sethunath/ocpp-lens/internal/citrine"
	"github.com/sethunath/ocpp-lens/internal/httpx"
	"github.com/sethunath/ocpp-lens/internal/ocpp"
	"github.com/sethunath/ocpp-lens/internal/reader"
)

type Source struct {
	c             *httpx.Client
	schema        citrine.Schema
	frameJSONB    bool // the frame column is jsonb, so a CALL can be matched in the query
	stationsTable bool
}

// Open checks the endpoint's OCPPMessages type. endpoint is the full /v1/graphql URL.
func Open(ctx context.Context, endpoint string, header http.Header) (*Source, []string, error) {
	s := &Source{c: &httpx.Client{Base: endpoint, Header: header}}
	var out struct {
		Messages *struct{ Fields []field } `json:"m"`
		Stations *struct{ Name string }    `json:"cs"`
	}
	err := s.query(ctx, `query {
		m: __type(name: "OCPPMessages") { fields { name type { name ofType { name } } } }
		cs: __type(name: "ChargingStations") { name }
	}`, nil, &out)
	if err != nil {
		return nil, nil, fmt.Errorf("read GraphQL schema: %w", err)
	}
	var cols []citrine.Column
	if out.Messages != nil {
		for _, f := range out.Messages.Fields {
			cols = append(cols, citrine.Column{Name: f.Name, Type: f.scalar()})
		}
	}
	schema, warns, err := citrine.FromColumns(cols)
	if err != nil {
		return nil, nil, err
	}
	s.schema, s.stationsTable = schema, out.Stations != nil
	for _, c := range cols {
		if c.Name == schema.FrameColumn {
			s.frameJSONB = c.Type == "jsonb"
		}
	}
	warns = append(warns, "Index not checked over GraphQL; see the README for the index ocpp-lens needs.")
	return s, warns, nil
}

type field struct {
	Name string
	Type struct {
		Name   *string
		OfType *struct{ Name *string }
	}
}

// scalar maps Hasura's scalar names onto the Postgres type names citrine.FromColumns knows.
func (f field) scalar() string {
	n := f.Type.Name
	if n == nil && f.Type.OfType != nil {
		n = f.Type.OfType.Name
	}
	if n == nil {
		return ""
	}
	switch *n {
	case "timestamptz":
		return "timestamp with time zone"
	case "timestamp":
		return "timestamp without time zone"
	}
	return *n
}

func (s *Source) query(ctx context.Context, q string, vars map[string]any, out any) error {
	var resp struct {
		Data   json.RawMessage
		Errors []struct{ Message string }
	}
	if err := s.c.Do(ctx, "POST", "", map[string]any{"query": q, "variables": vars}, &resp); err != nil {
		return err
	}
	if len(resp.Errors) > 0 {
		msgs := make([]string, len(resp.Errors))
		for i, e := range resp.Errors {
			msgs[i] = e.Message
		}
		return errors.New("GraphQL: " + strings.Join(msgs, "; "))
	}
	if err := json.Unmarshal(resp.Data, out); err != nil {
		return fmt.Errorf("decode GraphQL data: %w", err)
	}
	return nil
}

// at formats a bound for the timestamp column: a naive column holds UTC wall time.
func (s *Source) at(t time.Time) string {
	if s.schema.TimestampTZ {
		return t.UTC().Format(time.RFC3339Nano)
	}
	return t.UTC().Format("2006-01-02T15:04:05.999999")
}

func (s *Source) parseTime(v string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return t, nil
	}
	return time.Parse("2006-01-02T15:04:05.999999999", v) // naive: no offset, read as UTC
}

func (s *Source) inRange(station string, from, to time.Time) map[string]any {
	return map[string]any{
		"stationId": map[string]any{"_eq": station},
		"timestamp": map[string]any{"_gte": s.at(from), "_lt": s.at(to)},
	}
}

func (s *Source) Stations(ctx context.Context) ([]reader.Station, error) {
	var ids []string
	if s.stationsTable {
		var out struct{ ChargingStations []struct{ ID string } }
		if err := s.query(ctx, `query { ChargingStations { id } }`, nil, &out); err != nil {
			return nil, fmt.Errorf("stations: %w", err)
		}
		for _, c := range out.ChargingStations {
			ids = append(ids, c.ID)
		}
	} else {
		var out struct{ OCPPMessages []struct{ StationID string } }
		if err := s.query(ctx, `query { OCPPMessages(distinct_on: stationId, order_by: {stationId: asc}) { stationId } }`, nil, &out); err != nil {
			return nil, fmt.Errorf("stations: %w", err)
		}
		for _, m := range out.OCPPMessages {
			ids = append(ids, m.StationID)
		}
	}
	sort.Strings(ids)
	out := make([]reader.Station, len(ids))
	for i, id := range ids {
		out[i] = reader.Station{ID: id}
	}
	return out, nil
}

func (s *Source) Bounds(ctx context.Context, station string) (reader.Bounds, error) {
	var out struct {
		A struct {
			Aggregate struct {
				Min, Max struct{ Timestamp *string }
			}
		}
	}
	err := s.query(ctx, `query($s: String!) { a: OCPPMessages_aggregate(where: {stationId: {_eq: $s}}) { aggregate { min { timestamp } max { timestamp } } } }`,
		map[string]any{"s": station}, &out)
	if err != nil {
		return reader.Bounds{}, fmt.Errorf("bounds: %w", err)
	}
	lo, hi := out.A.Aggregate.Min.Timestamp, out.A.Aggregate.Max.Timestamp
	if lo == nil || hi == nil {
		return reader.Bounds{}, nil
	}
	o, err1 := s.parseTime(*lo)
	n, err2 := s.parseTime(*hi)
	if err := errors.Join(err1, err2); err != nil {
		return reader.Bounds{}, fmt.Errorf("bounds: %w", err)
	}
	return reader.Bounds{Oldest: o.UTC(), Newest: n.UTC()}, nil
}

type msgRow struct {
	ID            *int64
	StationID     *string
	CorrelationID *string
	Origin        *string
	Protocol      *string
	Action        *string
	Frame         json.RawMessage
	Timestamp     *string
}

// fetch returns up to limit rows and how many rows match. A Hasura role can carry a row
// limit that cuts any answer short without saying so; the count shows when it did.
func (s *Source) fetch(ctx context.Context, where map[string]any, limit int, fields string) ([]msgRow, error) {
	order := `[{timestamp: asc}]`
	if s.schema.HasID {
		order = `[{timestamp: asc}, {id: asc}]`
	}
	q := `query($w: OCPPMessages_bool_exp!, $l: Int!) {
		rows: OCPPMessages(where: $w, order_by: ` + order + `, limit: $l) { ` + fields + ` }
		n: OCPPMessages_aggregate(where: $w) { aggregate { count } }
	}`
	var out struct {
		Rows []msgRow
		N    struct{ Aggregate struct{ Count int } }
	}
	if err := s.query(ctx, q, map[string]any{"w": where, "l": limit}, &out); err != nil {
		return nil, err
	}
	if n := out.N.Aggregate.Count; len(out.Rows) < limit && len(out.Rows) < n {
		return nil, fmt.Errorf("Hasura returned %d of %d matching rows: the role has a row limit; remove it from the select permission on OCPPMessages", len(out.Rows), n)
	}
	return out.Rows, nil
}

func (s *Source) Messages(ctx context.Context, q reader.Query) ([]ocpp.Message, error) {
	where := s.inRange(q.Station, q.From, q.To)
	if len(q.Actions) > 0 {
		// Replies are found by correlationId: CitrineOS 1.6–1.8 logs them without an action.
		w := s.inRange(q.Station, q.From, q.To)
		w["action"] = map[string]any{"_in": q.Actions}
		calls, err := s.fetch(ctx, w, q.Limit+1, "correlationId frame: "+s.schema.FrameColumn)
		if err != nil {
			return nil, fmt.Errorf("messages: %w", err)
		}
		if len(calls) > q.Limit {
			return nil, reader.ErrTooMany
		}
		ids := []string{}
		for _, c := range calls {
			if c.CorrelationID == nil {
				continue
			}
			if m, err := ocpp.ParseFrame(c.Frame); err == nil && m.Kind == ocpp.KindCall {
				ids = append(ids, *c.CorrelationID)
			}
		}
		where["correlationId"] = map[string]any{"_in": ids}
	}
	fields := "stationId origin protocol timestamp frame: " + s.schema.FrameColumn
	if s.schema.HasID {
		fields = "id " + fields
	}
	rows, err := s.fetch(ctx, where, q.Limit+1, fields)
	if err != nil {
		return nil, fmt.Errorf("messages: %w", err)
	}
	if len(rows) > q.Limit {
		return nil, reader.ErrTooMany
	}
	out := make([]ocpp.Message, 0, len(rows))
	skipped := 0
	for _, r := range rows {
		m, err := s.toMessage(r)
		if err != nil {
			skipped++
			continue
		}
		out = append(out, m)
	}
	if skipped > 0 {
		log.Printf("%s: skipped %d rows that are not readable OCPP 1.6 messages", q.Station, skipped)
	}
	reader.SortMessages(out)
	return out, nil
}

func (s *Source) toMessage(r msgRow) (ocpp.Message, error) {
	if r.StationID == nil || r.Origin == nil || r.Protocol == nil || r.Timestamp == nil || len(r.Frame) == 0 {
		return ocpp.Message{}, errors.New("missing column value")
	}
	ts, err := s.parseTime(*r.Timestamp)
	if err != nil {
		return ocpp.Message{}, err
	}
	return reader.FromRow(reader.Row{ID: r.ID, StationID: *r.StationID, Origin: *r.Origin, Protocol: *r.Protocol, Message: r.Frame, Timestamp: ts})
}

func (s *Source) ActionCounts(ctx context.Context, station string, from, to time.Time) (map[string]int, error) {
	base := s.inRange(station, from, to)
	base["protocol"] = map[string]any{"_eq": "ocpp1.6"}
	if s.frameJSONB {
		base[s.schema.FrameColumn] = map[string]any{"_contains": []int{2}} // a CALL frame: [2, id, action, payload]
	}
	var actions struct{ OCPPMessages []struct{ Action *string } }
	if err := s.query(ctx, `query($w: OCPPMessages_bool_exp!) { OCPPMessages(where: $w, distinct_on: action, order_by: {action: asc}) { action } }`,
		map[string]any{"w": base}, &actions); err != nil {
		return nil, fmt.Errorf("action counts: %w", err)
	}
	counts := map[string]int{}
	var parts, decls []string
	vars := map[string]any{}
	names := map[string]string{}
	for i, a := range actions.OCPPMessages {
		if a.Action == nil {
			continue
		}
		w := map[string]any{}
		for k, v := range base {
			w[k] = v
		}
		w["action"] = map[string]any{"_eq": *a.Action}
		alias := fmt.Sprintf("a%d", i)
		names[alias] = *a.Action
		vars["w"+alias] = w
		decls = append(decls, "$w"+alias+": OCPPMessages_bool_exp!")
		parts = append(parts, alias+": OCPPMessages_aggregate(where: $w"+alias+") { aggregate { count } }")
	}
	if len(parts) == 0 {
		return counts, nil
	}
	var out map[string]struct{ Aggregate struct{ Count int } }
	if err := s.query(ctx, "query("+strings.Join(decls, ", ")+") { "+strings.Join(parts, " ")+" }", vars, &out); err != nil {
		return nil, fmt.Errorf("action counts: %w", err)
	}
	for alias, v := range out {
		counts[names[alias]] = v.Aggregate.Count
	}
	return counts, nil
}

var _ reader.Source = (*Source)(nil)
