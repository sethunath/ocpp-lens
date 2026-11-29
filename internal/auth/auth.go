// Package auth puts one login in front of the whole app: a single user from the environment,
// a bcrypt password hash, and an HMAC-signed session cookie.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	cookieName  = "ocpp_lens_session"
	sessionTTL  = 12 * time.Hour
	maxFailures = 5
	lockWindow  = 15 * time.Minute
	hashCost    = 12
)

//go:embed login.html
var loginPage []byte

// Auth checks one user's password and the session cookies it issues.
type Auth struct {
	user string
	hash []byte
	// decoy is compared against when the user name is wrong, so a wrong name costs the
	// same bcrypt time as a wrong password and response time does not reveal the name.
	decoy []byte
	key   []byte
	now   func() time.Time

	mu       sync.Mutex
	failures map[string][]time.Time
}

// New checks the configuration. The signing key is random per process, so a restart ends
// every session.
func New(user, passwordHash string, now func() time.Time) (*Auth, error) {
	if user == "" || passwordHash == "" {
		return nil, errors.New("ADMIN_USER and ADMIN_PASSWORD_HASH are required")
	}
	cost, err := bcrypt.Cost([]byte(passwordHash))
	if err != nil {
		return nil, fmt.Errorf("ADMIN_PASSWORD_HASH is not a bcrypt hash: %w", err)
	}
	decoy, err := bcrypt.GenerateFromPassword([]byte("decoy"), cost)
	if err != nil {
		return nil, fmt.Errorf("decoy hash: %w", err)
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("session key: %w", err)
	}
	return &Auth{user: user, hash: []byte(passwordHash), decoy: decoy, key: key, now: now, failures: map[string][]time.Time{}}, nil
}

// HashPassword returns the bcrypt hash to put in ADMIN_PASSWORD_HASH.
func HashPassword(pw string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(pw), hashCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(h), nil
}

// Wrap serves /login, /logout and /healthz itself and passes every other request to next
// only with a valid session.
func (a *Auth) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/healthz" && r.Method == http.MethodGet:
			w.Write([]byte("ok"))
		case r.URL.Path == "/login" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(loginPage)
		case r.URL.Path == "/login" && r.Method == http.MethodPost:
			a.login(w, r)
		case r.URL.Path == "/logout" && r.Method == http.MethodPost:
			http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure(r)})
			http.Redirect(w, r, "/login", http.StatusSeeOther)
		case a.valid(r):
			next.ServeHTTP(w, r)
		case strings.HasPrefix(r.URL.Path, "/api/"):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":"Log in first."}` + "\n"))
		default:
			http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
		}
	})
}

func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	next := localPath(r.PostFormValue("next"))
	// Count the attempt before bcrypt runs: checked after, parallel guesses would all pass.
	if !a.reserve(ip) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte("Too many attempts. Try again in 15 minutes.\n"))
		return
	}
	userOK := subtle.ConstantTimeCompare([]byte(r.PostFormValue("user")), []byte(a.user)) == 1
	hash := a.hash
	if !userOK {
		hash = a.decoy
	}
	pwOK := bcrypt.CompareHashAndPassword(hash, []byte(r.PostFormValue("password"))) == nil
	if !userOK || !pwOK {
		http.Redirect(w, r, "/login?error=1&next="+url.QueryEscape(next), http.StatusSeeOther)
		return
	}
	a.mu.Lock()
	delete(a.failures, ip)
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: a.sign(a.now().Add(sessionTTL)), Path: "/",
		MaxAge: int(sessionTTL.Seconds()), HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure(r)})
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (a *Auth) sign(expiry time.Time) string {
	body := base64.RawURLEncoding.EncodeToString([]byte(a.user + "|" + strconv.FormatInt(expiry.Unix(), 10)))
	return body + "." + base64.RawURLEncoding.EncodeToString(a.mac(body))
}

func (a *Auth) mac(body string) []byte {
	m := hmac.New(sha256.New, a.key)
	m.Write([]byte(body))
	return m.Sum(nil)
}

func (a *Auth) valid(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	body, sig, ok := strings.Cut(c.Value, ".")
	if !ok {
		return false
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, a.mac(body)) {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return false
	}
	user, exp, ok := strings.Cut(string(raw), "|")
	if !ok || user != a.user {
		return false
	}
	unix, err := strconv.ParseInt(exp, 10, 64)
	return err == nil && a.now().Before(time.Unix(unix, 0))
}

// recent drops failures older than the lock window; the caller holds mu.
func (a *Auth) recent(ip string) []time.Time {
	cut := a.now().Add(-lockWindow)
	kept := a.failures[ip][:0]
	for _, t := range a.failures[ip] {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(a.failures, ip)
		return nil
	}
	a.failures[ip] = kept
	return kept
}

// reserve records an attempt as a failure up front, or refuses once the window is full; a
// successful login then clears the address's failures.
func (a *Auth) reserve(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.recent(ip)
	if len(r) >= maxFailures {
		return false
	}
	a.failures[ip] = append(r, a.now())
	return true
}

// clientIP trusts X-Forwarded-For only from a proxy on the same host, and then only its last
// hop: that is the one the proxy appended, while earlier hops come from the client.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			hops := strings.Split(xff, ",")
			return strings.TrimSpace(hops[len(hops)-1])
		}
	}
	return host
}

// localPath keeps redirects on this site: a path, never "//host" or "/\host", which
// browsers treat as another origin. Browsers drop tabs and newlines from URLs and read a
// backslash as a slash, so any of those, or another control byte, rejects the path.
func localPath(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") {
		return "/"
	}
	for i := 0; i < len(p); i++ {
		if c := p[i]; c < 0x20 || c == 0x7f || c == '\\' {
			return "/"
		}
	}
	return p
}

func secure(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}
