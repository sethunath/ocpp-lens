package reader

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sethunath/ocpp-lens/internal/ocpp"
)

func line(station, origin, frame, ts string) string {
	return `{"stationId":"` + station + `","origin":"` + origin + `","protocol":"ocpp1.6","message":` + frame + `,"timestamp":"` + ts + `"}`
}

func writeFile(t *testing.T, dir, name string, lines ...string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestLoadDirTwoStations(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.jsonl",
		line("CP-A", "cs", `[2,"1","Heartbeat",{}]`, "2026-11-08T10:00:00Z"),
		line("CP-A", "csms", `[3,"1",{}]`, "2026-11-08T10:00:01Z"),
		line("CP-B", "cs", `[2,"1","Heartbeat",{}]`, "2026-11-08T11:00:00Z"))
	writeFile(t, dir, "b.jsonl",
		line("CP-A", "cs", `[2,"2","Heartbeat",{}]`, "2026-11-08T09:00:00Z"))

	r, errs, err := LoadDir(dir)
	if err != nil || len(errs) != 0 {
		t.Fatalf("err=%v errs=%v", err, errs)
	}
	st, _ := r.Stations(context.Background())
	if len(st) != 2 || st[0].ID != "CP-A" || st[1].ID != "CP-B" {
		t.Fatalf("stations %+v", st)
	}
	if *st[0].Count != 3 || !st[0].First.Equal(mustTime(t, "2026-11-08T09:00:00Z")) || !st[0].Last.Equal(mustTime(t, "2026-11-08T10:00:01Z")) {
		t.Fatalf("CP-A %+v", st[0])
	}
	if *st[1].Count != 1 {
		t.Fatalf("CP-B %+v", st[1])
	}
}

func TestLoadDirBadLinesSkipped(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.jsonl",
		line("CP-A", "cs", `[2,"1","Heartbeat",{}]`, "2026-11-08T10:00:00Z"),
		`{"stationId":"CP-A","origin":"cs"`,
		line("CP-A", "cs", `[2,"2","Heartbeat",{}]`, "2026-11-08T10:01:00Z"),
		line("CP-A", "cs", `{"not":"array"}`, "2026-11-08T10:02:00Z"),
		line("CP-A", "cs", `[2,"3","Heartbeat",{}]`, "2026-11-08T10:03:00Z"))

	r, errs, err := LoadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(errs) != 2 || errs[0].Line != 2 || errs[1].Line != 4 {
		t.Fatalf("errs %v", errs)
	}
	if !strings.HasPrefix(errs[0].Error(), "a.jsonl:2: ") {
		t.Fatalf("error text %q", errs[0].Error())
	}
	if count(t, r) != 3 {
		t.Fatalf("count %d", count(t, r))
	}
}

func TestLoadDirRejectsNaiveTimestamp(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.jsonl", line("CP-A", "cs", `[2,"1","Heartbeat",{}]`, "2026-11-08 10:15:02"))
	_, errs, _ := LoadDir(dir)
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "UTC offset") {
		t.Fatalf("errs %v", errs)
	}
}

func TestLoadDirRejectsNon16(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.jsonl", strings.Replace(line("CP-A", "cs", `[2,"1","Heartbeat",{}]`, "2026-11-08T10:00:00Z"), "ocpp1.6", "ocpp2.0.1", 1))
	_, errs, _ := LoadDir(dir)
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "ocpp2.0.1") {
		t.Fatalf("errs %v", errs)
	}
}

func TestMessagesWindow(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.jsonl",
		line("CP-A", "cs", `[2,"x","Heartbeat",{}]`, "2026-11-08T11:00:00Z"),
		line("CP-A", "csms", `[3,"y",{}]`, "2026-11-08T10:30:00Z"),
		line("CP-A", "cs", `[2,"y","Heartbeat",{}]`, "2026-11-08T10:30:00Z"),
		line("CP-A", "cs", `[2,"z","Heartbeat",{}]`, "2026-11-08T10:00:00Z"))
	r, _, _ := LoadDir(dir)
	got, err := r.Messages(context.Background(), Query{Station: "CP-A", From: mustTime(t, "2026-11-08T10:00:00Z"), To: mustTime(t, "2026-11-08T11:00:00Z"), Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("len %d", len(got))
	}
	if got[0].MessageID != "z" || got[1].Kind != ocpp.KindCall || got[2].Kind != ocpp.KindResult {
		t.Fatalf("order %+v", got)
	}
	if got[0].Station != "CP-A" || got[0].Direction != ocpp.ChargerToCSMS || got[2].Direction != ocpp.CSMSToCharger {
		t.Fatalf("fields %+v", got)
	}
}

