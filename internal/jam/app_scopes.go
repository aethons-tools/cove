package jam

import (
	"github.com/aethons-tools/cove/internal/ident"
)

// AppScope is a person's scope: whether Common is in it, and the projects
// they cleared, by name (metafore/books/architecture/usage/jam/app-scope.md).
type AppScope struct {
	Common bool
	Hidden []string
}

// ScopeStore is the Store's app_scopes table: each person's app scope,
// shared by every client they use. Kept when the person is removed, like
// their rail order. A scope holds its projects by id, so a renamed project
// keeps its place under its new name and a removed one leaves every scope.
type ScopeStore interface {
	// AppScope is user's scope: with none saved, everything is in scope
	// (Common, nothing hidden). Hidden names live projects only.
	AppScope(user ident.ID) AppScope
	// PutAppScope replaces user's scope. A hidden name that is no live
	// project is dropped, and so is a repeat.
	PutAppScope(user ident.ID, s AppScope) error
}

// appScope is a stored scope: Hidden is project ids.
type appScope struct {
	common bool
	hidden []ident.ID
}

func (m *memState) AppScope(user ident.ID) AppScope {
	m.mu.RLock()
	defer m.mu.RUnlock()
	sc, ok := m.appScopes[user]
	if !ok {
		return AppScope{Common: true}
	}
	out := AppScope{Common: sc.common}
	for _, id := range sc.hidden {
		if p, ok := m.liveProjectByID(id); ok {
			out.Hidden = append(out.Hidden, p.Name)
		}
	}
	return out
}

// appScopeIDsLocked is s's hidden names as live project ids, once each; the
// caller holds mu.
func (m *memState) appScopeIDsLocked(s AppScope) []ident.ID {
	ids := []ident.ID{}
	seen := map[ident.ID]bool{}
	for _, name := range s.Hidden {
		p, ok := m.projects[name]
		if !ok || p.ID == "" || seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		ids = append(ids, p.ID)
	}
	return ids
}

// putAppScopeLocked is PutAppScope's state change; the caller holds mu.
func (m *memState) putAppScopeLocked(user ident.ID, common bool, hidden []ident.ID) {
	m.appScopes[user] = appScope{common: common, hidden: append([]ident.ID{}, hidden...)}
}

func (fs *MemStore) PutAppScope(user ident.ID, s AppScope) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.putAppScopeLocked(user, s.Common, fs.appScopeIDsLocked(s))
	return nil
}
