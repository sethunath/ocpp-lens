// Package citrinetest builds throwaway CitrineOS tables for integration tests.
package citrinetest

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/sethunath/ocpp-lens/internal/reader/readertest"
)

// Paths into testdata, valid from any package's tests.
var (
	root     = func() string { _, f, _, _ := runtime.Caller(0); return filepath.Join(filepath.Dir(f), "../../..") }()
	Samples  = filepath.Join(root, "testdata/samples")
	Fixtures = filepath.Join(root, "testdata/citrine")
)

// NewDB loads a fixture and every sample row into a fresh schema and returns a URL whose
// connections use it, and the schema name. It skips without OCPP_LENS_PG_TEST_URL. The session zone is Asia/Kolkata, so a reader that leans on the
// session zone shows up as a +05:30 shift.
func NewDB(t testing.TB, fixture string, setup ...string) (dbURL, schema string) {
	t.Helper()
	base := os.Getenv("OCPP_LENS_PG_TEST_URL")
	if base == "" {
		t.Skip("OCPP_LENS_PG_TEST_URL not set; run make itest")
	}
	ctx := context.Background()
	schema = fmt.Sprintf("t_%d", rand.Uint32())
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), base)
		if err == nil {
			_, _ = c.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") // best effort; the container is thrown away anyway
			c.Close(context.Background())
		}
	})
	u, _ := url.Parse(base)
	q := u.Query()
	q.Set("search_path", schema)
	q.Set("timezone", "Asia/Kolkata")
	u.RawQuery = q.Encode()
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	sql, err := os.ReadFile(Fixtures + "/" + fixture + ".sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, string(sql)); err != nil {
		t.Fatalf("fixture %s: %v", fixture, err)
	}
	rows := readertest.LoadSamples(t, Samples)
	batch := [][]any{}
	stations := map[string]bool{}
	for _, r := range rows {
		batch = append(batch, []any{r.ID, r.StationID, r.CorrelationID, r.Origin, r.Protocol, r.Action, string(r.Message), r.Timestamp})
		stations[r.StationID] = true
	}
	if _, err := conn.CopyFrom(ctx, pgx.Identifier{"OCPPMessages"}, []string{"id", "stationId", "correlationId", "origin", "protocol", "action", "message", "timestamp"}, pgx.CopyFromRows(batch)); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if strings.Contains(string(sql), `"ChargingStations"`) {
		for s := range stations {
			if _, err := conn.Exec(ctx, `INSERT INTO "ChargingStations" (id) VALUES ($1)`, s); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, s := range setup {
		if _, err := conn.Exec(ctx, s); err != nil {
			t.Fatalf("setup %q: %v", s, err)
		}
	}
	return u.String(), schema
}
