// Package reader turns message sources into ocpp.Message slices.
package reader

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/sethunath/ocpp-lens/internal/ocpp"
)

// Station is one charger. First, Last and Count are only filled where they are cheap (files).
type Station struct {
	ID    string     `json:"id"`
	First *time.Time `json:"first,omitempty"`
	Last  *time.Time `json:"last,omitempty"`
	Count *int       `json:"count,omitempty"`
}

type LoadError struct {
	File string
	Line int
	Err  error
}

func (e LoadError) Error() string { return fmt.Sprintf("%s:%d: %v", e.File, e.Line, e.Err) }

// FileReader holds every message from a directory of .jsonl files in memory, per station,
// sorted by (ReceivedAt, Kind, Seq) so a CALL precedes a reply logged at the same instant.
type FileReader struct {
	byStation map[string][]ocpp.Message
}

const maxLineBytes = 10 << 20

func LoadDir(dir string) (*FileReader, []LoadError, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if err != nil {
		return nil, nil, fmt.Errorf("list %s: %w", dir, err)
	}
	if _, err := os.Stat(dir); err != nil {
		return nil, nil, fmt.Errorf("read data dir: %w", err)
	}
	r := &FileReader{byStation: map[string][]ocpp.Message{}}
	var loadErrs []LoadError
	for _, p := range paths {
		errs, err := r.loadFile(p)
		if err != nil {
			return nil, nil, err
		}
		loadErrs = append(loadErrs, errs...)
	}
	for _, msgs := range r.byStation {
		SortMessages(msgs)
	}
	return r, loadErrs, nil
}

func (r *FileReader) loadFile(path string) ([]LoadError, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()
	name := filepath.Base(path)
	var errs []LoadError
	br := bufio.NewReaderSize(f, 64<<10)
	for n := 1; ; n++ {
		b, tooLong, readErr := readLine(br)
		if readErr != nil && readErr != io.EOF {
			return nil, fmt.Errorf("read %s: %w", path, readErr)
		}
		switch {
		case tooLong:
			errs = append(errs, LoadError{File: name, Line: n, Err: fmt.Errorf("line too long (over %d bytes)", maxLineBytes)})
		case len(b) > 0:
			m, err := parseLine(b)
			if err != nil {
				errs = append(errs, LoadError{File: name, Line: n, Err: err})
				break
			}
			if m.Seq == 0 {
				m.Seq = int64(n)
			}
			r.byStation[m.Station] = append(r.byStation[m.Station], m)
		}
		if readErr == io.EOF {
			break
		}
	}
	return errs, nil
}

func parseLine(b []byte) (ocpp.Message, error) {
	r, err := ParseRowJSON(b)
	if err != nil {
		return ocpp.Message{}, err
	}
	return FromRow(r)
}

func (r *FileReader) Stations(context.Context) ([]Station, error) {
	out := make([]Station, 0, len(r.byStation))
	for id, msgs := range r.byStation {
		first, last, n := msgs[0].ReceivedAt, msgs[len(msgs)-1].ReceivedAt, len(msgs)
		out = append(out, Station{ID: id, First: &first, Last: &last, Count: &n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (r *FileReader) Bounds(_ context.Context, station string) (Bounds, error) {
	msgs := r.byStation[station]
	if len(msgs) == 0 {
		return Bounds{}, nil
	}
	return Bounds{Oldest: msgs[0].ReceivedAt, Newest: msgs[len(msgs)-1].ReceivedAt}, nil
}

// window returns the station's messages with from <= ReceivedAt < to.
func (r *FileReader) window(station string, from, to time.Time) []ocpp.Message {
	msgs := r.byStation[station]
	lo := sort.Search(len(msgs), func(i int) bool { return !msgs[i].ReceivedAt.Before(from) })
	hi := sort.Search(len(msgs), func(i int) bool { return !msgs[i].ReceivedAt.Before(to) })
	if lo >= hi {
		return nil
	}
	return msgs[lo:hi]
}

func (r *FileReader) Messages(_ context.Context, q Query) ([]ocpp.Message, error) {
	msgs := r.window(q.Station, q.From, q.To)
	if len(q.Actions) > 0 {
		want := map[string]bool{}
		for _, a := range q.Actions {
			want[a] = true
		}
		ids := map[string]bool{}
		for _, m := range msgs {
			if m.Kind == ocpp.KindCall && want[m.Action] {
				ids[m.MessageID] = true
			}
		}
		kept := []ocpp.Message{}
		for _, m := range msgs {
			if ids[m.MessageID] && (m.Kind != ocpp.KindCall || want[m.Action]) {
				kept = append(kept, m)
			}
		}
		msgs = kept
	}
	if len(msgs) > q.Limit {
		return nil, ErrTooMany
	}
	return msgs, nil
}

func (r *FileReader) ActionCounts(_ context.Context, station string, from, to time.Time) (map[string]int, error) {
	counts := map[string]int{}
	for _, m := range r.window(station, from, to) {
		if m.Kind == ocpp.KindCall {
			counts[m.Action]++
		}
	}
	return counts, nil
}

// readLine returns one line without its newline. A line longer than maxLineBytes is
// drained and reported as tooLong, so one bad line never stops the rest of the file.
func readLine(br *bufio.Reader) (line []byte, tooLong bool, err error) {
	for {
		chunk, err := br.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(chunk) > maxLineBytes {
				tooLong, line = true, nil
			} else {
				line = append(line, chunk...)
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		return bytes.TrimRight(line, "\r\n"), tooLong, err
	}
}
