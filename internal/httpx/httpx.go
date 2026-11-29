// Package httpx is the HTTP client the remote readers share: a deadline on every call, extra
// headers for auth, and errors that never repeat the URL or a header value.
package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/sethunath/ocpp-lens/internal/reader"
)

// Timeout bounds every call; a var so tests can shorten it.
var Timeout = 10 * time.Second

// noRedirects never follows a redirect: Go forwards custom headers such as
// x-hasura-admin-secret to whatever host a redirect names.
var noRedirects = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

type Client struct {
	Base   string       // scheme://host[:port][/path], no trailing slash
	Header http.Header  // sent with every request, e.g. x-hasura-admin-secret
	HTTP   *http.Client // nil: a client that never follows redirects
}

// Do sends body (JSON, when not nil) to Base+path and decodes a 2xx JSON answer into out.
func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, rd)
	if err != nil {
		return errors.New("invalid source URL")
	}
	for k, vs := range c.Header {
		req.Header[k] = vs
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.HTTP
	if hc == nil {
		hc = noRedirects
	}
	resp, err := hc.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return reader.ErrTimeout
		}
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // url.Error quotes the whole URL, which may hold credentials
		}
		return fmt.Errorf("request failed: %v", c.scrub(err.Error()))
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return reader.ErrTimeout
		}
		return fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		snippet := strings.TrimSpace(string(b[:min(len(b), 200)]))
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, c.scrub(snippet))
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// scrub removes header values (tokens, secrets) from text a server or the transport produced.
func (c *Client) scrub(s string) string {
	for _, vs := range c.Header {
		for _, v := range vs {
			if len(v) >= 4 {
				s = strings.ReplaceAll(s, v, "***")
			}
		}
	}
	return s
}
