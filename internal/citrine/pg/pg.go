// Package pg reads a CitrineOS OCPPMessages table straight from Postgres. Every query runs in
// a READ ONLY transaction with a statement timeout, on a pool of at most two connections.
package pg

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sethunath/ocpp-lens/internal/citrine"
	"github.com/sethunath/ocpp-lens/internal/ocpp"
	"github.com/sethunath/ocpp-lens/internal/reader"
)

const defaultTimeout = 10 * time.Second

// Test hooks: a shorter timeout, and a statement run inside every transaction.
var (
	queryTimeout = defaultTimeout
	testSleep    string
	// testCountsSleep runs just before the counts query of a Snapshot.
	testCountsSleep string
)

// IndexHint is the index ocpp-lens asks for when none fits its queries.
const IndexHint = `CREATE INDEX CONCURRENTLY ocpp_lens_station_time ON "OCPPMessages" ("stationId", "timestamp");`

type Source struct {
	pool          *pgxpool.Pool
	schema        citrine.Schema
	stationsTable bool
	// SQL fragments chosen once from the schema.
	id, frame, ts, tsParam, isCallSQL string
}

// Open connects, checks the table and returns warnings to show the user. Errors never carry
// the URL: pgx's can quote it, with host, user and database.
func Open(ctx context.Context, url string) (*Source, []string, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, nil, errors.New("invalid database URL")
	}
	cfg.MaxConns = 2
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("connect: %w", redact(err))
	}
	s := &Source{pool: pool}
	warns, err := s.init(ctx)
	if err != nil {
		pool.Close()
		return nil, nil, err
	}
	return s, warns, nil
}

func (s *Source) Close() { s.pool.Close() }

func (s *Source) init(ctx context.Context) ([]string, error) {
	var cols []citrine.Column
	var hasStations bool
	var indexes [][]string
	err := s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT column_name, data_type FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = 'OCPPMessages'`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var c citrine.Column
			if err := rows.Scan(&c.Name, &c.Type); err != nil {
				return err
			}
			cols = append(cols, c)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(cols) == 0 {
			return nil
		}
		if err := tx.QueryRow(ctx, `SELECT CASE WHEN to_regclass('"ChargingStations"') IS NULL THEN false
			ELSE has_table_privilege('"ChargingStations"', 'SELECT') END`).Scan(&hasStations); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT array_agg(a.attname::text ORDER BY k.ord)
			FROM pg_index i
			CROSS JOIN LATERAL unnest(i.indkey) WITH ORDINALITY AS k(attnum, ord)
			JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum
			WHERE i.indrelid = '"OCPPMessages"'::regclass AND k.ord <= 2
			GROUP BY i.indexrelid`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var key []string
			if err := rows.Scan(&key); err != nil {
				return err
			}
			indexes = append(indexes, key)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("read table layout: %w", err)
	}
	schema, warns, err := citrine.FromColumns(cols)
	if err != nil {
		return nil, err
	}
	if !indexFits(indexes) {
		warns = append(warns, `No index on "OCPPMessages" fits a one-charger time-range query, so reads scan the table. Ask a DBA to run: `+IndexHint)
	}
	s.schema, s.stationsTable = schema, hasStations
	s.id, s.frame, s.ts, s.tsParam = "NULL::bigint", `"`+schema.FrameColumn+`"::text`, `"timestamp"`, "$%d::timestamptz"
	if schema.HasID {
		s.id = "id::bigint"
	}
	// A text frame is matched by pattern, never cast: one row that is not JSON would make
	// a ::jsonb cast fail the whole query.
	s.isCallSQL = `"` + schema.FrameColumn + `" ~ '^\s*\[\s*2\s*,'`
	for _, c := range cols {
		if c.Name == schema.FrameColumn && c.Type == "jsonb" {
			s.isCallSQL = `"` + schema.FrameColumn + `"->>0 = '2'`
		}
	}
	if !schema.TimestampTZ {
		// Convert the parameter, not the column, so an index on "timestamp" still applies.
		s.ts, s.tsParam = `("timestamp" AT TIME ZONE 'UTC')`, "($%d::timestamptz AT TIME ZONE 'UTC')"
	}
	return warns, nil
}

func indexFits(indexes [][]string) bool {
	for _, k := range indexes {
		if len(k) == 2 && k[0] == "stationId" && (k[1] == "timestamp" || k[1] == "correlationId") {
			return true
		}
	}
	return false
}

