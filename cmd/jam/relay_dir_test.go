package main

import (
	"context"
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

// relayKit is project acme, with members alice, bob and carol; a ticket
// session on unit ACME-1 of Jam's own, a personal
// session alice started, and a standing one — over a channel log, the
// intercom, its units and the relay directory.
type relayKit struct {
	t                     *testing.T
	st                    *jam.MemStore
	lg                    *intercom.Log
	ic                    *jam.Intercom
	dir                   *directory
	units                 *jam.MemUnitStore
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
		{Name: "alice", Handle: "alice.h"},
		{Name: "bob"},
		{Name: "carol", Handle: "carol.h"},
	} {
		if err := jam.AddPerson(st, "acme", h); err != nil {
			t.Fatal(err)
		}
	}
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
	k.dir = &directory{store: st, ic: k.ic}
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
	// Push is the only service: no other has a surface.
	k.dir.pushOn = true
	wantSurfaces(t, "another service", k.dir.Surfaces("discord", m), nil)
}

// An ask notifies the people it names, in any channel kind: push is not
// paused for parts.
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
