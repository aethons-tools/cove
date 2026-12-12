package jam

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

func (s *PostgresStore) AddCredentialName(name string) error {
	if err := checkAddedCredential(name); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.registryTx("AddCredentialName", func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO added_credentials (name) VALUES ($1) ON CONFLICT (name) DO NOTHING`, name)
		return err
	}); err != nil {
		return err
	}
	s.addedCreds[name] = true
	return nil
}

func (s *PostgresStore) loadAddedCredentials(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT name FROM added_credentials`)
	if err != nil {
		return fmt.Errorf("pgstore: load added_credentials: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		s.addedCreds[name] = true
	}
	return rows.Err()
}
