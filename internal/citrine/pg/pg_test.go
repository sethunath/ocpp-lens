package pg

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/sethunath/ocpp-lens/internal/citrine/citrinetest"
	"github.com/sethunath/ocpp-lens/internal/reader"
	"github.com/sethunath/ocpp-lens/internal/reader/readertest"
)

var samples = citrinetest.Samples

func newDB(t *testing.T, fixture string, setup ...string) string {
	t.Helper()
	u, _ := citrinetest.NewDB(t, fixture, setup...)
	return u
}

func open(t *testing.T, dbURL string) (*Source, []string) {
	t.Helper()
	src, warns, err := Open(context.Background(), dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(src.Close)
	return src, warns
}

func TestConformance(t *testing.T) {
	for _, f := range []string{"v1.7", "v1.9", "v2.0"} {
		t.Run(f, func(t *testing.T) {
			src, _ := open(t, newDB(t, f))
			readertest.Run(t, samples, src)
		})
	}
}

const naive = `ALTER TABLE "OCPPMessages" ALTER COLUMN "timestamp" TYPE timestamp USING "timestamp" AT TIME ZONE 'UTC'`

func TestNaiveTimestampIsUTC(t *testing.T) {
	src, warns := open(t, newDB(t, "v1.7", naive))
	if len(warns) == 0 || !strings.Contains(strings.Join(warns, " "), "UTC") {
		t.Fatalf("warnings %v", warns)
	}
	readertest.Run(t, samples, src)
}

func TestIndexCheck(t *testing.T) {
	cases := []struct {
		fixture string
		setup   []string
		warn    bool
	}{
		{"v1.7", nil, true},
		{"v1.7", []string{`CREATE INDEX ON "OCPPMessages" ("stationId", "timestamp")`}, false},
		{"v1.9", nil, false},
		{"v2.0", nil, false},
	}
	for _, c := range cases {
		_, warns := open(t, newDB(t, c.fixture, c.setup...))
		got := strings.Contains(strings.Join(warns, "\n"), `CREATE INDEX CONCURRENTLY ocpp_lens_station_time ON "OCPPMessages" ("stationId", "timestamp");`)
		if got != c.warn {
			t.Errorf("%s %v: warnings %v", c.fixture, c.setup, warns)
		}
	}
}

func TestTimeout(t *testing.T) {
	src, _ := open(t, newDB(t, "v1.7"))
	queryTimeout, testSleep = time.Second, "SELECT pg_sleep(3)"
	defer func() { queryTimeout, testSleep = defaultTimeout, "" }()
	start := time.Now()
	_, err := src.Bounds(context.Background(), "CP-CLEAN-SESSION")
	if !errors.Is(err, reader.ErrTimeout) || time.Since(start) > 2500*time.Millisecond {
		t.Fatalf("err %v after %v", err, time.Since(start))
	}
	testSleep = ""
	if b, err := src.Bounds(context.Background(), "CP-CLEAN-SESSION"); err != nil || b.Newest.IsZero() {
		t.Fatalf("after timeout: %v %v", b, err)
	}
}

func TestReadOnly(t *testing.T) {
	src, _ := open(t, newDB(t, "v1.7"))
	err := src.tx(context.Background(), func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `INSERT INTO "OCPPMessages" ("stationId") VALUES ('x')`)
		return err
	})
	var pe *pgconn.PgError
	if !errors.As(err, &pe) || pe.Code != "25006" {
		t.Fatalf("err %v", err)
	}
}

func TestOpenErrorHidesURL(t *testing.T) {
	for _, u := range []string{"postgres://u:s3cret@127.0.0.1:1/db", "postgres://u:s3cret@[bad"} {
		_, _, err := Open(context.Background(), u)
		if err == nil || strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), "postgres://") {
			t.Errorf("%s: err %v", u, err)
		}
	}
}

// A text frame column may hold a row that is not JSON; it must be skipped, not fail the query.
func TestRawTextFrameWithBadRow(t *testing.T) {
	src, _ := open(t, newDB(t, "v1.7",
		`ALTER TABLE "OCPPMessages" RENAME COLUMN message TO raw`,
		`ALTER TABLE "OCPPMessages" ALTER COLUMN raw TYPE text USING raw::text`,
		`INSERT INTO "OCPPMessages" (id, "stationId", "correlationId", origin, protocol, action, raw, "timestamp")
		 VALUES (1, 'CP-ORPHAN-STOP', 'junk', 'cs', 'ocpp1.6', NULL, 'not json', '2026-11-05T00:00:00Z')`))
	readertest.Run(t, samples, src)
}

func fullWindow(b reader.Bounds) (time.Time, time.Time, error) {
	return b.Oldest, b.Newest.Add(time.Millisecond), nil
}

func TestSnapshotMatchesSeparateCalls(t *testing.T) {
	src, _ := open(t, newDB(t, "v1.9"))
	ctx := context.Background()
	const st = "CP-ORPHAN-STOP"
	snap, err := src.Snapshot(ctx, st, nil, 1<<20, fullWindow)
	if err != nil || snap.CountsErr != nil {
		t.Fatal(err, snap.CountsErr)
	}
	b, _ := src.Bounds(ctx, st)
	from, to, _ := fullWindow(b)
	msgs, err := src.Messages(ctx, reader.Query{Station: st, From: from, To: to, Limit: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	counts, _ := src.ActionCounts(ctx, st, from, to)
	if snap.Bounds != b || !snap.From.Equal(from) || !snap.To.Equal(to) {
		t.Fatalf("bounds %v %v vs %v", snap.Bounds, snap.From, b)
	}
	if readertest.Canonical(t, snap.Messages) != readertest.Canonical(t, msgs) {
		t.Fatal("messages differ")
	}
	if readertest.Canonical(t, snap.Counts) != readertest.Canonical(t, counts) {
		t.Fatalf("counts %v vs %v", snap.Counts, counts)
	}
}

func TestSnapshotCountsTimeoutKeepsMessages(t *testing.T) {
	src, _ := open(t, newDB(t, "v1.7"))
	queryTimeout, testCountsSleep = time.Second, "SELECT pg_sleep(3)"
	defer func() { queryTimeout, testCountsSleep = defaultTimeout, "" }()
	snap, err := src.Snapshot(context.Background(), "CP-CLEAN-SESSION", nil, 1<<20, fullWindow)
	if err != nil || len(snap.Messages) == 0 || !errors.Is(snap.CountsErr, reader.ErrTimeout) || snap.Counts != nil {
		t.Fatalf("err %v, %d messages, counts err %v", err, len(snap.Messages), snap.CountsErr)
	}
}

func TestSnapshotTooMany(t *testing.T) {
	src, _ := open(t, newDB(t, "v1.7"))
	snap, err := src.Snapshot(context.Background(), "CP-CLEAN-SESSION", nil, 10, fullWindow)
	if !errors.Is(err, reader.ErrTooMany) || snap.Messages != nil || len(snap.Counts) == 0 {
		t.Fatalf("err %v, counts %v", err, snap.Counts)
	}
}
