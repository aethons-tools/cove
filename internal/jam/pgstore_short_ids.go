package jam

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/aethons-tools/cove/internal/ident"
)

// nextShortSQL is a statement, for a WITH, that takes kind's next short id
// number from short_id_seq as column n. With from, it takes one for each row
// of from (none or one); otherwise one.
func nextShortSQL(kind, from string) string {
	src := "VALUES (" + kind + ", 2)"
	if from != "" {
		src = "SELECT " + kind + ", 2 FROM " + from
	}
	return `INSERT INTO short_id_seq AS q (kind, next) ` + src + `
		ON CONFLICT (kind) DO UPDATE SET next = q.next + 1 RETURNING q.next - 1 AS n`
}

func (s *PostgresStore) ResolveID(ctx context.Context, str string) (ident.ID, error) {
	return resolveID(str,
		func(k ident.Kind, n uint64) (ident.ID, bool, error) {
			q, args := `SELECT id FROM participants WHERE kind = $1 AND short_id = $2`, []any{string(k), int64(n)}
			if k == ident.AppToken {
				q, args = `SELECT id FROM app_tokens WHERE short_id = $1`, []any{int64(n)}
			}
			var id string
			if err := s.pool.QueryRow(ctx, q, args...).Scan(&id); err != nil {
				return "", false, noRows(err)
			}
			return ident.ID(id), true, nil
		},
		func(id ident.ID) (bool, error) {
			var ok bool
			err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM participants WHERE id = $1 AND kind = $2)`, id, string(ident.Session)).Scan(&ok)
			return ok, err
		})
}

func (s *PostgresStore) ShortID(ctx context.Context, id ident.ID) (string, error) {
	q := `SELECT kind, short_id FROM participants WHERE id = $1 AND short_id IS NOT NULL`
	if id.Kind() == ident.AppToken {
		q = `SELECT 'apt', short_id FROM app_tokens WHERE id = $1`
	}
	var k string
	var n int64
	if err := s.pool.QueryRow(ctx, q, id).Scan(&k, &n); err != nil {
		if err = noRows(err); err == nil {
			err = fmt.Errorf("%w: no short id for %q", ErrNotFound, id)
		}
		return "", err
	}
	return ident.FormatShort(ident.Kind(k), uint64(n)), nil
}

func (s *PostgresStore) ShortIDs(ctx context.Context, ids []ident.ID) (map[ident.ID]string, error) {
	out := map[ident.ID]string{}
	if len(ids) == 0 {
		return out, nil
	}
	strs := make([]string, len(ids))
	for i, id := range ids {
		strs[i] = string(id)
	}
	rows, err := s.pool.Query(ctx, `SELECT id, kind, short_id FROM participants WHERE id = ANY($1) AND short_id IS NOT NULL
		UNION ALL SELECT id, 'apt', short_id FROM app_tokens WHERE id = ANY($1)`, strs)
	if err != nil {
		return nil, fmt.Errorf("pgstore: short ids: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, k string
		var n int64
		if err := rows.Scan(&id, &k, &n); err != nil {
			return nil, fmt.Errorf("pgstore: short ids: %w", err)
		}
		out[ident.ID(id)] = ident.FormatShort(ident.Kind(k), uint64(n))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pgstore: short ids: %w", err)
	}
	return out, nil
}

// noRows is nil for pgx.ErrNoRows (a lookup that found nothing), else err.
func noRows(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return fmt.Errorf("pgstore: short id: %w", err)
}
