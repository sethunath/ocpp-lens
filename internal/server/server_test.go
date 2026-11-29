package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/sethunath/ocpp-lens/internal/ocpp"

	"github.com/sethunath/ocpp-lens/internal/analysis"
	"github.com/sethunath/ocpp-lens/internal/fields"
	"github.com/sethunath/ocpp-lens/internal/mask"
	"github.com/sethunath/ocpp-lens/internal/reader"
)

var last = time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)

func hb(id int, at time.Time) string {
	return fmt.Sprintf(`{"stationId":"CP-A","origin":"cs","protocol":"ocpp1.6","message":[2,"%d","Heartbeat",{}],"timestamp":"%s"}`, id, at.Format(time.RFC3339Nano))
}

func newServer(t *testing.T, lines []string) http.Handler {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.jsonl"), []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	r, errs, err := reader.LoadDir(dir)
	if err != nil || len(errs) > 0 {
		t.Fatalf("load: %v %v", err, errs)
	}
	return New(r, fstest.MapFS{"index.html": {Data: []byte("<html>ui</html>")}}, fields.BuiltIn(), analysis.DefaultThresholds(), Status{Source: "files"})
}

func get(t *testing.T, h http.Handler, url string) (int, map[string]any, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", url, nil)
	req.Host = "127.0.0.1:8080"
	h.ServeHTTP(rec, req)
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body) // non-JSON bodies are checked via the raw string
	return rec.Code, body, rec.Body.String()
}

func TestStations(t *testing.T) {
	h := newServer(t, []string{hb(1, last.Add(-time.Hour)), hb(2, last)})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/stations", nil)
	req.Host = "127.0.0.1:8080"
	h.ServeHTTP(rec, req)
	var st []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || rec.Code != 200 {
		t.Fatalf("code %d body %s", rec.Code, rec.Body)
	}
	if len(st) != 1 || st[0]["id"] != "CP-A" || st[0]["count"] != float64(2) {
		t.Fatalf("stations %v", st)
	}
}

func TestTimelineDefaultsToLast6h(t *testing.T) {
	h := newServer(t, []string{hb(1, last.Add(-7*time.Hour)), hb(2, last.Add(-time.Hour)), hb(3, last)})
	code, body, raw := get(t, h, "/api/timeline?station=CP-A")
	if code != 200 {
		t.Fatalf("code %d %s", code, raw)
	}
	if body["messageCount"] != float64(2) {
		t.Fatalf("messageCount %v", body["messageCount"])
	}
	if len(body["rows"].([]any)) != 2 {
		t.Fatalf("rows %v", body["rows"])
	}
}

func TestTimelineRejects(t *testing.T) {
	h := newServer(t, []string{hb(1, last)})
	from, to := last.Add(-time.Hour).Format(time.RFC3339), last.Format(time.RFC3339)
	cases := []struct {
		url  string
		code int
	}{
		{"/api/timeline", 400},
		{"/api/timeline?station=CP-A&from=garbage", 400},
		{"/api/timeline?station=CP-A&from=" + to + "&to=" + from, 400},
		{"/api/timeline?station=CP-A&from=" + last.Add(-8*24*time.Hour).Format(time.RFC3339) + "&to=" + to, 400},
		{"/api/timeline?station=NOPE", 404},
	}
	for _, c := range cases {
		code, body, raw := get(t, h, c.url)
		if code != c.code || body["error"] == nil || body["error"] == "" {
			t.Errorf("%s: code %d body %s", c.url, code, raw)
		}
	}
}

func TestTimelineTooMany(t *testing.T) {
	lines := make([]string, 0, 20001)
	for i := 0; i < 20001; i++ {
		lines = append(lines, hb(i, last.Add(-time.Duration(i)*time.Second)))
	}
	h := newServer(t, lines)
	code, body, raw := get(t, h, "/api/timeline?station=CP-A")
	if code != 422 || !strings.Contains(fmt.Sprint(body["error"]), "20,000") {
		t.Fatalf("code %d %s", code, raw)
	}
}

