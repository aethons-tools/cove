package jam

import "fmt"

// SessionRecord is the part of a session's Instance that is its record in
// Jam, kept when its studio is replaced under the same id: its inbox cursor,
// focus, ticket report, alarms and escalation category. Recovery's re-raise
// restores it, and so does the re-raise of a standing session torn down by a
// restart, an upgrade or a hand teardown (metafore/books/architecture/usage/jam/standing-state.md#the-session-record-across-a-restart).
// Its JSON is the same fields' in the Instance doc.
type SessionRecord struct {
	CommitSeq          int64         `json:"commit_seq,omitempty"`
	CommitCursor       string        `json:"commit_cursor,omitempty"`
	Focus              string        `json:"focus,omitempty"`
	FocusBy            string        `json:"focus_by,omitempty"`
	Report             *TicketReport `json:"report,omitempty"`
	Alarms             []Alarm       `json:"alarms,omitempty"`
	EscalationCategory string        `json:"escalation_category,omitempty"`
}

// SessionRecordStore is the Store's kept_session_records table: the record
// a standing session's teardown keeps, by session id, for its next raise.
// It outlives the instance, so a Jam restart between the teardown and the
// re-raise keeps it.
type SessionRecordStore interface {
	SessionRecord(actorID string) (SessionRecord, bool)
	// PutSessionRecord upserts actorID's kept record.
	PutSessionRecord(actorID string, r SessionRecord) error
	// RemoveSessionRecord deletes actorID's kept record; none is no error.
	RemoveSessionRecord(actorID string) error
}

func (m *memState) SessionRecord(actorID string) (SessionRecord, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.records[actorID]
	return r, ok
}

func (fs *MemStore) PutSessionRecord(actorID string, r SessionRecord) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.records[actorID] = r
	return nil
}

func (fs *MemStore) RemoveSessionRecord(actorID string) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	delete(fs.records, actorID)
	return nil
}

// recordOf is inst's record.
func recordOf(inst Instance) SessionRecord {
	return SessionRecord{
		CommitSeq: inst.CommitSeq, CommitCursor: inst.CommitCursor,
		Focus: inst.Focus, FocusBy: inst.FocusBy, Report: inst.Report, Alarms: inst.Alarms, EscalationCategory: inst.EscalationCategory,
	}
}

// restore writes r onto i.
func (r SessionRecord) restore(i *Instance) {
	i.CommitSeq, i.CommitCursor = r.CommitSeq, r.CommitCursor
	i.Focus, i.FocusBy, i.Report, i.Alarms, i.EscalationCategory = r.Focus, r.FocusBy, r.Report, r.Alarms, r.EscalationCategory
}

// keepRecord keeps the record of actorID's instance, when it is a standing
// session's, in the store for its next raise (Teardown, right before
// removing it).
func (s *Supervisor) keepRecord(actorID string) error {
	inst, ok := s.store.GetInstance(actorID)
	if !ok || inst.SessionKind != SessionKindStanding {
		return nil
	}
	if err := s.store.PutSessionRecord(actorID, recordOf(inst)); err != nil {
		return fmt.Errorf("keep session record: %w", err)
	}
	return nil
}

// keptRecord is the record kept for spec's session: only a standing raise
// that isn't a recovery's (which restores its own) takes one.
func (s *Supervisor) keptRecord(spec RaiseSpec) (SessionRecord, bool) {
	if spec.SessionKind != SessionKindStanding || spec.recovering {
		return SessionRecord{}, false
	}
	return s.store.SessionRecord(spec.ActorID)
}

// ForgetRecord deletes the record kept for actorID, so its next raise starts
// empty: the standing reconciler's reset and dismissal, and a raise that
// restored it.
func (s *Supervisor) ForgetRecord(actorID string) {
	if err := s.store.RemoveSessionRecord(actorID); err != nil && s.log != nil {
		s.log.Warn("forgetting the kept session record failed", "id", actorID, "err", err.Error())
	}
}
