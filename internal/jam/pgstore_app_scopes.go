package jam

import (
	"context"
	"fmt"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/jackc/pgx/v5"
)

func (s *PostgresStore) PutAppScope(user ident.ID, sc AppScope) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	hidden := s.appScopeIDsLocked(sc)
	ids := make([]string, len(hidden))
	for i, id := range hidden {
		ids[i] = string(id)
	}
	if err := s.registryTx("PutAppScope", func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO app_scopes (user_id, common, hidden) VALUES ($1, $2, $3)
			ON CONFLICT (user_id) DO UPDATE SET common = EXCLUDED.common, hidden = EXCLUDED.hidden, updated_at = now()`,
			user, sc.Common, ids)
		return err
	}); err != nil {
		return err
	}
	s.putAppScopeLocked(user, sc.Common, hidden)
	return nil
}

func (s *PostgresStore) loadAppScopes(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT user_id, common, hidden FROM app_scopes`)
	if err != nil {
		return fmt.Errorf("pgstore: load app_scopes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var user string
		var common bool
		var ids []string
		if err := rows.Scan(&user, &common, &ids); err != nil {
			return err
		}
		hidden := make([]ident.ID, len(ids))
		for i, id := range ids {
			hidden[i] = ident.ID(id)
		}
		s.putAppScopeLocked(ident.ID(user), common, hidden)
	}
	return rows.Err()
}