// tx runs fn in a READ ONLY transaction under the statement timeout, and always rolls back.
func (s *Source) tx(ctx context.Context, fn func(pgx.Tx) error) error {
	return s.txN(ctx, 1, fn)
}

// txN is tx for a transaction of n statements, each under the statement timeout.
func (s *Source) txN(ctx context.Context, n int, fn func(pgx.Tx) error) error {
	// The context outlives the statement timeouts, so Postgres cancels first and says so.
	ctx, cancel := context.WithTimeout(ctx, time.Duration(n)*queryTimeout+2*time.Second)
	defer cancel()
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return classify(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }() // read only: nothing to keep, and a failed rollback closes the connection
	if _, err := tx.Exec(ctx, fmt.Sprintf("SET LOCAL statement_timeout = %d", queryTimeout.Milliseconds())); err != nil {
		return classify(err)
	}
	if testSleep != "" {
		if _, err := tx.Exec(ctx, testSleep); err != nil {
			return classify(err)
		}
	}
	return classify(fn(tx))
}

func classify(err error) error {
	var pe *pgconn.PgError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &pe) && pe.Code == "57014", errors.Is(err, context.DeadlineExceeded):
		return reader.ErrTimeout
	}
	return redact(err)
}

// redact keeps what helps (SQLSTATE and the server's message) and drops connection details.
func redact(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe
	}
	var ce *pgconn.ConnectError
	var ne net.Error
	switch {
	case errors.As(err, &ne), errors.As(err, &ce):
		return errors.New("could not connect to the database server")
	}
	return err
}

func (s *Source) p(n int) string { return fmt.Sprintf(s.tsParam, n) }

func (s *Source) Stations(ctx context.Context) ([]reader.Station, error) {
	q := `WITH RECURSIVE s AS (
		SELECT min("stationId") AS id FROM "OCPPMessages"
		UNION ALL
		SELECT (SELECT min("stationId") FROM "OCPPMessages" WHERE "stationId" > s.id) FROM s WHERE s.id IS NOT NULL
	) SELECT id FROM s WHERE id IS NOT NULL`
	if s.stationsTable {
		q = `SELECT id::text FROM "ChargingStations"`
	}
	var out []reader.Station
	err := s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, q)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		for _, id := range ids {
			out = append(out, reader.Station{ID: id})
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("stations: %w", err)
	}
	// Go's byte order, not the database collation, so every source lists chargers alike.
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *Source) Bounds(ctx context.Context, station string) (reader.Bounds, error) {
	var b reader.Bounds
	err := s.tx(ctx, func(tx pgx.Tx) (err error) {
		b, err = s.bounds(ctx, tx, station)
		return err
	})
	if err != nil {
		return b, fmt.Errorf("bounds: %w", err)
	}
	return b, nil
}

func (s *Source) bounds(ctx context.Context, tx pgx.Tx, station string) (reader.Bounds, error) {
	var b reader.Bounds
	var lo, hi *time.Time
	if err := tx.QueryRow(ctx, `SELECT min(`+s.ts+`), max(`+s.ts+`) FROM "OCPPMessages" WHERE "stationId" = $1`, station).Scan(&lo, &hi); err != nil {
		return b, err
	}
	if lo != nil && hi != nil {
		b.Oldest, b.Newest = lo.UTC(), hi.UTC()
	}
	return b, nil
}

func (s *Source) inRange() string {
	return `"stationId" = $1 AND "timestamp" >= ` + s.p(2) + ` AND "timestamp" < ` + s.p(3)
}

func (s *Source) isCall() string { return s.isCallSQL }

func (s *Source) Messages(ctx context.Context, q reader.Query) ([]ocpp.Message, error) {
	var out []ocpp.Message
	err := s.tx(ctx, func(tx pgx.Tx) (err error) {
		out, err = s.messages(ctx, tx, q)
		return err
	})
	if errors.Is(err, reader.ErrTooMany) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("messages: %w", err)
	}
	return out, nil
}

