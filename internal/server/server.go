// Package server exposes the timeline API and the embedded web UI.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sethunath/ocpp-lens/internal/analysis"
	"github.com/sethunath/ocpp-lens/internal/fields"
	"github.com/sethunath/ocpp-lens/internal/reader"
	"github.com/sethunath/ocpp-lens/internal/timeline"
)

const (
	defaultRange = 6 * time.Hour
	maxRange     = 7 * 24 * time.Hour
)

// maxRows is the most messages one request reads from the source; a var so tests can lower it.
var maxRows = 20000

// Status is what /api/status reports: which kind of source is read, and startup warnings.
type Status struct {
	Source   string   `json:"source"`
	Warnings []string `json:"warnings"`
	Masked   bool     `json:"masked"`
	// Live: the source is a running CSMS, so "now" means something and a charger silent up to
	// now is flagged. False for files.
	Live bool `json:"live"`
}

// thinBuckets is how many time slots a long track series is thinned to.
const thinBuckets = 600

type server struct {
	src      reader.Source
	status   Status
	ui       fs.FS
	defaults fields.Defaults
	th       analysis.Thresholds
}

// New returns the HTTP handler. It has no login of its own: main wraps it in auth.Wrap.
func New(src reader.Source, ui fs.FS, defaults fields.Defaults, th analysis.Thresholds, status Status) http.Handler {
	if status.Warnings == nil {
		status.Warnings = []string{}
	}
	s := &server{src: src, status: status, ui: ui, defaults: defaults, th: th}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/stations", s.stations)
	mux.HandleFunc("GET /api/timeline", s.timeline)
	mux.HandleFunc("GET /api/fields/defaults", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.defaults)
	})
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.status)
	})
	mux.HandleFunc("GET /api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "Unknown API path.")
	})
	mux.HandleFunc("GET /", s.static)
	return mux
}

