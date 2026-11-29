// Package mask hides personal data (idTags and DataTransfer data, which can carry a vehicle's
// MAC address) in messages as they leave a source, so nothing downstream ever sees it.
package mask

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/sethunath/ocpp-lens/internal/ocpp"
	"github.com/sethunath/ocpp-lens/internal/reader"
)

var tagKeys = map[string]bool{"idTag": true, "parentIdTag": true, "idToken": true}

// Tag is the stable stand-in for an idTag: the same card always gives the same tag, so two
// sessions on one card still look alike.
func Tag(key []byte, v string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(v))
	return "tag#" + hex.EncodeToString(m.Sum(nil))[:6]
}

type source struct {
	inner reader.Source
	key   []byte
}

type snapSource struct {
	source
	snap reader.Snapshotter
}

// Wrap masks every message inner returns. The result is a reader.Snapshotter exactly when
// inner is one, so the server keeps its one-transaction path.
func Wrap(inner reader.Source, key []byte) reader.Source {
	s := source{inner: inner, key: key}
	if sn, ok := inner.(reader.Snapshotter); ok {
		return snapSource{source: s, snap: sn}
	}
	return s
}

func (s source) Stations(ctx context.Context) ([]reader.Station, error) { return s.inner.Stations(ctx) }

func (s source) Bounds(ctx context.Context, station string) (reader.Bounds, error) {
	return s.inner.Bounds(ctx, station)
}

func (s source) ActionCounts(ctx context.Context, station string, from, to time.Time) (map[string]int, error) {
	return s.inner.ActionCounts(ctx, station, from, to)
}

func (s source) Messages(ctx context.Context, q reader.Query) ([]ocpp.Message, error) {
	msgs, err := s.inner.Messages(ctx, q)
	if err != nil {
		return nil, err
	}
	return s.all(msgs), nil
}

func (s snapSource) Snapshot(ctx context.Context, station string, actions []string, limit int,
	window func(reader.Bounds) (time.Time, time.Time, error)) (reader.Snapshot, error) {
	snap, err := s.snap.Snapshot(ctx, station, actions, limit, window)
	if err != nil {
		return snap, err
	}
	if snap.Messages != nil {
		snap.Messages = s.all(snap.Messages)
	}
	return snap, nil
}

// all returns masked copies; the inner source may hand out messages it keeps (the file
// reader does), so they are never changed in place.
func (s source) all(msgs []ocpp.Message) []ocpp.Message {
	out := make([]ocpp.Message, len(msgs))
	for i, m := range msgs {
		m.Payload = s.payload(m)
		out[i] = m
	}
	return out
}

func (s source) payload(m ocpp.Message) json.RawMessage {
	if len(m.Payload) == 0 {
		return m.Payload
	}
	dec := json.NewDecoder(bytes.NewReader(m.Payload))
	dec.UseNumber() // keep meter readings byte-exact
	var v any
	if err := dec.Decode(&v); err != nil {
		// Unparsed, a tag could pass through untouched: drop the payload instead.
		return json.RawMessage("null")
	}
	changed := s.walk(v)
	if obj, ok := v.(map[string]any); ok && m.Kind == ocpp.KindCall && m.Action == "DataTransfer" {
		if _, has := obj["data"]; has {
			obj["data"] = "REDACTED"
			changed = true
		}
	}
	if !changed {
		// Re-encoding sorts keys; leave untouched payloads exactly as the charger sent them.
		return m.Payload
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return json.RawMessage("null")
	}
	return json.RawMessage(bytes.TrimRight(b.Bytes(), "\n"))
}

// scalar gives a non-container JSON value as text: chargers that break the spec send numeric
// idTags, which are still personal data.
func scalar(v any) (string, bool) {
	switch t := v.(type) {
	case string:
		return t, true
	case json.Number:
		return t.String(), true
	case bool:
		return fmt.Sprint(t), true
	}
	return "", false
}

// walk replaces tags in place and reports whether it replaced any.
func (s source) walk(v any) bool {
	changed := false
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if str, ok := scalar(val); ok && tagKeys[k] {
				t[k] = Tag(s.key, str)
				changed = true
			} else if s.walk(val) {
				changed = true
			}
		}
	case []any:
		for _, e := range t {
			if s.walk(e) {
				changed = true
			}
		}
	}
	return changed
}
