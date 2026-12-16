package jam

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

func (s *PostgresStore) PutPluginRev(r PluginRev) error {
	r, err := checkPluginRev(r)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.registryTx("PutPluginRev", func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO plugin_revs (plugin, commit, resolved_at) VALUES ($1, $2, $3)
			ON CONFLICT (plugin) DO UPDATE SET commit = EXCLUDED.commit, resolved_at = EXCLUDED.resolved_at`, r.Plugin, r.Commit, r.ResolvedAt)
		return err
	}); err != nil {
		return err
	}
	s.pluginRevs[r.Plugin] = r
	return nil
}

func (s *PostgresStore) loadPluginRevs(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT plugin, commit, resolved_at FROM plugin_revs`)
	if err != nil {
		return fmt.Errorf("pgstore: load plugin_revs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r PluginRev
		if err := rows.Scan(&r.Plugin, &r.Commit, &r.ResolvedAt); err != nil {
			return err
		}
		r.ResolvedAt = r.ResolvedAt.UTC()
		s.pluginRevs[r.Plugin] = r
	}
	return rows.Err()
}
