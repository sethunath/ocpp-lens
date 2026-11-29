package source

import (
	"context"
	"strings"
	"testing"
)

func TestOpenFiles(t *testing.T) {
	src, info, err := Open(context.Background(), "../../testdata/samples", nil)
	if err != nil || info.Kind != "files" {
		t.Fatalf("kind %q err %v", info.Kind, err)
	}
	defer info.Close()
	if st, _ := src.Stations(context.Background()); len(st) != 5 {
		t.Fatalf("stations %v", st)
	}
}

func TestOpenPicksByScheme(t *testing.T) {
	for spec, kind := range map[string]string{
		"postgres://u:s3cret@127.0.0.1:1/db":                 "postgres",
		"postgresql://u:s3cret@127.0.0.1:1/db":               "postgres",
		"graphql+http://u:s3cret@127.0.0.1:1/v1/graphql":     "graphql",
		"rest+http://u:s3cret@127.0.0.1:1/ocpp?token=s3cret": "rest",
	} {
		_, _, err := Open(context.Background(), spec, nil)
		if err == nil || !strings.HasPrefix(err.Error(), kind+": ") || strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), "127.0.0.1:1/") {
			t.Errorf("%s: err %v", kind, err)
		}
	}
}

func TestOpenUnknownScheme(t *testing.T) {
	_, _, err := Open(context.Background(), "mysql://u:s3cret@h/db", nil)
	if err == nil || !strings.Contains(err.Error(), `"mysql"`) || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("err %v", err)
	}
}

func TestParseHeaders(t *testing.T) {
	h, err := ParseHeaders("x-hasura-admin-secret: abc\n\nX-Hasura-Role:  ocpp_lens \n")
	if err != nil || h.Get("X-Hasura-Admin-Secret") != "abc" || h.Get("X-Hasura-Role") != "ocpp_lens" {
		t.Fatalf("%v %v", h, err)
	}
	if _, err := ParseHeaders("no colon here s3cret"); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("err %v", err)
	}
}
