// Package rest reads messages from any service that implements docs/rest-contract.md: four
// GET endpoints returning JSON. It never sends anything but GET.
package rest

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sethunath/ocpp-lens/internal/httpx"
	"github.com/sethunath/ocpp-lens/internal/ocpp"
	"github.com/sethunath/ocpp-lens/internal/reader"
)

type Source struct{ c *httpx.Client }

// Open checks that base answers /stations. base is the contract's root, e.g. https://host/ocpp.
func Open(ctx context.Context, base string, header http.Header) (*Source, error) {
	s := &Source{c: &httpx.Client{Base: strings.TrimSuffix(base, "/"), Header: header}}
	if _, err := s.Stations(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Source) get(ctx context.Context, path string, q url.Values, out any) error {
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return s.c.Do(ctx, http.MethodGet, path, nil, out)
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func (s *Source) Stations(ctx context.Context) ([]reader.Station, error) {
	var out []reader.Station
	if err := s.get(ctx, "/stations", nil, &out); err != nil {
		return nil, fmt.Errorf("stations: %w", err)
	}
	for i := range out {
		out[i] = reader.Station{ID: out[i].ID} // the contract carries ids only
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *Source) Bounds(ctx context.Context, station string) (reader.Bounds, error) {
	var out struct{ Oldest, Newest *time.Time }
	if err := s.get(ctx, "/bounds", url.Values{"station": {station}}, &out); err != nil {
		return reader.Bounds{}, fmt.Errorf("bounds: %w", err)
	}
	if out.Oldest == nil || out.Newest == nil {
		return reader.Bounds{}, nil
	}
	return reader.Bounds{Oldest: out.Oldest.UTC(), Newest: out.Newest.UTC()}, nil
}

func (s *Source) Messages(ctx context.Context, q reader.Query) ([]ocpp.Message, error) {
	v := url.Values{"station": {q.Station}, "from": {stamp(q.From)}, "to": {stamp(q.To)}, "limit": {strconv.Itoa(q.Limit + 1)}}
	if len(q.Actions) > 0 {
		v.Set("actions", strings.Join(q.Actions, ","))
	}
	var rows []json.RawMessage
	if err := s.get(ctx, "/messages", v, &rows); err != nil {
		return nil, fmt.Errorf("messages: %w", err)
	}
	if len(rows) > q.Limit {
		return nil, reader.ErrTooMany
	}
	out := make([]ocpp.Message, 0, len(rows))
	var bad []error
	for _, b := range rows {
		r, err := reader.ParseRowJSON(b)
		if err == nil {
			var m ocpp.Message
			if m, err = reader.FromRow(r); err == nil {
				out = append(out, m)
				continue
			}
		}
		bad = append(bad, err)
	}
	if len(bad) > 0 {
		log.Printf("%s: skipped %d rows that are not readable OCPP 1.6 messages, first: %v", q.Station, len(bad), bad[0])
	}
	reader.SortMessages(out)
	return out, nil
}

func (s *Source) ActionCounts(ctx context.Context, station string, from, to time.Time) (map[string]int, error) {
	out := map[string]int{}
	if err := s.get(ctx, "/action-counts", url.Values{"station": {station}, "from": {stamp(from)}, "to": {stamp(to)}}, &out); err != nil {
		return nil, fmt.Errorf("action counts: %w", err)
	}
	return out, nil
}

var _ reader.Source = (*Source)(nil)
