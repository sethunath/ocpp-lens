// Package source opens the reader a --source value names. A new backend is one package and
// one case here.
package source

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/sethunath/ocpp-lens/internal/citrine/hasura"
	"github.com/sethunath/ocpp-lens/internal/citrine/pg"
	"github.com/sethunath/ocpp-lens/internal/reader"
	"github.com/sethunath/ocpp-lens/internal/rest"
)

type Info struct {
	Kind     string   // files, postgres, graphql or rest
	Warnings []string // shown in the UI banner
	Close    func()
}

// Open picks the backend from spec's scheme; anything without one is a directory of .jsonl
// files. Errors start with the kind and never repeat spec, which can hold a password.
func Open(ctx context.Context, spec string, header http.Header) (reader.Source, Info, error) {
	scheme, _, hasScheme := strings.Cut(spec, "://")
	noop := func() {}
	switch {
	case !hasScheme:
		r, errs, err := reader.LoadDir(spec)
		if err != nil {
			return nil, Info{}, fmt.Errorf("files: %w", err)
		}
		for _, e := range errs {
			log.Printf("skipped %v", e)
		}
		return r, Info{Kind: "files", Close: noop}, nil
	case scheme == "postgres" || scheme == "postgresql":
		s, warns, err := pg.Open(ctx, spec)
		if err != nil {
			return nil, Info{}, fmt.Errorf("postgres: %w", err)
		}
		return s, Info{Kind: "postgres", Warnings: warns, Close: s.Close}, nil
	case scheme == "graphql+http" || scheme == "graphql+https":
		s, warns, err := hasura.Open(ctx, strings.TrimPrefix(spec, "graphql+"), header)
		if err != nil {
			return nil, Info{}, fmt.Errorf("graphql: %w", err)
		}
		return s, Info{Kind: "graphql", Warnings: warns, Close: noop}, nil
	case scheme == "rest+http" || scheme == "rest+https":
		s, err := rest.Open(ctx, strings.TrimPrefix(spec, "rest+"), header)
		if err != nil {
			return nil, Info{}, fmt.Errorf("rest: %w", err)
		}
		return s, Info{Kind: "rest", Close: noop}, nil
	}
	return nil, Info{}, fmt.Errorf("unknown source scheme %q; use a directory, postgres://, graphql+https:// or rest+https://", scheme)
}

// ParseHeaders reads OCPP_LENS_HEADERS: one "Name: value" per line, blank lines ignored.
func ParseHeaders(env string) (http.Header, error) {
	h := http.Header{}
	for i, line := range strings.Split(env, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("OCPP_LENS_HEADERS line %d is not \"Name: value\"", i+1)
		}
		h.Add(strings.TrimSpace(name), strings.TrimSpace(value))
	}
	return h, nil
}
