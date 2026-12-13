package jam

import (
	"errors"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/ticketkey"
)

// newGitLabICFixture is newICFixture on a GitLab-tracked Jam: its linear
// connection removed, its tracker the gitlab connection "gl-acme", and the
// ticket session on group/sub/board#7 (a nested-group project).
func newGitLabICFixture(t *testing.T, addressing ...string) *icFixture {
	t.Helper()
	f := newICFixture(t, addressing...)
	if err := f.store.RemoveConnection(f.tracker.ID); err != nil {
		t.Fatal(err)
	}
	gl, err := f.store.CreateConnection(Connection{Kind: "gitlab", Name: "gl-acme"})
	if err != nil {
		t.Fatal(err)
	}
	f.tracker = gl
	f.ticket.Unit = "Group/Sub/Board#007"
	if err := f.store.PutInstance(f.ticket); err != nil {
		t.Fatal(err)
	}
	f.ic = NewIntercom(f.store, func(ident.ID) (ident.ID, bool) { return f.tracker.ID, true }, f.log, func() int64 { return f.tail }, nil)
	if err := f.ic.SetUp(f.ticket); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestGitLabTicketChannel(t *testing.T) {
	f := newGitLabICFixture(t)
	ch, ok := f.store.ChannelByKey(f.project.ID, SourceWork, string(f.tracker.ID)+"/group/sub/board#7")
	if !ok || ch.Label != "group/sub/board#7" || len(ch.Bindings) != 1 || ch.Bindings[0].Ref != "group/sub/board#7" {
		t.Fatalf("ticket channel = %+v, %v; want group/sub/board#7's", ch, ok)
	}
	if unit, ok := TicketUnit(f.store, f.tracker.ID, "GROUP/sub/board#07"); !ok || unit != "group/sub/board#7" {
		t.Fatalf("TicketUnit = %q, %v", unit, ok)
	}
	for _, unit := range []string{"board#7", "ACME-7", "group/../board#7", "group//board#7"} {
		if got, ok := TicketUnit(f.store, f.tracker.ID, unit); ok {
			t.Errorf("TicketUnit(%q) = %q; want none", unit, got)
		}
	}
}

// work:<key> on a gitlab tracker: the key, nested groups and all, is
// matched whole and authorized by its canonical spelling.
func TestPlanGitLabWorkTargets(t *testing.T) {
	f := newGitLabICFixture(t, "ticket:*")
	own := f.mustPlan(f.ticket, "work:group/sub/board#7")
	for _, addr := range []string{
		"work:group/sub/board#7", "work:Group/Sub/Board#007", "ticket:group/sub/board#7",
		"work:gl-acme/group/sub/board#7", "work:" + string(f.tracker.ID) + "/GROUP/sub/board#7",
	} {
		if got := f.mustPlan(f.standing, addr); got.Channel.ID != own.Channel.ID {
			t.Fatalf("%s → %s; want %s", addr, got.Channel.ID, own.Channel.ID)
		}
	}
	if _, err := f.plan(f.standing, "work:group/sub/board#9"); !errors.Is(err, ErrSendUnresolved) {
		t.Fatalf("a ticket with no log: %v", err)
	}
	for _, addr := range []string{"work:group/sub/board#x", "work:group/../board#7"} {
		_, err := f.plan(f.standing, addr)
		if !errors.Is(err, ErrSendUnresolved) || !errors.Is(err, ticketkey.ErrGitLab) || strings.Contains(err.Error(), "board#") {
			t.Fatalf("malformed key %s: %v; want the fixed ErrGitLab", addr, err)
		}
	}

	// Authorized by the canonical key: a glob on the group reaches it, one
	// on another group doesn't, whatever the address's spelling.
	for glob, want := range map[string]error{
		"ticket:group/*": nil, "ticket:Group/sub/board#07": nil, "ticket:other/*": ErrSendDenied, "ticket:group/sub/board#8": ErrSendDenied,
	} {
		g := newGitLabICFixture(t, glob)
		if _, err := g.plan(g.standing, "work:GROUP/Sub/board#0007"); !errors.Is(err, want) {
			t.Errorf("glob %s: work:GROUP/Sub/board#0007 → %v; want %v", glob, err, want)
		}
	}
	// A session's own ticket needs no addressing.
	none := newGitLabICFixture(t, "ticket:other/*")
	if _, err := none.plan(none.ticket, "work:group/sub/board#7"); err != nil {
		t.Fatalf("own ticket: %v", err)
	}
}

func TestGitLabRoomBindingIsCanonical(t *testing.T) {
	f := newGitLabICFixture(t)
	v, _, err := PutRoom(f.store, "acme", RoomBody{Name: "eng", Connection: "gl-acme", Ref: "Group/Sub/Board#03"})
	if err != nil {
		t.Fatalf("PutRoom: %v", err)
	}
	if _, ok := f.store.ChannelByBinding(f.tracker.ID, "group/sub/board#3"); !ok {
		t.Fatalf("room %+v not bound to group/sub/board#3", v)
	}
	if _, _, err := PutRoom(f.store, "acme", RoomBody{Name: "bad", Connection: "gl-acme", Ref: "board#3"}); !errors.Is(err, ticketkey.ErrGitLab) {
		t.Fatalf("PutRoom(board#3) = %v; want ErrGitLab", err)
	}
}

// A connection named after the GitLab group (connection group, project
// group/sub/board) doesn't capture the key: the whole ref is tried as a
// key on the tracker first, and the scoped form still works.
func TestPlanGitLabKeyWhoseGroupNamesAConnection(t *testing.T) {
	f := newGitLabICFixture(t, "ticket:*")
	if _, err := f.store.CreateConnection(Connection{Kind: "gitlab", Name: "group"}); err != nil {
		t.Fatal(err)
	}
	own := f.mustPlan(f.ticket, "work:group/sub/board#7")
	for _, addr := range []string{"work:group/sub/board#7", "work:Group/Sub/Board#07", "work:gl-acme/group/sub/board#7"} {
		if got := f.mustPlan(f.standing, addr); got.Channel.ID != own.Channel.ID {
			t.Fatalf("%s → %s; want %s", addr, got.Channel.ID, own.Channel.ID)
		}
	}
	// With no log for the whole key, a first segment naming a connection
	// still scopes the ref to it.
	if _, err := f.plan(f.standing, "work:group/sub/board#9"); !errors.Is(err, ErrSendUnresolved) {
		t.Fatalf("no log either way: %v", err)
	}
}

// With a connection named after the GitLab group, a poster the whole key's
// glob doesn't cover gets the same answer whether or not the key has a
// work log: the log is never looked up for it, so 403 vs 404 can't show
// which keys have logs.
func TestPlanGitLabKeyFirstIsNoLogOracle(t *testing.T) {
	for _, glob := range []string{"ticket:sub/*", "ticket:group/sub/board#8", "session:*"} {
		f := newGitLabICFixture(t, glob)
		if _, err := f.store.CreateConnection(Connection{Kind: "gitlab", Name: "group"}); err != nil {
			t.Fatal(err)
		}
		_, withLog := f.plan(f.standing, "work:group/sub/board#7")
		_, noLog := f.plan(f.standing, "work:group/sub/board#9")
		if withLog == nil || noLog == nil || withLog.Error() != noLog.Error() {
			t.Errorf("glob %s: with a log %v, without %v; want the same refusal", glob, withLog, noLog)
		}
	}
}

// With the tracker's project known (serve's SetTrackerRepo), another
// project's key is no ticket on the tracker, and a room can't be bound to
// it — nothing could ever be delivered there.
func TestTrackerProjectScopesGitLabBindingsAndTickets(t *testing.T) {
	f := newGitLabICFixture(t, "ticket:*")
	SetTrackerRepo(f.tracker.ID, "Group/Sub/Board")
	t.Cleanup(func() { SetTrackerRepo(f.tracker.ID, "") })
	if unit, ok := TicketUnit(f.store, f.tracker.ID, "group/other#7"); ok {
		t.Fatalf("TicketUnit(group/other#7) = %q; want none on the group/sub/board tracker", unit)
	}
	if unit, ok := TicketUnit(f.store, f.tracker.ID, "GROUP/sub/board#07"); !ok || unit != "group/sub/board#7" {
		t.Fatalf("TicketUnit(GROUP/sub/board#07) = %q, %v; want group/sub/board#7", unit, ok)
	}
	_, _, err := PutRoom(f.store, "acme", RoomBody{Name: "eng", Connection: "gl-acme", Ref: "group/other#3"})
	if !errors.Is(err, ticketkey.ErrOtherRepo) || strings.Contains(err.Error(), "group/other") {
		t.Fatalf("room on another project = %v; want the fixed ErrOtherRepo", err)
	}
	if _, _, err := PutRoom(f.store, "acme", RoomBody{Name: "eng", Connection: "gl-acme", Ref: "Group/Sub/Board#3"}); err != nil {
		t.Fatalf("room on the tracker's project: %v", err)
	}
	// Another project's key is unresolved, not malformed.
	if _, err := f.plan(f.standing, "work:group/other/board#7"); !errors.Is(err, ErrSendUnresolved) || errors.Is(err, ticketkey.ErrGitLab) {
		t.Fatalf("work:group/other/board#7 = %v; want unresolved, not malformed", err)
	}
	if c, ok := TrackerConnection(f.store); !ok || c.ID != f.tracker.ID {
		t.Fatalf("TrackerConnection = %+v, %v; want serve's gitlab tracker", c, ok)
	}
}

// A reply needs no addressing on a 404 as on a 403, for every target kind
// (COV-705). Under a glob that covers only the scoped spelling
// (ticket:sub/*), work:group/sub/board#7 is read as connection group's key
// sub/board#7, which has no log (404); the reply lookup reads it whole, as
// the tracker's log. So it posts there once the session was delivered a
// message in it, and stays 404 until then.
func TestPlanReplyOn404WorkAndWorker(t *testing.T) {
	f := newGitLabICFixture(t, "ticket:sub/*", "channel:*")
	group, err := f.store.CreateConnection(Connection{Kind: "gitlab", Name: "group"})
	if err != nil {
		t.Fatal(err)
	}
	log := f.mustPlan(f.ticket, "work:group/sub/board#7").Channel
	room := f.mustPlan(f.standing, "channel:eng").Channel
	if _, err := f.ic.PostTrusted(room, intercom.Squawk{From: f.alice.ID, Body: "elsewhere"}); err != nil {
		t.Fatal(err)
	}
	for _, addr := range []string{"work:group/sub/board#7", "ticket:group/sub/board#7"} {
		if _, err := f.plan(f.standing, addr); !errors.Is(err, ErrSendUnresolved) {
			t.Fatalf("%s before delivery = %v; want ErrSendUnresolved", addr, err)
		}
	}
	// channel: has no such case: the room's lookup is the same either way,
	// so a missing room stays 404, whatever the session was delivered.
	if _, err := f.plan(f.standing, "channel:gone"); !errors.Is(err, ErrSendUnresolved) {
		t.Fatalf("channel:gone = %v; want ErrSendUnresolved", err)
	}
	if err := f.store.JoinChannel(log.ID, ident.ID(f.standing.ActorID), f.tail); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ic.PostTrusted(log, intercom.Squawk{From: f.alice.ID, Body: "for you"}); err != nil {
		t.Fatal(err)
	}
	for _, addr := range []string{"work:group/sub/board#7", "ticket:group/sub/board#7"} {
		if p := f.mustPlan(f.standing, addr); p.Channel.ID != log.ID {
			t.Fatalf("%s after delivery → %s; want the log %s", addr, p.Channel.ID, log.ID)
		}
	}
	// Another key with no log stays 404.
	if _, err := f.plan(f.standing, "work:group/sub/board#9"); !errors.Is(err, ErrSendUnresolved) {
		t.Fatalf("work:group/sub/board#9 = %v; want ErrSendUnresolved", err)
	}

	// worker:: with connection group on another project, sub/board#7 is no
	// ticket there (404, not the 409 of a ticket with no log); the reply
	// lookup finds the dm with the tracker log's worker once the session
	// was delivered a message in it.
	SetTrackerRepo(group.ID, "other/project")
	t.Cleanup(func() { SetTrackerRepo(group.ID, "") })
	if _, err := f.plan(f.standing, "worker:group/sub/board#7"); !errors.Is(err, ErrSendUnresolved) {
		t.Fatalf("worker: before delivery = %v; want ErrSendUnresolved", err)
	}
	dm, err := f.ic.chat(f.project, []ident.ID{ident.ID(f.standing.ActorID), ident.ID(f.ticket.ActorID)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.plan(f.standing, "worker:group/sub/board#7"); !errors.Is(err, ErrSendUnresolved) {
		t.Fatalf("worker: with an undelivered dm = %v; want ErrSendUnresolved", err)
	}
	if _, err := f.ic.PostTrusted(dm, intercom.Squawk{From: ident.ID(f.ticket.ActorID), Body: "ping"}); err != nil {
		t.Fatal(err)
	}
	if p := f.mustPlan(f.standing, "worker:group/sub/board#7"); p.Channel.ID != dm.ID {
		t.Fatalf("worker: after delivery → %s; want the dm %s", p.Channel.ID, dm.ID)
	}
	// The worker addressing itself has no conversation to reply in: 404.
	if _, err := f.plan(f.ticket, "worker:group/sub/board#7"); !errors.Is(err, ErrSendUnresolved) {
		t.Fatalf("the worker addressing itself = %v; want ErrSendUnresolved", err)
	}
}
