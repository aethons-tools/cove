package launcher

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/backend"
	"github.com/aethons-tools/cove/internal/connect"
	"github.com/aethons-tools/cove/internal/harnessinstall"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/sessionctx"
	"github.com/aethons-tools/cove/internal/runner"
	"github.com/aethons-tools/cove/internal/sshargs"
	"github.com/aethons-tools/cove/internal/studio"
)

// testKitRef is the prepared studio kit the raise-path tests run from; its image
// tag is l.imageTag(ref) (jam-kit:<Digest>-<asm>).
var testKitRef = jam.KitRef{ID: "web", Version: 1, Digest: studio.BuildDigest(studio.StudioKit{Kind: studio.Kind}, harnessinstall.Default())}

// readyInv is an inventory with testKitRef already prepared.
func readyInv() *fakeInv {
	i := &fakeInv{}
	i.set(testKitRef, true)
	return i
}

// fakeImageID is the image id the fake builders return: a well-formed
// sha256:<64 hex> image id, as docker reports one.
const fakeImageID = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

type fakeOps struct {
	ran         bool
	runName     string
	runImage    string
	runDigest   string
	runAddHost  []string
	runHostIP   string
	runLabels   []string
	containers  map[string]map[string]string // name -> labels (ListContainers)
	volLabels   map[string]map[string]string // CreateVolume name -> labels
	runMounts   []backend.Mount
	removed     string
	volsRemoved []string // RemoveVolumes names, across calls
	volsErr     error
	created     []string // CreateVolume "name label…" records, in order
	createdRan  bool     // RunEphemeral had run when a volume was created
	createErr   error
	listed      map[string]string // ListVolumes result
	listedKey   string            // ListVolumes key
	listedMatch []string          // ListVolumes match filters
	paused      string
	unpaused    string
	status      backend.State
	statusErr   error
	runErr      error
	runDocker   bool // RunEphemeral's docker: Sysbox, the cache volume and systemd

	// KitImageBuilder scripting/recording.
	builds       int
	builtTag     string
	builtBase    string
	builtArgs    map[string]string
	buildErr     error
	hasImage     map[string]bool
	hasImageAsks []string // HasKitImage tags, in order
	resolvedBase string   // ResolveKitBase returns this (default "blessed-default")
	resolvedFrom string   // the declaredBase ResolveKitBase was asked about

	resolvedTarBase string // ResolveKitBaseTar returns this (default "blessed-tar-base")
	resolvedTar     []byte // the context tar bytes ResolveKitBaseTar was streamed
	resolveTarErr   error  // when set, ResolveKitBaseTar fails (gate-fail simulation)

	// Chain stages: ResolveKitBaseTarOn records each call and, like the real
	// backend, makes the stage present (hasBase) once its gate passes.
	stages      []stageCall
	stageErrAt  int // 1-based ResolveKitBaseTarOn call that fails (gate-fail); 0 = none
	hasBase     map[string]bool
	hasBaseAsks []string
}

// stageCall is one recorded ResolveKitBaseTarOn.
type stageCall struct {
	parent, stage string
	tar           []byte
}

func (f *fakeOps) RunEphemeral(image, digest, name string, labels []string, dns, addHosts []string, hostIP string, docker bool, mounts ...backend.Mount) (backend.Instance, error) {
	f.ran, f.runName, f.runImage, f.runDigest, f.runAddHost, f.runMounts = true, name, image, digest, addHosts, mounts
	f.runLabels, f.runHostIP, f.runDocker = labels, hostIP, docker
	if f.runErr != nil {
		return backend.Instance{}, f.runErr
	}
	return backend.Instance{Container: name, Image: image}, nil
}
func (f *fakeOps) BuildKitImage(buildDir, tag, base string, buildArgs map[string]string, noCache bool) (string, error) {
	f.builds++
	f.builtTag, f.builtBase, f.builtArgs = tag, base, buildArgs
	if f.buildErr != nil {
		return "", f.buildErr
	}
	return fakeImageID, nil
}
func (f *fakeOps) HasKitImage(tag string) (bool, error) {
	f.hasImageAsks = append(f.hasImageAsks, tag)
	return f.hasImage[tag], nil
}
func (f *fakeOps) ResolveKitBase(declaredBase string) (string, error) {
	f.resolvedFrom = declaredBase
	if f.resolvedBase != "" {
		return f.resolvedBase, nil
	}
	return "blessed-default", nil
}
func (f *fakeOps) ResolveKitBaseTar(ctx io.Reader) (string, error) {
	b, _ := io.ReadAll(ctx)
	f.resolvedTar = b
	if f.resolveTarErr != nil {
		return "", f.resolveTarErr
	}
	if f.resolvedTarBase != "" {
		return f.resolvedTarBase, nil
	}
	return "blessed-tar-base", nil
}
func (f *fakeOps) ResolveKitBaseTarOn(ctx io.Reader, parentRef, stageTag string) (string, error) {
	b, _ := io.ReadAll(ctx)
	f.stages = append(f.stages, stageCall{parent: parentRef, stage: stageTag, tar: b})
	if f.stageErrAt == len(f.stages) {
		return "", errors.New("base does not descend from any blessed jam-studio-base")
	}
	if f.hasBase == nil {
		f.hasBase = map[string]bool{}
	}
	f.hasBase[stageTag] = true
	return stageTag, nil
}
func (f *fakeOps) HasKitBase(tag string) (bool, error) {
	f.hasBaseAsks = append(f.hasBaseAsks, tag)
	return f.hasBase[tag], nil
}
func (f *fakeOps) Dial(container string) (backend.Endpoint, func(), error) {
	return backend.Endpoint{Host: "127.0.0.1", Port: 2222, User: "agent"}, func() {}, nil
}
func (f *fakeOps) RemoveContainer(name string) error { f.removed = name; return nil }
func (f *fakeOps) CreateVolume(name string, labels ...string) error {
	f.created = append(f.created, strings.Join(append([]string{name}, labels...), " "))
	f.createdRan = f.createdRan || f.ran
	if f.volLabels == nil {
		f.volLabels = map[string]map[string]string{}
	}
	f.volLabels[name] = parseLabels(labels)
	return f.createErr
}
func (f *fakeOps) ListVolumes(key string, match ...string) (map[string]string, error) {
	f.listedKey, f.listedMatch = key, match
	if f.listed == nil && f.volLabels != nil {
		return filterLabelled(f.volLabels, key, match), nil
	}
	return f.listed, nil
}

func (f *fakeOps) ListContainers(key string, match ...string) (map[string]string, error) {
	return filterLabelled(f.containers, key, match), nil
}

func parseLabels(labels []string) map[string]string {
	m := map[string]string{}
	for _, l := range labels {
		k, v, _ := strings.Cut(l, "=")
		m[k] = v
	}
	return m
}

// filterLabelled maps name -> labels[key] for entries carrying key and every
// "k=v" match.
func filterLabelled(all map[string]map[string]string, key string, match []string) map[string]string {
	out := map[string]string{}
next:
	for name, ls := range all {
		v, ok := ls[key]
		if !ok {
			continue
		}
		for _, m := range match {
			k, want, _ := strings.Cut(m, "=")
			if got, has := ls[k]; !has || got != want {
				continue next
			}
		}
		out[name] = v
	}
	return out
}
func (f *fakeOps) RemoveVolumes(names ...string) error {
	f.volsRemoved = append(f.volsRemoved, names...)
	return f.volsErr
}

