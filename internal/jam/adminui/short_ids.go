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

// prefetch looks up the short ids of ids not seen yet, at once; an id with
// none is seen as none. A failed lookup leaves of to look each up alone.
func (s *shortIDs) prefetch(ids []string) {
	var want []ident.ID
	for _, id := range ids {
		if _, ok := s.seen[id]; !ok && id != "" {
			want = append(want, ident.ID(id))
		}
	}
	if len(want) == 0 {
		return
	}
	got, err := s.store.ShortIDs(s.ctx, want)
	if err != nil {
		return
	}
	for _, id := range want {
		s.seen[string(id)] = got[id]
	}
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

// partyShortSource is the id shownParty looks up the short id of for p;
// "" when it names p by its label.
func partyShortSource(p jam.Party) string {
	if p.Kind == "session" && p.Label == string(p.ID) {
		return p.Label
	}
	return ""
}

// chatMembers is a dm's or group's members, from the channel's key (their
// ids): the label stored with the channel was written when it was created,
// with a session's id for a session without a label, so the console works it
// out again (chatLabel).
func chatMembers(ic *jam.Intercom, ch jam.Channel) []jam.Party {
	keys := strings.Split(ch.Key, ",")
	out := make([]jam.Party, len(keys))
	for i, m := range keys {
		out[i] = ic.PartyOf(ident.ID(m))
	}
	return out
}

// chatSuffix is what follows a dm's or group's members in its label: that it
// is archived, if it is.
func chatSuffix(ch jam.Channel) string {
	if ch.Status != jam.StatusLive {
		return " (archived)"
	}
	return ""
}

// chatLabel is a dm's or group's label as the console shows it: its members,
// named as shownParty names them.
func chatLabel(members []jam.Party, ids *shortIDs) string {
	names := make([]string, len(members))
	for i, p := range members {
		names[i] = shownParty(p, ids)
	}
	return strings.Join(names, ", ")
}
