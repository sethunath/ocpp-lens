package timeline_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sethunath/ocpp-lens/internal/reader"
	"github.com/sethunath/ocpp-lens/internal/timeline"
)

var update = flag.Bool("update", false, "rewrite testdata/golden from the current output")

const samplesDir = "../../testdata/samples"

func buildAll(t *testing.T) map[string][]timeline.Row {
	t.Helper()
	r, errs, err := reader.LoadDir(samplesDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(errs) != 0 {
		t.Fatalf("%d load errors, first: %v", len(errs), errs[0])
	}
	out := map[string][]timeline.Row{}
	stations, _ := r.Stations(context.Background())
	for _, st := range stations {
		to := st.Last.Add(time.Millisecond)
		msgs, err := r.Messages(context.Background(), reader.Query{Station: st.ID, From: *st.First, To: to, Limit: 1 << 30})
		if err != nil {
			t.Fatal(err)
		}
		out[st.ID] = timeline.Build(msgs, to)
	}
	return out
}

// sampleName maps the anonymised station name back to its file: CP-ORPHAN-STOP → orphan-stop.
func sampleName(station string) string {
	return strings.ToLower(strings.TrimPrefix(station, "CP-"))
}

func TestSamples(t *testing.T) {
	all := buildAll(t)
	if len(all) != 5 {
		t.Fatalf("want 5 sample stations, got %d", len(all))
	}
	for station, rows := range all {
		got, err := json.MarshalIndent(rows, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join("../../testdata/golden", sampleName(station)+".json")
		if *update {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, got, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: %v (run with -update)", station, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s: timeline differs from %s (rerun with -update and review the diff)", station, path)
		}
	}
}

func TestCleanSessionHasNoProblems(t *testing.T) {
	var walk func(rows []timeline.Row)
	walk = func(rows []timeline.Row) {
		for _, r := range rows {
			switch r.Status {
			case timeline.StatusUnanswered, timeline.StatusOrphan, timeline.StatusError, timeline.StatusLate, timeline.StatusRejected, timeline.StatusFault:
				t.Errorf("clean session has a %s %s at %s", r.Status, r.Action, r.At)
			}
			walk(r.Children)
		}
	}
	walk(buildAll(t)["CP-CLEAN-SESSION"])
}
