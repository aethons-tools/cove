package userui

import (
	"net/http"
	"slices"
	"sync"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// The viewer's app scope: the projects, and Common, the Jam app shows them
// (metafore/books/architecture/usage/jam/app-scope.md#the-api).

// apiScope is GET api/scope: the viewer's scope, and every project they can
// see, sorted by name. A hidden project they can no longer see is left out.
func (h *handler) apiScope(w http.ResponseWriter, r *http.Request) {
	p, ok := jam.ParticipantFrom(r)
	if !ok {
		writeAPIError(w, http.StatusForbidden, "forbidden", "sign in as a project member")
		return
	}
	sc := h.d.Store.AppScope(p.UserID)
	projects := slices.Sorted(slices.Values(p.Projects))
	hidden := []string{}
	for _, name := range sc.Hidden {
		if slices.Contains(projects, name) {
			hidden = append(hidden, name)
		}
	}
	writeJSON(w, http.StatusOK, ScopeResponse{Common: sc.Common, Hidden: hidden, Projects: projects})
}

// apiPutScope replaces the viewer's scope (PUT api/scope), keeping only the
// projects they can see, once each, and tells their other clients to read it
// again with `changed`.
func (h *handler) apiPutScope(w http.ResponseWriter, r *http.Request) {
	var req ScopeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	p, ok := jam.ParticipantFrom(r)
	if !ok {
		writeAPIError(w, http.StatusForbidden, "forbidden", "sign in as a project member")
		return
	}
	if req.Common == nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "common is required")
		return
	}
	hidden := []string{}
	for _, name := range req.Hidden {
		if slices.Contains(p.Projects, name) && !slices.Contains(hidden, name) {
			hidden = append(hidden, name)
		}
	}
	if err := h.d.Store.PutAppScope(p.UserID, jam.AppScope{Common: *req.Common, Hidden: hidden}); err != nil {
		h.lg.Error("userui scope save failed", "error", err.Error())
		writeAPIError(w, http.StatusInternalServerError, "internal", "couldn't save the scope")
		return
	}
	h.userChanges.publish(p.UserID)
	w.WriteHeader(http.StatusNoContent)
}

// userChanges is the in-process per-user fan-out of a change to what is the
// user's own, such as their scope: each of the user's open event streams
// sends `changed`.
type userChanges struct {
	mu   sync.Mutex
	subs map[ident.ID]map[chan struct{}]struct{}
}

func newUserChanges() *userChanges {
	return &userChanges{subs: map[ident.ID]map[chan struct{}]struct{}{}}
}

// subscribe opens a subscription of user and a cancel that removes it. The
// channel holds one pending change: a burst coalesces.
func (u *userChanges) subscribe(user ident.ID) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.subs[user] == nil {
		u.subs[user] = map[chan struct{}]struct{}{}
	}
	u.subs[user][ch] = struct{}{}
	return ch, func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		delete(u.subs[user], ch)
		if len(u.subs[user]) == 0 {
			delete(u.subs, user)
		}
	}
}

// publish wakes each of user's subscriptions; it never blocks.
func (u *userChanges) publish(user ident.ID) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for ch := range u.subs[user] {
		select {
		case ch <- struct{}{}:
		default: // one is already pending
		}
	}
}
