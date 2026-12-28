package jam

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aethons-tools/cove/internal/tracker"
)

var _ UnitOutbox = (*PgUnitStore)(nil)

// outboxWhere lists the outbox rows where says, in id order.
func (s *PgUnitStore) outboxWhere(where string, args ...any) ([]OutboxRow, error) {
	rows, err := s.pool.Query(context.Background(), `SELECT id, unit_id, seq, connection, op, attempts, clock_from, held, next_at, done_at, failed_at, error
		FROM unit_outbox WHERE `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OutboxRow
	for rows.Next() {
		var r OutboxRow
		var op []byte
		var done, failed *time.Time
		if err := rows.Scan(&r.ID, &r.Unit, &r.Seq, &r.Connection, &op, &r.Attempts, &r.ClockFrom, &r.Held, &r.NextAt, &done, &failed, &r.Error); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(op, &r.Op); err != nil {
			return nil, err
		}
		r.ClockFrom, r.NextAt, r.DoneAt, r.FailedAt = r.ClockFrom.UTC(), r.NextAt.UTC(), utcOf(done), utcOf(failed)
		out = append(out, r)
	}
	return out, rows.Err()
}

// OutboxOpen implements UnitOutbox.
func (s *PgUnitStore) OutboxOpen(connection string) []OutboxRow {
	out, err := s.outboxWhere(`connection = $1 AND done_at IS NULL AND failed_at IS NULL`, connection)
	if err != nil {
		s.log.Error("pgstore: units: outbox failed", "connection", connection, "err", err)
		return nil
	}
	return out
}

// UpdateOutboxRow implements UnitOutbox. A row already done or failed,
// such as one its unit's cutover dropped while an adapter held a copy,
// stays as it is.
func (s *PgUnitStore) UpdateOutboxRow(ctx context.Context, row OutboxRow) error {
	var found bool
	err := s.pool.QueryRow(ctx, `WITH u AS (
			UPDATE unit_outbox SET attempts = $2, clock_from = $3, held = $4, next_at = $5, done_at = $6, failed_at = $7, error = $8
			WHERE id = $1 AND done_at IS NULL AND failed_at IS NULL)
		SELECT EXISTS (SELECT 1 FROM unit_outbox WHERE id = $1)`,
		row.ID, row.Attempts, row.ClockFrom, row.Held, row.NextAt, nullTime(row.DoneAt), nullTime(row.FailedAt), row.Error).Scan(&found)
	if err != nil {
		return fmt.Errorf("pgstore: outbox row %d: %w", row.ID, err)
	}
	if !found {
		return fmt.Errorf("outbox row %d: %w", row.ID, ErrNotFound)
	}
	return nil
}

// OutboxCounts implements UnitOutbox.
func (s *PgUnitStore) OutboxCounts(connection string) OutboxCounts {
	var c OutboxCounts
	err := s.pool.QueryRow(context.Background(), `SELECT
		count(*) FILTER (WHERE done_at IS NULL AND failed_at IS NULL AND NOT held),
		count(*) FILTER (WHERE done_at IS NULL AND failed_at IS NULL AND held),
		count(*) FILTER (WHERE done_at IS NULL AND failed_at IS NOT NULL)
		FROM unit_outbox WHERE connection = $1`, connection).Scan(&c.Pending, &c.Held, &c.Failed)
	if err != nil {
		s.log.Error("pgstore: units: outbox counts failed", "connection", connection, "err", err)
	}
	return c
}

// PgAdapterCursors keeps each connection's import cursors in
// adapter_cursors (tracker-adapters.md#import): the cursor's own time as
// scope "", and each scope's (tracker.Cursor.Scopes) under its scope.
type PgAdapterCursors struct{ pool *pgxpool.Pool }

// NewPgAdapterCursors returns the cursors on pool (migrated:
// NewPostgresStore).
func NewPgAdapterCursors(pool *pgxpool.Pool) *PgAdapterCursors { return &PgAdapterCursors{pool: pool} }

// Cursor is connection's cursor; the zero Cursor when it has none.
func (c *PgAdapterCursors) Cursor(ctx context.Context, connection string) (tracker.Cursor, error) {
	rows, err := c.pool.Query(ctx, `SELECT scope, cursor FROM adapter_cursors WHERE connection = $1`, connection)
	if err != nil {
		return tracker.Cursor{}, fmt.Errorf("pgstore: adapter cursor: %w", err)
	}
	defer rows.Close()
	var out tracker.Cursor
	for rows.Next() {
		var scope string
		var at time.Time
		if err := rows.Scan(&scope, &at); err != nil {
			return tracker.Cursor{}, fmt.Errorf("pgstore: adapter cursor: %w", err)
		}
		if scope == "" {
			out.Updated = at.UTC()
			continue
		}
		if out.Scopes == nil {
			out.Scopes = map[string]time.Time{}
		}
		out.Scopes[scope] = at.UTC()
	}
	if err := rows.Err(); err != nil {
		return tracker.Cursor{}, fmt.Errorf("pgstore: adapter cursor: %w", err)
	}
	return out, nil
}

// SetCursor saves connection's cursor: its time, and each of its scopes'.
// A scope it doesn't name keeps what it had.
func (c *PgAdapterCursors) SetCursor(ctx context.Context, connection string, cur tracker.Cursor) error {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("pgstore: adapter cursor: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	put := func(scope string, at time.Time) error {
		_, err := tx.Exec(ctx, `INSERT INTO adapter_cursors (connection, scope, cursor) VALUES ($1, $2, $3)
			ON CONFLICT (connection, scope) DO UPDATE SET cursor = EXCLUDED.cursor, updated_at = now()`, connection, scope, at)
		return err
	}
	if err := put("", cur.Updated); err != nil {
		return fmt.Errorf("pgstore: adapter cursor: %w", err)
	}
	for scope, at := range cur.Scopes {
		if scope == "" {
			continue
		}
		if err := put(scope, at); err != nil {
			return fmt.Errorf("pgstore: adapter cursor: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("pgstore: adapter cursor: %w", err)
	}
	return nil
}
