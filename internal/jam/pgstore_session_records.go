package jam

import (
	"context"
	"encoding/json"
	"fmt"
)

func (s *PostgresStore) PutSessionRecord(actorID string, r SessionRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := s.exec("PutSessionRecord",
		`INSERT INTO kept_session_records (actor_id, doc) VALUES ($1,$2)
		 ON CONFLICT (actor_id) DO UPDATE SET doc = EXCLUDED.doc`,
		actorID, doc); err != nil {
		return err
	}
	s.records[actorID] = r
	return nil
}

func (s *PostgresStore) RemoveSessionRecord(actorID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[actorID]; !ok {
		return nil
	}
	if err := s.exec("RemoveSessionRecord", `DELETE FROM kept_session_records WHERE actor_id = $1`, actorID); err != nil {
		return err
	}
	delete(s.records, actorID)
	return nil
}

// loadSessionRecords fills the kept-record map. load's part; no lock.
func (s *PostgresStore) loadSessionRecords(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT actor_id, doc FROM kept_session_records`)
	if err != nil {
		return fmt.Errorf("pgstore: load kept_session_records: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var doc []byte
		if err := rows.Scan(&id, &doc); err != nil {
			return err
		}
		var r SessionRecord
		if err := json.Unmarshal(doc, &r); err != nil {
			return fmt.Errorf("pgstore: kept_session_records %q: %w", id, err)
		}
		s.records[id] = r
	}
	return rows.Err()
}