func (f *fakeOps) Pause(name string) error                           { f.paused = name; return nil }
func (f *fakeOps) Unpause(name string) error                         { f.unpaused = name; return nil }
func (f *fakeOps) GetStatus(container string) (backend.State, error) { return f.status, f.statusErr }

// failingRunner is a Runner whose Run/RunStdin always error, for exercising the
// Raise cleanup-on-launch-failure path (there is no built-in runner.Failing()).
type failingRunner struct{}

func (failingRunner) Run(name string, args ...string) error { return errors.New("boom") }
func (failingRunner) RunEnv(extraEnv []string, name string, args ...string) error {
	return errors.New("boom")
}
func (failingRunner) Output(name string, args ...string) (string, error) {
	return "", errors.New("boom")
}
func (failingRunner) OutputEnv(extraEnv []string, name string, args ...string) (string, error) {
	return "", errors.New("boom")
}
func (failingRunner) Probe(name string, args ...string) error { return errors.New("boom") }
func (failingRunner) RunStdin(stdin io.Reader, name string, args ...string) error {
	return errors.New("boom")
}
func (failingRunner) RunIO(stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error {
	return errors.New("boom")
}

func newLauncher(ops *fakeOps) *Launcher {
	return New(Config{
		Ops: ops, Runner: &runner.Fake{},
		JamHost: "jam.example.com", RuntimeAddr: "jam.example.com:443",
		IdentityFile: "k", KnownHostsDir: "/kh",
		Inventory: readyInv(),
		clock:     &fakeClock{}, // injected no-op wait-for-sshd
	})
}

func TestRaiseRunsDialsLaunches(t *testing.T) {
	ops := &fakeOps{}
	l := newLauncher(ops)
	loc, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "w1", Kit: testKitRef, Prompt: "go"}, jam.LaunchCreds{IdentityToken: "t", LaunchSecret: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if !ops.ran || ops.runName != "jam-studio-w1" || ops.runImage != l.imageTag(testKitRef) {
		t.Fatalf("RunEphemeral not called correctly: %+v", ops)
	}
	if len(ops.runAddHost) != 1 || ops.runAddHost[0] != "jam.example.com" {
		t.Fatalf("addHosts = %v, want [jam.example.com]", ops.runAddHost)
	}
	if loc != "jam-studio-w1" {
		t.Fatalf("location = %q, want jam-studio-w1", loc)
	}
}

// A kit-referenced raise whose kit is not in the launcher's inventory returns
// ErrKitNotReady and creates NO container — the supervisor prepares it and
// retries. l.imageTag(spec.Kit) is never run.
func TestRaiseKitNotReady(t *testing.T) {
	ops := &fakeOps{}
	l := New(Config{
		Ops: ops, Runner: &runner.Fake{},
		JamHost: "h", RuntimeAddr: "h:443", IdentityFile: "k", KnownHostsDir: "/kh",
		Inventory: &fakeInv{}, // empty: nothing prepared
		clock:     &fakeClock{},
	})
	_, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "a", Kit: testKitRef}, jam.LaunchCreds{})
	if !errors.Is(err, ErrKitNotReady) {
		t.Fatalf("want ErrKitNotReady, got %v", err)
	}
	if ops.ran {
		t.Fatal("no container may be created on a not-ready kit")
	}
}

// A studio raise with no kit (empty KitRef) errors and creates no container —
// studio raises always carry a kit.
func TestRaiseRequiresKit(t *testing.T) {
	ops := &fakeOps{}
	l := New(Config{
		Ops: ops, Runner: &runner.Fake{},
		JamHost: "h", RuntimeAddr: "h:443", IdentityFile: "k", KnownHostsDir: "/kh",
		Inventory: &fakeInv{},
		clock:     &fakeClock{},
	})
	_, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "a"}, jam.LaunchCreds{})
	if err == nil || !strings.Contains(err.Error(), "no kit") {
		t.Fatalf("want a no-kit error, got %v", err)
	}
	if ops.ran {
		t.Fatal("no container may be created without a kit")
	}
}

// A studio ref with an empty build-digest is rejected (it would yield the invalid
// image tag "jam-kit:") and creates no container.
func TestRaiseRejectsEmptyDigest(t *testing.T) {
	ops := &fakeOps{}
	l := New(Config{
		Ops: ops, Runner: &runner.Fake{},
		JamHost: "h", RuntimeAddr: "h:443", IdentityFile: "k", KnownHostsDir: "/kh",
		Inventory: &fakeInv{},
		clock:     &fakeClock{},
	})
	_, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "a", Kit: jam.KitRef{ID: "web", Version: 1}}, jam.LaunchCreds{})
	if err == nil || !strings.Contains(err.Error(), "no build-digest") {
		t.Fatalf("want a no-build-digest error, got %v", err)
	}
	if ops.ran {
		t.Fatal("no container may be created without a build-digest")
	}
}

// A kit-referenced raise whose kit is prepared runs the jam-kit:<build-digest>-<asm>
// image and launches jam-studio-agent as usual.
func TestRaiseFromPreparedKit(t *testing.T) {
	ops := &fakeOps{}
	inv := &fakeInv{}
	ref := jam.KitRef{ID: "web", Version: 3, Digest: "cafef00d"}
	inv.set(ref, true)
	l := New(Config{
		Ops: ops, Runner: &runner.Fake{},
		JamHost: "h", RuntimeAddr: "h:443", IdentityFile: "k", KnownHostsDir: "/kh",
		Inventory: inv,
		clock:     &fakeClock{},
	})
	loc, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "w1", Kit: ref, Prompt: "go"}, jam.LaunchCreds{IdentityToken: "t", LaunchSecret: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if !ops.ran || ops.runImage != l.imageTag(ref) {
		t.Fatalf("kit raise ran image %q, want %q (calls=%+v)", ops.runImage, l.imageTag(ref), ops)
	}
	// The kit path must run the tag with NO digest pin — the build-digest tag
	// already names the exact built image.
	if ops.runDigest != "" {
		t.Fatalf("kit raise pinned digest %q; want none (the tag already pins the build)", ops.runDigest)
	}
	if loc != "jam-studio-w1" {
		t.Fatalf("location = %q, want jam-studio-w1", loc)
	}
}

func TestRaiseRemovesContainerOnLaunchFailure(t *testing.T) {
	ops := &fakeOps{}
	l := New(Config{
		Ops: ops, Runner: failingRunner{}, // a Runner whose Run/RunStdin returns an error
		JamHost: "h", RuntimeAddr: "h:443", IdentityFile: "k", KnownHostsDir: "/kh",
		Inventory: readyInv(),
		clock:     &fakeClock{},
	})
	_, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "w1", Kit: testKitRef}, jam.LaunchCreds{})
	if err == nil {
		t.Fatal("want error on launch failure")
	}
	if ops.removed != "jam-studio-w1" {
		t.Fatalf("container not cleaned up on failure: removed=%q", ops.removed)
	}
}

func TestTeardownRemoves(t *testing.T) {
	ops := &fakeOps{}
	if err := newLauncher(ops).Teardown(context.Background(), jam.Instance{Location: "jam-studio-w1"}); err != nil {
		t.Fatal(err)
	}
	if ops.removed != "jam-studio-w1" {
		t.Fatalf("removed = %q", ops.removed)
	}
}

