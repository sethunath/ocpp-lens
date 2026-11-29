// Package readertest holds every reader.Source to the file reader's behaviour on the same
// sample data, so a new backend proves itself by passing Run.
package readertest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sethunath/ocpp-lens/internal/ocpp"
	"github.com/sethunath/ocpp-lens/internal/reader"
	"github.com/sethunath/ocpp-lens/internal/timeline"
)

// SampleRow is one sample line with every column a CitrineOS table holds, for seeding a backend.
type SampleRow struct {
	ID            int64           `json:"id"`
	StationID     string          `json:"stationId"`
	CorrelationID string          `json:"correlationId"`
	Origin        string          `json:"origin"`
	Protocol      string          `json:"protocol"`
	Action        *string         `json:"action"`
	Message       json.RawMessage `json:"message"`
	Timestamp     time.Time       `json:"timestamp"`
}

// LoadSamples reads every .jsonl file in dir.
func LoadSamples(t testing.TB, dir string) []SampleRow {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no samples in %s: %v", dir, err)
	}
	var out []SampleRow
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(nil, 10<<20)
		for sc.Scan() {
			var r SampleRow
			if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
				t.Fatalf("%s: %v", p, err)
			}
			out = append(out, r)
		}
		f.Close()
		if err := sc.Err(); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// Run checks src, which must hold every row of every .jsonl file in samplesDir.
func Run(t *testing.T, samplesDir string, src reader.Source) {
	ctx := context.Background()
	want, errs, err := reader.LoadDir(samplesDir)
	if err != nil || len(errs) > 0 {
		t.Fatalf("load samples: %v %v", err, errs)
	}
	wantStations, _ := want.Stations(ctx)
	all := func(b reader.Bounds) (time.Time, time.Time) { return b.Oldest, b.Newest.Add(time.Millisecond) }

	t.Run("StationsSorted", func(t *testing.T) {
		got, err := src.Stations(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(wantStations) {
			t.Fatalf("got %d stations, want %d", len(got), len(wantStations))
		}
		for i := range got {
			if got[i].ID != wantStations[i].ID {
				t.Fatalf("station %d is %q, want %q", i, got[i].ID, wantStations[i].ID)
			}
		}
	})

	t.Run("Bounds", func(t *testing.T) {
		for _, st := range wantStations {
			wb, _ := want.Bounds(ctx, st.ID)
			gb, err := src.Bounds(ctx, st.ID)
			if err != nil || !gb.Oldest.Equal(wb.Oldest) || !gb.Newest.Equal(wb.Newest) {
				t.Errorf("%s: bounds %v err %v, want %v", st.ID, gb, err, wb)
			}
		}
	})

	t.Run("SamplesMatchFileReader", func(t *testing.T) {
		for _, st := range wantStations {
			wb, _ := want.Bounds(ctx, st.ID)
			from, to := all(wb)
			q := reader.Query{Station: st.ID, From: from, To: to, Limit: 1 << 20}
			same(t, st.ID, mustMessages(t, want, q), mustMessages(t, src, q), to)
		}
	})

	t.Run("ActionPushdownKeepsReplies", func(t *testing.T) {
		const st = "CP-ORPHAN-STOP"
		wb, _ := want.Bounds(ctx, st)
		from, to := all(wb)
		q := reader.Query{Station: st, From: from, To: to, Actions: []string{"StartTransaction"}, Limit: 1 << 20}
		wm, gm := mustMessages(t, want, q), mustMessages(t, src, q)
		replies := 0
		for _, m := range gm {
			if m.Kind == ocpp.KindResult {
				replies++
			}
		}
		if replies == 0 {
			t.Fatalf("no StartTransaction replies among %d messages", len(gm))
		}
		same(t, st, wm, gm, to)
	})

	t.Run("TooMany", func(t *testing.T) {
		wb, _ := want.Bounds(ctx, "CP-STOP-REPLAY")
		from, to := all(wb)
		_, err := src.Messages(ctx, reader.Query{Station: "CP-STOP-REPLAY", From: from, To: to, Limit: 10})
		if !errors.Is(err, reader.ErrTooMany) {
			t.Fatalf("err %v, want ErrTooMany", err)
		}
	})

	t.Run("ActionCounts", func(t *testing.T) {
		for _, st := range wantStations {
			wb, _ := want.Bounds(ctx, st.ID)
			from, to := all(wb)
			wc, _ := want.ActionCounts(ctx, st.ID, from, to)
			gc, err := src.ActionCounts(ctx, st.ID, from, to)
			if err != nil || Canonical(t, wc) != Canonical(t, gc) {
				t.Errorf("%s: counts %v err %v, want %v", st.ID, gc, err, wc)
			}
		}
	})

	t.Run("UnknownStation", func(t *testing.T) {
		b, err := src.Bounds(ctx, "NO-SUCH-STATION")
		if err != nil || !b.Oldest.IsZero() || !b.Newest.IsZero() {
			t.Fatalf("bounds %v err %v", b, err)
		}
		now := time.Now()
		m, err := src.Messages(ctx, reader.Query{Station: "NO-SUCH-STATION", From: now.Add(-time.Hour), To: now, Limit: 10})
		if err != nil || len(m) != 0 {
			t.Fatalf("messages %d err %v", len(m), err)
		}
	})
}

func mustMessages(t *testing.T, src reader.Source, q reader.Query) []ocpp.Message {
	t.Helper()
	m, err := src.Messages(context.Background(), q)
	if err != nil {
		t.Fatalf("%s: %v", q.Station, err)
	}
	return m
}

// same compares the paired timelines. Both go through canon: a database may store a payload
// with different key order or spacing (jsonb does), which is the same message.
func same(t *testing.T, station string, want, got []ocpp.Message, to time.Time) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("%s: %d messages, want %d", station, len(got), len(want))
	}
	w, g := Canonical(t, timeline.Pair(want, to)), Canonical(t, timeline.Pair(got, to))
	if w != g {
		i := 0
		for i < len(w) && i < len(g) && w[i] == g[i] {
			i++
		}
		lo := max(0, i-200)
		t.Fatalf("%s: timelines differ at byte %d\nwant …%s\ngot  …%s", station, i, w[lo:min(len(w), i+200)], g[lo:min(len(g), i+200)])
	}
}

// Canonical is v as JSON with numbers kept exact, for comparing values across sources.
func Canonical(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var x any
	if err := dec.Decode(&x); err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(x) // re-encoding a decoded value cannot fail
	return string(out)
}