// messages returns reader.ErrTooMany unwrapped when the range holds more than q.Limit rows.
func (s *Source) messages(ctx context.Context, tx pgx.Tx, q reader.Query) ([]ocpp.Message, error) {
	args := []any{q.Station, q.From, q.To, q.Limit + 1}
	where := s.inRange()
	if len(q.Actions) > 0 {
		// A reply is matched to its CALL by correlationId: 1.6–1.8 replies have no action.
		where += ` AND "correlationId" IN (SELECT "correlationId" FROM "OCPPMessages" WHERE ` + s.inRange() +
			` AND action = ANY($5) AND ` + s.isCall() + `)`
		args = append(args, q.Actions)
	}
	sql := `SELECT ` + s.id + `, "stationId", origin, protocol, ` + s.frame + `, ` + s.ts +
		` FROM "OCPPMessages" WHERE ` + where + ` ORDER BY "timestamp"` + map[bool]string{true: ", id"}[s.schema.HasID] + ` LIMIT $4`
	var out []ocpp.Message
	skipped := 0
	err := func() error {
		rows, err := tx.Query(ctx, sql, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r reader.Row
			var frame *string
			var station, origin, protocol *string
			var ts *time.Time
			if err := rows.Scan(&r.ID, &station, &origin, &protocol, &frame, &ts); err != nil {
				return err
			}
			if frame == nil || ts == nil || station == nil || origin == nil || protocol == nil {
				skipped++
				continue
			}
			r.StationID, r.Origin, r.Protocol, r.Message, r.Timestamp = *station, *origin, *protocol, []byte(*frame), *ts
			m, err := reader.FromRow(r)
			if err != nil {
				skipped++
				continue
			}
			out = append(out, m)
		}
		return rows.Err()
	}()
	if err != nil {
		return nil, err
	}
	if skipped > 0 {
		log.Printf("%s: skipped %d rows that are not readable OCPP 1.6 messages", q.Station, skipped)
	}
	if len(out)+skipped > q.Limit {
		return nil, reader.ErrTooMany
	}
	reader.SortMessages(out)
	return out, nil
}

func (s *Source) ActionCounts(ctx context.Context, station string, from, to time.Time) (map[string]int, error) {
	var counts map[string]int
	err := s.tx(ctx, func(tx pgx.Tx) (err error) {
		counts, err = s.actionCounts(ctx, tx, station, from, to)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("action counts: %w", err)
	}
	return counts, nil
}

func (s *Source) actionCounts(ctx context.Context, tx pgx.Tx, station string, from, to time.Time) (map[string]int, error) {
	counts := map[string]int{}
	err := func() error {
		rows, err := tx.Query(ctx, `SELECT coalesce(action, ''), count(*) FROM "OCPPMessages" WHERE `+s.inRange()+
			` AND protocol = 'ocpp1.6' AND `+s.isCall()+` GROUP BY 1`, station, from, to)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a string
			var n int
			if err := rows.Scan(&a, &n); err != nil {
				return err
			}
			counts[a] = n
		}
		return rows.Err()
	}()
	if err != nil {
		return nil, err
	}
	return counts, nil
}

// Snapshot reads bounds, messages and counts in one transaction: three statements and one
// BEGIN/SET/ROLLBACK instead of three of each. Counts run last, so when they time out (a busy
// week, read cold) the messages are already in hand and are still returned.
func (s *Source) Snapshot(ctx context.Context, station string, actions []string, limit int,
	window func(reader.Bounds) (time.Time, time.Time, error)) (reader.Snapshot, error) {
	var snap reader.Snapshot
	var winErr, msgErr error
	err := s.txN(ctx, 3, func(tx pgx.Tx) error {
		b, err := s.bounds(ctx, tx, station)
		if err != nil {
			return fmt.Errorf("bounds: %w", err)
		}
		snap.Bounds = b
		if snap.From, snap.To, winErr = window(b); winErr != nil {
			return nil
		}
		snap.Messages, msgErr = s.messages(ctx, tx, reader.Query{Station: station, From: snap.From, To: snap.To, Actions: actions, Limit: limit})
		if msgErr != nil && !errors.Is(msgErr, reader.ErrTooMany) {
			return fmt.Errorf("messages: %w", msgErr)
		}
		if testCountsSleep != "" {
			if _, err := tx.Exec(ctx, testCountsSleep); err != nil {
				snap.CountsErr = fmt.Errorf("action counts: %w", classify(err))
				return nil
			}
		}
		if snap.Counts, err = s.actionCounts(ctx, tx, station, snap.From, snap.To); err != nil {
			snap.Counts, snap.CountsErr = nil, fmt.Errorf("action counts: %w", classify(err))
		}
		return nil
	})
	switch {
	case err != nil:
		return reader.Snapshot{}, err
	case winErr != nil:
		return snap, winErr
	}
	return snap, msgErr
}

var (
	_ reader.Source      = (*Source)(nil)
	_ reader.Snapshotter = (*Source)(nil)
)