// TestRaiseMountsStateForEveryKind: a raise first creates its
// <container>-agent-data and <container>-workspace volumes labeled with its
// actor id, then mounts them at /agent-data and the agent's WorkDir (so a
// re-raise under the same actor id re-attaches them), whatever its kind.
func TestRaiseMountsStateForEveryKind(t *testing.T) {
	persisted := []backend.Mount{
		{Volume: "jam-studio-s1-agent-data", Target: "/agent-data"},
		{Volume: "jam-studio-s1-workspace", Target: "/work/here"},
	}
	// Every kind persists its state (uniform sessions): a crashed session is
	// re-raised over it.
	for kind, want := range map[string][]backend.Mount{
		"":                      persisted,
		"ephemeral":             persisted,
		jam.SessionKindPersonal: persisted,
		jam.SessionKindStanding: persisted,
	} {
		ops := &fakeOps{}
		l := New(Config{
			Ops: ops, Runner: &runner.Fake{}, JamHost: "h", RuntimeAddr: "h:443", IdentityFile: "k", KnownHostsDir: "/kh",
			Inventory: readyInv(), WorkDir: "/work/here", clock: &fakeClock{},
		})
		if _, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "s1", Kit: testKitRef, Prompt: "go", SessionKind: kind}, jam.LaunchCreds{}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(ops.runMounts, want) {
			t.Errorf("kind %q: mounts = %v, want %v", kind, ops.runMounts, want)
		}
		var wantCreated []string
		for _, m := range want {
			wantCreated = append(wantCreated, m.Volume+" "+StateLabel+"=s1 "+JamLabel+"=h:443")
		}
		if !slices.Equal(ops.created, wantCreated) || ops.createdRan {
			t.Errorf("kind %q: created = %v (after run: %v), want %v before the run", kind, ops.created, ops.createdRan, wantCreated)
		}
	}
}

// A docker:true standing raise also creates its -docker cache volume labeled
// (the backend mounts it), so the sweep removes it with the rest; the jam
// label carries the configured JamID.
// The -docker cache is the studio's, not the session's: a standing raise
// labels (and persists) only agent-data and workspace; the backend mounts its
// own -docker volume.
func TestRaiseDockerStandingKeepsCacheOutOfState(t *testing.T) {
	ops := &fakeOps{}
	l := New(Config{
		Ops: ops, Runner: &runner.Fake{}, JamHost: "h", RuntimeAddr: "h:443", IdentityFile: "k", KnownHostsDir: "/kh",
		Inventory: readyInv(), Docker: true, JamID: "jam-a", clock: &fakeClock{},
	})
	if _, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "s1", Kit: testKitRef, SessionKind: jam.SessionKindStanding}, jam.LaunchCreds{}); err != nil {
		t.Fatal(err)
	}
	lbl := " " + StateLabel + "=s1 " + JamLabel + "=jam-a"
	want := []string{"jam-studio-s1-agent-data" + lbl, "jam-studio-s1-workspace" + lbl}
	if !slices.Equal(ops.created, want) {
		t.Fatalf("created = %v, want %v", ops.created, want)
	}
	if len(ops.runMounts) != 2 {
		t.Fatalf("mounts = %v; the -docker volume is the backend's own mount", ops.runMounts)
	}
}

// A state volume that can't be created fails the raise before any container.
func TestRaiseStateVolumeCreateFailure(t *testing.T) {
	ops := &fakeOps{createErr: errors.New("disk full")}
	if _, err := newLauncher(ops).Raise(context.Background(), jam.RaiseSpec{ActorID: "s1", Kit: testKitRef, SessionKind: jam.SessionKindStanding}, jam.LaunchCreds{}); err == nil {
		t.Fatal("want the create error")
	}
	if ops.ran {
		t.Fatal("no container may run without its state volumes")
	}
}

// TestRaiseFailureKeepsStateVolumes: a failed standing raise removes its
// container but never its state volumes.
func TestRaiseFailureKeepsStateVolumes(t *testing.T) {
	ops := &fakeOps{}
	l := New(Config{
		Ops: ops, Runner: failingRunner{}, JamHost: "h", RuntimeAddr: "h:443", IdentityFile: "k", KnownHostsDir: "/kh",
		Inventory: readyInv(), clock: &fakeClock{},
	})
	if _, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "s1", Kit: testKitRef, SessionKind: jam.SessionKindStanding}, jam.LaunchCreds{}); err == nil {
		t.Fatal("want a launch failure")
	}
	if ops.removed != "jam-studio-s1" || len(ops.volsRemoved) != 0 {
		t.Fatalf("removed=%q volsRemoved=%v; want the container only", ops.removed, ops.volsRemoved)
	}
}

// Only a studio whose kit asks for docker runs with it (Sysbox, the cache
// volume, systemd); one whose kit doesn't runs unchanged on any manager. A
// docker ask on a manager without docker is refused before any container.
func TestRaiseDockerOnlyWhenKitAsks(t *testing.T) {
	for _, tc := range []struct {
		name            string
		manager, kit    bool
		wantRun, wantOn bool
	}{
		{"kit asks, manager has it", true, true, true, true},
		{"kit doesn't ask, manager has it", true, false, true, false},
		{"kit doesn't ask, manager lacks it", false, false, true, false},
		{"kit asks, manager lacks it", false, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ops := &fakeOps{}
			l := New(Config{
				Ops: ops, Runner: &runner.Fake{}, JamHost: "h", RuntimeAddr: "h:443", IdentityFile: "k", KnownHostsDir: "/kh",
				Inventory: readyInv(), Docker: tc.manager, clock: &fakeClock{},
			})
			_, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "s1", Kit: testKitRef, Docker: tc.kit}, jam.LaunchCreds{})
			if tc.wantRun != (err == nil) {
				t.Fatalf("raise = %v, want success %v", err, tc.wantRun)
			}
			if !tc.wantRun && !errors.Is(err, jam.ErrDockerNotEnabled) {
				t.Fatalf("raise = %v, want ErrDockerNotEnabled", err)
			}
			if ops.ran != tc.wantRun || ops.runDocker != tc.wantOn {
				t.Fatalf("ran=%v docker=%v, want ran=%v docker=%v", ops.ran, ops.runDocker, tc.wantRun, tc.wantOn)
			}
		})
	}
}

// TestTeardownKeepsVolumes: Teardown removes the container only.
func TestTeardownKeepsVolumes(t *testing.T) {
	ops := &fakeOps{}
	if err := newLauncher(ops).Teardown(context.Background(), jam.Instance{ActorID: "s1", Location: "jam-studio-s1"}); err != nil {
		t.Fatal(err)
	}
	if len(ops.volsRemoved) != 0 {
		t.Fatalf("Teardown removed volumes %v", ops.volsRemoved)
	}
}

