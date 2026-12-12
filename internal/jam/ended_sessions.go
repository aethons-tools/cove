package jam

import (
	"cmp"
	"fmt"
	"slices"
)

// EndedSessionStore is the Store's ended_sessions table: each session that
// ended, as its instance was when Teardown removed it, with Phase gone. The
// rail's lookup and the session view read it
// (metafore/books/architecture/usage/jam/rail-api.md#looking-up). A standing
// session re-raised under the same id keeps its record until it ends again,
// which replaces it. Rows are never deleted.
type EndedSessionStore interface {
	// EndInstance removes actorID's instance and keeps it as an ended
	// session, in one write; error if there is no instance.
	EndInstance(actorID string) error
	EndedSession(actorID string) (Instance, bool)
	ListEndedSessions() []Instance
}

func (m *memState) EndedSession(actorID string) (Instance, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	i, ok := m.ended[actorID]
	return i, ok
}

func (m *memState) ListEndedSessions() []Instance {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Instance, 0, len(m.ended))
	for _, i := range m.ended {
		out = append(out, i)
	}
	slices.SortFunc(out, func(a, b Instance) int { return cmp.Compare(a.ActorID, b.ActorID) })
	return out
}

// prepareEndInstance is actorID's instance as its ended-session record; the
// caller holds mu.
func (m *memState) prepareEndInstance(actorID string) (Instance, error) {
	i, ok := m.instances[actorID]
	if !ok {
		return Instance{}, fmt.Errorf("instance %q not found", actorID)
	}
	i.Phase = PhaseGone
	return i, nil
}

// applyEndInstance removes i's instance and keeps i; the caller holds mu.
func (m *memState) applyEndInstance(i Instance) {
	m.applyRemoveInstance(i.ActorID)
	m.ended[i.ActorID] = i
}

func (fs *MemStore) EndInstance(actorID string) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	i, err := fs.prepareEndInstance(actorID)
	if err != nil {
		return err
	}
	fs.applyEndInstance(i)
	return nil
}
