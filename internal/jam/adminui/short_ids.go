package adminui

import (
	"context"
	"strings"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// shortIDs looks up the short ids a page shows beside names
// (ids.md#names-on-screen), each id once per page: the store answers each
// with a query of its own.
type shortIDs struct {
	ctx   context.Context
	store jam.ShortIDStore
	seen  map[string]string
}

func newShortIDs(ctx context.Context, store jam.ShortIDStore) *shortIDs {
	return &shortIDs{ctx: ctx, store: store, seen: map[string]string{}}
}

// of is id's short id, such as "ses_aa1032"; "" when it has none, such as an
// enrolled agent's id.
func (s *shortIDs) of(id string) string {
	if v, ok := s.seen[id]; ok {
		return v
	}
	v, err := s.store.ShortID(s.ctx, ident.ID(id))
	if err != nil {
		v = ""
	}
	s.seen[id] = v
	return v
}

// orID is id's short id, else id itself.
func (s *shortIDs) orID(id string) string {
	if v := s.of(id); v != "" {
		return v
	}
	return id
}

// shownParty is how the console names a participant: its name, else its
// short id. A session without a label comes back from the intercom labelled
// by its id, and an account by its handle.
func shownParty(p jam.Party, ids *shortIDs) string {
	if p.Kind == "session" && p.Label == string(p.ID) {
		return ids.orID(p.Label)
	}
	return p.Label
}

// chatLabel is a dm's or group's label as the console shows it: its members,
// named as shownParty names them. The label stored with the channel was
// written when it was created, with a session's id for a session without a
// label, so it is worked out again from the channel's key (its members' ids).
func chatLabel(ic *jam.Intercom, ch jam.Channel, ids *shortIDs) string {
	members := strings.Split(ch.Key, ",")
	for i, m := range members {
		members[i] = shownParty(ic.PartyOf(ident.ID(m)), ids)
	}
	label := strings.Join(members, ", ")
	if ch.Status != jam.StatusLive {
		label += " (archived)"
	}
	return label
}
