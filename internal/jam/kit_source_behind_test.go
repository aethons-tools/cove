package jam

import (
	"context"
	"errors"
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
	if open := conds.Open(); len(open) != 0 {
		t.Fatalf("open after one failed check = %+v; want none until %d in a row", open, KitSourceUnreachableAfter)
	}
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

// stubResolver answers every resolve with its current commit or error.
type stubResolver struct {
	mu     sync.Mutex
	commit string
	err    error
}

func (r *stubResolver) set(commit string, err error) {
	r.mu.Lock()
	r.commit, r.err = commit, err
	r.mu.Unlock()
}

func (r *stubResolver) Resolve(context.Context, gitsource.Source) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.commit, r.err
}

// stubTracked tracks web-dev from a fake repo at commit c1.
func stubTracked(t *testing.T) (*MemStore, *fakeFetcher) {
	t.Helper()
	st := NewMemStore()
	f := newFakeFetcher(t, map[string]string{"main": "c1"}, map[string]map[string]string{"c1": {"web/kit.yml": behindKitYML}})
	if _, err := TrackKit(context.Background(), st, f, nil, "web-dev", gitsource.Source{Repo: "https://github.com/acme/kits", Dir: "web", Ref: "main"}, time.Unix(10, 0)); err != nil {
		t.Fatal(err)
	}
	return st, f
}

// The source moves on again between the check and a sync: the synced kit is
// not judged by the older resolution.
func TestKitSourceCheckerSyncPastTheCheckClears(t *testing.T) {
	st, f := stubTracked(t)
	r := &stubResolver{commit: "c2"}
	conds := condition.New(condition.Options{})
	c := &KitSourceChecker{Store: st, Resolver: r, Conditions: conds}
	c.Resolve(context.Background())
	if !conds.IsOpen("kit.source.behind:web-dev") {
		t.Fatal("not behind after the check")
	}
	f.commit("main", "c3", map[string]string{"web/kit.yml": behindKitYML + "# c3\n"})
	if _, err := SyncKit(context.Background(), st, f, nil, "web-dev", time.Unix(20, 0)); err != nil {
		t.Fatal(err)
	}
	c.Evaluate()
	if open := conds.Open(); len(open) != 0 {
		t.Fatalf("open after a sync past the check = %+v; want none", open)
	}
	r.set("c3", nil)
	c.Resolve(context.Background())
	if open := conds.Open(); len(open) != 0 {
		t.Fatalf("open after the next check = %+v; want none", open)
	}
}

func TestKitSourceCheckerBehindThenUnreachable(t *testing.T) {
	st, _ := stubTracked(t)
	r := &stubResolver{commit: "c2"}
	conds := condition.New(condition.Options{})
	c := &KitSourceChecker{Store: st, Resolver: r, Conditions: conds}
	c.Resolve(context.Background())
	if got := conds.OpenKeys(KitSourceBehindKind); len(got) != 1 {
		t.Fatalf("behind = %v", got)
	}
	r.set("", errors.New("git fetch failed: connection refused"))
	for range KitSourceUnreachableAfter {
		c.Resolve(context.Background())
	}
	if behind, unreachable := conds.OpenKeys(KitSourceBehindKind), conds.OpenKeys(KitSourceUnreachableKind); len(behind) != 0 || len(unreachable) != 1 {
		t.Fatalf("behind = %v, unreachable = %v; want only unreachable", behind, unreachable)
	}
	r.set("c2", nil)
	c.Resolve(context.Background())
	if behind, unreachable := conds.OpenKeys(KitSourceBehindKind), conds.OpenKeys(KitSourceUnreachableKind); len(behind) != 1 || len(unreachable) != 0 {
		t.Fatalf("behind = %v, unreachable = %v; want only behind", behind, unreachable)
	}
}

// Off clears what an earlier run left open (conditions survive restarts).
func TestKitSourceCheckerRunOffClears(t *testing.T) {
	st, _ := stubTracked(t)
	conds := condition.New(condition.Options{})
	conds.Raise(condition.Condition{Key: "kit.source.behind:web-dev", Severity: condition.Info, Summary: "s"})
	conds.Raise(condition.Condition{Key: "kit.source.unreachable:web-dev", Severity: condition.Warning, Summary: "s"})
	done := make(chan struct{})
	go func() {
		(&KitSourceChecker{Store: st, Resolver: &stubResolver{commit: "c2"}, Conditions: conds}).Run(context.Background(), 0, time.Minute, nil)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run with interval 0 did not return")
	}
	if open := conds.Open(); len(open) != 0 {
		t.Fatalf("open after Run off = %+v; want none", open)
	}
}

func TestKitSourceCheckerRunLoop(t *testing.T) {
	st, _ := stubTracked(t)
	r := &stubResolver{commit: "c2"}
	conds := condition.New(condition.Options{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		(&KitSourceChecker{Store: st, Resolver: r, Conditions: conds}).Run(ctx, 20*time.Millisecond, 5*time.Millisecond, nil)
		close(done)
	}()
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s; open = %+v", what, conds.Open())
			}
		}
	}
	waitFor("behind", func() bool { return conds.IsOpen("kit.source.behind:web-dev") })
	if err := UntrackKit(st, nil, "web-dev"); err != nil {
		t.Fatal(err)
	}
	waitFor("cleared after untrack", func() bool { return len(conds.Open()) == 0 })
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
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
	c.Resolve(context.Background())
	got, ok := conds.Get("kit.source.unreachable:web-dev")
	if !ok || !strings.Contains(got.Detail, "http://127.0.0.1:1/r.git//web@main") {
		t.Fatalf("unreachable = %+v, %v; open = %+v", got, ok, conds.Open())
	}
}
