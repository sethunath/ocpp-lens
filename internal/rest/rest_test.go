package rest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sethunath/ocpp-lens/internal/httpx"
	"github.com/sethunath/ocpp-lens/internal/reader"
	"github.com/sethunath/ocpp-lens/internal/reader/readertest"
)

const samples = "../../testdata/samples"

// reference serves docs/rest-contract.md from the sample files: the file reader answers, and
// each message goes back out as its original row.
func reference(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	fr, _, err := reader.LoadDir(samples)
	if err != nil {
		t.Fatal(err)
	}
	rows := map[int64]readertest.SampleRow{}
	for _, r := range readertest.LoadSamples(t, samples) {
		rows[r.ID] = r
	}
	var mu sync.Mutex
	var methods []string
	ctx := context.Background()
	tm := func(v string) time.Time { x, _ := time.Parse(time.RFC3339Nano, v); return x }
	mux := http.NewServeMux()
	mux.HandleFunc("/stations", func(w http.ResponseWriter, r *http.Request) {
		st, _ := fr.Stations(ctx)
		out := []map[string]string{}
		for _, s := range st {
			out = append(out, map[string]string{"id": s.ID})
		}
		json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("/bounds", func(w http.ResponseWriter, r *http.Request) {
		b, _ := fr.Bounds(ctx, r.URL.Query().Get("station"))
		if b.Newest.IsZero() {
			w.Write([]byte(`{"oldest":null,"newest":null}`))
			return
		}
		json.NewEncoder(w).Encode(map[string]time.Time{"oldest": b.Oldest, "newest": b.Newest})
	})
	mux.HandleFunc("/messages", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		var actions []string
		if a := q.Get("actions"); a != "" {
			actions = strings.Split(a, ",")
		}
		msgs, _ := fr.Messages(ctx, reader.Query{Station: q.Get("station"), From: tm(q.Get("from")), To: tm(q.Get("to")), Actions: actions, Limit: 1 << 30})
		out := []readertest.SampleRow{}
		for i, m := range msgs {
			if i == limit {
				break
			}
			out = append(out, rows[m.Seq])
		}
		json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("/action-counts", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		c, _ := fr.ActionCounts(ctx, q.Get("station"), tm(q.Get("from")), tm(q.Get("to")))
		json.NewEncoder(w).Encode(c)
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		methods = append(methods, r.Method)
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer t0ken" {
			http.Error(w, "unauthorized", 401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), methods...) }
}

var auth = http.Header{"Authorization": {"Bearer t0ken"}}

func TestConformance(t *testing.T) {
	srv, methods := reference(t)
	src, err := Open(context.Background(), srv.URL, auth)
	if err != nil {
		t.Fatal(err)
	}
	readertest.Run(t, samples, src)
	for _, m := range methods() {
		if m != "GET" {
			t.Fatalf("sent %s", m)
		}
	}
}

func TestTimeout(t *testing.T) {
	httpx.Timeout = time.Second
	defer func() { httpx.Timeout = 10 * time.Second }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	}))
	defer srv.Close()
	start := time.Now()
	_, err := Open(context.Background(), srv.URL, nil)
	if !errors.Is(err, reader.ErrTimeout) || time.Since(start) > 2500*time.Millisecond {
		t.Fatalf("err %v after %v", err, time.Since(start))
	}
}

func TestErrorHidesSecret(t *testing.T) {
	srv, _ := reference(t)
	_, err := Open(context.Background(), srv.URL, http.Header{"Authorization": {"Bearer wr0ngtoken"}})
	if err == nil || strings.Contains(err.Error(), "wr0ngtoken") || !strings.Contains(err.Error(), "401") {
		t.Fatalf("err %v", err)
	}
	_, err = Open(context.Background(), "http://user:p4ss@127.0.0.1:1", nil)
	if err == nil || strings.Contains(err.Error(), "p4ss") {
		t.Fatalf("err %v", err)
	}
}