func TestUIFallback(t *testing.T) {
	h := newServer(t, []string{hb(1, last)})
	code, _, raw := get(t, h, "/some/deep/link")
	if code != 200 || raw != "<html>ui</html>" {
		t.Fatalf("code %d body %q", code, raw)
	}
}

func sn(id string, conn int, at time.Time) string {
	return fmt.Sprintf(`{"stationId":"CP-A","origin":"cs","protocol":"ocpp1.6","message":[2,"%s","StatusNotification",{"connectorId":%d,"status":"Available","errorCode":"NoError"}],"timestamp":"%s"}`, id, conn, at.Format(time.RFC3339Nano))
}

func res(id string, at time.Time) string {
	return fmt.Sprintf(`{"stationId":"CP-A","origin":"csms","protocol":"ocpp1.6","message":[3,"%s",{}],"timestamp":"%s"}`, id, at.Format(time.RFC3339Nano))
}

func rowsOf(t *testing.T, body map[string]any) []map[string]any {
	t.Helper()
	raw, ok := body["rows"].([]any)
	if !ok {
		t.Fatalf("rows is %T, want array", body["rows"])
	}
	out := make([]map[string]any, len(raw))
	for i, r := range raw {
		out[i] = r.(map[string]any)
	}
	return out
}

func TestTimelineActionFilter(t *testing.T) {
	h := newServer(t, []string{hb(1, last.Add(-2*time.Second)), hb(2, last.Add(-time.Second)), sn("s", 1, last)})
	code, body, raw := get(t, h, "/api/timeline?station=CP-A&actions=StatusNotification")
	if code != 200 {
		t.Fatalf("code %d %s", code, raw)
	}
	rows := rowsOf(t, body)
	if len(rows) != 1 || rows[0]["action"] != "StatusNotification" {
		t.Fatalf("rows %v", rows)
	}
	c := body["actionCounts"].(map[string]any)
	if c["Heartbeat"] != float64(2) || c["StatusNotification"] != float64(1) {
		t.Fatalf("counts %v", c)
	}
	if body["messageCount"] != float64(1) {
		t.Fatalf("messageCount %v", body["messageCount"])
	}
}

func TestTimelineFilterKeepsPairing(t *testing.T) {
	h := newServer(t, []string{hb(1, last.Add(-time.Minute)), res("1", last.Add(-time.Minute+time.Second)), sn("s", 1, last)})
	_, body, _ := get(t, h, "/api/timeline?station=CP-A&actions=Heartbeat")
	rows := rowsOf(t, body)
	if len(rows) != 1 || rows[0]["status"] != "ok" || body["messageCount"] != float64(2) {
		t.Fatalf("rows %v count %v", rows, body["messageCount"])
	}
}

func TestTimelineConnectorFilter(t *testing.T) {
	h := newServer(t, []string{sn("a", 1, last.Add(-2*time.Second)), sn("b", 2, last.Add(-time.Second)), hb(3, last)})
	_, body, _ := get(t, h, "/api/timeline?station=CP-A&connector=2")
	rows := rowsOf(t, body)
	if len(rows) != 2 || rows[0]["connector"] != float64(2) || rows[1]["action"] != "Heartbeat" {
		t.Fatalf("rows %v", rows)
	}
}

func TestTimelineProblemsOnly(t *testing.T) {
	h := newServer(t, []string{hb(1, last.Add(-time.Hour)), hb(2, last.Add(-time.Minute)), res("2", last.Add(-time.Minute+time.Second)), hb(3, last)})
	_, body, _ := get(t, h, "/api/timeline?station=CP-A&problems=1")
	rows := rowsOf(t, body)
	if len(rows) != 1 || rows[0]["status"] != "unanswered" {
		t.Fatalf("rows %v", rows)
	}
}

func TestTimelineFilterEmpty(t *testing.T) {
	h := newServer(t, []string{hb(1, last)})
	code, body, raw := get(t, h, "/api/timeline?station=CP-A&actions=Nope")
	if code != 200 || !strings.Contains(raw, `"rows":[]`) {
		t.Fatalf("code %d %s", code, raw)
	}
	if len(body["actionCounts"].(map[string]any)) == 0 {
		t.Fatalf("counts empty: %s", raw)
	}
}