// With docker, teardown removes the studio's -docker cache (any session kind;
// a session's agent-data and workspace stay): the next studio starts with a
// clean Docker store, and a non-standing cove's cache no longer leaks.
func TestTeardownRemovesDockerCache(t *testing.T) {
	ops := &fakeOps{}
	l := New(Config{
		Ops: ops, Runner: &runner.Fake{}, JamHost: "h", RuntimeAddr: "h:443", IdentityFile: "k", KnownHostsDir: "/kh",
		Inventory: readyInv(), Docker: true, clock: &fakeClock{},
	})
	if err := l.Teardown(context.Background(), jam.Instance{ActorID: "s1", Location: "jam-studio-s1"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ops.volsRemoved, []string{"jam-studio-s1-docker"}) {
		t.Fatalf("volsRemoved = %v, want only the -docker cache", ops.volsRemoved)
	}
	// A failed cache removal never fails the teardown.
	ops = &fakeOps{volsErr: errors.New("in use")}
	l.cfg.Ops = ops
	if err := l.Teardown(context.Background(), jam.Instance{ActorID: "s1", Location: "jam-studio-s1"}); err != nil {
		t.Fatalf("teardown = %v; the cache removal is best-effort", err)
	}
}

// TestPurgeStateRemovesVolumes: PurgeState removes the actor's state
// volumes (stateVolumes, -docker cache included: absent is fine).
func TestPurgeStateRemovesVolumes(t *testing.T) {
	ops := &fakeOps{}
	if err := newLauncher(ops).PurgeState(context.Background(), "s1"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"jam-studio-s1-agent-data", "jam-studio-s1-workspace", "jam-studio-s1-docker"}; !slices.Equal(ops.volsRemoved, want) {
		t.Fatalf("volsRemoved = %v, want %v", ops.volsRemoved, want)
	}
	ops = &fakeOps{volsErr: errors.New("in use")}
	if err := newLauncher(ops).PurgeState(context.Background(), "s1"); err == nil {
		t.Fatal("want the removal error")
	}
}

// TestPurgeStateRefusesWhileStudioPresent: a studio container still present
// under the actor's name keeps its state (COV-1305), running or stopped; a
// failed check purges nothing either.
func TestPurgeStateRefusesWhileStudioPresent(t *testing.T) {
	for _, st := range []backend.State{backend.StateRunning, backend.StateStopped} {
		ops := &fakeOps{status: st}
		if err := newLauncher(ops).PurgeState(context.Background(), "s1"); !errors.Is(err, ErrStudioPresent) {
			t.Fatalf("state %v: err = %v, want ErrStudioPresent", st, err)
		}
		if len(ops.volsRemoved) != 0 {
			t.Fatalf("state %v: volsRemoved = %v, want none", st, ops.volsRemoved)
		}
	}
	ops := &fakeOps{statusErr: errors.New("docker down")}
	if err := newLauncher(ops).PurgeState(context.Background(), "s1"); err == nil || len(ops.volsRemoved) != 0 {
		t.Fatalf("err = %v, volsRemoved = %v; want an error and nothing removed", err, ops.volsRemoved)
	}
}

// TestStateOwners: the actor ids owning labeled state volumes, deduplicated
// and sorted.
func TestStateOwners(t *testing.T) {
	ops := &fakeOps{listed: map[string]string{"a-agent-data": "id-b", "a-workspace": "id-b", "c-agent-data": "id-a", "x": ""}}
	got, err := newLauncher(ops).StateOwners(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"id-a", "id-b"}; !slices.Equal(got, want) {
		t.Fatalf("owners = %v, want %v", got, want)
	}
	// Only this Jam's volumes: another Jam on the same docker host never
	// has its state swept from here.
	if ops.listedKey != StateLabel || !slices.Equal(ops.listedMatch, []string{JamLabel + "=jam.example.com:443"}) {
		t.Fatalf("ListVolumes(%q, %v); want scoped to this Jam (JamID defaults to RuntimeAddr)", ops.listedKey, ops.listedMatch)
	}
}

func TestTeardownCapturesAgentLog(t *testing.T) {
	var buf bytes.Buffer
	ops := &fakeOps{}
	r := &runner.Fake{Outputs: []runner.FakeResult{{Stdout: "panic: claude auth failed\n"}}}
	l := New(Config{
		Ops: ops, Runner: r, IdentityFile: "id", KnownHostsDir: "kh",
		Log: slog.New(slog.NewTextHandler(&buf, nil)),
	})

	if err := l.Teardown(context.Background(), jam.Instance{Location: "jam-studio-w1", ActorID: "w1"}); err != nil {
		t.Fatal(err)
	}
	// Container is still removed.
	if ops.removed != "jam-studio-w1" {
		t.Fatalf("removed = %q, want jam-studio-w1", ops.removed)
	}
	// The captured tail was logged.
	if !strings.Contains(buf.String(), "claude auth failed") {
		t.Errorf("teardown log missing the captured agent log; got: %s", buf.String())
	}
	// It read the jam-studio-agent log over ssh before removal.
	var sawTail bool
	for _, c := range r.Calls {
		if c.Name == "ssh" && strings.Contains(strings.Join(c.Args, " "), connect.StudioAgentLogVMPath) {
			sawTail = true
		}
	}
	if !sawTail {
		t.Errorf("expected an ssh tail of %s; calls: %+v", connect.StudioAgentLogVMPath, r.Calls)
	}
}

func TestTeardownCaptureIsBestEffort(t *testing.T) {
	ops := &fakeOps{}
	r := &runner.Fake{Err: errors.New("ssh boom")} // Output errors → capture yields ""
	l := New(Config{Ops: ops, Runner: r, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})

	if err := l.Teardown(context.Background(), jam.Instance{Location: "c1", ActorID: "a1"}); err != nil {
		t.Fatalf("teardown must not fail when log capture fails: %v", err)
	}
	if ops.removed != "c1" {
		t.Fatalf("container must still be removed; removed = %q", ops.removed)
	}
}

func TestPauseUnpause(t *testing.T) {
	ops := &fakeOps{}
	l := newLauncher(ops)
	if err := l.Pause(context.Background(), jam.Instance{Location: "cove-1"}); err != nil {
		t.Fatal(err)
	}
	if ops.paused != "cove-1" {
		t.Fatalf("paused = %q, want cove-1", ops.paused)
	}
	if err := l.Unpause(context.Background(), jam.Instance{Location: "cove-1"}); err != nil {
		t.Fatal(err)
	}
	if ops.unpaused != "cove-1" {
		t.Fatalf("unpaused = %q, want cove-1", ops.unpaused)
	}
}

func TestProbeMapsState(t *testing.T) {
	cases := []struct {
		st   backend.State
		err  error
		want jam.Liveness
	}{
		{backend.StateRunning, nil, jam.LivenessAlive},
		{backend.StateStopped, nil, jam.LivenessDead},
		{backend.StateAbsent, nil, jam.LivenessDead},
		{backend.StateAbsent, errors.New("docker hiccup"), jam.LivenessUnknown},
	}
	for _, c := range cases {
		ops := &fakeOps{status: c.st, statusErr: c.err}
		got, _ := newLauncher(ops).Probe(context.Background(), jam.Instance{Location: "x"})
		if got != c.want {
			t.Fatalf("state %v err %v → %v, want %v", c.st, c.err, got, c.want)
		}
	}
}

// TestRaiseResidentKinds: the launcher asks jam-studio-agent for resident mode
// (JAM_RESIDENT=1) only for resident kinds — personal and standing.
func TestRaiseResidentKinds(t *testing.T) {
	for kind, want := range map[string]bool{"": false, "ephemeral": false, jam.SessionKindPersonal: true, jam.SessionKindStanding: true} {
		ops := &fakeOps{}
		r := &runner.Fake{}
		l := New(Config{
			Ops: ops, Runner: r, JamHost: "h", RuntimeAddr: "h:443", IdentityFile: "k", KnownHostsDir: "/kh",
			Inventory: readyInv(),
			clock:     &fakeClock{},
		})
		if _, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "w1", Kit: testKitRef, Prompt: "go", SessionKind: kind}, jam.LaunchCreds{IdentityToken: "t", LaunchSecret: "s"}); err != nil {
			t.Fatal(err)
		}
		got := false
		for _, c := range r.Calls {
			if strings.Contains(c.Stdin, "JAM_RESIDENT=1") {
				got = true
			}
		}
		if got != want {
			t.Fatalf("kind %q: JAM_RESIDENT set = %v, want %v", kind, got, want)
		}
	}
}

