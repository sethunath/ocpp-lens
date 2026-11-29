package reader

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/sethunath/ocpp-lens/internal/ocpp"
)

// Query selects one station's messages with From <= ReceivedAt < To.
type Query struct {
	Station  string
	From, To time.Time
	// Actions, when set, keeps CALLs with these actions plus every reply to them. Replies
	// are matched by message id because CitrineOS 1.6–1.8 logs them without an action.
	Actions []string
	// Limit is the most messages a source returns; more matching messages give ErrTooMany.
	Limit int
}

// Bounds is the time of a station's oldest and newest message; zero when it has none.
type Bounds struct{ Oldest, Newest time.Time }

var (
	ErrTooMany = errors.New("too many messages")
	ErrTimeout = errors.New("query timed out")
)

// Source is a store of OCPP messages: files, a CitrineOS database or a remote API.
type Source interface {
	Stations(ctx context.Context) ([]Station, error)
	Bounds(ctx context.Context, station string) (Bounds, error)
	// Messages returns the matching messages in SortMessages order.
	Messages(ctx context.Context, q Query) ([]ocpp.Message, error)
	// ActionCounts counts CALLs per action in [from, to).
	ActionCounts(ctx context.Context, station string, from, to time.Time) (map[string]int, error)
}

// SortMessages orders by (ReceivedAt, Kind, Seq), so a CALL precedes a reply logged at the
// same instant.
func SortMessages(msgs []ocpp.Message) {
	sort.SliceStable(msgs, func(i, j int) bool {
		a, b := msgs[i], msgs[j]
		if !a.ReceivedAt.Equal(b.ReceivedAt) {
			return a.ReceivedAt.Before(b.ReceivedAt)
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Seq < b.Seq
	})
}

// Snapshot is everything one timeline request needs from a source.
type Snapshot struct {
	Bounds    Bounds
	From, To  time.Time
	Messages  []ocpp.Message // nil when the read failed with ErrTooMany
	Counts    map[string]int // nil when CountsErr is set
	CountsErr error
}

// Snapshotter is optional: a source that has it answers a timeline request in one
// transaction instead of three. window turns the bounds into the time range to read; its
// error is returned unchanged.
type Snapshotter interface {
	Snapshot(ctx context.Context, station string, actions []string, limit int,
		window func(Bounds) (from, to time.Time, err error)) (Snapshot, error)
}