func TestTimelineBadConnector(t *testing.T) {
	h := newServer(t, []string{hb(1, last)})
	if code, _, raw := get(t, h, "/api/timeline?station=CP-A&connector=x"); code != 400 {
		t.Fatalf("code %d %s", code, raw)
	}
}

func TestFieldDefaults(t *testing.T) {
	h := newServer(t, []string{hb(1, last)})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/fields/defaults", nil)
	req.Host = "127.0.0.1:8080"
	h.ServeHTTP(rec, req)
	var d map[string][]string
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil || rec.Code != 200 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	if strings.Join(d["StatusNotification"], ",") != "connectorId,status,errorCode,vendorErrorCode" {
		t.Fatalf("defaults %v", d)
	}
}

func TestTimelineCapAfterFilter(t *testing.T) {
	lines := make([]string, 0, 20002)
	for i := 0; i < 20001; i++ {
		lines = append(lines, hb(i, last.Add(-time.Duration(i+1)*time.Second)))
	}
	lines = append(lines, sn("s", 1, last))
	h := newServer(t, lines)
	if code, _, _ := get(t, h, "/api/timeline?station=CP-A"); code != 422 {
		t.Fatalf("unfiltered code %d", code)
	}
	if code, _, raw := get(t, h, "/api/timeline?station=CP-A&actions=StatusNotification"); code != 200 {
		t.Fatalf("filtered code %d %s", code, raw[:min(len(raw), 200)])
	}
}

func TestTimelineConnectorZeroAlwaysShown(t *testing.T) {
	h := newServer(t, []string{sn("z", 0, last.Add(-time.Second)), sn("b", 2, last)})
	_, body, _ := get(t, h, "/api/timeline?station=CP-A&connector=1")
	rows := rowsOf(t, body)
	if len(rows) != 1 || rows[0]["connector"] != float64(0) {
		t.Fatalf("rows %v", rows)
	}
}

func TestTimelineTooManyReturnsCounts(t *testing.T) {
	lines := make([]string, 0, 20001)
	for i := 0; i < 20001; i++ {
		lines = append(lines, hb(i, last.Add(-time.Duration(i)*time.Second)))
	}
	h := newServer(t, lines)
	code, body, _ := get(t, h, "/api/timeline?station=CP-A")
	c, _ := body["actionCounts"].(map[string]any)
	if code != 422 || c["Heartbeat"] != float64(20001) {
		t.Fatalf("code %d counts %v", code, body["actionCounts"])
	}
}

func TestTimelineIncludesBounds(t *testing.T) {
	h := newServer(t, []string{hb(1, last.Add(-time.Hour)), hb(2, last)})
	code, body, raw := get(t, h, "/api/timeline?station=CP-A")
	if code != 200 || body["oldest"] != last.Add(-time.Hour).Format(time.RFC3339) || body["newest"] != last.Format(time.RFC3339) {
		t.Fatalf("code %d %s", code, raw)
	}
}

func TestTimelineCountsCoverUnfilteredActions(t *testing.T) {
	h := newServer(t, []string{hb(1, last.Add(-time.Second)), sn("s", 1, last)})
	_, body, raw := get(t, h, "/api/timeline?station=CP-A&actions=StatusNotification")
	c, _ := body["actionCounts"].(map[string]any)
	if c["Heartbeat"] != float64(1) || c["StatusNotification"] != float64(1) {
		t.Fatalf("counts %s", raw)
	}
}

type timeoutSource struct{ reader.Source }

func (timeoutSource) Bounds(context.Context, string) (reader.Bounds, error) {
	return reader.Bounds{Oldest: last, Newest: last}, nil
}

func (timeoutSource) ActionCounts(context.Context, string, time.Time, time.Time) (map[string]int, error) {
	return map[string]int{}, nil
}

