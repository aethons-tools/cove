package jam

import (
	"errors"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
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
