package jam

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

func (s *PostgresStore) EndInstance(actorID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.prepareEndInstance(actorID)
	if err != nil {
		return err
	}
	doc, err := json.Marshal(i)
	if err != nil {
		return err
	}
	if err := s.registryTx("EndInstance", func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO ended_sessions (actor_id, doc) VALUES ($1,$2)
			ON CONFLICT (actor_id) DO UPDATE SET doc = EXCLUDED.doc`, actorID, doc); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM instances WHERE actor_id = $1`, actorID)
		return err
	}); err != nil {
		return err
	}
	s.applyEndInstance(i)
	return nil
}

func (s *PostgresStore) loadEndedSessions(ctx context.Context) error {
	return s.loadDocs(ctx, "ended_sessions", func(doc []byte) error {
		var i Instance
		if err := json.Unmarshal(doc, &i); err != nil {
			return err
		}
		s.ended[i.ActorID] = i
		return nil
	})
}