func (timeoutSource) Messages(context.Context, reader.Query) ([]ocpp.Message, error) {
	return nil, fmt.Errorf("messages: %w", reader.ErrTimeout)
}

func TestTimelineTimeoutIs504(t *testing.T) {
	h := New(timeoutSource{}, fstest.MapFS{}, fields.BuiltIn(), analysis.DefaultThresholds(), Status{})
	code, body, raw := get(t, h, "/api/timeline?station=CP-A")
	if code != 504 || body["error"] != "The query took longer than 10 s. Narrow the time range." {
		t.Fatalf("code %d %s", code, raw)
	}
}

func TestStatusReportsWarnings(t *testing.T) {
	h := New(timeoutSource{}, fstest.MapFS{}, fields.BuiltIn(), analysis.DefaultThresholds(), Status{Source: "postgres", Warnings: []string{"No index"}})
	code, body, raw := get(t, h, "/api/status")
	w, _ := body["warnings"].([]any)
	if code != 200 || body["source"] != "postgres" || len(w) != 1 || w[0] != "No index" {
		t.Fatalf("code %d %s", code, raw)
	}
	h = New(timeoutSource{}, fstest.MapFS{}, fields.BuiltIn(), analysis.DefaultThresholds(), Status{Source: "files"})
	if _, _, raw := get(t, h, "/api/status"); !strings.Contains(raw, `"warnings":[]`) {
		t.Fatalf("no warnings must be an empty list: %s", raw)
	}
}

type countsFail struct{ timeoutSource }

func (countsFail) ActionCounts(context.Context, string, time.Time, time.Time) (map[string]int, error) {
	return nil, fmt.Errorf("action counts: %w", reader.ErrTimeout)
}

func (countsFail) Messages(context.Context, reader.Query) ([]ocpp.Message, error) {
	return nil, nil
}

func TestTimelineSurvivesCountsFailure(t *testing.T) {
	h := New(countsFail{}, fstest.MapFS{}, fields.BuiltIn(), analysis.DefaultThresholds(), Status{})
	code, body, raw := get(t, h, "/api/timeline?station=CP-A&actions=Heartbeat")
	if code != 200 || body["actionCounts"] == nil {
		t.Fatalf("code %d %s", code, raw)
	}
}

// tooManySource answers every Messages call with ErrTooMany; its first ActionCounts fails.
type tooManySource struct {
	timeoutSource
	counts      map[string]int
	countsCalls int
}

func (s *tooManySource) ActionCounts(context.Context, string, time.Time, time.Time) (map[string]int, error) {
	s.countsCalls++
	if s.countsCalls == 1 {
		return nil, fmt.Errorf("action counts: %w", reader.ErrTimeout)
	}
	return s.counts, nil
}

func (*tooManySource) Messages(context.Context, reader.Query) ([]ocpp.Message, error) {
	return nil, reader.ErrTooMany
}

func TestTooManyRetriesCountsOnce(t *testing.T) {
	src := &tooManySource{counts: map[string]int{"Heartbeat": 3}}
	h := New(src, fstest.MapFS{}, fields.BuiltIn(), analysis.DefaultThresholds(), Status{})
	code, body, raw := get(t, h, "/api/timeline?station=CP-A")
	c, _ := body["actionCounts"].(map[string]any)
	if code != 422 || c["Heartbeat"] != float64(3) || src.countsCalls != 2 {
		t.Fatalf("code %d, %d counts calls: %s", code, src.countsCalls, raw)
	}
}

func TestTooManyNamesTypesOverCap(t *testing.T) {
	defer func(n int) { maxRows = n }(maxRows)
	maxRows = 100
	src := &tooManySource{counts: map[string]int{"StatusNotification": 80, "Heartbeat": 10}, countsCalls: 1}
	h := New(src, fstest.MapFS{}, fields.BuiltIn(), analysis.DefaultThresholds(), Status{})
	code, body, raw := get(t, h, "/api/timeline?station=CP-A")
	big, _ := body["tooBig"].([]any)
	msg, _ := body["error"].(string)
	if code != 422 || len(big) != 1 || big[0] != "StatusNotification" || !strings.Contains(msg, "StatusNotification alone has about 160 messages in this range") {
		t.Fatalf("code %d %s", code, raw)
	}
}

