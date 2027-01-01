package jam

import (
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
)

// peopleFixture is project acme chatting over discord with alice (bound to
// 111, inbox-A, @alice.h), bob (unbound, inbox-B), carol (bound to 333) and
// dave (unbound) sharing an inbox, and a room bound to team-ch.
func peopleFixture(t *testing.T) (*MemStore, Project) {
	t.Helper()
	s := NewMemStore()
	if err := s.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	disc := func(addr, uid string) []DeliveryProfile {
		return []DeliveryProfile{{Service: "discord", Address: addr, UserID: uid}}
	}
	for _, h := range []Human{
		{Name: "alice", Handle: "alice.h", Login: "auth0|a", Delivery: disc("inbox-A", "111")},
		{Name: "bob", Delivery: disc("inbox-B", "")},
		{Name: "carol", Delivery: disc("shared", "333")},
		{Name: "dave", Delivery: disc("shared", "")},
	} {
		if err := AddPerson(s, "acme", h); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := PutRoom(s, "acme", RoomBody{Name: "team", Connection: "discord", Ref: "team-ch"}); err != nil {
		t.Fatal(err)
	}
	p, _ := s.GetProject("acme")
	return s, p
}

func TestMembers(t *testing.T) {
	s, p := peopleFixture(t)
	ms := MembersOf(s, p.ID)
	if len(ms) != 4 || ms[0].User.Name != "alice" || ms[0].Handle != "alice.h" || ms[0].DiscordUID != "111" || ms[1].DiscordUID != "" {
		t.Fatalf("members = %+v", ms)
	}
	if inbox, ok := ms[0].Inbox("discord"); !ok || inbox != "inbox-A" {
		t.Fatalf("alice's inbox = %q, %v", inbox, ok)
	}
	if m, ok := MemberByLogin(s, "acme", "auth0|a"); !ok || m.User.Name != "alice" {
		t.Fatalf("by login = %+v, %v", m, ok)
	}
	for _, login := range []string{"", "auth0|nobody"} {
		if _, ok := MemberByLogin(s, "acme", login); ok {
			t.Errorf("login %q must not match", login)
		}
	}
	other, _ := s.CreateUser(User{Name: "eve"})
	if _, ok := MemberOf(s, p.ID, other.ID); ok {
		t.Fatal("a non-member is no member")
	}
}

func TestMemberOfCopiesDelivery(t *testing.T) {
	s, p := peopleFixture(t)
	ms := MembersOf(s, p.ID)
	if len(ms) == 0 || len(ms[0].Delivery) == 0 {
		t.Fatalf("fixture members = %+v", ms)
	}
	want := ms[0].Delivery[0].Address
	ms[0].Delivery[0].Address = "MUTATED"
	if again := MembersOf(s, p.ID); again[0].Delivery[0].Address != want {
		t.Fatalf("MemberOf leaked a live Delivery slice: %+v", again[0].Delivery)
	}
}

// Final fix 2: a member's tracker @-handle is per tracker kind — on a
// GitHub-tracked Jam the github login, not the linear handle that happens
// to be first; and a roster handle links to the tracker's kind.
func TestMemberHandleOnTrackerKind(t *testing.T) {
	s := NewMemStore()
	if err := s.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	gh, err := s.CreateConnection(Connection{Kind: "github", Name: "github"})
	if err != nil {
		t.Fatal(err)
	}
	// A roster handle on a Jam whose only tracker is github: a github account.
	if err := AddPerson(s, "acme", Human{Name: "alice", Handle: "alice-gh"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.ConnectionOfKind("linear"); ok {
		t.Fatal("a roster handle created a linear connection on a github-tracked Jam")
	}
	if a, ok := s.AccountByHandle(gh.ID, "alice-gh"); !ok || a.UserID == "" {
		t.Fatalf("alice-gh on github = %+v, %v; want alice's linked account", a, ok)
	}
	// alice gains a linear handle too (a linear connection now exists).
	uid, _ := s.LookupName(ident.User, "alice")
	if err := linkPersonAccount(s, "linear", uid, Account{Handle: "alice.lin"}); err != nil {
		t.Fatal(err)
	}
	p, _ := s.GetProject("acme")
	m, ok := MemberOf(s, p.ID, uid)
	if !ok {
		t.Fatal("no member")
	}
	if got := m.HandleOn("github"); got != "alice-gh" {
		t.Errorf("HandleOn(github) = %q; want alice-gh", got)
	}
	if got := m.HandleOn("linear"); got != "" {
		t.Errorf("HandleOn(linear) = %q; want none: a handle is a code host login", got)
	}
	if m.Handle != "alice-gh" {
		t.Errorf("Handle = %q; want alice-gh", m.Handle)
	}
	if got := m.HandleOn("discord"); got != "" {
		t.Errorf("HandleOn(discord) = %q; want none", got)
	}
}