// egressOps is a fakeOps that also implements backend.RoleEgress, recording the
// domains it was given and how many runner calls had happened by then (so a
// test can prove the policy lands before jam-studio-agent launches).
type egressOps struct {
	*fakeOps
	r          *runner.Fake
	applied    bool
	container  string
	domains    []string
	callsAtApp int
	err        error
	reset      string // container passed to ResetRoleEgress
}

func (e *egressOps) ApplyRoleEgress(container string, domains []string) error {
	e.applied, e.container, e.domains, e.callsAtApp = true, container, domains, len(e.r.Calls)
	return e.err
}

func (e *egressOps) ResetRoleEgress(container string) error {
	e.reset = container
	return e.err
}

var _ backend.RoleEgress = (*egressOps)(nil)

func newEgressLauncher(ops Backend, r *runner.Fake, logw io.Writer) *Launcher {
	return New(Config{
		Ops: ops, Runner: r, JamHost: "h", RuntimeAddr: "h:443", IdentityFile: "k", KnownHostsDir: "/kh",
		Inventory: readyInv(),
		Log:       slog.New(slog.NewJSONHandler(logw, nil)),
		clock:     &fakeClock{},
	})
}

// isStudioAgentLaunch reports whether a runner call is part of the jam-studio-agent
// bootstrap (staging its env/prompt on stdin, or starting it), not the sshd probe.
func isStudioAgentLaunch(c runner.Call) bool {
	return c.Stdin != "" || strings.Contains(strings.Join(c.Args, " "), "jam-studio-agent")
}

// A role's policy is applied in-box after sshd answers and before jam-studio-agent
// (and so the agent) starts; the domains reach the op unchanged; the info log
// carries the count, never the list.
func TestRaiseAppliesRoleEgressBeforeStudioAgent(t *testing.T) {
	r := &runner.Fake{}
	ops := &egressOps{fakeOps: &fakeOps{}, r: r}
	var logs bytes.Buffer
	l := newEgressLauncher(ops, r, &logs)
	domains := []string{".b.org", "a.com"}
	spec := jam.RaiseSpec{ActorID: "w1", Kit: testKitRef, Project: "acme", Role: "fenced", Prompt: "go", Egress: &jam.EgressPolicy{Domains: domains}}
	if _, err := l.Raise(context.Background(), spec, jam.LaunchCreds{IdentityToken: "t", LaunchSecret: "s"}); err != nil {
		t.Fatal(err)
	}
	if !ops.applied || ops.container != "jam-studio-w1" || !slices.Equal(ops.domains, domains) {
		t.Fatalf("ApplyRoleEgress = applied %v, %q, %v; want jam-studio-w1 with %v", ops.applied, ops.container, ops.domains, domains)
	}
	if ops.callsAtApp == 0 {
		t.Fatal("egress applied before sshd answered")
	}
	for _, c := range r.Calls[:ops.callsAtApp] {
		if isStudioAgentLaunch(c) {
			t.Fatal("jam-studio-agent launched before the role egress was applied")
		}
	}
	launched := false
	for _, c := range r.Calls[ops.callsAtApp:] {
		launched = launched || isStudioAgentLaunch(c)
	}
	if !launched {
		t.Fatal("jam-studio-agent never launched after the egress apply")
	}
	out := logs.String()
	if !strings.Contains(out, `"msg":"role egress applied"`) || !strings.Contains(out, `"domains":2`) {
		t.Fatalf("log = %s; want role egress applied with domains=2", out)
	}
	if strings.Contains(out, "a.com") {
		t.Fatalf("log must carry the count, not the list: %s", out)
	}
}

// No policy (the kit default): no egress call at all.
func TestRaiseNilEgressSkipsApply(t *testing.T) {
	r := &runner.Fake{}
	ops := &egressOps{fakeOps: &fakeOps{}, r: r}
	l := newEgressLauncher(ops, r, io.Discard)
	if _, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "w1", Kit: testKitRef, Role: "guest", Prompt: "go"}, jam.LaunchCreds{}); err != nil {
		t.Fatal(err)
	}
	if ops.applied {
		t.Fatal("ApplyRoleEgress called for a role with no policy")
	}
}

// An empty (set) policy is still applied — it narrows to base + infra.
func TestRaiseEmptyEgressStillApplies(t *testing.T) {
	r := &runner.Fake{}
	ops := &egressOps{fakeOps: &fakeOps{}, r: r}
	l := newEgressLauncher(ops, r, io.Discard)
	if _, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "w1", Kit: testKitRef, Role: "r", Egress: &jam.EgressPolicy{Domains: []string{}}}, jam.LaunchCreds{}); err != nil {
		t.Fatal(err)
	}
	if !ops.applied || len(ops.domains) != 0 {
		t.Fatalf("empty policy: applied=%v domains=%v", ops.applied, ops.domains)
	}
}

// A failed apply (e.g. a domain outside the kit's ceiling) fails the raise,
// never launches jam-studio-agent, and removes the container.
func TestRaiseEgressApplyErrorFailsAndCleansUp(t *testing.T) {
	r := &runner.Fake{}
	ops := &egressOps{fakeOps: &fakeOps{}, r: r, err: errors.New("apply-role-egress: evil.example is outside the kit's egress ceiling")}
	l := newEgressLauncher(ops, r, io.Discard)
	_, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "w1", Kit: testKitRef, Role: "r", Egress: &jam.EgressPolicy{Domains: []string{"evil.example"}}}, jam.LaunchCreds{})
	if err == nil || !strings.Contains(err.Error(), "apply role egress") || !strings.Contains(err.Error(), "evil.example") {
		t.Fatalf("err = %v; want apply role egress naming the domain", err)
	}
	if ops.removed != "jam-studio-w1" {
		t.Fatalf("container not removed on egress failure: removed=%q", ops.removed)
	}
	for _, c := range r.Calls {
		if isStudioAgentLaunch(c) {
			t.Fatal("jam-studio-agent launched despite the egress failure")
		}
	}
}

// A backend without RoleEgress fails closed for a role with a policy: never
// falls back to the wider kit default.
func TestRaiseEgressFailsClosedWithoutOp(t *testing.T) {
	r := &runner.Fake{}
	ops := &fakeOps{}
	l := newEgressLauncher(ops, r, io.Discard)
	_, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "w1", Kit: testKitRef, Project: "acme", Role: "fenced", Egress: &jam.EgressPolicy{Domains: []string{"a.com"}}}, jam.LaunchCreds{})
	if err == nil || !strings.Contains(err.Error(), "backend does not support role egress (required for role acme/fenced)") {
		t.Fatalf("err = %v; want fail-closed", err)
	}
	if ops.removed != "jam-studio-w1" {
		t.Fatalf("container not removed: removed=%q", ops.removed)
	}
	for _, c := range r.Calls {
		if isStudioAgentLaunch(c) {
			t.Fatal("jam-studio-agent launched without the role egress")
		}
	}
}