func samplesServer(t *testing.T) http.Handler {
	t.Helper()
	r, errs, err := reader.LoadDir("../../testdata/samples")
	if err != nil || len(errs) > 0 {
		t.Fatalf("load: %v %v", err, errs)
	}
	return New(r, fstest.MapFS{}, fields.BuiltIn(), analysis.DefaultThresholds(), Status{})
}

type analysed struct {
	TracksPartial bool               `json:"tracksPartial"`
	Anomalies     []analysis.Anomaly `json:"anomalies"`
	Tracks        analysis.Tracks    `json:"tracks"`
}

func getAnalysed(t *testing.T, h http.Handler, url string) (analysed, string) {
	t.Helper()
	code, _, raw := get(t, h, url)
	if code != 200 {
		t.Fatalf("code %d %s", code, raw)
	}
	var a analysed
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		t.Fatal(err)
	}
	return a, raw
}

func TestTimelineHasTracksAndAnomalies(t *testing.T) {
	h := samplesServer(t)
	// Read the bounds first, then ask for the station's whole span.
	_, body, raw := get(t, h, "/api/timeline?station=CP-RECONNECT-LOOP")
	from, _ := body["oldest"].(string)
	newest, _ := body["newest"].(string)
	nt, err := time.Parse(time.RFC3339Nano, newest)
	if err != nil {
		t.Fatalf("newest %q: %s", newest, raw)
	}
	a, _ := getAnalysed(t, h, "/api/timeline?station=CP-RECONNECT-LOOP&from="+from+"&to="+nt.Add(time.Millisecond).Format(time.RFC3339Nano))
	boot := false
	for _, x := range a.Anomalies {
		boot = boot || x.Rule == analysis.RuleBootLoop
	}
	if !boot || len(a.Tracks.Connectivity.Boots) != 111 || a.TracksPartial {
		t.Fatalf("boot-loop %v, %d boots, partial %v", boot, len(a.Tracks.Connectivity.Boots), a.TracksPartial)
	}
}

func TestTimelineTypeFilterMarksTracksPartial(t *testing.T) {
	a, raw := getAnalysed(t, samplesServer(t), "/api/timeline?station=CP-RECONNECT-LOOP&actions=Heartbeat")
	if !a.TracksPartial || a.Anomalies == nil || len(a.Anomalies) != 0 || !strings.Contains(raw, `"anomalies":[]`) {
		t.Fatalf("partial %v anomalies %v", a.TracksPartial, a.Anomalies)
	}
}

func TestTimelineConnectorFilterKeepsAllAnomalies(t *testing.T) {
	h := samplesServer(t)
	all, _ := getAnalysed(t, h, "/api/timeline?station=CP-ORPHAN-STOP")
	one, _ := getAnalysed(t, h, "/api/timeline?station=CP-ORPHAN-STOP&connector=1")
	if len(all.Anomalies) == 0 || len(one.Anomalies) != len(all.Anomalies) {
		t.Fatalf("%d vs %d", len(one.Anomalies), len(all.Anomalies))
	}
}

func TestTimelineEmptyWindowTracks(t *testing.T) {
	h := newServer(t, []string{hb(1, last)})
	_, raw := getAnalysed(t, h, "/api/timeline?station=CP-A")
	for _, k := range []string{`"status":[]`, `"transactions":[]`, `"energy":[]`, `"skew":[]`, `"boots":[]`, `"gaps":[]`, `"anomalies":[]`} {
		if !strings.Contains(raw, k) {
			t.Errorf("missing %s in %s", k, raw)
		}
	}
}

