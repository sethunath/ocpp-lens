package hasura

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sethunath/ocpp-lens/internal/citrine/citrinetest"
	"github.com/sethunath/ocpp-lens/internal/httpx"
	"github.com/sethunath/ocpp-lens/internal/reader"
	"github.com/sethunath/ocpp-lens/internal/reader/readertest"
)

const secret = "test"

func adminHeader() http.Header { return http.Header{"X-Hasura-Admin-Secret": {secret}} }

// newHasura loads a fixture into Postgres and tracks its tables in the Hasura that serves
// that database, under their plain names, so the GraphQL schema looks like CitrineOS's.
func newHasura(t *testing.T, fixture string, setup ...string) string {
	t.Helper()
	base := os.Getenv("OCPP_LENS_HASURA_TEST_URL")
	if base == "" {
		t.Skip("OCPP_LENS_HASURA_TEST_URL not set; run make itest")
	}
	_, schema := citrinetest.NewDB(t, fixture, setup...)
	c := &httpx.Client{Base: base, Header: adminHeader()}
	ctx := context.Background()
	tables := []string{"OCPPMessages"}
	if b, _ := os.ReadFile(citrinetest.Fixtures + "/" + fixture + ".sql"); strings.Contains(string(b), `"ChargingStations"`) {
		tables = append(tables, "ChargingStations")
	}
	for _, tb := range tables {
		args := map[string]any{"source": "default", "table": map[string]string{"schema": schema, "name": tb}, "configuration": map[string]string{"custom_name": tb}}
		var out any
		if err := c.Do(ctx, "POST", "/v1/metadata", map[string]any{"type": "pg_track_table", "args": args}, &out); err != nil {
			t.Fatalf("track %s: %v", tb, err)
		}
		t.Cleanup(func() {
			delete(args, "configuration")
			_ = c.Do(context.Background(), "POST", "/v1/metadata", map[string]any{"type": "pg_untrack_table", "args": args}, &out) // the next test re-tracks under the same name; failure shows up there
		})
	}
	return base + "/v1/graphql"
}

func open(t *testing.T, endpoint string, h http.Header) (*Source, []string) {
	t.Helper()
	src, warns, err := Open(context.Background(), endpoint, h)
	if err != nil {
		t.Fatal(err)
	}
	return src, warns
}

func TestConformance(t *testing.T) {
	for _, f := range []string{"v1.7", "v1.9"} {
		t.Run(f, func(t *testing.T) {
			src, warns := open(t, newHasura(t, f), adminHeader())
			if !strings.Contains(strings.Join(warns, " "), "not checked") {
				t.Errorf("warnings %v", warns)
			}
			readertest.Run(t, citrinetest.Samples, src)
		})
	}
}

func TestNaiveTimestampIsUTC(t *testing.T) {
	ep := newHasura(t, "v1.7", `ALTER TABLE "OCPPMessages" ALTER COLUMN "timestamp" TYPE timestamp USING "timestamp" AT TIME ZONE 'UTC'`)
	src, warns := open(t, ep, adminHeader())
	if !strings.Contains(strings.Join(warns, " "), "UTC") {
		t.Fatalf("warnings %v", warns)
	}
	readertest.Run(t, citrinetest.Samples, src)
}

// recorder proxies to a real Hasura and keeps every request body.
func recorder(t *testing.T, target string) (string, func() []string) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		req, _ := http.NewRequestWithContext(r.Context(), r.Method, target, strings.NewReader(string(b)))
		req.Header = r.Header.Clone()
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		defer resp.Body.Close()
		for k, vs := range resp.Header {
			w.Header()[k] = vs
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body) // a test proxy; a short copy fails the test that reads it
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), bodies...) }
}

func TestNoMutations(t *testing.T) {
	ep, bodies := recorder(t, newHasura(t, "v1.9"))
	src, _ := open(t, ep, adminHeader())
	readertest.Run(t, citrinetest.Samples, src)
	all := bodies()
	if len(all) == 0 {
		t.Fatal("no requests recorded")
	}
	for _, b := range all {
		if strings.Contains(strings.ToLower(b), "mutation") {
			t.Fatalf("request sent a mutation: %.200s", b)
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
	_, _, err := Open(context.Background(), srv.URL+"/v1/graphql", nil)
	if !errors.Is(err, reader.ErrTimeout) || time.Since(start) > 2500*time.Millisecond {
		t.Fatalf("err %v after %v", err, time.Since(start))
	}
}

func TestErrorHidesSecret(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"invalid x-hasura-admin-secret: `+r.Header.Get("X-Hasura-Admin-Secret")+`"}`, 401)
	}))
	defer srv.Close()
	_, _, err := Open(context.Background(), srv.URL+"/v1/graphql", http.Header{"X-Hasura-Admin-Secret": {"sup3rsecret"}})
	if err == nil || strings.Contains(err.Error(), "sup3rsecret") || !strings.Contains(err.Error(), "401") {
		t.Fatalf("err %v", err)
	}
}

// A Hasura role with a row limit returns at most that many rows without saying so; the
// reader must report it rather than show a timeline cut short.
func TestRoleRowLimitIsAnError(t *testing.T) {
	ep := newHasura(t, "v1.9")
	c := &httpx.Client{Base: strings.TrimSuffix(ep, "/v1/graphql"), Header: adminHeader()}
	var out any
	for _, tb := range []string{"OCPPMessages", "ChargingStations"} {
		perm := map[string]any{"columns": "*", "filter": map[string]any{}, "allow_aggregations": true}
		if tb == "OCPPMessages" {
			perm["limit"] = 100
		}
		args := map[string]any{"source": "default", "table": map[string]string{"schema": schemaOf(t, c), "name": tb}, "role": "ocpp_lens", "permission": perm}
		if err := c.Do(context.Background(), "POST", "/v1/metadata", map[string]any{"type": "pg_create_select_permission", "args": args}, &out); err != nil {
			t.Fatalf("permission on %s: %v", tb, err)
		}
	}
	h := adminHeader()
	h.Set("X-Hasura-Role", "ocpp_lens")
	src, _ := open(t, ep, h)
	b, err := src.Bounds(context.Background(), "CP-STOP-REPLAY")
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := src.Messages(context.Background(), reader.Query{Station: "CP-STOP-REPLAY", From: b.Oldest, To: b.Newest.Add(time.Millisecond), Limit: 20000})
	if err == nil || !strings.Contains(err.Error(), "row limit") {
		t.Fatalf("got %d messages, err %v", len(msgs), err)
	}
}

// schemaOf finds the schema the tracked OCPPMessages table lives in.
func schemaOf(t *testing.T, c *httpx.Client) string {
	t.Helper()
	var md struct {
		Sources []struct {
			Tables []struct {
				Table struct{ Schema, Name string }
			}
		}
	}
	if err := c.Do(context.Background(), "POST", "/v1/metadata", map[string]any{"type": "export_metadata", "args": map[string]any{}}, &md); err != nil {
		t.Fatal(err)
	}
	for _, s := range md.Sources {
		for _, tb := range s.Tables {
			if tb.Table.Name == "OCPPMessages" {
				return tb.Table.Schema
			}
		}
	}
	t.Fatal("OCPPMessages not tracked")
	return ""
}
