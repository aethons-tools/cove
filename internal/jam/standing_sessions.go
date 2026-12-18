package jam

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/ident"
)

// Standing sessions (intercom slice 1b): a declared standing session (project,
// role, name) maps to the session it currently is. A restart or upgrade sets
// the same session up in a new studio; a reset ends it, and the next raise
// starts a new one. Session ids are minted (ident.Session); sessions live when
// this map was seeded keep their pre-registry ids ("standing-…").

// StandingSessionRef is one entry of the standing-session map.
type StandingSessionRef struct {
	ProjectID ident.ID `json:"project_id"`
	Role      string   `json:"role"`
	Name      string   `json:"name"`
	SessionID string   `json:"session_id"`
	Manager   string   `json:"manager,omitempty"` // the manager holding its state; "" = not yet pinned
}

// standingEntry is a standing-session map value.
type standingEntry struct {
	sessionID, manager string
}

type standingKey struct {
	project    ident.ID
	role, name string
}

// StandingSessionStore is the Store's standing-session map.
type StandingSessionStore interface {
	StandingSessionID(project ident.ID, role, name string) (string, bool)
	// PutStandingSession maps a declaration to a session (one session per
	// declaration, and a session id serves one declaration).
	PutStandingSession(project ident.ID, role, name, sessionID string) error
	// RemoveStandingSession drops a declaration's entry (no-op if absent).
	RemoveStandingSession(project ident.ID, role, name string) error
	ListStandingSessions() []StandingSessionRef
	// StandingSessionManager is the manager a declaration is pinned to ("" if
	// unpinned or absent).
	StandingSessionManager(project ident.ID, role, name string) string
	// SetStandingSessionManager pins a declaration to a manager ("" unpins);
	// a no-op if the entry is absent.
	SetStandingSessionManager(project ident.ID, role, name, manager string) error
}

func (m *memState) StandingSessionID(project ident.ID, role, name string) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.standing[standingKey{project, role, name}]
	return e.sessionID, ok
}

func (m *memState) StandingSessionManager(project ident.ID, role, name string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.standing[standingKey{project, role, name}].manager
}

func (m *memState) ListStandingSessions() []StandingSessionRef {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]StandingSessionRef, 0, len(m.standing))
	for k, e := range m.standing {
		out = append(out, StandingSessionRef{ProjectID: k.project, Role: k.role, Name: k.name, SessionID: e.sessionID, Manager: e.manager})
	}
	slices.SortFunc(out, func(a, b StandingSessionRef) int {
		return cmp.Or(cmp.Compare(a.ProjectID, b.ProjectID), cmp.Compare(a.Role, b.Role), cmp.Compare(a.Name, b.Name))
	})
	return out
}

// preparePutStandingSession validates an entry. Caller holds mu.
func (m *memState) preparePutStandingSession(project ident.ID, role, name, sessionID string) error {
	if _, ok := m.liveProjectByID(project); !ok {
		return fmt.Errorf("%w: %s", ErrProjectNotFound, project)
	}
	if role == "" || name == "" || sessionID == "" {
		return fmt.Errorf("standing session: role, name and session id are required")
	}
	key := standingKey{project, role, name}
	for k, e := range m.standing {
		if e.sessionID == sessionID && k != key {
			return fmt.Errorf("session %s already serves standing session %s/%s", sessionID, k.role, k.name)
		}
	}
	return nil
}

func (m *memState) applyPutStandingSession(project ident.ID, role, name, sessionID string) {
	key := standingKey{project, role, name}
	e := m.standing[key] // a re-put keeps the pin
	e.sessionID = sessionID
	m.standing[key] = e
}

// applyPutStandingSessionRef applies a ref (an import or migration plan's
// entry), restoring its pin when it carries one.
func (m *memState) applyPutStandingSessionRef(r StandingSessionRef) {
	m.applyPutStandingSession(r.ProjectID, r.Role, r.Name, r.SessionID)
	if r.Manager != "" {
		m.applySetStandingSessionManager(r.ProjectID, r.Role, r.Name, r.Manager)
	}
}

// applySetStandingSessionManager pins an existing entry (no-op if absent).
func (m *memState) applySetStandingSessionManager(project ident.ID, role, name, manager string) {
	key := standingKey{project, role, name}
	if e, ok := m.standing[key]; ok {
		e.manager = manager
		m.standing[key] = e
	}
}

func (m *memState) applyRemoveStandingSession(project ident.ID, role, name string) {
	delete(m.standing, standingKey{project, role, name})
}

func (fs *MemStore) PutStandingSession(project ident.ID, role, name, sessionID string) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if err := fs.preparePutStandingSession(project, role, name, sessionID); err != nil {
		return err
	}
	fs.applyPutStandingSession(project, role, name, sessionID)
	return nil
}

func (fs *MemStore) SetStandingSessionManager(project ident.ID, role, name, manager string) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.applySetStandingSessionManager(project, role, name, manager)
	return nil
}