// ApplyEgress on a running cove: a policy goes to ApplyRoleEgress on the cove's
// location with its domains; the log carries the count, not the list.
func TestApplyEgressPolicy(t *testing.T) {
	r := &runner.Fake{}
	ops := &egressOps{fakeOps: &fakeOps{}, r: r}
	var logs bytes.Buffer
	l := newEgressLauncher(ops, r, &logs)
	inst := jam.Instance{ActorID: "w1", Project: "acme", Role: "fenced", Location: "jam-studio-w1"}
	domains := []string{".b.org", "a.com"}
	if err := l.ApplyEgress(context.Background(), inst, &jam.EgressPolicy{Domains: domains}); err != nil {
		t.Fatal(err)
	}
	if !ops.applied || ops.container != "jam-studio-w1" || !slices.Equal(ops.domains, domains) {
		t.Fatalf("ApplyRoleEgress = applied %v, %q, %v", ops.applied, ops.container, ops.domains)
	}
	if ops.reset != "" {
		t.Fatal("a policy must not reset to the kit default")
	}
	if out := logs.String(); !strings.Contains(out, `"domains":2`) || strings.Contains(out, "a.com") {
		t.Fatalf("log = %s; want the count, never the list", out)
	}
}

// ApplyEgress with a nil policy restores the kit default via ResetRoleEgress.
func TestApplyEgressNilResets(t *testing.T) {
	r := &runner.Fake{}
	ops := &egressOps{fakeOps: &fakeOps{}, r: r}
	l := newEgressLauncher(ops, r, io.Discard)
	inst := jam.Instance{ActorID: "w1", Role: "r", Location: "jam-studio-w1"}
	if err := l.ApplyEgress(context.Background(), inst, nil); err != nil {
		t.Fatal(err)
	}
	if ops.reset != "jam-studio-w1" || ops.applied {
		t.Fatalf("reset=%q applied=%v; want a reset of jam-studio-w1 only", ops.reset, ops.applied)
	}
}

// ApplyEgress surfaces the backend's error.
func TestApplyEgressError(t *testing.T) {
	r := &runner.Fake{}
	ops := &egressOps{fakeOps: &fakeOps{}, r: r, err: errors.New("exit status 3: evil.example is outside")}
	l := newEgressLauncher(ops, r, io.Discard)
	inst := jam.Instance{ActorID: "w1", Role: "r", Location: "jam-studio-w1"}
	for _, p := range []*jam.EgressPolicy{nil, {Domains: []string{"evil.example"}}} {
		if err := l.ApplyEgress(context.Background(), inst, p); err == nil || !strings.Contains(err.Error(), "exit status 3") {
			t.Fatalf("policy %v: err = %v; want the backend error", p, err)
		}
	}
}

// A backend without RoleEgress can't re-apply or reset: an error, never a silent no-op.
func TestApplyEgressWithoutOpErrors(t *testing.T) {
	l := newEgressLauncher(&fakeOps{}, &runner.Fake{}, io.Discard)
	inst := jam.Instance{ActorID: "w1", Project: "acme", Role: "fenced", Location: "jam-studio-w1"}
	for _, p := range []*jam.EgressPolicy{nil, {Domains: []string{"a.com"}}} {
		if err := l.ApplyEgress(context.Background(), inst, p); err == nil || !strings.Contains(err.Error(), "backend does not support role egress") {
			t.Fatalf("policy %v: err = %v; want fail-closed", p, err)
		}
	}
}

// ForceStop removes the container at once: no unpause, no log capture, and
// its state volumes kept; only the studio's docker cache goes.
func TestForceStopRemovesContainerOnly(t *testing.T) {
	ops := &fakeOps{}
	r := &runner.Fake{}
	l := New(Config{
		Ops: ops, Runner: r, JamHost: "h", RuntimeAddr: "h:443", IdentityFile: "k", KnownHostsDir: "/kh",
		Inventory: readyInv(), Docker: true, clock: &fakeClock{},
	})
	if err := l.ForceStop(context.Background(), jam.Instance{ActorID: "s1", Location: "jam-studio-s1"}); err != nil {
		t.Fatal(err)
	}
	if ops.removed != "jam-studio-s1" {
		t.Fatalf("removed = %q, want the container", ops.removed)
	}
	if ops.unpaused != "" || len(r.Calls) != 0 {
		t.Fatalf("ForceStop unpaused %q, ran %v; want neither", ops.unpaused, r.Calls)
	}
	if !slices.Equal(ops.volsRemoved, []string{"jam-studio-s1-docker"}) {
		t.Fatalf("ForceStop removed volumes %v, want only the -docker cache", ops.volsRemoved)
	}
}

func TestTeardownUnpausesBeforeRemoving(t *testing.T) {
	ops := &fakeOps{}
	if err := newLauncher(ops).Teardown(context.Background(), jam.Instance{Location: "jam-studio-w1", ActorID: "w1"}); err != nil {
		t.Fatal(err)
	}
	if ops.unpaused != "jam-studio-w1" {
		t.Fatalf("Teardown must unpause first (an idled cove is paused; SSH into it hangs); unpaused=%q", ops.unpaused)
	}
	if ops.removed != "jam-studio-w1" {
		t.Fatalf("Teardown must still remove the container; removed=%q", ops.removed)
	}
}

// The launcher stages the compiled context and the session kind for jam-studio-agent.
func TestRaisePassesContextAndKind(t *testing.T) {
	r := &runner.Fake{}
	l := New(Config{Ops: &fakeOps{}, Runner: r, JamHost: "h", RuntimeAddr: "h:443", IdentityFile: "k", KnownHostsDir: "/kh", Inventory: readyInv(), clock: &fakeClock{}})
	b := &sessionctx.Bundle{Core: "CORE-TEXT", Fingerprint: "ab"}
	if _, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "w1", Kit: testKitRef, Prompt: "go", SessionKind: jam.SessionKindStanding, Context: b}, jam.LaunchCreds{IdentityToken: "t", LaunchSecret: "s"}); err != nil {
		t.Fatal(err)
	}
	var kind, ctx bool
	for _, c := range r.Calls {
		kind = kind || strings.Contains(c.Stdin, "JAM_SESSION_KIND='standing'")
		ctx = ctx || strings.Contains(c.Stdin, `"core":"CORE-TEXT"`)
	}
	if !kind || !ctx {
		t.Fatalf("kind staged = %v, context staged = %v", kind, ctx)
	}
}

// sshCAOps is an egressOps that also implements backend.SSHCA, recording the
// install and whether the role egress had landed by then.
type sshCAOps struct {
	*egressOps
	installs       int
	container      string
	key            []byte
	callsAtInstall int
	egressBeforeCA bool
	installErr     error
}

func (s *sshCAOps) InstallSSHUserCA(container string, pub []byte) error {
	s.installs++
	s.container, s.key, s.callsAtInstall, s.egressBeforeCA = container, pub, len(s.r.Calls), s.applied
	return s.installErr
}

var _ backend.SSHCA = (*sshCAOps)(nil)

const testSSHUserCA = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl\n"

func newSSHCALauncher(ops Backend, r *runner.Fake, logw io.Writer, ca []byte) *Launcher {
	l := newEgressLauncher(ops, r, logw)
	l.cfg.SSHUserCA = ca
	return l
}

