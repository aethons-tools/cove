package adminui

import (
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
)

// newImage reports one current image tag for every role, so a studio raised
// on another tag is stale.
type newImage struct{}

func (newImage) CurrentImage(project, role, manager string) (jam.CurrentImage, error) {
	return jam.CurrentImage{HasKit: true, Tag: "img:new"}, nil
}

// attnFixture: project acme with one studio per trouble (lost, teardown
// stuck, egress failing, stale image, healthy, and a teardown too young to
// be stuck), a role naming a missing kit and one
// naming a missing model-spec, an escalation target naming nobody; Jam with
// an unparseable kit and two destinations whose git routes conflict in one
// role; project beta with nothing wrong.
func attnFixture(t *testing.T) jam.Store {
	t.Helper()
	st := jam.NewMemStore()
	for _, p := range []string{"acme", "beta"} {
		if err := st.CreateProject(p); err != nil {
			t.Fatal(err)
		}
	}
	for _, i := range []jam.Instance{
		{ActorID: "s-lost", Project: "acme", Role: "dev", Phase: jam.PhaseLost},
		{ActorID: "s-term", Project: "acme", Role: "dev", Phase: jam.PhaseTerminating,
			TeardownSince: time.Now().Add(-6 * time.Minute), TeardownError: "teardown launcher: context deadline exceeded"},
		{ActorID: "s-term-new", Project: "acme", Role: "dev", Phase: jam.PhaseTerminating, TeardownSince: time.Now().Add(-2 * time.Minute)},
		{ActorID: "s-egress", Project: "acme", Role: "dev", Phase: jam.PhaseLive, EgressFailures: 2},
		{ActorID: "s-stale", Project: "acme", Role: "dev", Phase: jam.PhaseLive, ImageTag: "img:old"},
		{ActorID: "s-ok", Project: "acme", Role: "dev", Phase: jam.PhaseLive, ImageTag: "img:new"},
		{ActorID: "s-beta", Project: "beta", Role: "w", Phase: jam.PhaseLive, ImageTag: "img:new"},
	} {
		if err := st.PutInstance(i); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.PushKit("bad", "listen: :443"); err != nil { // not a studio kit
		t.Fatal(err)
	}
	for _, d := range []jam.Destination{
		{Name: "git-a", Endpoints: []jam.Endpoint{{Name: "git-a", Route: "/git-a/", Upstream: "https://github.com", Git: true}}},
		{Name: "git-b", Endpoints: []jam.Endpoint{{Name: "git-b", Route: "/git-b/", Upstream: "https://github.com", Git: true}}},
	} {
		if err := st.AddDestination(d); err != nil {
			t.Fatal(err)
		}
	}
	// A kit removed after a role bound it (RemoveKit doesn't check users).
	if _, err := st.PushKit("ghost", "kind: studio\n"); err != nil {
		t.Fatal(err)
	}
	for _, r := range []jam.Role{
		{Name: "dev", Scope: jam.Scope{Destinations: []string{"git-a", "git-b"}}},
		{Name: "nokit", Kit: "ghost"},
		{Name: "nospec", ModelSpec: "ghost-spec"},
	} {
		if err := st.PutRole("acme", r); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.RemoveKit("ghost"); err != nil {
		t.Fatal(err)
	}
	if err := st.PutRole("beta", jam.Role{Name: "w"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetEscalationPolicy("acme", "", []jam.EscalationTier{{Targets: []string{"user:ghost"}, Timeout: time.Minute}}); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestAttention(t *testing.T) {
	items := attention(attnFixture(t), newImage{})
	got := map[string]attnItem{}
	for _, it := range items {
		if _, dup := got[it.Scope+"|"+it.Tab+"|"+it.Subject]; dup {
			t.Errorf("duplicate item %+v", it)
		}
		got[it.Scope+"|"+it.Tab+"|"+it.Subject] = it
	}
	for key, want := range map[string]struct {
		kind attnKind
		why  string
	}{
		"acme|agents|s-lost":                     {attnBroken, "lost"},
		"acme|agents|s-term":                     {attnBroken, "teardown stuck since "},
		"acme|agents|s-egress":                   {attnBroken, "egress re-apply failing (2)"},
		"acme|agents|s-stale":                    {attnStale, "image stale"},
		"acme|agents|acme/nokit":                 {attnConfig, "kit ghost not found"},
		"acme|agents|acme/nospec":                {attnConfig, "model-spec ghost-spec not found"},
		"acme|escalation|escalation::user:ghost": {attnConfig, "user:ghost"},
		"|specs|kit:bad":                         {attnConfig, "does not parse"},
		"|specs|dest:git-a":                      {attnConfig, "conflicts"},
		"|specs|dest:git-b":                      {attnConfig, "conflicts"},
	} {
		it, ok := got[key]
		if !ok {
			t.Errorf("missing %s", key)
			continue
		}
		if it.Kind != want.kind || !strings.Contains(it.Why, want.why) || it.Href == "" {
			t.Errorf("%s = %+v, want kind %s, why containing %q, an href", key, it, want.kind, want.why)
		}
		delete(got, key)
	}
	for key := range got {
		t.Errorf("unexpected item %s", key) // s-ok, s-term-new, s-beta and beta are healthy
	}
	if items[0].Scope != "" || items[len(items)-1].Scope != "acme" {
		t.Errorf("Jam's items come first, then each project's")
	}
}

// A teardown more than jam.TeardownStuckAfter old is listed with when it
// began and its last error; a younger one, or one with no start recorded,
// isn't listed at all.
func TestAttentionStuckTeardown(t *testing.T) {
	st := jam.NewMemStore()
	if err := st.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	since := time.Now().Add(-jam.TeardownStuckAfter - time.Minute).Truncate(time.Second)
	for _, i := range []jam.Instance{
		{ActorID: "s-stuck", Project: "acme", Role: "dev", Phase: jam.PhaseTerminating, Manager: "m1",
			TeardownSince: since, TeardownError: "teardown launcher: manager m1: context deadline exceeded"},
		{ActorID: "s-young", Project: "acme", Role: "dev", Phase: jam.PhaseTerminating, TeardownSince: time.Now().Add(-time.Minute)},
		{ActorID: "s-unstamped", Project: "acme", Role: "dev", Phase: jam.PhaseTerminating},
	} {
		if err := st.PutInstance(i); err != nil {
			t.Fatal(err)
		}
	}
	want := "s-stuck: teardown stuck since " + since.UTC().Format(time.RFC3339) + ": teardown launcher: manager m1: context deadline exceeded"
	items := attention(st, newImage{})
	if len(items) != 1 || items[0].Subject != "s-stuck" || items[0].Kind != attnBroken || items[0].Why != want {
		t.Fatalf("attention = %+v, want one broken item for s-stuck: %q", items, want)
	}
}

// A recovery held on its manager says where and why, and that Restart moves
// it, rather than a bare "recovering".
func TestAttentionHeldRecovery(t *testing.T) {
	st := jam.NewMemStore()
	if err := st.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	if err := st.PutInstance(jam.Instance{ActorID: "s-held", Project: "acme", Role: "dev", Phase: jam.PhaseRecovering, Manager: "m1",
		Recovery: &jam.Recovery{InPlace: true, Held: "m1 is not in role dev's placement"}}); err != nil {
		t.Fatal(err)
	}
	want := "s-held: recovery held on m1 (m1 is not in role dev's placement); Restart moves it and drops its state"
	for _, it := range attention(st, newImage{}) {
		if it.Subject == "s-held" {
			if it.Kind != attnBroken || it.Why != want {
				t.Fatalf("item = %+v; want broken, why %q", it, want)
			}
			return
		}
	}
	t.Fatal("no item for the held session")
}

func TestBadgeOf(t *testing.T) {
	if b := badgeOf(nil); b.N != 0 {
		t.Errorf("no items: %+v", b)
	}
	b := badgeOf([]attnItem{{Kind: attnStale}, {Kind: attnConfig}, {Kind: attnStale}})
	if b.N != 3 || b.Red || b.Title != "2 out of date · 1 config" {
		t.Errorf("amber badge = %+v", b)
	}
	b = badgeOf([]attnItem{{Kind: attnStale}, {Kind: attnBroken}})
	if b.N != 2 || !b.Red || b.Title != "1 broken · 1 out of date" {
		t.Errorf("red badge = %+v", b)
	}
}

// A target named twice in one chain is one item.
func TestAttentionEscalationDedupe(t *testing.T) {
	st := jam.NewMemStore()
	if err := st.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetEscalationPolicy("acme", "", []jam.EscalationTier{
		{Targets: []string{"user:ghost"}, Timeout: time.Minute},
		{Targets: []string{"user:ghost"}, Timeout: time.Minute},
	}); err != nil {
		t.Fatal(err)
	}
	if items := attention(st, nil); len(items) != 1 || items[0].Subject != "escalation::user:ghost" {
		t.Errorf("items = %+v, want one escalation::user:ghost", items)
	}
}

// A kit whose current version the tree migration kept broken says so, not
// "does not parse"; its reason is the kit page's, not the card's.
func TestAttentionBrokenKit(t *testing.T) {
	st := jam.NewMemStore()
	if err := st.PutKitDocs([]jam.Kit{{Name: "old", Current: 1, Broken: map[int]string{1: "its base.context is not valid base64"}}}, jam.KitObjects{}); err != nil {
		t.Fatal(err)
	}
	items := attention(st, newImage{})
	if len(items) != 1 || items[0].Subject != "kit:old" || items[0].Kind != attnConfig || items[0].Why != "kit old v1 could not be migrated to a tree" {
		t.Fatalf("items = %+v", items)
	}
}
