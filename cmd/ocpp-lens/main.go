// Command ocpp-lens serves an OCPP message timeline from saved message files, a CitrineOS
// database, its GraphQL endpoint, or a REST service.
package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/sethunath/ocpp-lens/internal/analysis"
	"github.com/sethunath/ocpp-lens/internal/auth"
	"github.com/sethunath/ocpp-lens/internal/fields"
	"github.com/sethunath/ocpp-lens/internal/mask"
	"github.com/sethunath/ocpp-lens/internal/server"
	"github.com/sethunath/ocpp-lens/internal/source"
	"github.com/sethunath/ocpp-lens/web"
)

const usage = `Where to read messages from (one of):
  --data DIR                  a directory of .jsonl files
  --source postgres://…       a CitrineOS database
  --source graphql+https://…/v1/graphql   CitrineOS's Hasura endpoint
  --source rest+https://…     a service implementing docs/rest-contract.md
DATABASE_URL (or OCPP_LENS_SOURCE) may replace --source; prefer it when the value holds a password.
OCPP_LENS_HEADERS adds HTTP headers, one "Name: value" per line.

Login (required): ADMIN_USER and ADMIN_PASSWORD_HASH; make the hash with
  echo -n 'password' | ocpp-lens hash-password
MASK_IDTAGS=true shows idTags as a stable hash. LISTEN_ADDR sets the default --addr.`

func main() {
	if len(os.Args) > 1 && os.Args[1] == "hash-password" {
		if err := hashPassword(os.Stdin, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	data := flag.String("data", "", "directory of .jsonl message files")
	src := flag.String("source", "", "message source; see below")
	defAddr := os.Getenv("LISTEN_ADDR")
	if defAddr == "" {
		defAddr = "127.0.0.1:8080"
	}
	addr := flag.String("addr", defAddr, "listen address (default from LISTEN_ADDR)")
	fieldsPath := flag.String("fields", "", "JSON file of default fields per message type (optional)")
	rulesPath := flag.String("rules", "", "JSON file overriding anomaly rule thresholds (optional)")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage of %s:\n", os.Args[0])
		flag.PrintDefaults()
		fmt.Fprintln(flag.CommandLine.Output(), "\n"+usage)
	}
	flag.Parse()
	spec, err := sourceSpec(*data, *src, os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		flag.Usage()
		os.Exit(2)
	}
	if err := run(spec, *addr, *fieldsPath, *rulesPath); err != nil {
		log.Fatal(err)
	}
}

func run(spec, addr, fieldsPath, rulesPath string) error {
	login, err := auth.New(os.Getenv("ADMIN_USER"), os.Getenv("ADMIN_PASSWORD_HASH"), time.Now)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprintln(os.Stderr, "Make a hash with: echo -n 'password' | ocpp-lens hash-password")
		os.Exit(2)
	}
	defaults := fields.BuiltIn()
	if fieldsPath != "" {
		d, warns, err := fields.Load(fieldsPath)
		if err != nil {
			return fmt.Errorf("load fields: %w", err)
		}
		for _, w := range warns {
			log.Print(w)
		}
		defaults = d
	}
	th := analysis.DefaultThresholds()
	var ruleWarns []string
	if rulesPath != "" {
		t, warns, err := analysis.LoadThresholds(rulesPath)
		if err != nil {
			return fmt.Errorf("load rules: %w", err)
		}
		th, ruleWarns = t, warns
	}
	header, err := source.ParseHeaders(os.Getenv("OCPP_LENS_HEADERS"))
	if err != nil {
		return err
	}
	masked, err := maskEnabled(os.Getenv("MASK_IDTAGS"))
	if err != nil {
		return err
	}
	ctx := context.Background()
	src, info, err := source.Open(ctx, spec, header)
	if err != nil {
		return err
	}
	if masked {
		// Derived from the password hash: stable across restarts with nothing more to
		// configure, and a new password changes every tag.
		k := sha256.Sum256([]byte("ocpp-lens mask\x00" + os.Getenv("ADMIN_PASSWORD_HASH")))
		src = mask.Wrap(src, k[:])
	}
	defer info.Close()
	stations, err := src.Stations(ctx)
	if err != nil {
		return err
	}
	log.Printf("reading %s: %d chargers", info.Kind, len(stations))
	info.Warnings = append(info.Warnings, ruleWarns...)
	if len(info.Warnings) > 0 {
		log.Printf("warning: %s", strings.Join(info.Warnings, "\nwarning: "))
	}
	ui, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		return fmt.Errorf("embedded ui: %w", err)
	}
	log.Printf("listening on http://%s", addr)
	h := login.Wrap(server.New(src, ui, defaults, th, server.Status{Source: info.Kind, Warnings: info.Warnings, Masked: masked, Live: info.Kind != "files"}))
	if err := http.ListenAndServe(addr, h); err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}

// hashPassword prints the bcrypt hash of the first line of in, for ADMIN_PASSWORD_HASH.
func hashPassword(in io.Reader, out io.Writer) error {
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && err != io.EOF {
		return fmt.Errorf("read password: %w", err)
	}
	pw := strings.TrimRight(line, "\r\n")
	if pw == "" {
		return fmt.Errorf("empty password on stdin")
	}
	h, err := auth.HashPassword(pw)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, h)
	return err
}

// maskEnabled reads MASK_IDTAGS; a typo must not silently leave idTags showing.
func maskEnabled(v string) (bool, error) {
	switch strings.ToLower(v) {
	case "true", "1":
		return true, nil
	case "", "false", "0":
		return false, nil
	}
	return false, fmt.Errorf("MASK_IDTAGS must be true or false, not %q", v)
}

// sourceSpec picks where to read from: a flag beats the environment. The source URL is never
// logged, as it usually holds a password.
func sourceSpec(dataFlag, sourceFlag string, getenv func(string) string) (string, error) {
	switch {
	case dataFlag != "" && sourceFlag != "":
		return "", errors.New("use --data or --source, not both")
	case dataFlag != "":
		return dataFlag, nil
	case sourceFlag != "":
		return sourceFlag, nil
	}
	db, legacy := getenv("DATABASE_URL"), getenv("OCPP_LENS_SOURCE")
	switch {
	case db != "" && legacy != "" && db != legacy:
		return "", errors.New("DATABASE_URL and OCPP_LENS_SOURCE differ; set one")
	}
	// Anything without a scheme would be read as a directory, and the error would print it,
	// password included.
	for _, v := range [][2]string{{"DATABASE_URL", db}, {"OCPP_LENS_SOURCE", legacy}} {
		if v[1] != "" {
			if !strings.Contains(v[1], "://") {
				return "", fmt.Errorf("%s must be a URL such as postgres://user:password@host/db", v[0])
			}
			return v[1], nil
		}
	}
	return "", errors.New("--data, --source or DATABASE_URL is required")
}