// The CA key is installed after sshd answers and the role egress lands, and
// before jam-studio-agent (and so the agent) starts.
func TestRaiseInstallsSSHUserCABeforeStudioAgent(t *testing.T) {
	r := &runner.Fake{}
	ops := &sshCAOps{egressOps: &egressOps{fakeOps: &fakeOps{}, r: r}}
	l := newSSHCALauncher(ops, r, io.Discard, []byte(testSSHUserCA))
	spec := jam.RaiseSpec{ActorID: "w1", Kit: testKitRef, Role: "r", Prompt: "go", Egress: &jam.EgressPolicy{Domains: []string{"a.com"}}}
	if _, err := l.Raise(context.Background(), spec, jam.LaunchCreds{}); err != nil {
		t.Fatal(err)
	}
	if ops.installs != 1 || ops.container != "jam-studio-w1" || string(ops.key) != testSSHUserCA {
		t.Fatalf("InstallSSHUserCA = %d calls, %q, %q", ops.installs, ops.container, ops.key)
	}
	if ops.callsAtInstall == 0 {
		t.Fatal("CA installed before sshd answered")
	}
	if !ops.egressBeforeCA {
		t.Fatal("CA installed before the role egress was applied")
	}
	for _, c := range r.Calls[:ops.callsAtInstall] {
		if isStudioAgentLaunch(c) {
			t.Fatal("jam-studio-agent launched before the CA was installed")
		}
	}
}

// No CA configured (SSH collaboration off): no install.
func TestRaiseWithoutSSHUserCASkipsInstall(t *testing.T) {
	r := &runner.Fake{}
	ops := &sshCAOps{egressOps: &egressOps{fakeOps: &fakeOps{}, r: r}}
	l := newSSHCALauncher(ops, r, io.Discard, nil)
	if _, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "w1", Kit: testKitRef}, jam.LaunchCreds{}); err != nil {
		t.Fatal(err)
	}
	if ops.installs != 0 {
		t.Fatal("InstallSSHUserCA called with no CA configured")
	}
}

// A backend without the op never fails the raise: it warns once (not per
// raise) that SSH collaboration is unavailable.
func TestRaiseSSHUserCAUnsupportedWarnsOnce(t *testing.T) {
	r := &runner.Fake{}
	var logs bytes.Buffer
	l := newSSHCALauncher(&fakeOps{}, r, &logs, []byte(testSSHUserCA))
	for _, id := range []string{"w1", "w2"} {
		if _, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: id, Kit: testKitRef}, jam.LaunchCreds{}); err != nil {
			t.Fatal(err)
		}
	}
	if n := strings.Count(logs.String(), "backend cannot install the SSH user CA"); n != 1 {
		t.Fatalf("warned %d times, want once:\n%s", n, logs.String())
	}
}

// A failed install warns and continues: the studio just lacks human SSH.
func TestRaiseSSHUserCAInstallErrorWarnsAndContinues(t *testing.T) {
	r := &runner.Fake{}
	ops := &sshCAOps{egressOps: &egressOps{fakeOps: &fakeOps{}, r: r}, installErr: errors.New("install-ssh-ca: boom")}
	var logs bytes.Buffer
	l := newSSHCALauncher(ops, r, &logs, []byte(testSSHUserCA))
	if _, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "w1", Kit: testKitRef}, jam.LaunchCreds{}); err != nil {
		t.Fatalf("raise failed on a CA install error: %v", err)
	}
	if ops.removed != "" {
		t.Fatalf("container removed on a CA install error: %q", ops.removed)
	}
	out := logs.String()
	if !strings.Contains(out, `"level":"WARN"`) || !strings.Contains(out, "install-ssh-ca: boom") || !strings.Contains(out, `"id":"w1"`) {
		t.Fatalf("log = %s; want a WARN naming the studio and the error", out)
	}
}

func TestTeardownCaptureReturnsTail(t *testing.T) {
	ops := &fakeOps{}
	r := &runner.Fake{Outputs: []runner.FakeResult{{Stdout: "boom\n"}}}
	l := New(Config{Ops: ops, Runner: r, IdentityFile: "id", KnownHostsDir: "kh", Log: slog.New(slog.DiscardHandler)})

	tail, err := l.TeardownCapture(context.Background(), jam.Instance{Location: "jam-studio-w1", ActorID: "w1"})
	if err != nil {
		t.Fatal(err)
	}
	if tail != "boom" {
		t.Fatalf("tail = %q, want boom", tail)
	}
	if ops.removed != "jam-studio-w1" {
		t.Fatalf("removed = %q, want jam-studio-w1", ops.removed)
	}
}

func TestRemoteManagerNamesItsStudio(t *testing.T) {
	ops := &fakeOps{}
	l := New(Config{
		Ops: ops, Runner: &runner.Fake{}, JamHost: "h", RuntimeAddr: "h:443", IdentityFile: "k", KnownHostsDir: "/kh",
		Inventory: readyInv(), WorkDir: "/work/here", Manager: "m1", clock: &fakeClock{},
	})
	loc, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "w1", Kit: testKitRef, Prompt: "go", SessionKind: jam.SessionKindStanding}, jam.LaunchCreds{})
	if err != nil {
		t.Fatal(err)
	}
	if ops.runName != "jam-studio.m1.w1" || loc != "jam-studio.m1.w1" {
		t.Fatalf("container = %q, loc = %q", ops.runName, loc)
	}
	var vols []string
	for _, m := range ops.runMounts {
		vols = append(vols, m.Volume)
	}
	if want := []string{"jam-studio.m1.w1-agent-data", "jam-studio.m1.w1-workspace"}; !slices.Equal(vols, want) {
		t.Fatalf("volumes = %v, want %v", vols, want)
	}
	if err := l.PurgeState(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"jam-studio.m1.w1-agent-data", "jam-studio.m1.w1-workspace", "jam-studio.m1.w1-docker"}; !slices.Equal(ops.volsRemoved, want) {
		t.Fatalf("volsRemoved = %v, want %v", ops.volsRemoved, want)
	}
}

func TestLocalNamesUnchanged(t *testing.T) {
	ops := &fakeOps{}
	l := New(Config{
		Ops: ops, Runner: &runner.Fake{}, JamHost: "h", RuntimeAddr: "h:443", IdentityFile: "k", KnownHostsDir: "/kh",
		Inventory: readyInv(), WorkDir: "/work/here", clock: &fakeClock{},
	})
	if _, err := l.Raise(context.Background(), jam.RaiseSpec{ActorID: "w1", Kit: testKitRef, Prompt: "go", SessionKind: jam.SessionKindStanding}, jam.LaunchCreds{}); err != nil {
		t.Fatal(err)
	}
	if ops.runName != "jam-studio-w1" || len(ops.runMounts) != 2 || ops.runMounts[0].Volume != "jam-studio-w1-agent-data" || ops.runMounts[1].Volume != "jam-studio-w1-workspace" {
		t.Fatalf("name = %q mounts = %v", ops.runName, ops.runMounts)
	}
}

// fakeClock is a virtual clock: Sleep advances it at once, unless ctx is done.
type fakeClock struct {
	elapsed time.Duration
}

var clockEpoch = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

func (c *fakeClock) Now() time.Time { return clockEpoch.Add(c.elapsed) }

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d > sshWaitMaxStep {
		panic("waitForSSH backoff exceeds 5s")
	}
	c.elapsed += d
	return nil
}

// lateSSHRunner is a runner.Fake whose ssh probes each take probeTime on
// clock and fail, writing stderr that names the probe, until clock reaches
// ready (never, when ready is 0). onProbe, when set, runs before each probe
// answers.
type lateSSHRunner struct {
	runner.Fake
	clock     *fakeClock
	ready     time.Duration
	probeTime time.Duration
	onProbe   func(n int)
	probes    int
	args      []string
}

