package jam

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam/modelspec"
)

// A stored plugin commit feeds the build digest: resolving a plugin the
// role's model-spec names to a new commit changes the tag (the studio shows
// stale), while the same commit again, or a commit for a plugin the spec
// doesn't name, keeps it. A raise then runs the new image.
func TestPluginCommitChangesImageTag(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive, asm: "asm1"}
	sup, store := imageKit(t, fl)
	plugin := modelspec.DefaultClaudePlugins()[0]
	put := func(p, c string) {
		t.Helper()
		if err := store.PutPluginRev(PluginRev{Plugin: p, Commit: c, ResolvedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	current := func() CurrentImage {
		t.Helper()
		cur, err := sup.CurrentImage("default", "dev", "")
		if err != nil {
			t.Fatal(err)
		}
		return cur
	}
	inst, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	if fl.gotSpec.Kit != inst.Kit || current().Tag != inst.ImageTag {
		t.Fatal("a raise and the image status disagree before any resolution")
	}

	put("other@claude-plugins-official", strings.Repeat("9", 40))
	if s := summaryImage(t, store, sup, "w1"); s != "ok" {
		t.Fatalf("a plugin the spec doesn't name changed the image: %q", s)
	}

	put(plugin, strings.Repeat("a", 40))
	moved := current()
	if moved.Tag == inst.ImageTag {
		t.Fatal("a stored commit kept the tag")
	}
	if s := summaryImage(t, store, sup, "w1"); s != "stale" {
		t.Fatalf("after a plugin release = %q, want stale", s)
	}

	put(plugin, strings.Repeat("a", 40)) // resolved again, unchanged
	if got := current(); got.Tag != moved.Tag {
		t.Fatalf("an unchanged commit changed the tag: %q → %q", moved.Tag, got.Tag)
	}

	inst2, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w2", Project: "default", Role: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	if inst2.ImageTag != moved.Tag || summaryImage(t, store, sup, "w2") != "ok" {
		t.Fatalf("raise after the release ran %q, want %q", inst2.ImageTag, moved.Tag)
	}
	def, ok, err := ResolveKitDefinition(store, inst2.Kit, sup.harnessFor(fl.gotSpec))
	if err != nil || !ok || def.Harness.PluginCommits[plugin] != strings.Repeat("a", 40) {
		t.Fatalf("raised harness = %+v (%v, %v)", def.Harness, ok, err)
	}
}

// A build the plugin seed's commit check fails resolves the moved plugin
// again and stores its new commit, so the next attempt builds it; a failure
// that names no moved plugin resolves nothing.
func TestBuildWithMovedPluginResolvesItAgain(t *testing.T) {
	plugin := modelspec.DefaultClaudePlugins()[0]
	old, fresh := strings.Repeat("a", 40), strings.Repeat("b", 40)
	fl := &fakeLauncher{liveness: LivenessAlive, asm: "asm1", notReadyOnce: true, prepareState: KitReady,
		prepareErr: errors.New("prepare kit web: build: exit status 1: seed-plugins.sh: plugin " + plugin +
			" moved: expected " + old + ", installed " + fresh)}
	sup, store := imageKit(t, fl)
	res := &FakePluginResolver{Commits: map[string]string{plugin: fresh}}
	sup.SetPluginResolver(res)
	if err := store.PutPluginRev(PluginRev{Plugin: plugin, Commit: old, ResolvedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "dev"}); err == nil {
		t.Fatal("the raise succeeded over a failed build")
	}
	if fl.preparedDef.Harness.PluginCommits[plugin] != old {
		t.Fatalf("built %+v, want the stored commit", fl.preparedDef.Harness)
	}
	if calls := res.Calls(); len(calls) != 1 || !slices.Equal(calls[0], []string{plugin}) {
		t.Fatalf("resolver calls = %q, want [[%s]]", calls, plugin)
	}
	if c, _ := store.PluginRev(plugin); c != fresh {
		t.Fatalf("stored commit = %s, want %s", c, fresh)
	}

	fl.prepareErr, fl.prepareCalls = nil, 0
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w2", Project: "default", Role: "dev"}); err != nil {
		t.Fatal(err)
	}
	if fl.preparedDef.Harness.PluginCommits[plugin] != fresh {
		t.Fatalf("retry built %+v, want the new commit", fl.preparedDef.Harness)
	}

	fl.prepareErr, fl.prepareCalls = errors.New("exit status 1"), 0
	_, _, _, _ = sup.Raise(context.Background(), RaiseSpec{ActorID: "w3", Project: "default", Role: "dev"})
	if n := len(res.Calls()); n != 1 {
		t.Fatalf("a build failure without a moved plugin resolved again (%d calls)", n)
	}
}