func TestLoadDirOversizeLineSkipped(t *testing.T) {
	dir := t.TempDir()
	huge := line("CP-A", "cs", `[2,"2","DataTransfer",{"data":"`+strings.Repeat("x", 11<<20)+`"}]`, "2026-11-08T10:01:00Z")
	writeFile(t, dir, "a.jsonl",
		line("CP-A", "cs", `[2,"1","Heartbeat",{}]`, "2026-11-08T10:00:00Z"),
		huge,
		line("CP-A", "cs", `[2,"3","Heartbeat",{}]`, "2026-11-08T10:02:00Z"))
	r, errs, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("load failed instead of skipping the line: %v", err)
	}
	if len(errs) != 1 || errs[0].Line != 2 || !strings.Contains(errs[0].Error(), "too long") {
		t.Fatalf("errs %v", errs)
	}
	if count(t, r) != 2 {
		t.Fatalf("count %d", count(t, r))
	}
}

func TestLoadDirIgnoresOtherFiles(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "README.txt", "not json at all")
	writeFile(t, dir, "a.jsonl", line("CP-A", "cs", `[2,"1","Heartbeat",{}]`, "2026-11-08T10:00:00Z"))
	r, errs, err := LoadDir(dir)
	if err != nil || len(errs) != 0 || len(mustStations(t, r)) != 1 {
		t.Fatalf("err=%v errs=%v", err, errs)
	}
}

func mustStations(t *testing.T, r *FileReader) []Station {
	t.Helper()
	st, err := r.Stations(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func count(t *testing.T, r *FileReader) int {
	t.Helper()
	return *mustStations(t, r)[0].Count
}

func pushdownReader(t *testing.T) *FileReader {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "a.jsonl",
		line("CP-A", "cs", `[2,"7","StartTransaction",{"connectorId":1}]`, "2026-11-08T10:00:00Z"),
		line("CP-A", "csms", `[3,"7",{"transactionId":1}]`, "2026-11-08T10:00:01Z"),
		line("CP-A", "cs", `[2,"8","Heartbeat",{}]`, "2026-11-08T10:00:02Z"),
		line("CP-A", "csms", `[3,"8",{}]`, "2026-11-08T10:00:03Z"))
	r, _, err := LoadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestMessagesActionPushdown(t *testing.T) {
	r := pushdownReader(t)
	got, err := r.Messages(context.Background(), Query{Station: "CP-A", From: mustTime(t, "2026-11-08T00:00:00Z"), To: mustTime(t, "2026-11-09T00:00:00Z"), Actions: []string{"StartTransaction"}, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].MessageID != "7" || got[1].MessageID != "7" || got[1].Kind != ocpp.KindResult {
		t.Fatalf("got %+v", got)
	}
}

func TestMessagesTooMany(t *testing.T) {
	r := pushdownReader(t)
	_, err := r.Messages(context.Background(), Query{Station: "CP-A", From: mustTime(t, "2026-11-08T00:00:00Z"), To: mustTime(t, "2026-11-08T10:00:02.5Z"), Limit: 2})
	if !errors.Is(err, ErrTooMany) {
		t.Fatalf("err %v", err)
	}
}

func TestBounds(t *testing.T) {
	r := pushdownReader(t)
	b, err := r.Bounds(context.Background(), "CP-A")
	if err != nil || !b.Oldest.Equal(mustTime(t, "2026-11-08T10:00:00Z")) || !b.Newest.Equal(mustTime(t, "2026-11-08T10:00:03Z")) {
		t.Fatalf("bounds %+v err %v", b, err)
	}
	if b, _ := r.Bounds(context.Background(), "NOPE"); !b.Oldest.IsZero() || !b.Newest.IsZero() {
		t.Fatalf("unknown station bounds %+v", b)
	}
}

func TestActionCountsCallsOnly(t *testing.T) {
	r := pushdownReader(t)
	c, err := r.ActionCounts(context.Background(), "CP-A", mustTime(t, "2026-11-08T00:00:00Z"), mustTime(t, "2026-11-09T00:00:00Z"))
	if err != nil || len(c) != 2 || c["StartTransaction"] != 1 || c["Heartbeat"] != 1 {
		t.Fatalf("counts %v err %v", c, err)
	}
}
