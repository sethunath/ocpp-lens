package auth

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func setup(t *testing.T) (http.Handler, *clock) {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte("s3cret"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)}
	a, err := New("admin", string(h), c.now)
	if err != nil {
		t.Fatal(err)
	}
	app := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("app")) })
	return a.Wrap(app), c
}

func do(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	if req.RemoteAddr == "" || req.RemoteAddr == "192.0.2.1:1234" {
		req.RemoteAddr = "198.51.100.7:4000"
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func login(h http.Handler, user, pw, next string) *httptest.ResponseRecorder {
	form := url.Values{"user": {user}, "password": {pw}, "next": {next}}
	req := httptest.NewRequest("POST", "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return do(h, req)
}

func sessionCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == cookieName && c.Value != "" {
			return c
		}
	}
	t.Fatalf("no session cookie; headers %v", rec.Header())
	return nil
}

func TestEveryRouteNeedsLogin(t *testing.T) {
	h, _ := setup(t)
	for _, p := range []string{"/api/stations", "/api/timeline?station=x", "/api/nope"} {
		rec := do(h, httptest.NewRequest("GET", p, nil))
		if rec.Code != 401 || strings.TrimSpace(rec.Body.String()) != `{"error":"Log in first."}` {
			t.Errorf("%s: %d %q", p, rec.Code, rec.Body)
		}
	}
	for _, p := range []string{"/", "/assets/index.js", "/?station=x"} {
		rec := do(h, httptest.NewRequest("GET", p, nil))
		want := "/login?next=" + url.QueryEscape(p)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
			t.Errorf("%s: %d %q, want 303 %q", p, rec.Code, rec.Header().Get("Location"), want)
		}
	}
	if rec := do(h, httptest.NewRequest("GET", "/healthz", nil)); rec.Code != 200 || rec.Body.String() != "ok" {
		t.Errorf("healthz: %d %q", rec.Code, rec.Body)
	}
	if rec := do(h, httptest.NewRequest("GET", "/login", nil)); rec.Code != 200 || !strings.Contains(rec.Body.String(), "<form") {
		t.Errorf("login page: %d", rec.Code)
	}
}

func TestLoginAndSession(t *testing.T) {
	h, _ := setup(t)
	rec := login(h, "admin", "s3cret", "/")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("login: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	c := sessionCookie(t, rec)
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Errorf("cookie attributes %+v", c)
	}
	req := httptest.NewRequest("GET", "/api/stations", nil)
	req.AddCookie(c)
	if rec := do(h, req); rec.Code != 200 || rec.Body.String() != "app" {
		t.Errorf("with session: %d %q", rec.Code, rec.Body)
	}
}

func TestSecureCookieBehindTLSProxy(t *testing.T) {
	h, _ := setup(t)
	form := url.Values{"user": {"admin"}, "password": {"s3cret"}, "next": {"/"}}
	req := httptest.NewRequest("POST", "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Forwarded-Proto", "https")
	if c := sessionCookie(t, do(h, req)); !c.Secure {
		t.Errorf("cookie not Secure behind https proxy")
	}
}

func TestWrongPassword(t *testing.T) {
	h, _ := setup(t)
	for _, tc := range [][2]string{{"admin", "nope"}, {"root", "s3cret"}} {
		rec := login(h, tc[0], tc[1], "/")
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?error=1&next=%2F" {
			t.Errorf("%v: %d %q", tc, rec.Code, rec.Header().Get("Location"))
		}
		for _, c := range rec.Result().Cookies() {
			if c.Name == cookieName && c.Value != "" {
				t.Errorf("%v: session cookie set", tc)
			}
		}
	}
}

