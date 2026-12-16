package intercompg

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
)

// nextShort is a statement, for a WITH, that takes kind's next short id
// number from short_id_seq as column n (migrations/0009_short_ids.sql). The
// insert that uses it commits the number with its row.
func nextShort(k ident.Kind) string {
	return `INSERT INTO short_id_seq AS q (kind, next) VALUES ('` + string(k) + `', 2)
		ON CONFLICT (kind) DO UPDATE SET next = q.next + 1 RETURNING q.next - 1 AS n`
}

// shortTable is the table that numbers kind k: blobs or boards.
func shortTable(k ident.Kind) (string, bool) {
	switch k {
	case ident.Blob:
		return "blobs", true
	case ident.Board:
		return "boards", true
	}
	return "", false
}

func (s *Store) ResolveID(ctx context.Context, str string) (ident.ID, error) {
	k, n, err := ident.ParseShort(str)
	if err != nil {
		return "", fmt.Errorf("%w: %v", intercom.ErrNoShortID, err)
	}
	table, ok := shortTable(k)
	if !ok {
		return "", fmt.Errorf("%w: %q", intercom.ErrNoShortID, str)
	}
	var id string
	if err := s.pool.QueryRow(ctx, `SELECT id FROM `+table+` WHERE short_id = $1`, int64(n)).Scan(&id); err != nil {
		return "", shortErr(err, str)
	}
	return ident.ID(id), nil
}

func (s *Store) ShortID(ctx context.Context, id ident.ID) (string, error) {
	table, ok := shortTable(id.Kind())
	if !ok {
		return "", fmt.Errorf("%w: %q", intercom.ErrNoShortID, id)
	}
	var n int64
	if err := s.pool.QueryRow(ctx, `SELECT short_id FROM `+table+` WHERE id = $1`, id).Scan(&n); err != nil {
		return "", shortErr(err, string(id))
	}
	return ident.FormatShort(id.Kind(), uint64(n)), nil
}

// shortErr is ErrNoShortID for a lookup of s that found no row.
func shortErr(err error, s string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: %q", intercom.ErrNoShortID, s)
	}
	return fmt.Errorf("intercompg: short id: %w", err)
}
