package httpx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRedirectDoesNotCarryHeaders(t *testing.T) {
	leaked := ""
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("X-Hasura-Admin-Secret")
		w.Write([]byte(`{}`))
	}))
	defer other.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	defer first.Close()
	c := &Client{Base: first.URL, Header: http.Header{"X-Hasura-Admin-Secret": {"sup3rsecret"}}}
	var out any
	err := c.Do(context.Background(), "POST", "/v1/graphql", map[string]string{"query": "{}"}, &out)
	if leaked != "" || err == nil {
		t.Fatalf("leaked %q err %v", leaked, err)
	}
}
