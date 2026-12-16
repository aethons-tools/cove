package jam

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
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
	var logs bytes.Buffer
	sup.log = slog.New(slog.NewTextHandler(&logs, nil))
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
	if l := logs.String(); !strings.Contains(l, "level=WARN") || !strings.Contains(l, upgradePlugin) || !strings.Contains(l, "git host unreachable") {
		t.Fatalf("logs = %q, want a warning naming the plugin and its error", l)
	}
}

// stuckResolver holds every Resolve, ignoring its context, until release is
// closed — a resolver busy with its own plugin check behind a lock.
type stuckResolver struct {
	release  chan struct{}
	returned chan struct{}
}

func (r *stuckResolver) ResolveAll(ctx context.Context) (map[string]string, map[string]error) {
	return r.Resolve(ctx, nil)
}

func (r *stuckResolver) Resolve(context.Context, []string) (map[string]string, map[string]error) {
	defer close(r.returned)
	<-r.release
	return map[string]string{upgradePlugin: commitAfter}, nil
}

// The request waits for the resolve at most pluginResolveTimeout, even when
// the resolver ignores its context, then answers from the stored resolution;
// the resolve still stores its commit when it finishes.
func TestUpgradeResolveIsBounded(t *testing.T) {
	_, store, sup, _, id := pluginUpgradeKit(t)
	defer func(d time.Duration) { pluginResolveTimeout = d }(pluginResolveTimeout)
	pluginResolveTimeout = 50 * time.Millisecond
	stuck := &stuckResolver{release: make(chan struct{}), returned: make(chan struct{})}
	sup.SetPluginResolver(stuck)
	type answer struct {
		res UpgradeResult
		err error
	}
	answered := make(chan answer, 1)
	go func() {
		res, err := UpgradeSession(context.Background(), store, sup, id, false)
		answered <- answer{res, err}
	}()
	select {
	case a := <-answered:
		if a.err != nil || a.res.Reason != "already current" {
			t.Fatalf("upgrade = %+v, %v; want already current", a.res, a.err)
		}
	case <-time.After(5 * time.Second):
		close(stuck.release)
		t.Fatal("the upgrade request waited on a stuck resolve past its timeout")
	}
	close(stuck.release)
	<-stuck.returned
	deadline := time.Now().Add(5 * time.Second)
	for {
		if c, _ := store.PluginRev(upgradePlugin); c == commitAfter {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the late resolve's commit was never stored")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A standing request the supervisor would refuse is refused before the
// resolve, so it doesn't wait for it.
func TestStandingUpgradeRefusedBeforeResolve(t *testing.T) {
	h, _, sup, res, _ := pluginUpgradeKit(t)
	sup.standingUp.(*fakeStanding).err = ErrStandingResetPending
	code, _, body := postUpgrade(t, h, upgradePath)
	if code != http.StatusConflict {
		t.Fatalf("upgrade = %d %s, want 409", code, body)
	}
	if calls := res.Calls(); len(calls) != 0 {
		t.Fatalf("resolver calls = %v, want none for a refused request", calls)
	}
}
