package jam

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam/modelspec"
)

const (
	upgradePlugin = "protophor@aethons-tools"
	commitBefore  = "1111111111111111111111111111111111111111"
	commitAfter   = "2222222222222222222222222222222222222222"
)

// pluginUpgradeKit is upgradeKit with role default/dev bound to a model-spec
// naming upgradePlugin, which last resolved to commitBefore, and a launcher
// whose image tag follows the plugin's stored commit, as the build digest
// does (model-spec-harness.md#plugin-releases). The resolver now finds
// commitAfter: the plugin's commit moved.
func pluginUpgradeKit(t *testing.T) (http.Handler, Store, *Supervisor, *FakePluginResolver, string) {
	t.Helper()
	h, store, sup, fl, _, id := upgradeKit(t)
	spec := modelspec.Default("anthropic")
	spec.Name = "with-plugin"
	spec.Claude.Plugins = []string{upgradePlugin}
	if err := store.PutModelSpec(spec); err != nil {
		t.Fatal(err)
	}
	role, _ := store.GetRole("default", "dev")
	role.ModelSpec = spec.Name
	if err := store.PutRole("default", role); err != nil {
		t.Fatal(err)
	}
	if err := store.PutPluginRev(PluginRev{Plugin: upgradePlugin, Commit: commitBefore}); err != nil {
		t.Fatal(err)
	}
	fl.asmFn = func() string {
		c, _ := store.PluginRev(upgradePlugin)
		return "asm1-" + c[:4]
	}
	// The session runs the image of the plugin's last resolution.
	inst, _ := store.GetInstance(id)
	cur, err := sup.CurrentImage("default", "dev", inst.Manager)
	if err != nil {
		t.Fatal(err)
	}
	inst.ImageTag = cur.Tag
	if err := store.PutInstance(inst); err != nil {
		t.Fatal(err)
	}
	if got := ImageStatus(sup, inst); got != "ok" {
		t.Fatalf("before the release: image %s, want ok", got)
	}
	res := &FakePluginResolver{Commits: map[string]string{upgradePlugin: commitAfter}}
	sup.SetPluginResolver(res)
	return h, store, sup, res, id
}

// A standing upgrade request right after the plugin's commit moved resolves
// the session's plugins first, so it finds the image stale and answers 202
// queued, not "already current".
func TestStandingUpgradeResolvesPluginsFirst(t *testing.T) {
	h, store, sup, res, id := pluginUpgradeKit(t)
	code, got, body := postUpgrade(t, h, upgradePath)
	if code != http.StatusAccepted || !got.Pending || got.State != UpgradeQueued {
		t.Fatalf("upgrade = %d %s, want 202 queued", code, body)
	}
	if calls := res.Calls(); len(calls) != 1 || !slices.Equal(calls[0], []string{upgradePlugin}) {
		t.Fatalf("resolver calls = %v, want one for the session's plugins", calls)
	}
	if c, _ := store.PluginRev(upgradePlugin); c != commitAfter {
		t.Fatalf("stored commit = %s, want the new resolution %s", c, commitAfter)
	}
	if _, ok := sup.upgrades[id]; !ok {
		t.Fatalf("queued = %v, want %s", sup.upgrades, id)
	}
}

// A session upgrade request (any kind) resolves the plugins first too.
func TestSessionUpgradeResolvesPluginsFirst(t *testing.T) {
	_, store, sup, _, id := pluginUpgradeKit(t)
	got, err := UpgradeSession(context.Background(), store, sup, id, false)
	if err != nil || !got.Pending || got.State != UpgradeQueued {
		t.Fatalf("upgrade = %+v, %v; want queued", got, err)
	}
	if c, _ := store.PluginRev(upgradePlugin); c != commitAfter {
		t.Fatalf("stored commit = %s, want %s", c, commitAfter)
	}
}

// A plugin the resolver can't resolve keeps its last resolution, and the
// request still answers: here "already current", on the image it runs.
func TestUpgradeResolveFailureStillAnswers(t *testing.T) {
	h, store, sup, res, id := pluginUpgradeKit(t)
	res.Errs = map[string]error{upgradePlugin: errors.New("git host unreachable")}
	code, got, body := postUpgrade(t, h, upgradePath)
	if code != http.StatusOK || got.Pending || got.Reason != "already current" {
		t.Fatalf("upgrade = %d %s, want 200 already current", code, body)
	}
	if c, _ := store.PluginRev(upgradePlugin); c != commitBefore {
		t.Fatalf("stored commit = %s, want the last resolution %s", c, commitBefore)
	}
	if _, ok := sup.upgrades[id]; ok {
		t.Fatal("an already-current session must not be queued")
	}
}

// slowResolver blocks until its context ends, recording the deadline it had.
type slowResolver struct{ deadline time.Duration }

func (r *slowResolver) ResolveAll(ctx context.Context) (map[string]string, map[string]error) {
	return r.Resolve(ctx, nil)
}

func (r *slowResolver) Resolve(ctx context.Context, plugins []string) (map[string]string, map[string]error) {
	if d, ok := ctx.Deadline(); ok {
		r.deadline = time.Until(d)
	}
	<-ctx.Done()
	errs := map[string]error{}
	for _, p := range plugins {
		errs[p] = ctx.Err()
	}
	return nil, errs
}

// The resolve is bounded by pluginResolveTimeout: a slow git host gives up
// and the request answers.
func TestUpgradeResolveIsBounded(t *testing.T) {
	_, store, sup, _, id := pluginUpgradeKit(t)
	slow := &slowResolver{}
	sup.SetPluginResolver(slow)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(10*time.Millisecond, cancel) // stands in for the timeout
	got, err := UpgradeSession(ctx, store, sup, id, false)
	if err != nil || got.Reason != "already current" {
		t.Fatalf("upgrade = %+v, %v; want already current", got, err)
	}
	if slow.deadline <= 0 || slow.deadline > pluginResolveTimeout {
		t.Fatalf("resolve deadline in %v, want within %v", slow.deadline, pluginResolveTimeout)
	}
}
