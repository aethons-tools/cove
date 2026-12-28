package jam

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/jackc/pgx/v5"
)

func (s *PostgresStore) PutUserPref(user ident.ID, name string, value json.RawMessage) error {
	if err := checkUserPref(name, value); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.registryTx("PutUserPref", func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO user_prefs (user_id, name, value) VALUES ($1, $2, $3)
			ON CONFLICT (user_id, name) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, user, name, string(value))
		return err
	}); err != nil {
		return err
	}
	s.putUserPrefLocked(user, name, value)
	return nil
}

func (s *PostgresStore) loadUserPrefs(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT user_id, name, value FROM user_prefs`)
	if err != nil {
		return fmt.Errorf("pgstore: load user_prefs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var user, name string
		var value []byte
		if err := rows.Scan(&user, &name, &value); err != nil {
			return err
		}
		s.putUserPrefLocked(ident.ID(user), name, value)
	}
	return rows.Err()
}
