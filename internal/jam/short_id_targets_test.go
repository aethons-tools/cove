package jam

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
)

// shortOf is id's short id in f's store, failing the test when it has none.
func (f *icFixture) shortOf(id string) string {
	f.t.Helper()
	s, err := ShortID(context.Background(), f.store, f.log, ident.ID(id))
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

// A session's target takes the session's short id, in any case
// (ids.md#where-a-short-id-works): session:, chat:session: and a send's
// mentions. A short id no session has, or one of a session out of the
// sender's reach, is not found alike.
func TestIntercomSessionTargetTakesAShortID(t *testing.T) {
	f := newICFixture(t, "session:*")
	byID := f.mustPlan(f.personal, "session:"+f.standing.ActorID)
	for _, addr := range []string{"session:" + f.shortOf(f.standing.ActorID), "session:" + strings.ToUpper(f.shortOf(f.standing.ActorID))} {
		if p := f.mustPlan(f.personal, addr); p.Channel.ID != byID.Channel.ID {
			t.Errorf("Plan(%q) = %s, want the dm %s", addr, p.Channel.ID, byID.Channel.ID)
		}
	}
	group := f.mustPlan(f.personal, "chat:session:"+f.shortOf(f.standing.ActorID)+",session:"+f.shortOf(f.ticket.ActorID))
	if group.Channel.Kind != SourceGroup || !slices.Equal(group.Audience, ids(f.standing, f.ticket)) {
		t.Fatalf("chat: by short ids = %+v", group)
	}

	if err := f.store.CreateProject("other"); err != nil {
		t.Fatal(err)
	}
	elsewhere := Instance{ActorID: string(ident.New(ident.Session)), Project: "other", Role: "impl", Phase: PhaseLive}
	if err := f.store.PutInstance(elsewhere); err != nil {
		t.Fatal(err)
	}
	for _, addr := range []string{
		"session:ses_zz9999",                       // no such session
		"session:" + f.shortOf(elsewhere.ActorID),  // another project's, unnamed
		"session:" + f.shortOf(f.room.ID.String()), // a channel's short id
	} {
		if _, err := f.plan(f.personal, addr); !errors.Is(err, ErrSendUnresolved) {
			t.Errorf("Plan(%q) = %v, want ErrSendUnresolved", addr, err)
		}
	}
}

// A policy glob matches the full id only: one written like a short id
// allows no session by its short id.
func TestIntercomShortIDMatchesNoGlob(t *testing.T) {
	f := newICFixture(t, "session:ses_aa*")
	if _, err := f.plan(f.personal, "session:"+f.shortOf(f.standing.ActorID)); !errors.Is(err, ErrSendDenied) {
		t.Fatalf("Plan = %v, want ErrSendDenied", err)
	}
}

// A short id no session has is refused as an existing one out of reach is,
// so a glob written like a short id never tells which short ids exist. A
// sender who may reach any session is told it doesn't exist.
func TestIntercomUnresolvedShortIDIsDenied(t *testing.T) {
	f := newICFixture(t, "session:ses_aa*")
	for _, addr := range []string{"session:" + f.shortOf(f.standing.ActorID), "session:ses_aa9999", "chat:session:ses_aa9999"} {
		if _, err := f.plan(f.personal, addr); !errors.Is(err, ErrSendDenied) {
			t.Errorf("Plan(%q) = %v, want ErrSendDenied (403)", addr, err)
		}
	}
	// session:? matches the ref "*" as written but allows no real session.
	f = newICFixture(t, "session:?")
	for _, addr := range []string{"session:" + f.shortOf(f.standing.ActorID), "session:ses_aa9999"} {
		if _, err := f.plan(f.personal, addr); !errors.Is(err, ErrSendDenied) {
			t.Errorf("under session:?, Plan(%q) = %v, want ErrSendDenied (403)", addr, err)
		}
	}
	f = newICFixture(t, "session:*")
	if _, err := f.plan(f.personal, "session:ses_aa9999"); !errors.Is(err, ErrSendUnresolved) {
		t.Errorf("under session:*, Plan = %v, want ErrSendUnresolved", err)
	}
}

// A send's mentions take a session member's short id.
func TestIntercomMentionTakesAShortID(t *testing.T) {
	f, _, checker := mentionsFixture(t)
	got, err := f.ic.ResolveMentions(t.Context(), f.room, []string{"session:" + f.shortOf(checker.ActorID)})
	if err != nil || !slices.Equal(got, ids(checker)) {
		t.Fatalf("ResolveMentions = %v, %v", got, err)
	}
	if _, err := f.ic.ResolveMentions(t.Context(), f.room, []string{"session:" + f.shortOf(f.ticket.ActorID)}); !errors.Is(err, ErrMentionUnresolved) {
		t.Fatalf("a non-member's short id: %v, want ErrMentionUnresolved", err)
	}
}

// A person's send takes a conversation's or a session's short id. One no
// thing has is refused as one they may not reach is, so a refusal never
// tells whether it exists.
func TestParticipantSendTakesShortIDs(t *testing.T) {
	f := newICFixture(t)
	if err := f.ic.SetUp(f.ticket); err != nil {
		t.Fatal(err)
	}
	if err := f.ic.SetUp(f.personal); err != nil {
		t.Fatal(err)
	}
	ticket, _ := f.ic.TicketChannelOf(f.ticket)
	h := NewParticipantSendHandler(f.store, f.ic, nil)
	bob := Participant{UserID: f.bob.ID, Name: f.bob.Name, Projects: []string{"acme"}}

	m, err := h.Send(bob, SendRequest{To: strings.ToUpper(f.shortOf(string(ticket.ID))), Body: "go ahead"})
	if err != nil || m.Channel != ticket.ID {
		t.Fatalf("send to the log's short id = %+v, %v", m, err)
	}
	byID, err := h.Send(bob, SendRequest{To: "session:" + f.standing.ActorID, Body: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if m, err := h.Send(bob, SendRequest{To: "session:" + f.shortOf(f.standing.ActorID), Body: "hi"}); err != nil || m.Channel != byID.Channel {
		t.Fatalf("send to session:<short id> = %+v, %v; want the dm %s", m, err, byID.Channel)
	}

	aliceDM := f.starterDM(f.personal)
	for _, to := range []string{
		"chn_zz9999",                               // no such conversation
		f.shortOf(string(aliceDM.ID)),              // alice's dm with her session
		"session:ses_zz9999",                       // no such session
		"session:" + f.shortOf(f.personal.ActorID), // alice's personal session
	} {
		var se *SendError
		if _, err := h.Send(bob, SendRequest{To: to, Body: "hi"}); !errors.As(err, &se) || se.Status != http.StatusForbidden {
			t.Errorf("send to %q = %v, want 403", to, err)
		}
	}
}