func TestSessionTamperedOrExpired(t *testing.T) {
	h, clk := setup(t)
	c := sessionCookie(t, login(h, "admin", "s3cret", "/"))
	get := func(v string) int {
		req := httptest.NewRequest("GET", "/api/stations", nil)
		req.AddCookie(&http.Cookie{Name: cookieName, Value: v})
		return do(h, req).Code
	}
	b := []byte(c.Value)
	if b[len(b)-2] == 'A' {
		b[len(b)-2] = 'B'
	} else {
		b[len(b)-2] = 'A'
	}
	if code := get(string(b)); code != 401 {
		t.Errorf("tampered: %d", code)
	}
	if code := get("garbage"); code != 401 {
		t.Errorf("garbage: %d", code)
	}
	clk.t = clk.t.Add(12*time.Hour + time.Second)
	if code := get(c.Value); code != 401 {
		t.Errorf("expired: %d", code)
	}
}

func TestLoginNextStaysLocal(t *testing.T) {
	h, _ := setup(t)
	for _, next := range []string{"//evil.example", "https://evil.example", `/\evil.example`, "", "/\t/evil.example", "/\n/evil.example", "/\r/evil.example", "/\t\\evil.example", "/x\x7f"} {
		if loc := login(h, "admin", "s3cret", next).Header().Get("Location"); loc != "/" {
			t.Errorf("next %q → %q, want /", next, loc)
		}
	}
	if loc := login(h, "admin", "s3cret", "/?station=CP-1").Header().Get("Location"); loc != "/?station=CP-1" {
		t.Errorf("local next → %q", loc)
	}
}

func TestLoginThrottle(t *testing.T) {
	h, clk := setup(t)
	for i := 0; i < 5; i++ {
		login(h, "admin", "wrong", "/")
	}
	rec := login(h, "admin", "s3cret", "/")
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "Too many attempts. Try again in 15 minutes.") {
		t.Fatalf("6th attempt: %d %q", rec.Code, rec.Body)
	}
	clk.t = clk.t.Add(15 * time.Minute)
	if rec := login(h, "admin", "s3cret", "/"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Errorf("after window: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestThrottleIsPerClient(t *testing.T) {
	h, _ := setup(t)
	for i := 0; i < 5; i++ {
		login(h, "admin", "wrong", "/")
	}
	form := url.Values{"user": {"admin"}, "password": {"s3cret"}, "next": {"/"}}
	req := httptest.NewRequest("POST", "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "203.0.113.9:5000"
	if rec := do(h, req); rec.Code != http.StatusSeeOther {
		t.Errorf("other client blocked: %d", rec.Code)
	}
}

func TestNewRejectsBadConfig(t *testing.T) {
	h, _ := bcrypt.GenerateFromPassword([]byte("x"), bcrypt.MinCost)
	for _, tc := range [][2]string{{"", string(h)}, {"admin", ""}, {"admin", "plaintext"}} {
		if _, err := New(tc[0], tc[1], time.Now); err == nil {
			t.Errorf("New(%q, %q) accepted", tc[0], tc[1])
		}
	}
}

func TestHashPasswordRoundTrip(t *testing.T) {
	h, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if bcrypt.CompareHashAndPassword([]byte(h), []byte("correct horse")) != nil {
		t.Error("hash does not verify")
	}
	if c, _ := bcrypt.Cost([]byte(h)); c != 12 {
		t.Errorf("cost %d, want 12", c)
	}
}

func TestLogout(t *testing.T) {
	h, _ := setup(t)
	c := sessionCookie(t, login(h, "admin", "s3cret", "/"))
	req := httptest.NewRequest("POST", "/logout", nil)
	req.AddCookie(c)
	rec := do(h, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("logout: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	cleared := false
	for _, k := range rec.Result().Cookies() {
		if k.Name == cookieName && k.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Error("cookie not cleared")
	}
}

func TestThrottleHoldsUnderParallelGuesses(t *testing.T) {
	h, _ := setup(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	tried := 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rec := login(h, "admin", "wrong", "/"); rec.Code == http.StatusSeeOther {
				mu.Lock()
				tried++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if tried > maxFailures {
		t.Fatalf("%d guesses checked in parallel, want at most %d", tried, maxFailures)
	}
}