func TestTimelineLeaksNoTag(t *testing.T) {
	r, errs, err := reader.LoadDir("../../testdata/samples")
	if err != nil || len(errs) > 0 {
		t.Fatalf("load: %v %v", err, errs)
	}
	h := New(mask.Wrap(r, []byte("k")), fstest.MapFS{}, fields.BuiltIn(), analysis.DefaultThresholds(), Status{Masked: true})
	_, body, _ := get(t, h, "/api/timeline?station=CP-CLEAN-SESSION")
	from, _ := body["oldest"].(string)
	nt, _ := time.Parse(time.RFC3339Nano, body["newest"].(string))
	_, _, raw := get(t, h, "/api/timeline?station=CP-CLEAN-SESSION&from="+from+"&to="+nt.Add(time.Millisecond).Format(time.RFC3339Nano))
	if strings.Contains(raw, "TAG-") || !strings.Contains(raw, "tag#") {
		t.Fatalf("leak or no tags: TAG- %v, tag# %v", strings.Contains(raw, "TAG-"), strings.Contains(raw, "tag#"))
	}
	if _, _, st := get(t, h, "/api/status"); !strings.Contains(st, `"masked":true`) {
		t.Fatalf("status %s", st)
	}
}

func meterLine(i int, at time.Time, wh int) string {
	return fmt.Sprintf(`{"stationId":"CP-A","origin":"cs","protocol":"ocpp1.6","message":[2,"m%d","MeterValues",{"connectorId":1,"transactionId":9,"meterValue":[{"timestamp":"%s","sampledValue":[{"value":"%d","measurand":"Energy.Active.Import.Register","unit":"Wh"}]}]}],"timestamp":"%s"}`,
		i, at.Format(time.RFC3339), wh, at.Format(time.RFC3339Nano))
}

func TestTimelineTracksThinned(t *testing.T) {
	start := last.Add(-6000 * time.Second)
	var lines []string
	for i := 0; i < 6000; i++ {
		wh := 1000 + 10*i
		if i == 3000 {
			wh = 500 // the register drops: meter-backwards must still be found
		}
		lines = append(lines, meterLine(i, start.Add(time.Duration(i)*time.Second), wh))
	}
	h := newServer(t, lines)
	a, _ := getAnalysed(t, h, "/api/timeline?station=CP-A&from="+start.Format(time.RFC3339Nano)+"&to="+last.Format(time.RFC3339Nano))
	if n := len(a.Tracks.Energy); n > 1800 || n < 600 {
		t.Fatalf("%d energy points", n)
	}
	back := false
	for _, x := range a.Anomalies {
		back = back || x.Rule == analysis.RuleMeterBack
	}
	if !back {
		t.Fatal("meter-backwards lost")
	}
}

func TestLiveSourceFlagsSilenceToNow(t *testing.T) {
	r, errs, err := reader.LoadDir(writeLines(t, []string{
		`{"stationId":"CP-A","origin":"cs","protocol":"ocpp1.6","message":[2,"b","BootNotification",{"chargePointVendor":"x","chargePointModel":"y"}],"timestamp":"` + last.Add(-time.Minute).Format(time.RFC3339Nano) + `"}`,
		`{"stationId":"CP-A","origin":"csms","protocol":"ocpp1.6","message":[3,"b",{"status":"Accepted","interval":60,"currentTime":"2026-11-08T12:00:00Z"}],"timestamp":"` + last.Add(-time.Minute+time.Millisecond).Format(time.RFC3339Nano) + `"}`,
		hb(1, last),
	}))
	if err != nil || len(errs) > 0 {
		t.Fatalf("load: %v %v", err, errs)
	}
	for live, want := range map[bool]int{true: 1, false: 0} {
		h := New(r, fstest.MapFS{}, fields.BuiltIn(), analysis.DefaultThresholds(), Status{Live: live})
		a, _ := getAnalysed(t, h, "/api/timeline?station=CP-A")
		open := 0
		for _, g := range a.Tracks.Connectivity.Gaps {
			if g.Open {
				open++
			}
		}
		if open != want {
			t.Errorf("live %v: %d open gaps, want %d", live, open, want)
		}
	}
}

func writeLines(t *testing.T, lines []string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.jsonl"), []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}