func (fs *MemStore) RemoveStandingSession(project ident.ID, role, name string) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.applyRemoveStandingSession(project, role, name)
	return nil
}

// RaiseManual starts a manual session (`studio raise`, the admin UI): a new
// session id, with label — the operator's --id — as its name, unique among
// live sessions so it can address the session (ResolveSession) and be reused
// once the session ends; a reused label is a new session that inherits
// nothing. A label with "/" or shaped like a short id (ident.IsShort) is a
// 400. spec's ActorID and Name are set here. It takes an ephemeral grant
// from alloc first (nil: none is taken), like every other raise, so the
// role's cap counts it; a denied grant is a 409, and a failed raise releases
// the grant.
func RaiseManual(ctx context.Context, store Store, sup *Supervisor, alloc SessionAllocator, label string, spec RaiseSpec) (Instance, string, string, string, error) {
	if label == "" {
		return Instance{}, "", "", "", writeErr(http.StatusBadRequest, "id (the session's label) is required")
	}
	if strings.Contains(label, "/") {
		return Instance{}, "", "", "", writeErr(http.StatusBadRequest, "session label %q may not contain \"/\": a \"/\" in a session target ends its project", label)
	}
	if ident.IsShort(label) {
		return Instance{}, "", "", "", writeErr(http.StatusBadRequest, "session label %q can't look like a short id: a short id resolves before a label", label)
	}
	if !sup.reserveLabel(store, label) {
		return Instance{}, "", "", "", writeErr(http.StatusConflict, "a live session is already labelled %q", label)
	}
	defer sup.releaseLabel(label)
	spec.ActorID, spec.Name = string(ident.New(ident.Session)), label
	if alloc != nil {
		project := orDefaultProject(spec.Project)
		granted, err := alloc.GrantEphemeral(ctx, project, spec.Role, spec.ActorID)
		if err != nil {
			return Instance{}, "", "", "", writeErr(http.StatusBadGateway, "allocation failed: %s", err.Error())
		}
		if !granted {
			return Instance{}, "", "", "", writeErr(http.StatusConflict, "role %s is at its session cap", spec.Role)
		}
	}
	inst, tok, secret, err := sup.Raise(ctx, spec)
	if err != nil && alloc != nil {
		// Grant, then raise, then compensate: free the reserved slot.
		if rerr := alloc.RecordRelease(context.WithoutCancel(ctx), orDefaultProject(spec.Project), spec.Role, spec.ActorID); rerr != nil && sup.log != nil {
			sup.log.Warn("manual raise: compensating release failed", "id", spec.ActorID, "err", rerr.Error())
		}
	}
	return inst, spec.ActorID, tok, secret, err
}

// sessionLabelTaken reports whether a live session already answers to label:
// its id, or the name of a non-standing session (a manual label or a personal
// session's name). Standing names are scoped to their role, so they don't count.
// Such labels are unique across the Jam, which keeps ResolveSession unambiguous.
func sessionLabelTaken(store Store, label string) bool {
	for _, inst := range store.ListInstances() {
		if inst.Phase != PhaseGone && (inst.ActorID == label || (inst.Name == label && inst.SessionKind != SessionKindStanding)) {
			return true
		}
	}
	return false
}

// ResolveSession maps an operator's reference to a session id: an id as is,
// else the live non-standing session labelled ref (a manual raise's --id).
// An unknown ref comes back unchanged (callers report it as not found).
func ResolveSession(store Store, ref string) string {
	if _, ok := store.GetInstance(ref); ok {
		return ref
	}
	for _, inst := range store.ListInstances() {
		if inst.Phase != PhaseGone && inst.SessionKind != SessionKindStanding && inst.Name == ref {
			return inst.ActorID
		}
	}
	return ref
}

// reserveLabel claims label for a manual raise in flight, unless a live
// session or another raise in flight already has it. A draft studio's raise
// waits for its test build before its instance is recorded, so the store
// alone cannot keep two raises of one label apart. The caller releases the
// claim (releaseLabel) once its raise has ended either way: on success the
// recorded instance holds the label from then on.
func (s *Supervisor) reserveLabel(store Store, label string) bool {
	s.labelsMu.Lock()
	defer s.labelsMu.Unlock()
	if s.pendingLabels[label] || sessionLabelTaken(store, label) {
		return false
	}
	if s.pendingLabels == nil {
		s.pendingLabels = map[string]bool{}
	}
	s.pendingLabels[label] = true
	return true
}

func (s *Supervisor) releaseLabel(label string) {
	s.labelsMu.Lock()
	defer s.labelsMu.Unlock()
	delete(s.pendingLabels, label)
}

// labelPending reports whether a manual raise in flight holds label.
func (s *Supervisor) labelPending(label string) bool {
	s.labelsMu.Lock()
	defer s.labelsMu.Unlock()
	return s.pendingLabels[label]
}