// A moved plugin that resolves to anything but a full lowercase commit keeps
// its stored resolution, with a warning: storing it would fail every build
// that names it, with no moved line to resolve it again.
func TestBuildWithMovedPluginSkipsMalformedCommit(t *testing.T) {
	plugin := modelspec.DefaultClaudePlugins()[0]
	old, fresh := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for _, bad := range []string{"bbbbbbb", strings.ToUpper(fresh)} {
		fl := &fakeLauncher{liveness: LivenessAlive, asm: "asm1", notReadyOnce: true, prepareState: KitReady,
			prepareErr: errors.New("prepare kit web: build: exit status 1: seed-plugins.sh: plugin " + plugin +
				" moved: expected " + old + ", installed " + fresh)}
		sup, store := imageKit(t, fl)
		var logs syncBuffer
		sup.log = slog.New(slog.NewTextHandler(&logs, nil))
		sup.SetPluginResolver(&FakePluginResolver{Commits: map[string]string{plugin: bad}})
		if err := store.PutPluginRev(PluginRev{Plugin: plugin, Commit: old, ResolvedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		_, _, _, _ = sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "dev"})
		if c, _ := store.PluginRev(plugin); c != old {
			t.Fatalf("%s: stored commit = %s, want the last resolution %s", bad, c, old)
		}
		if l := logs.String(); !strings.Contains(l, "level=WARN") || !strings.Contains(l, plugin) || !strings.Contains(l, "40 lowercase hex") {
			t.Fatalf("%s: logs = %q, want a warning naming the plugin", bad, l)
		}
	}
}

// A moved line for a plugin the spec doesn't name (a kit's RUN step can print
// one) resolves and stores nothing, with a warning; a named plugin on the same
// build still resolves again.
func TestBuildWithMovedPluginIgnoresUnnamedPlugin(t *testing.T) {
	plugin, forged := modelspec.DefaultClaudePlugins()[0], "forged@claude-plugins-official"
	old, fresh := strings.Repeat("a", 40), strings.Repeat("b", 40)
	fl := &fakeLauncher{liveness: LivenessAlive, asm: "asm1", notReadyOnce: true, prepareState: KitReady,
		prepareErr: errors.New("prepare kit web: build: exit status 1: seed-plugins.sh: plugin " + forged +
			" moved: expected " + old + ", installed " + fresh + "\nseed-plugins.sh: plugin " + plugin +
			" moved: expected " + old + ", installed " + fresh)}
	sup, store := imageKit(t, fl)
	var logs syncBuffer
	sup.log = slog.New(slog.NewTextHandler(&logs, nil))
	res := &FakePluginResolver{Commits: map[string]string{plugin: fresh, forged: fresh}}
	sup.SetPluginResolver(res)
	if err := store.PutPluginRev(PluginRev{Plugin: plugin, Commit: old, ResolvedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	_, _, _, _ = sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "dev"})
	if calls := res.Calls(); len(calls) != 1 || !slices.Equal(calls[0], []string{plugin}) {
		t.Fatalf("resolver calls = %q, want [[%s]]", calls, plugin)
	}
	if c, ok := store.PluginRev(forged); ok {
		t.Fatalf("stored %s for a plugin the spec doesn't name", c)
	}
	if c, _ := store.PluginRev(plugin); c != fresh {
		t.Fatalf("stored commit = %s, want %s", c, fresh)
	}
	if l := logs.String(); !strings.Contains(l, "level=WARN") || !strings.Contains(l, forged) {
		t.Fatalf("logs = %q, want a warning naming the forged plugin", l)
	}

	// Only a forged line: nothing is resolved at all.
	fl.prepareErr = errors.New("seed-plugins.sh: plugin " + forged + " moved: expected " + old + ", installed " + fresh)
	fl.prepareCalls = 0
	_, _, _, _ = sup.Raise(context.Background(), RaiseSpec{ActorID: "w2", Project: "default", Role: "dev"})
	if n := len(res.Calls()); n != 1 {
		t.Fatalf("a forged moved line alone resolved again (%d calls)", n)
	}
	if _, ok := store.PluginRev(forged); ok {
		t.Fatal("stored a plugin the spec doesn't name")
	}
}
