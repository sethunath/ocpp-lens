package main

import "testing"

func TestMaskEnabled(t *testing.T) {
	for v, want := range map[string]bool{"": false, "false": false, "0": false, "true": true, "TRUE": true, "1": true} {
		if got, err := maskEnabled(v); err != nil || got != want {
			t.Errorf("%q: %v %v", v, got, err)
		}
	}
	if _, err := maskEnabled("yes"); err == nil {
		t.Error("yes accepted")
	}
}

func TestDatabaseURLEnv(t *testing.T) {
	env := func(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }
	cases := []struct {
		data, source string
		env          map[string]string
		want, err    string
	}{
		{env: map[string]string{"DATABASE_URL": "postgres://a"}, want: "postgres://a"},
		{env: map[string]string{"OCPP_LENS_SOURCE": "postgres://b"}, want: "postgres://b"},
		{env: map[string]string{"DATABASE_URL": "postgres://a", "OCPP_LENS_SOURCE": "postgres://a"}, want: "postgres://a"},
		{source: "postgres://flag", env: map[string]string{"DATABASE_URL": "postgres://a"}, want: "postgres://flag"},
		{data: "dir", env: map[string]string{"DATABASE_URL": "postgres://a"}, want: "dir"},
		{env: map[string]string{"DATABASE_URL": "postgres://a", "OCPP_LENS_SOURCE": "postgres://b"}, err: "DATABASE_URL and OCPP_LENS_SOURCE differ; set one"},
		{data: "dir", source: "postgres://flag", err: "use --data or --source, not both"},
		{err: "--data, --source or DATABASE_URL is required"},
		{env: map[string]string{"DATABASE_URL": "host=db password=s3cret"}, err: "DATABASE_URL must be a URL such as postgres://user:password@host/db"},
		{env: map[string]string{"OCPP_LENS_SOURCE": "postgres:/typo"}, err: "OCPP_LENS_SOURCE must be a URL such as postgres://user:password@host/db"},
	}
	for _, c := range cases {
		got, err := sourceSpec(c.data, c.source, env(c.env))
		if c.err != "" {
			if err == nil || err.Error() != c.err {
				t.Errorf("%+v: err %v, want %q", c, err, c.err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%+v: %q %v", c, got, err)
		}
	}
}
