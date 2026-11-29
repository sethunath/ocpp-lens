// Command anonymize scrubs idTags, serial numbers and DataTransfer data from a .jsonl
// message file read on stdin and writes the result to stdout.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"

	"github.com/sethunath/ocpp-lens/internal/anonymize"
)

func main() {
	salt := flag.String("salt", "", "secret salt for idTag hashes (required)")
	station := flag.String("station", "", "replace stationId with this name")
	flag.Parse()
	if *salt == "" {
		fmt.Fprintln(os.Stderr, "--salt is required")
		os.Exit(2)
	}
	if err := run(anonymize.Scrubber{Salt: *salt, Station: *station}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(s anonymize.Scrubber) error {
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64<<10), 10<<20)
	w := bufio.NewWriter(os.Stdout)
	n := 0
	for sc.Scan() {
		n++
		if len(sc.Bytes()) == 0 {
			continue
		}
		out, err := s.Line(sc.Bytes())
		if err != nil {
			return fmt.Errorf("line %d: %w", n, err)
		}
		w.Write(out)
		w.WriteByte('\n')
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("read stdin: %w", err)
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("write stdout: %w", err)
	}
	return nil
}
