package jam

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam/condition"
	"github.com/aethons-tools/cove/internal/jam/gitsource"
	"github.com/aethons-tools/cove/internal/jam/gitsource/gittest"
)

const behindKitYML = "kind: studio\nname: web-dev\nprompt: hi\n"

// trackServed serves a repo with web/kit.yml and tracks it as web-dev with
// a real fetcher; update commits more files to main.
func trackServed(t *testing.T, opts ...gittest.Option) (*MemStore, *gitsource.Fetcher, func(map[string]string) string) {
	t.Helper()
	url, _, update := gittest.Serve(t, map[string]string{"web/kit.yml": behindKitYML}, opts...)
	st := NewMemStore()
	f := &gitsource.Fetcher{Timeout: 30 * time.Second}
	if _, err := TrackKit(context.Background(), st, f, nil, "web-dev", gitsource.Source{Repo: url, Dir: "web", Ref: "main"}, time.Unix(10, 0)); err != nil {
		t.Fatal(err)
	}
	return st, f, update
}

func TestKitSourceCheckerCurrentRaisesNothing(t *testing.T) {
	st, f, _ := trackServed(t)
	conds := condition.New(condition.Options{})
	c := &KitSourceChecker{Store: st, Resolver: f, Conditions: conds}
	c.Resolve(context.Background())
	if open := conds.Open(); len(open) != 0 {
		t.Fatalf("open = %+v; want none for a current kit", open)
	}
}

func TestKitSourceCheckerBehindThenSyncClears(t *testing.T) {
	st, f, update := trackServed(t)
	head := update(map[string]string{"web/README": "new\n"})
	conds := condition.New(condition.Options{})
	c := &KitSourceChecker{Store: st, Resolver: f, Conditions: conds}
	c.Resolve(context.Background())
	got, ok := conds.Get("kit.source.behind:web-dev")
	if !ok {
		t.Fatalf("kit.source.behind:web-dev not open; open = %+v", conds.Open())
	}
	if got.Severity != condition.Info || !strings.Contains(got.Detail, head) || !strings.Contains(got.Fix, "jam kit sync web-dev") {
		t.Errorf("condition = %+v", got)
	}
	k, _ := st.GetKit("web-dev")
	if k.Source.Commit == head {
		t.Fatal("the check synced the kit")
	}

	if _, err := SyncKit(context.Background(), st, f, nil, "web-dev", time.Unix(20, 0)); err != nil {
		t.Fatal(err)
	}
	c.Evaluate() // no network: the last resolution against the synced kit
	if conds.IsOpen("kit.source.behind:web-dev") {
		t.Fatal("still behind after sync")
	}
}

func TestKitSourceCheckerUntrackAndRemoveClear(t *testing.T) {
	for _, tc := range []struct {
		name string
		drop func(st *MemStore) error
	}{
		{"untrack", func(st *MemStore) error { return UntrackKit(st, nil, "web-dev") }},
		{"remove", func(st *MemStore) error { return st.RemoveKit("web-dev") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, f, update := trackServed(t)
			update(map[string]string{"web/README": "new\n"})
			conds := condition.New(condition.Options{})
			c := &KitSourceChecker{Store: st, Resolver: f, Conditions: conds}
			c.Resolve(context.Background())
			if !conds.IsOpen("kit.source.behind:web-dev") {
				t.Fatal("not behind before " + tc.name)
			}
			if err := tc.drop(st); err != nil {
				t.Fatal(err)
			}
			c.Evaluate()
			if conds.IsOpen("kit.source.behind:web-dev") {
				t.Fatalf("still behind after %s", tc.name)
			}
		})
	}
}