func (r *lateSSHRunner) RunIOContext(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error {
	if name != "ssh" || args[len(args)-1] != "true" {
		return r.Fake.RunIOContext(ctx, stdin, stdout, stderr, name, args...)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	r.probes++
	r.args = args
	r.clock.elapsed += r.probeTime
	if r.onProbe != nil {
		r.onProbe(r.probes)
	}
	if r.ready > 0 && r.clock.elapsed >= r.ready {
		return nil
	}
	if stderr != nil {
		fmt.Fprintf(stderr, "kex_exchange_identification: read: Connection reset by peer\nConnection closed by 127.0.0.1 port 32956 (probe %d)\n", r.probes)
	}
	return &runner.ExitError{Code: 255}
}

func newSSHWaitLauncher(r *lateSSHRunner, log io.Writer) *Launcher {
	if log == nil {
		log = io.Discard
	}
	return New(Config{
		Ops: &fakeOps{}, Runner: r, JamHost: "h", RuntimeAddr: "h:443",
		IdentityFile: "k", KnownHostsDir: "/kh", Inventory: readyInv(),
		clock: r.clock,
		Log:   slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
}

var sshWaitTarget = sshargs.Target{Host: "127.0.0.1", User: "agent", Port: 32956}

// An sshd that answers only after more than 30 one-second probes' worth of
// time still lets the wait succeed (COV-784), and each failed probe leaves
// its stderr in the debug log, so a slow raise that succeeds is traceable.
func TestWaitForSSHLateSSHD(t *testing.T) {
	r := &lateSSHRunner{clock: &fakeClock{}, ready: 90 * time.Second}
	var logs bytes.Buffer
	if err := newSSHWaitLauncher(r, &logs).waitForSSH(context.Background(), sshWaitTarget); err != nil {
		t.Fatalf("late sshd: %v", err)
	}
	if r.clock.elapsed < 90*time.Second {
		t.Fatalf("waited %v, want >= 90s", r.clock.elapsed)
	}
	failed := r.probes - 1
	if n := strings.Count(logs.String(), "wait for sshd: probe failed"); n != failed {
		t.Fatalf("logged %d failed probes, want %d:\n%s", n, failed, logs.String())
	}
	for _, want := range []string{"level=DEBUG", "(probe 1)", fmt.Sprintf("(probe %d)", failed)} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("debug log lacks %q:\n%s", want, logs.String())
		}
	}
}

// The probe gives up connecting after a bounded time, instead of waiting on
// the OS TCP timeout.
func TestWaitForSSHProbeHasConnectTimeout(t *testing.T) {
	r := &lateSSHRunner{clock: &fakeClock{}, ready: time.Nanosecond}
	if err := newSSHWaitLauncher(r, nil).waitForSSH(context.Background(), sshWaitTarget); err != nil {
		t.Fatalf("wait: %v", err)
	}
	if !slices.Contains(r.args, "ConnectTimeout=10") {
		t.Fatalf("probe argv lacks ConnectTimeout: %v", r.args)
	}
}

// An sshd that never answers fails after about two minutes, well past the
// old limit of 30 one-second probes, and the error carries the last probe's
// stderr, not an earlier probe's or just ssh's exit status (COV-784).
func TestWaitForSSHNeverAnswersReportsStderr(t *testing.T) {
	r := &lateSSHRunner{clock: &fakeClock{}}
	err := newSSHWaitLauncher(r, nil).waitForSSH(context.Background(), sshWaitTarget)
	if err == nil {
		t.Fatal("want an error from a never-answering sshd")
	}
	if c := r.clock.elapsed; c < sshWaitBudget || c > sshWaitBudget+sshWaitMaxStep {
		t.Fatalf("waited %v, want about 2m (the old 30-probe limit waited about 30s)", c)
	}
	// Backoff 1s, 2s, 3s, 4s, then 5s steps until 2m: 4 + 22 sleeps, 27 probes.
	if r.probes != 27 {
		t.Fatalf("probed %d times, want 27", r.probes)
	}
	last := fmt.Sprintf("Connection closed by 127.0.0.1 port 32956 (probe %d)", r.probes)
	if !strings.Contains(err.Error(), last) || !strings.Contains(err.Error(), "status 255") {
		t.Fatalf("error lacks the last probe's stderr or exit status: %v", err)
	}
	if strings.Count(err.Error(), "(probe ") != 1 {
		t.Fatalf("error carries more than the last probe's stderr: %v", err)
	}
	var ee *runner.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("error no longer wraps the exit status: %v", err)
	}
}

// The budget is wall clock, not sleep time: probes that each hang until
// their connect timeout still end the wait near two minutes.
func TestWaitForSSHBudgetCountsProbeTime(t *testing.T) {
	r := &lateSSHRunner{clock: &fakeClock{}, probeTime: sshProbeConnectTimeout}
	if err := newSSHWaitLauncher(r, nil).waitForSSH(context.Background(), sshWaitTarget); err == nil {
		t.Fatal("want an error from a hanging sshd")
	}
	if c, most := r.clock.elapsed, sshWaitBudget+sshWaitMaxStep+sshProbeConnectTimeout; c < sshWaitBudget || c > most {
		t.Fatalf("waited %v, want between %v and %v", c, sshWaitBudget, most)
	}
}

// A cancelled raise stops probing at once and says why.
func TestWaitForSSHStopsWhenRaiseCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := &lateSSHRunner{clock: &fakeClock{}, onProbe: func(n int) {
		if n == 3 {
			cancel()
		}
	}}
	err := newSSHWaitLauncher(r, nil).waitForSSH(ctx, sshWaitTarget)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if r.probes != 3 {
		t.Fatalf("probed %d times after the cancel, want 3 in all", r.probes)
	}
}

// Raise hands its ctx to the sshd wait: a raise whose ctx is already done
// never probes, and removes its container.
func TestRaiseCancelledStopsSSHWait(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := &lateSSHRunner{clock: &fakeClock{}}
	l := newSSHWaitLauncher(r, nil)
	ops := l.cfg.Ops.(*fakeOps)
	if _, err := l.Raise(ctx, jam.RaiseSpec{ActorID: "w1", Kit: testKitRef}, jam.LaunchCreds{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if r.probes != 0 || ops.removed != "jam-studio-w1" {
		t.Fatalf("probes=%d removed=%q; want no probe and the container removed", r.probes, ops.removed)
	}
}

// TestProbeColimaInspectFailureIsUnknown: on the colima backend an inspect
// failure other than docker's "No such …" is an error, so Probe reads the
// studio as unknown (not reaped), while "No such container" reads as dead
// (COV-1305).
func TestProbeColimaInspectFailureIsUnknown(t *testing.T) {
	cases := []struct {
		stderr string
		want   jam.Liveness
	}{
		{"Error response from daemon: i/o timeout\n", jam.LivenessUnknown},
		{"Error: No such container: x\n", jam.LivenessDead},
	}
	for _, c := range cases {
		f := &runner.Fake{Outputs: []runner.FakeResult{{Stderr: c.stderr, Err: &runner.ExitError{Code: 1}}}}
		got, err := colimaDraftLauncher(t, f).Probe(context.Background(), jam.Instance{Location: "x"})
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Fatalf("inspect stderr %q → %v, want %v", c.stderr, got, c.want)
		}
	}
}
