package main

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/push"
	"github.com/aethons-tools/cove/internal/relay"
)

func newTestStore(t *testing.T) *jam.MemStore {
	t.Helper()
	return jam.NewMemStore()
}

// relayKit is project acme chatting over Discord, with members alice (inbox
// inbox-A, bound to Discord id 111), bob (inbox inbox-B, unbound) and carol
// (no Discord); a ticket session on unit ACME-1 of Jam's own, a personal
// session alice started, and a standing one — over a channel log, the
// intercom, its units and the relay directory.
type relayKit struct {
	t                     *testing.T
	st                    *jam.MemStore
	lg                    *intercom.Log
	ic                    *jam.Intercom
	dir                   *directory
	units                 *jam.MemUnitStore
	discord               jam.Connection
	alice, bob, carol     jam.User
	ticket, personal, std jam.Instance
	actor                 jam.Actor
}

func newRelayKit(t *testing.T) *relayKit {
	t.Helper()
	k := &relayKit{t: t, st: newTestStore(t)}
	st := k.st
	mustCreateProject(t, st, "acme")
	for _, h := range []jam.Human{
		{Name: "alice", Handle: "alice.h", Delivery: []jam.DeliveryProfile{{Service: "discord", Address: "inbox-A", UserID: "111"}}},
		{Name: "bob", Delivery: []jam.DeliveryProfile{{Service: "discord", Address: "inbox-B"}}},
		{Name: "carol", Handle: "carol.h"},
	} {
		if err := jam.AddPerson(st, "acme", h); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetChatService("acme", "discord"); err != nil {
		t.Fatal(err)
	}
	k.discord, _ = st.ConnectionOfKind("discord")
	for _, u := range []*jam.User{&k.alice, &k.bob, &k.carol} {
		name := map[*jam.User]string{&k.alice: "alice", &k.bob: "bob", &k.carol: "carol"}[u]
		id, _ := st.LookupName(ident.User, name)
		*u, _ = st.GetUser(id)
	}
	if err := st.PutRole("acme", jam.Role{Name: "impl", Scope: jam.Scope{Addressing: []string{"user:*", "channel:*"}}}); err != nil {
		t.Fatal(err)
	}
	k.actor = jam.Actor{ID: "a", Grants: []jam.Grant{{Project: "acme", Role: "impl"}}}
	acme, _ := jam.ProjectIDOf(st, "acme")
	k.units = jam.NewMemUnitStore(nil, nil)
	k.units.KeyPrefixes(func(ident.ID) (string, bool) { return "ACME", true })
	k.units.KeepLogs(st, nil)
	u, err := k.units.Create(context.Background(), acme, jam.UnitFields{Title: "do it", Lane: jam.LaneAutonomous, Status: jam.UnitTodo}, "user:alice")
	if err != nil {
		t.Fatal(err)
	}
	k.ticket = jam.Instance{ActorID: string(ident.New(ident.Session)), Project: "acme", Role: "impl", Unit: u.Key(), UnitID: u.ID, Phase: jam.PhaseLive}
	k.personal = jam.Instance{ActorID: string(ident.New(ident.Session)), Project: "acme", Role: "impl", Owner: "alice", OwnerID: k.alice.ID,
		SessionKind: jam.SessionKindPersonal, Phase: jam.PhaseLive}
	k.std = jam.Instance{ActorID: string(ident.New(ident.Session)), Project: "acme", Role: "impl", SessionKind: jam.SessionKindStanding, Phase: jam.PhaseLive}
	for _, inst := range []jam.Instance{k.ticket, k.personal, k.std} {
		if err := st.PutInstance(inst); err != nil {
			t.Fatal(err)
		}
	}
	k.lg = intercom.NewMemLog(nil)
	k.ic = jam.NewIntercom(st, nil, k.lg, nil, nil)
	k.ic.SetUnits(k.units)
	if err := k.ic.SetUp(k.ticket); err != nil {
		t.Fatal(err)
	}
	receipts, err := newFileReceipts(filepath.Join(t.TempDir(), "receipts.json"))
	if err != nil {
		t.Fatal(err)
	}
	k.dir = &directory{store: st, ic: k.ic, discord: k.discord.ID, receipts: receipts}
	return k
}

// send posts body from a session to addr ("" = its default channel).
// ticketChannel sets the ticket session up and returns its ticket's channel
// (its home is its own session channel).
func (k *relayKit) ticketChannel() (jam.Channel, error) {
	if err := k.ic.SetUp(k.ticket); err != nil {
		return jam.Channel{}, err
	}
	ch, _ := k.ic.TicketChannelOf(k.ticket)
	return ch, nil
}

func (k *relayKit) send(inst jam.Instance, addr, body string) intercom.Squawk {
	k.t.Helper()
	a := k.actor
	pl, err := k.ic.Plan(jam.Poster{ID: ident.ID(inst.ActorID), Session: &inst, Actor: &a}, addr, time.Now())
	if err != nil {
		k.t.Fatalf("Plan(%q): %v", addr, err)
	}
	m, err := k.ic.Post(pl, intercom.Squawk{From: ident.ID(inst.ActorID), Body: body})
	if err != nil {
		k.t.Fatal(err)
	}
	return m
}

func addresses(ds []relay.Delivery) map[string]string {
	out := map[string]string{}
	for _, d := range ds {
		out[d.Service+":"+d.Address] = d.BodyPrefix
	}
	return out
}

func wantSurfaces(t *testing.T, what string, got []relay.Delivery, want map[string]string) {
	t.Helper()
	a := addresses(got)
	if len(a) != len(want) {
		t.Fatalf("%s: surfaces = %v, want %v", what, a, want)
	}
	for k, v := range want {
		if p, ok := a[k]; !ok || p != v {
			t.Fatalf("%s: surfaces = %v, want %v", what, a, want)
		}
	}
}

// A ticket's work log is bound on nothing: its messages, a session's or a
// person's, reach no surface.
func TestSurfacesTicket(t *testing.T) {
	k := newRelayKit(t)
	m := k.send(k.ticket, "ticket:"+k.ticket.Unit, "status")
	wantSurfaces(t, "discord", k.dir.Surfaces("discord", m), nil)

	ch, _ := k.ticketChannel()
	byAlice, err := k.ic.PostTrusted(ch, intercom.Squawk{From: k.alice.ID, Body: "from /me"})
	if err != nil {
		t.Fatal(err)
	}
	wantSurfaces(t, "a person on the ticket", k.dir.Surfaces("discord", byAlice), nil)
}

func TestSurfacesChatOverDiscord(t *testing.T) {
	k := newRelayKit(t)
	label := k.ic.PartyOf(ident.ID(k.personal.ActorID)).Label
	m := k.send(k.personal, "", "done?")
	wantSurfaces(t, "personal session to its owner", k.dir.Surfaces("discord", m), map[string]string{"discord:inbox-A": label + ": "})

	group := k.send(k.std, "chat:user:alice,user:bob", "standup")
	wantSurfaces(t, "group chat", k.dir.Surfaces("discord", group), map[string]string{"discord:inbox-A": k.ic.PartyOf(ident.ID(k.std.ActorID)).Label + ": ", "discord:inbox-B": k.ic.PartyOf(ident.ID(k.std.ActorID)).Label + ": "})
	ch, _ := k.st.GetChannel(group.Channel)
	reply, err := k.ic.PostTrusted(ch, intercom.Squawk{ID: "in:discord:9", From: k.alice.ID, Body: "here", Origin: k.discord.ID, OriginRef: "inbox-A"})
	if err != nil {
		t.Fatal(err)
	}
	wantSurfaces(t, "alice's reply reaches bob, not back to her", k.dir.Surfaces("discord", reply), map[string]string{"discord:inbox-B": "alice: "})
}

// A dm with a session reaches its person in their Discord inbox: a person
// who DMed a standing session from /me gets its reply there (an older
// studio's turn end, which goes back where it was last delivered a message).
func TestSurfacesSessionDM(t *testing.T) {
	k := newRelayKit(t)
	pl, err := k.ic.PlanSessionDM(k.bob.ID, k.std.ActorID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.ic.Post(pl, intercom.Squawk{From: k.bob.ID, Body: "hello"}); err != nil {
		t.Fatal(err)
	}
	m := k.send(k.std, "", "hi bob")
	if m.Channel != pl.Channel.ID {
		t.Fatalf("the reply went to %s, want the dm %s", m.Channel, pl.Channel.ID)
	}
	wantSurfaces(t, "standing session to bob", k.dir.Surfaces("discord", m), map[string]string{"discord:inbox-B": k.ic.PartyOf(ident.ID(k.std.ActorID)).Label + ": "})
}

// An archived session channel an older Jam made is no surface's: nothing
// in it is delivered anywhere.
func TestSurfacesArchivedSessionChannel(t *testing.T) {
	k := newRelayKit(t)
	p, _ := k.st.GetProject("acme")
	ch, err := k.st.CreateChannel(jam.Channel{ProjectID: p.ID, Kind: jam.SourceSession, Key: k.std.ActorID, Label: "old"})
	if err != nil {
		t.Fatal(err)
	}
	for _, who := range []ident.ID{ident.ID(k.std.ActorID), k.bob.ID} {
		if err := k.st.JoinChannel(ch.ID, who, 0); err != nil {
			t.Fatal(err)
		}
	}
	m := intercom.Squawk{ID: "old-1", Channel: ch.ID, From: ident.ID(k.std.ActorID), Body: "from before"}
	wantSurfaces(t, "discord", k.dir.Surfaces("discord", m), nil)
}

func TestSurfacesRooms(t *testing.T) {
	k := newRelayKit(t)
	if err := putRoom(k.st, "acme", "eng", "discord", "chan-C"); err != nil {
		t.Fatal(err)
	}
	if err := putRoom(k.st, "acme", "ops", "linear", "ACME-1"); err == nil {
		t.Fatal("a room on a linear issue was bound: a room binds only a discord channel")
	}
	label := k.ic.PartyOf(ident.ID(k.std.ActorID)).Label
	wantSurfaces(t, "discord room", k.dir.Surfaces("discord", k.send(k.std, "channel:eng", "x")), map[string]string{"discord:chan-C": label + ": "})
}

// The Discord reply loop: a nag posted to alice's inbox records a receipt; her
// reply routes back into the chat as hers, replying to the nag.
func TestRouteDiscordReplyLoop(t *testing.T) {
	k := newRelayKit(t)
	nag, err := k.ic.Notify(k.personal, jam.NagMessageID(k.personal.ActorID, time.Unix(1, 0)), "still there?")
	if err != nil {
		t.Fatal(err)
	}
	surfaces := k.dir.Surfaces("discord", nag)
	fc := &fakeDiscordClient{postID: "D1"}
	s := &discordSurface{dial: func([]string) discordClient { return fc }, receipts: k.dir.receipts}
	if _, err := s.Deliver(context.Background(), surfaces[0], nag); err != nil {
		t.Fatal(err)
	}
	ev := relay.Event{ForeignID: "D2", Surface: "inbox-A", Author: "Alice", AuthorID: "111", Body: "keep", ReplyToForeign: "D1"}
	r, ok := k.dir.Route("discord", "acme", ev)
	if !ok || r.Channel != nag.Channel || r.From != k.alice.ID || r.ReplyTo != nag.ID || r.Origin != k.discord.ID || r.OriginRef != "inbox-A" {
		t.Fatalf("routed = %+v, %v", r, ok)
	}
	if err := k.dir.Post(r, intercom.Squawk{ID: "in:discord:D2", From: r.From, Body: ev.Body, ReplyTo: r.ReplyTo, Origin: r.Origin, OriginRef: r.OriginRef}); err != nil {
		t.Fatal(err)
	}
	if got := k.lg.InboxSince(ident.ID(k.personal.ActorID), 0, 0); len(got) != 1 || got[0].ReplyTo != nag.ID || got[0].From != k.alice.ID {
		t.Fatalf("the session hears alice's reply to its nag: %+v", got)
	}
	// A stranger in alice's inbox is an account, never alice (she's bound).
	if r, _ := k.dir.Route("discord", "acme", relay.Event{ForeignID: "D3", Surface: "inbox-A", Author: "Alice", AuthorID: "999", ReplyToForeign: "D1"}); r.From == k.alice.ID || r.From.Kind() != ident.Account {
		t.Fatalf("stranger = %s", r.From)
	}
}

func TestRouteDiscordAttributesUnboundInbox(t *testing.T) {
	k := newRelayKit(t)
	m := k.send(k.std, "user:bob", "hi bob")
	fc := &fakeDiscordClient{postID: "DB"}
	s := &discordSurface{dial: func([]string) discordClient { return fc }, receipts: k.dir.receipts}
	if _, err := s.Deliver(context.Background(), k.dir.Surfaces("discord", m)[0], m); err != nil {
		t.Fatal(err)
	}
	r, ok := k.dir.Route("discord", "acme", relay.Event{ForeignID: "x", Surface: "inbox-B", Author: "Robert", AuthorID: "222", ReplyToForeign: "DB"})
	if !ok || r.From != k.bob.ID {
		t.Fatalf("unbound bob in his own inbox = %+v, %v", r, ok)
	}
}

func TestRouteDiscordOtherCases(t *testing.T) {
	k := newRelayKit(t)
	if err := putRoom(k.st, "acme", "eng", "discord", "chan-C"); err != nil {
		t.Fatal(err)
	}
	room, _ := k.st.ChannelByBinding(k.discord.ID, "chan-C")
	if r, ok := k.dir.Route("discord", "acme", relay.Event{ForeignID: "1", Surface: "chan-C", Author: "Bob", AuthorID: "222"}); !ok || r.Channel != room.ID {
		t.Fatalf("a post in a room's channel goes to the room: %+v, %v", r, ok)
	}
	// A receipt from before the channel log names no conversation: the
	// reply has nowhere to go, even while its session lives (sessions have no
	// home channel to fall back on).
	if err := k.dir.receipts.Record("OLD", k.personal.ActorID, "", ""); err != nil {
		t.Fatal(err)
	}
	for name, e := range map[string]relay.Event{
		"legacy receipt":          {ForeignID: "3", Surface: "inbox-A", AuthorID: "111", ReplyToForeign: "OLD"},
		"a bot":                   {ForeignID: "4", Surface: "chan-C", AuthorID: "b", AuthorBot: true},
		"a non-reply in an inbox": {ForeignID: "5", Surface: "inbox-A", AuthorID: "111"},
		"a reply to no receipt":   {ForeignID: "6", Surface: "inbox-A", AuthorID: "111", ReplyToForeign: "nope"},
	} {
		if _, ok := k.dir.Route("discord", "acme", e); ok {
			t.Errorf("%s: must be unroutable", name)
		}
	}
}

// Jam's notices reach the owner after the session is torn down: the chat
// outlives it.
func TestReclaimNoticeDeliversAfterTeardown(t *testing.T) {
	k := newRelayKit(t)
	if err := k.st.RemoveInstance(k.personal.ActorID); err != nil {
		t.Fatal(err)
	}
	m, err := k.ic.Notify(k.personal, "", "Reclaimed your personal session")
	if err != nil {
		t.Fatal(err)
	}
	if s := k.dir.Surfaces("discord", m); len(s) != 1 || s[0].Address != "inbox-A" {
		t.Fatalf("surfaces = %+v", s)
	}
}

// A reply to a post in a room that has since been archived goes nowhere, and
// a post into an archived channel is a permanent failure (never retried).
func TestRouteDiscordArchivedRoom(t *testing.T) {
	k := newRelayKit(t)
	if err := putRoom(k.st, "acme", "eng", "discord", "chan-C"); err != nil {
		t.Fatal(err)
	}
	m := k.send(k.std, "channel:eng", "x")
	fc := &fakeDiscordClient{postID: "DR"}
	s := &discordSurface{dial: func([]string) discordClient { return fc }, receipts: k.dir.receipts}
	if _, err := s.Deliver(context.Background(), k.dir.Surfaces("discord", m)[0], m); err != nil {
		t.Fatal(err)
	}
	if err := jam.RemoveRoom(k.st, "acme", "eng"); err != nil {
		t.Fatal(err)
	}
	if _, ok := k.dir.Route("discord", "acme", relay.Event{ForeignID: "x", Surface: "chan-C", AuthorID: "111", ReplyToForeign: "DR"}); ok {
		t.Fatal("a reply into an archived room must be unroutable")
	}
	err := k.dir.Post(relay.Routed{Channel: m.Channel, From: k.alice.ID}, intercom.Squawk{ID: "in:discord:y", From: k.alice.ID, Body: "late"})
	if !errors.Is(err, relay.ErrPermanent) {
		t.Fatalf("post into an archived channel: %v, want ErrPermanent", err)
	}
}

// putRoom adds a project's room on the connection of kind service.
func putRoom(st jam.Store, project, name, service, ref string) error {
	_, _, err := jam.PutRoom(st, project, jam.RoomBody{Name: name, Connection: service, Ref: ref})
	return err
}

// A call-in notice in a room is Jam's own note: it never becomes a post in
// the room's Discord channel.
func TestSurfacesSkipCallInNotice(t *testing.T) {
	k := newRelayKit(t)
	if err := putRoom(k.st, "acme", "eng", "discord", "chan-C"); err != nil {
		t.Fatal(err)
	}
	ch, _ := k.st.ChannelByBinding(k.discord.ID, "chan-C")
	if err := k.st.JoinChannel(ch.ID, k.alice.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := k.ic.CallIn(jam.Poster{ID: k.alice.ID}, ch.ID, "user:bob"); err != nil {
		t.Fatal(err)
	}
	m := k.lg.InboxSince(k.bob.ID, 0, 0)
	if len(m) != 1 {
		t.Fatalf("bob's inbox = %+v", m)
	}
	wantSurfaces(t, "call-in notice", k.dir.Surfaces("discord", m[0]), nil)
}

// An escalation notice lands in the group of the session and the tier's
// people: it reaches each person's Discord inbox, and its copy lands in the
// work log.
func TestSurfacesEscalationNotice(t *testing.T) {
	k := newRelayKit(t)
	var members []jam.Member
	for _, u := range []jam.User{k.alice, k.bob, k.carol} {
		p, _ := k.st.GetProject("acme")
		m, ok := jam.MemberOf(k.st, p.ID, u.ID)
		if !ok {
			t.Fatal("no member")
		}
		members = append(members, m)
	}
	k.ticket.Activity = jam.ActivityWaiting
	if err := k.st.PutInstance(k.ticket); err != nil {
		t.Fatal(err)
	}
	if err := k.ic.Escalate(context.Background(), k.ticket, 0, "", members); err != nil {
		t.Fatal(err)
	}
	m := k.lg.InboxSince(k.carol.ID, 0, 0)
	if len(m) != 1 {
		t.Fatalf("carol's inbox = %+v", m)
	}
	label := k.ic.PartyOf(ident.ID(k.ticket.ActorID)).Label + ": "
	wantSurfaces(t, "discord", k.dir.Surfaces("discord", m[0]), map[string]string{"discord:inbox-A": label, "discord:inbox-B": label})
	work, ok := k.ic.TicketChannelOf(k.ticket)
	if !ok {
		t.Fatal("no work log")
	}
	inLog := k.lg.ChannelSince(work.ID, 0, 0)
	if len(inLog) == 0 || !jam.IsEscalationNotice(inLog[len(inLog)-1].ID) {
		t.Fatalf("work log = %+v", inLog)
	}
}

// Relays are paused for asks: a squawk with parts reaches no surface.
func TestSurfacesSkipAsks(t *testing.T) {
	k := newRelayKit(t)
	ch, _ := k.ticketChannel()
	ev := intercom.AskEvent{Event: intercom.AskEventAsk, Question: "Merge?", Options: []intercom.AskOption{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No"}}}
	m, err := k.ic.PostTrusted(ch, intercom.Squawk{From: ident.ID(k.ticket.ActorID), Body: "asked: Merge?", Parts: []intercom.Part{intercom.AskPart(ev)}})
	if err != nil {
		t.Fatal(err)
	}
	wantSurfaces(t, "an ask over discord", k.dir.Surfaces("discord", m), nil)
}

// subscribe gives user n push devices; it returns their endpoints.
func (k *relayKit) subscribe(u ident.ID, names ...string) []string {
	k.t.Helper()
	var out []string
	for _, n := range names {
		ep := "https://fcm.googleapis.com/fcm/send/" + n
		if err := k.st.PutPushSubscription(jam.PushSubscription{Endpoint: ep, UserID: u, P256dh: "p", Auth: "a"}); err != nil {
			k.t.Fatal(err)
		}
		out = append(out, ep)
	}
	return out
}

// pushWant is the push deliveries for endpoints of user u.
func pushWant(want map[string]string, u ident.ID, endpoints ...string) {
	for _, ep := range endpoints {
		want[push.Service+":"+push.AddressFor(ep)] = string(u)
	}
}

// Push: one delivery per (recipient, device), BodyPrefix the recipient's id;
// a person focused on the conversation is left out; no ingress.
func TestSurfacesPush(t *testing.T) {
	k := newRelayKit(t)
	k.dir.pushOn, k.dir.pushFocus = true, push.NewFocus(nil)
	aliceDevs := k.subscribe(k.alice.ID, "a1", "a2")
	bobDevs := k.subscribe(k.bob.ID, "b1", "b2")
	k.subscribe(k.carol.ID, "c1")
	m := k.send(k.std, "chat:user:alice,user:bob", "standup")

	want := map[string]string{}
	pushWant(want, k.alice.ID, aliceDevs...)
	pushWant(want, k.bob.ID, bobDevs...)
	wantSurfaces(t, "group chat", k.dir.Surfaces("push", m), want)

	k.dir.pushFocus.Set(k.bob.ID, m.Channel)
	want = map[string]string{}
	pushWant(want, k.alice.ID, aliceDevs...)
	wantSurfaces(t, "bob focused", k.dir.Surfaces("push", m), want)

	// Alice read it elsewhere before this tick: no device of hers.
	if err := k.st.CommitChannelRead(k.alice.ID, m.Channel, m.Seq); err != nil {
		t.Fatal(err)
	}
	wantSurfaces(t, "alice read it, bob focused", k.dir.Surfaces("push", m), map[string]string{})

	if p := k.dir.Projects("push"); p != nil {
		t.Fatalf("Projects(push) = %v", p)
	}
	if _, ok := k.dir.Route("push", "", relay.Event{ForeignID: "x"}); ok {
		t.Fatal("push routed an event")
	}
	k.dir.pushOn = false
	wantSurfaces(t, "push off", k.dir.Surfaces("push", m), nil)
	// The push surfaces never leak onto the others.
	k.dir.pushOn = true
	for _, d := range k.dir.Surfaces("discord", m) {
		if d.Service == push.Service {
			t.Fatalf("discord surfaces carry a push delivery: %+v", d)
		}
	}
}

// An ask notifies the people it names, in any channel kind — push is not
// paused for parts as the other relays are.
func TestSurfacesPushAsk(t *testing.T) {
	k := newRelayKit(t)
	k.dir.pushOn = true
	devs := k.subscribe(k.alice.ID, "a1")
	k.subscribe(k.bob.ID, "b1")
	ch, _ := k.ticketChannel()
	for _, u := range []ident.ID{k.alice.ID, k.bob.ID} {
		if err := k.st.JoinChannel(ch.ID, u, 1); err != nil {
			t.Fatal(err)
		}
	}
	ev := intercom.AskEvent{Event: intercom.AskEventAsk, Question: "Merge?", Of: []ident.ID{k.alice.ID},
		Options: []intercom.AskOption{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No"}}}
	m, err := k.ic.PostTrusted(ch, intercom.Squawk{From: ident.ID(k.ticket.ActorID), Body: "asked: Merge?", Parts: []intercom.Part{intercom.AskPart(ev)}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	pushWant(want, k.alice.ID, devs...)
	wantSurfaces(t, "an ask on a ticket", k.dir.Surfaces("push", m), want)
	plain := k.send(k.ticket, "ticket:"+k.ticket.Unit, "just progress")
	wantSurfaces(t, "a ticket message", k.dir.Surfaces("push", plain), nil)
}

// pushSender answers by endpoint: 404 for the dead ones, 201 otherwise.
type pushSender struct {
	mu   sync.Mutex
	dead map[string]bool
	sent []string
}

func (s *pushSender) Send(_ context.Context, _ []byte, sub jam.PushSubscription, _ push.SendOptions) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, sub.Endpoint)
	if s.dead[sub.Endpoint] {
		return 404, nil
	}
	return 201, nil
}

// One dead device among a person's: the 404 prunes it, the healthy one is
// pushed, and the push mark moves past the squawk.
func TestPushEngineDeadEndpoint(t *testing.T) {
	k := newRelayKit(t)
	k.dir.pushOn = true
	devs := k.subscribe(k.alice.ID, "dead", "healthy")
	dir := t.TempDir()
	markers, err := newFileMarkers(filepath.Join(dir, "markers.json"))
	if err != nil {
		t.Fatal(err)
	}
	cursors, err := newFileCursors(filepath.Join(dir, "cursors.json"))
	if err != nil {
		t.Fatal(err)
	}
	m := k.send(k.personal, "", "done?") // alice's personal session to her
	sender := &pushSender{dead: map[string]bool{devs[0]: true}}
	r := pushReader{store: k.st, ic: k.ic}
	surf := &push.Surface{Store: k.st, Sender: sender, Payload: pushPayload(r, nil, func(ident.ID) int { return 0 }, true)}
	eng := relay.New(surf, k.lg, markers, cursors, k.dir, relay.Config{EgressEnabled: true, EgressPoll: 5 * time.Millisecond, IngressPoll: time.Hour}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { eng.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for markers.Egress("push").LastSeq < m.Seq {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("push mark stuck at %d, want %d", markers.Egress("push").LastSeq, m.Seq)
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	subs := k.st.PushSubscriptions(k.alice.ID)
	if len(subs) != 1 || subs[0].Endpoint != devs[1] || subs[0].LastOKAt.IsZero() {
		t.Fatalf("alice's devices = %+v", subs)
	}
	sender.mu.Lock()
	defer sender.mu.Unlock()
	if len(sender.sent) != 2 {
		t.Fatalf("sends = %v", sender.sent)
	}
}