func TestKitSourceCheckerUnreachableRedactsAndClears(t *testing.T) {
	const token = "s3cr3t-t0ken-value"
	url, _, _ := gittest.Serve(t, map[string]string{"web/kit.yml": behindKitYML}, gittest.WithAuth("git", token))
	st := NewMemStore()
	good := &gitsource.Fetcher{Timeout: 30 * time.Second, Creds: gitsource.Creds{{Prefix: url, Name: "kits", Value: token}}}
	if _, err := TrackKit(context.Background(), st, good, nil, "web-dev", gitsource.Source{Repo: url, Dir: "web", Ref: "main"}, time.Unix(10, 0)); err != nil {
		t.Fatal(err)
	}
	wrong := &gitsource.Fetcher{Timeout: 30 * time.Second, Creds: gitsource.Creds{{Prefix: url, Name: "kits", Value: "wrong-" + token}}}
	conds := condition.New(condition.Options{})
	c := &KitSourceChecker{Store: st, Resolver: wrong, Conditions: conds}
	c.Resolve(context.Background())
	got, ok := conds.Get("kit.source.unreachable:web-dev")
	if !ok {
		t.Fatalf("kit.source.unreachable:web-dev not open; open = %+v", conds.Open())
	}
	if got.Severity != condition.Warning || conds.IsOpen("kit.source.behind:web-dev") {
		t.Errorf("condition = %+v, open = %+v", got, conds.Open())
	}
	if text := got.Summary + got.Detail + got.Fix; strings.Contains(text, token) {
		t.Errorf("condition text holds the token: %q", text)
	}

	c.Resolver = good
	c.Resolve(context.Background())
	if open := conds.Open(); len(open) != 0 {
		t.Fatalf("open = %+v; want none once the repo resolves", open)
	}
}

// countingResolver answers every ref with commit and counts resolves by
// repo and ref.
type countingResolver struct {
	mu     sync.Mutex
	commit string
	calls  map[gitsource.Source]int
}

func (r *countingResolver) Resolve(_ context.Context, src gitsource.Source) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls[src]++
	return r.commit, nil
}

func TestKitSourceCheckerResolvesOncePerRepoAndRef(t *testing.T) {
	st := NewMemStore()
	f := newFakeFetcher(t, map[string]string{"main": "c1"}, map[string]map[string]string{"c1": {
		"web/kit.yml": behindKitYML,
		"api/kit.yml": "kind: studio\nname: api-dev\nprompt: hi\n",
	}})
	for name, dir := range map[string]string{"web-dev": "web", "api-dev": "api"} {
		if _, err := TrackKit(context.Background(), st, f, nil, name, gitsource.Source{Repo: "https://github.com/acme/kits", Dir: dir, Ref: "main"}, time.Unix(10, 0)); err != nil {
			t.Fatal(err)
		}
	}
	r := &countingResolver{commit: "c2", calls: map[gitsource.Source]int{}}
	conds := condition.New(condition.Options{})
	(&KitSourceChecker{Store: st, Resolver: r, Conditions: conds}).Resolve(context.Background())
	if want := (gitsource.Source{Repo: "https://github.com/acme/kits", Ref: "main"}); len(r.calls) != 1 || r.calls[want] != 1 {
		t.Errorf("resolves = %v; want one of %v", r.calls, want)
	}
	if got := conds.OpenKeys(KitSourceBehindKind); len(got) != 2 {
		t.Errorf("behind = %v; want both kits", got)
	}
}

func TestKitSourceCheckerRunOff(t *testing.T) {
	r := &countingResolver{calls: map[gitsource.Source]int{}}
	done := make(chan struct{})
	go func() {
		(&KitSourceChecker{Store: NewMemStore(), Resolver: r, Conditions: condition.New(condition.Options{})}).Run(context.Background(), 0, time.Minute, nil)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run with interval 0 did not return")
	}
}

func TestKitSourceCheckerUnreachableHost(t *testing.T) {
	st := NewMemStore()
	f := newFakeFetcher(t, map[string]string{"main": "c1"}, map[string]map[string]string{"c1": {"web/kit.yml": behindKitYML}})
	// A loopback port nothing listens on: the repo can't be reached.
	src := gitsource.Source{Repo: "http://127.0.0.1:1/r.git", Dir: "web", Ref: "main"}
	if _, err := TrackKit(context.Background(), st, f, nil, "web-dev", src, time.Unix(10, 0)); err != nil {
		t.Fatal(err)
	}
	conds := condition.New(condition.Options{})
	c := &KitSourceChecker{Store: st, Resolver: &gitsource.Fetcher{Timeout: 10 * time.Second}, Conditions: conds}
	c.Resolve(context.Background())
	got, ok := conds.Get("kit.source.unreachable:web-dev")
	if !ok || !strings.Contains(got.Detail, "http://127.0.0.1:1/r.git//web@main") {
		t.Fatalf("unreachable = %+v, %v; open = %+v", got, ok, conds.Open())
	}
}
