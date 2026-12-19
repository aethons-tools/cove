package jam

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
)

// What a session sees names things by name and short id
// (metafore/books/architecture/usage/jam/ids.md#names-on-screen): the
// /squawks routes show a channel's, a participant's, an attachment's and a
// board's short id, and take a short id wherever they take a full id. Jam
// itself stores, logs and compares full ids only.

// sessionIDs is one request's short ids, looked up on the request's context:
// it keeps each short id it finds for the rest of the request, so it looks an
// id up again only when its lookup failed, and prefetch looks many up in one
// go (ShortIDs). A read of many entries prefetches the ids they name, so it
// makes a bounded number of lookups however many entries it has.
type sessionIDs struct {
	ic   *Intercom
	ctx  context.Context
	seen map[ident.ID]string
}

// sessionIDs is the short ids of a request on ctx (sessionIDs).
func (ic *Intercom) sessionIDs(ctx context.Context) *sessionIDs {
	return &sessionIDs{ic: ic, ctx: ctx, seen: map[ident.ID]string{}}
}

// numbered reports whether id may have a short id to look up: not a user's,
// nor a thing the stores don't number.
func (s *sessionIDs) numbered(id ident.ID) bool {
	if s.ic == nil || id == "" || s.ic.lg == nil && intercomShortKind(id.Kind()) {
		return false
	}
	_, err := ident.Parse(string(id))
	return err != nil || ident.HasShort(id.Kind())
}

// prefetch looks up the short ids of ids not seen yet, at once.
func (s *sessionIDs) prefetch(ids []ident.ID) {
	var want []ident.ID
	for _, id := range ids {
		if _, ok := s.seen[id]; !ok && s.numbered(id) {
			want = append(want, id)
			s.seen[id] = string(id) // none, unless the lookup finds one
		}
	}
	if len(want) == 0 {
		return
	}
	got, err := ShortIDs(s.ctx, s.ic.store, s.ic.lg, want)
	if err != nil {
		for _, id := range want {
			delete(s.seen, id) // of looks each up on its own
		}
		if s.ic.log != nil {
			s.ic.log.Warn("intercom: reading short ids failed", "count", len(want), "err", err.Error())
		}
		return
	}
	for id, short := range got {
		s.seen[id] = short
	}
}

// of is id's short id (ShortID), or id as it is when it has none: a user's,
// or a thing the stores don't number.
func (s *sessionIDs) of(id ident.ID) string {
	if !s.numbered(id) {
		return string(id)
	}
	if short, ok := s.seen[id]; ok {
		return short
	}
	short, err := ShortID(s.ctx, s.ic.store, s.ic.lg, id)
	if err != nil {
		if !errors.Is(err, ErrNotFound) && s.ic.log != nil {
			s.ic.log.Warn("intercom: reading a short id failed", "id", string(id), "err", err.Error())
		}
		return string(id) // a failed lookup is tried again
	}
	s.seen[id] = short
	return short
}

// party is p as a session sees it: its id as its short id, and an account,
// whose handle is the service's, labelled by its short id. A full id in its
// label (a session with no label, or one in a dm's or group's member list)
// shows as its short id too.
func (s *sessionIDs) party(p Party) Party {
	p.ID = ident.ID(s.of(p.ID))
	if p.Kind == "account" {
		p.Label = string(p.ID)
		return p
	}
	p.Label = s.label(p.Label)
	return p
}

// label is label with each ", "-separated name that is a full id replaced by
// its short id; " (archived)" stays at its end.
func (s *sessionIDs) label(label string) string {
	base, archived := strings.CutSuffix(label, " (archived)")
	names := strings.Split(base, ", ")
	for i, n := range names {
		if id, err := ident.Parse(n); err == nil && ident.HasShort(id.Kind()) {
			names[i] = s.of(id)
		}
	}
	out := strings.Join(names, ", ")
	if archived {
		out += " (archived)"
	}
	return out
}