func (s *server) stations(w http.ResponseWriter, req *http.Request) {
	st, err := s.src.Stations(req.Context())
	if err != nil {
		writeSourceError(w, "list stations", err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// writeSourceError answers a failed source call. The error itself is logged, not sent: a
// source's errors can name hosts and users.
func writeSourceError(w http.ResponseWriter, what string, err error) {
	log.Printf("%s: %v", what, err)
	if errors.Is(err, reader.ErrTimeout) {
		writeError(w, http.StatusGatewayTimeout, "The query took longer than 10 s. Narrow the time range.")
		return
	}
	writeError(w, http.StatusBadGateway, "Reading messages failed; see the server log.")
}

type timelineResponse struct {
	Station      string             `json:"station"`
	From         time.Time          `json:"from"`
	To           time.Time          `json:"to"`
	Oldest       time.Time          `json:"oldest"`
	Newest       time.Time          `json:"newest"`
	MessageCount int                `json:"messageCount"`
	ActionCounts map[string]int     `json:"actionCounts"`
	Rows         []timeline.Row     `json:"rows"`
	Tracks       analysis.Tracks    `json:"tracks"`
	Anomalies    []analysis.Anomaly `json:"anomalies"`
	// TracksPartial: a type filter left messages out, so the tracks are incomplete and the
	// rules were not run.
	TracksPartial bool `json:"tracksPartial"`
}

type filter struct {
	actions   map[string]bool
	connector *int
	problems  bool
}

func parseFilter(q map[string][]string) (filter, error) {
	var f filter
	get := func(k string) string {
		if v := q[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	if v := get("actions"); v != "" {
		f.actions = map[string]bool{}
		for _, a := range strings.Split(v, ",") {
			f.actions[strings.TrimSpace(a)] = true
		}
	}
	if v := get("connector"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return f, errors.New("connector must be a number")
		}
		f.connector = &n
	}
	f.problems = get("problems") == "1"
	return f, nil
}

// keep: rows with no connector (Boot, Heartbeat) and connector 0 (the whole charge point, so
// it affects every connector) stay visible under a connector filter.
func (f filter) keep(r timeline.Row) bool {
	if f.actions != nil && !f.actions[r.Action] {
		return false
	}
	if f.connector != nil && r.Connector != nil && *r.Connector != 0 && *r.Connector != *f.connector {
		return false
	}
	if f.problems && (r.Status == timeline.StatusOK || r.Status == timeline.StatusPending) {
		return false
	}
	return true
}

func messagesIn(r timeline.Row) int {
	n := 0
	if r.Request != nil {
		n++
	}
	if r.Response != nil {
		n++
	}
	return n
}

func (s *server) timeline(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	id := q.Get("station")
	if id == "" {
		writeError(w, http.StatusBadRequest, "The station parameter is required.")
		return
	}
	f, err := parseFilter(q)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var actions []string
	for a := range f.actions {
		actions = append(actions, a)
	}
	sort.Strings(actions)
	snap, err := s.read(req.Context(), id, actions, func(b reader.Bounds) (time.Time, time.Time, error) {
		return window(b, id, q.Get("from"), q.Get("to"))
	})
	var we windowError
	switch {
	case errors.As(err, &we):
		writeError(w, we.code, we.msg)
		return
	case errors.Is(err, reader.ErrTooMany):
		counts := snap.Counts
		if counts == nil {
			// The counts are what lets the user recover from a range that is too big, and they
			// usually fail only because the first read of the range was cold: try once more.
			if counts, err = s.src.ActionCounts(req.Context(), id, snap.From, snap.To); err != nil {
				log.Printf("action counts for %s (retry): %v", id, err)
				counts = map[string]int{}
			}
		}
		big := tooBig(counts)
		msg := fmt.Sprintf("More than %s messages in this range. ", thousands(maxRows))
		if len(big) > 0 {
			msg += fmt.Sprintf("%s alone has about %s messages in this range, so narrow the time range.", big[0], thousands(2*counts[big[0]]))
		} else {
			msg += "Narrow the time range or filter by message type."
		}
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": msg, "actionCounts": counts, "tooBig": big})
		return
	case err != nil:
		writeSourceError(w, "timeline", err)
		return
	}
	from, to, b, msgs, counts := snap.From, snap.To, snap.Bounds, snap.Messages, snap.Counts
	if snap.CountsErr != nil {
		// Counts only feed the type chips; the timeline is still answered without them.
		log.Printf("action counts for %s: %v", id, snap.CountsErr)
	}
	if counts == nil {
		counts = map[string]int{}
	}
	// The source already applied the action filter; filtering again after pairing applies the
	// connector and problem filters, and never leaves a kept action's reply looking unanswered.
	paired := timeline.Pair(msgs, to)
	// Analysis sees every row of the window; the connector and problem filters only decide
	// which rows are listed.
	in := analysis.Input{Messages: msgs, Rows: paired, From: from, To: to, Newest: b.Newest}
	if s.status.Live {
		in.Now = time.Now()
	}
	tracks := analysis.BuildTracksWith(in, s.th)
	anomalies := []analysis.Anomaly{}
	if len(actions) == 0 {
		anomalies = analysis.Detect(in, tracks, s.th)
	}
	tracks = analysis.Thin(tracks, from, to, thinBuckets)
	kept := []timeline.Row{}
	n := 0
	for _, r := range paired {
		if f.keep(r) {
			kept = append(kept, r)
			n += messagesIn(r)
		}
	}
	writeJSON(w, http.StatusOK, timelineResponse{Station: id, From: from, To: to, Oldest: b.Oldest, Newest: b.Newest, MessageCount: n, ActionCounts: counts, Rows: timeline.Collapse(kept),
		Tracks: tracks, Anomalies: anomalies, TracksPartial: len(actions) > 0})
}

// tooBig lists the actions too numerous to show even on their own. Counts are CALLs, and each
// CALL comes with a reply, hence the 2.
func tooBig(counts map[string]int) []string {
	big := []string{}
	for a, n := range counts {
		if 2*n > maxRows {
			big = append(big, a)
		}
	}
	sort.Slice(big, func(i, j int) bool {
		return counts[big[i]] > counts[big[j]] || counts[big[i]] == counts[big[j]] && big[i] < big[j]
	})
	return big
}

// windowError is a bad or empty time range, answered as code with msg.
type windowError struct {
	code int
	msg  string
}

func (e windowError) Error() string { return e.msg }

// window turns the station's bounds and the from/to parameters into the range to read.
func window(b reader.Bounds, id, fromQ, toQ string) (time.Time, time.Time, error) {
	if b.Newest.IsZero() {
		return time.Time{}, time.Time{}, windowError{http.StatusNotFound, fmt.Sprintf("Station %q has no messages.", id)}
	}
	to, err := parseTime(toQ, b.Newest.Add(time.Millisecond))
	if err != nil {
		return time.Time{}, time.Time{}, windowError{http.StatusBadRequest, "to: " + err.Error()}
	}
	from, err := parseTime(fromQ, to.Add(-defaultRange))
	if err != nil {
		return time.Time{}, time.Time{}, windowError{http.StatusBadRequest, "from: " + err.Error()}
	}
	if !from.Before(to) {
		return time.Time{}, time.Time{}, windowError{http.StatusBadRequest, "from must be before to."}
	}
	if to.Sub(from) > maxRange {
		return time.Time{}, time.Time{}, windowError{http.StatusBadRequest, "The time range is longer than 7 days. Narrow it."}
	}
	return from, to, nil
}

// read gets the request's data in one transaction when the source can, else in three calls.
func (s *server) read(ctx context.Context, id string, actions []string,
	win func(reader.Bounds) (time.Time, time.Time, error)) (reader.Snapshot, error) {
	if sn, ok := s.src.(reader.Snapshotter); ok {
		return sn.Snapshot(ctx, id, actions, maxRows, win)
	}
	var snap reader.Snapshot
	b, err := s.src.Bounds(ctx, id)
	if err != nil {
		return snap, err
	}
	snap.Bounds = b
	if snap.From, snap.To, err = win(b); err != nil {
		return snap, err
	}
	snap.Counts, snap.CountsErr = s.src.ActionCounts(ctx, id, snap.From, snap.To)
	if snap.CountsErr != nil {
		snap.Counts = nil
	}
	snap.Messages, err = s.src.Messages(ctx, reader.Query{Station: id, From: snap.From, To: snap.To, Actions: actions, Limit: maxRows})
	if err != nil {
		snap.Messages = nil
	}
	return snap, err
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func parseTime(v string, def time.Time) (time.Time, error) {
	if v == "" {
		return def, nil
	}
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return time.Time{}, errors.New("must be an RFC 3339 time with a UTC offset")
	}
	return t, nil
}

// static serves the embedded UI; any path that is not a file gets index.html so
// deep links survive a reload.
func (s *server) static(w http.ResponseWriter, req *http.Request) {
	p := strings.TrimPrefix(req.URL.Path, "/")
	if p != "" {
		if info, err := fs.Stat(s.ui, p); err == nil && !info.IsDir() {
			http.ServeFileFS(w, req, s.ui, p)
			return
		}
	}
	b, err := fs.ReadFile(s.ui, "index.html")
	if err != nil {
		http.Error(w, "UI not built: run make web", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(b) // a failed write means the client went away; nothing to do
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write response: %v", err)
	}
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