// partyIDs is the ids party (sessionIDs.party) looks up for p: its own and
// those in its label, for a prefetch.
func partyIDs(p Party) []ident.ID {
	return append([]ident.ID{p.ID}, labelIDs(p.Label)...)
}

// labelIDs is the full ids of kinds with short ids in label (label).
func labelIDs(label string) []ident.ID {
	var out []ident.ID
	base, _ := strings.CutSuffix(label, " (archived)")
	for _, n := range strings.Split(base, ", ") {
		if id, err := ident.Parse(n); err == nil && ident.HasShort(id.Kind()) {
			out = append(out, id)
		}
	}
	return out
}

// parts is parts as a session sees them: each attachment's ref as its short
// id.
func (s *sessionIDs) parts(parts []intercom.Part) []intercom.Part {
	if len(parts) == 0 {
		return parts
	}
	out := make([]intercom.Part, len(parts))
	for i, p := range parts {
		if p.Ref != "" {
			p.Ref = s.of(ident.ID(p.Ref))
		}
		out[i] = p
	}
	return out
}

// replyMembers is the sessions a reply to each dm or group of msgs names
// (ReplyTo): each one's members but self and people.
func (ic *Intercom) replyMembers(self Instance, msgs []intercom.Squawk) []ident.ID {
	var out []ident.ID
	seen := map[ident.ID]bool{}
	for _, m := range msgs {
		if m.Channel == "" || seen[m.Channel] {
			continue
		}
		seen[m.Channel] = true
		ch, ok := ic.store.GetChannel(m.Channel)
		if !ok || ch.Kind != SourceDM && ch.Kind != SourceGroup {
			continue
		}
		for _, id := range strings.Split(ch.Key, ",") {
			if id != self.ActorID && id != "" && participantKind(ident.ID(id)) != string(ident.User) {
				out = append(out, ident.ID(id))
			}
		}
	}
	return out
}

// sessionEntries is a read's entries as a session sees them, the short ids
// they name looked up at once: each one's author and channel (the Intercom's
// PartyOf and ChannelParty), its attachments, and, with self, the members of
// a dm or group its ReplyTo names.
func (ic *Intercom) sessionEntries(ctx context.Context, msgs []intercom.Squawk, self *Instance) (*sessionIDs, []Party, []Party) {
	ids := ic.sessionIDs(ctx)
	from, chans := make([]Party, len(msgs)), make([]Party, len(msgs))
	var want []ident.ID
	for i, m := range msgs {
		from[i] = ic.PartyOf(m.From)
		want = append(want, from[i].ID)
		want = append(want, labelIDs(from[i].Label)...)
		for _, p := range m.Parts {
			if p.Ref != "" {
				want = append(want, ident.ID(p.Ref))
			}
		}
		if m.Channel == "" {
			continue
		}
		chans[i] = ic.ChannelParty(m.Channel)
		want = append(want, chans[i].ID)
		want = append(want, labelIDs(chans[i].Label)...)
	}
	if self != nil {
		want = append(want, ic.replyMembers(*self, msgs)...)
	}
	ids.prefetch(want)
	return ids, from, chans
}

// ShortIDHeader names, on a download a session may read (an attachment, a
// board's snapshot), the short id of what it is, which the studio's tools
// name the file they write by: so a full id in the request still leads to
// ~/attachments/<short id>-<name>.
const ShortIDHeader = "X-Short-Id"

// shortIDOnOK is w, setting ShortIDHeader to short on a 200 only: a refusal
// says nothing of a thing the session may not see.
func shortIDOnOK(w http.ResponseWriter, short string) http.ResponseWriter {
	return &shortIDWriter{ResponseWriter: w, short: short}
}

type shortIDWriter struct {
	http.ResponseWriter
	short string
	wrote bool
}

func (w *shortIDWriter) WriteHeader(code int) {
	if !w.wrote && code == http.StatusOK {
		w.Header().Set(ShortIDHeader, w.short)
	}
	w.wrote = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *shortIDWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}
