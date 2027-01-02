package jam

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/harnessinstall"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam/modelspec"
	"github.com/aethons-tools/cove/internal/jam/sessionctx"
	"github.com/aethons-tools/cove/internal/kittree"
	"github.com/aethons-tools/cove/internal/kittree/kittreetest"
	"github.com/aethons-tools/cove/internal/studio"
)

// fakeLauncher is a scripted Launcher for hermetic supervisor tests.
type fakeLauncher struct {
	loc         string
	raiseErr    error
	teardownErr error
	liveness    Liveness
	probeErr    error
	raised      []string
	tornDown    []string
	probed      []string
	paused      []string
	pauseErr    error
	resumed     []string
	egressed    []*EgressPolicy // policies passed to ApplyEgress, in order
	egressErr   error
	gotSpec     RaiseSpec
	gotCreds    LaunchCreds
	purged      []string // PurgeState calls (actor ids), in order
	purgeErr    error
	owners      []string // StateOwners result

	// onProbe / onEgress run inside Probe / ApplyEgress, simulating a concurrent
	// write (e.g. a cove's connector report) landing mid-Reconcile.
	onProbe  func(Instance)
	onEgress func(Instance)

	// Kit-prepare scripting: notReadyOnce makes the first Raise return
	// ErrKitNotReady until a PrepareKit lands; prepareCalls counts PrepareKit and
	// preparedDef records the last definition it received; prepareState is the
	// status PrepareKit reports (zero value KitPreparing → set KitReady to succeed).
	notReadyOnce bool
	prepareCalls int
	preparedDef  KitDefinition
	prepareState KitState
	prepareErr   error

	asm string // ImageTag's assembly half, like the real launcher's fingerprint
	// asmFn, when set, computes the assembly half instead of asm.
	asmFn func() string
}

// ImageTag names an image like the real launcher: kit digest + assembly fingerprint.
func (f *fakeLauncher) ImageTag(ref KitRef) string {
	if f.asmFn != nil {
		return "jam-kit:" + ref.Digest + "-" + f.asmFn()
	}
	return "jam-kit:" + ref.Digest + "-" + f.asm
}

func (f *fakeLauncher) Raise(_ context.Context, spec RaiseSpec, creds LaunchCreds) (string, error) {
	f.gotSpec, f.gotCreds = spec, creds
	if f.raiseErr != nil {
		return "", f.raiseErr
	}
	if f.notReadyOnce && f.prepareCalls == 0 && spec.DraftImage == nil {
		return "", fmt.Errorf("raise %s: %w", spec.Kit, ErrKitNotReady)
	}
	f.raised = append(f.raised, spec.ActorID)
	if f.loc != "" {
		return f.loc, nil
	}
	return "fake:" + spec.ActorID, nil
}
func (f *fakeLauncher) Teardown(_ context.Context, inst Instance) error {
	f.tornDown = append(f.tornDown, inst.ActorID)
	return f.teardownErr
}
func (f *fakeLauncher) PurgeState(_ context.Context, id string) error {
	f.purged = append(f.purged, id)
	return f.purgeErr
}
func (f *fakeLauncher) StateOwners(context.Context) ([]string, error) { return f.owners, nil }
func (f *fakeLauncher) Probe(_ context.Context, inst Instance) (Liveness, error) {
	f.probed = append(f.probed, inst.ActorID)
	if f.onProbe != nil {
		f.onProbe(inst)
	}
	return f.liveness, f.probeErr
}
func (f *fakeLauncher) Pause(_ context.Context, inst Instance) error {
	f.paused = append(f.paused, inst.ActorID)
	return f.pauseErr
}
func (f *fakeLauncher) Unpause(_ context.Context, inst Instance) error {
	f.resumed = append(f.resumed, inst.ActorID)
	return nil
}
func (f *fakeLauncher) ApplyEgress(_ context.Context, inst Instance, p *EgressPolicy) error {
	f.egressed = append(f.egressed, p)
	if f.onEgress != nil {
		f.onEgress(inst)
	}
	return f.egressErr
}
func (f *fakeLauncher) PrepareKit(_ context.Context, def KitDefinition) (KitStatus, error) {
	f.prepareCalls++
	f.preparedDef = def
	if f.prepareErr != nil {
		return KitStatus{State: KitPreparing, Err: f.prepareErr.Error()}, f.prepareErr
	}
	return KitStatus{State: f.prepareState}, nil
}

// supTestKit builds a supervisor over a temp store with a guest role, a fixed
// clock, and the given launcher. Returns the supervisor, store, and a pointer to
// the mutable clock.
func supTestKit(t *testing.T, l Launcher) (*Supervisor, Store, *time.Time) {
	t.Helper()
	store := NewMemStore()
	if err := store.PutRole("default", Role{Name: "guest", Scope: Scope{Destinations: []string{"anthropic"}, TTL: time.Hour}}); err != nil {
		t.Fatal(err)
	}
	clk := time.Unix(1000, 0).UTC()
	clkp := &clk
	sup := NewSupervisor(store, l, "holder-A", 60*time.Second, 30*time.Second,
		func() time.Time { return *clkp }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return sup, store, clkp
}

func TestRaiseEnrollsAndRecordsLiveInstance(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, f)
	inst, tok, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest", Unit: "AET-1"})
	if err != nil {
		t.Fatal(err)
	}
	if tok == "" {
		t.Fatal("expected a minted identity token")
	}
	if inst.Phase != PhaseLive || inst.Activity != ActivityRunning {
		t.Fatalf("phase/activity = %s/%s", inst.Phase, inst.Activity)
	}
	if inst.Lease.Holder != "holder-A" || !inst.Lease.Expiry.Equal(time.Unix(1060, 0).UTC()) {
		t.Fatalf("lease = %+v", inst.Lease)
	}
	if got, ok := store.GetInstance("w1"); !ok || got.Location != "fake:w1" {
		t.Fatalf("instance not recorded: %+v ok=%v", got, ok)
	}
	// Identity was enrolled (an actor exists).
	if len(store.ListActors()) != 1 {
		t.Fatalf("expected 1 actor, got %d", len(store.ListActors()))
	}
	if f.raised[0] != "w1" {
		t.Fatalf("launcher not called: %+v", f.raised)
	}
}

// A personal raise records its owner and session kind on the Instance (and the
// launcher sees them on the spec); an ordinary raise leaves both empty.
func TestRaiseRecordsOwnerAndSessionKind(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, f)
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "p1", Role: "guest", Owner: "alice", SessionKind: "personal"}); err != nil {
		t.Fatal(err)
	}
	got, ok := store.GetInstance("p1")
	if !ok || got.Owner != "alice" || got.SessionKind != "personal" {
		t.Fatalf("instance = %+v,%v; want owner alice, kind personal", got, ok)
	}
	if f.gotSpec.Owner != "alice" || f.gotSpec.SessionKind != "personal" {
		t.Fatalf("launcher spec = %+v", f.gotSpec)
	}
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.GetInstance("w1"); got.Owner != "" || got.SessionKind != "" {
		t.Fatalf("plain raise instance = %+v; want no owner/kind", got)
	}
}

// A standing raise records its name and kind on the Instance; the name is how
// the standing reconciler matches a cove to its declaration.
func TestRaiseRecordsStandingName(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, f)
	id := StandingActorID("default", "guest", "alice-bot")
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: id, Role: "guest", Name: "alice-bot", SessionKind: SessionKindStanding}); err != nil {
		t.Fatal(err)
	}
	got, ok := store.GetInstance(id)
	if !ok || got.Name != "alice-bot" || got.SessionKind != SessionKindStanding || got.Owner != "" {
		t.Fatalf("instance = %+v,%v; want name alice-bot, kind standing, no owner", got, ok)
	}
}

func TestRaiseRollsBackIdentityWhenLauncherFails(t *testing.T) {
	f := &fakeLauncher{raiseErr: errors.New("backend down")}
	sup, store, _ := supTestKit(t, f)
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"}); err == nil {
		t.Fatal("expected raise to fail")
	}
	if len(store.ListActors()) != 0 {
		t.Fatal("failed raise must leave no dangling identity")
	}
	if _, ok := store.GetInstance("w1"); ok {
		t.Fatal("failed raise must record no instance")
	}
}

// A studio supervisor stamps the default KitRef on the raise; when the launcher
// reports ErrKitNotReady it resolves the definition from the registry, calls
// PrepareKit once, and retries the raise, which then succeeds.
func TestSupervisorPreparesKitOnNotReadyThenRaises(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive, notReadyOnce: true, prepareState: KitReady}
	sup, store, _ := supTestKit(t, fl)
	sk := studio.StudioKit{Kind: studio.Kind, Egress: []string{"github.com"}}
	ref, err := EnsureStudioKit(store, "base", sk)
	if err != nil {
		t.Fatal(err)
	}
	sup.SetDefaultStudioKit(ref)

	inst, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "spider", Project: "default", Role: "guest"})
	if err != nil {
		t.Fatalf("Raise after prepare: %v", err)
	}
	if fl.prepareCalls != 1 {
		t.Fatalf("PrepareKit called %d times, want 1", fl.prepareCalls)
	}
	if len(fl.raised) != 1 || inst.Location == "" {
		t.Fatalf("cove not raised after prepare+retry: raised=%v inst=%+v", fl.raised, inst)
	}
	if fl.gotSpec.Kit != ref {
		t.Fatalf("raise spec.Kit = %v, want the default studio ref %v", fl.gotSpec.Kit, ref)
	}
	if fl.preparedDef.Ref != ref || !slices.Contains(fl.preparedDef.Kit.Egress, "github.com") {
		t.Fatalf("PrepareKit got the wrong definition: %+v", fl.preparedDef)
	}
	if _, ok := store.GetInstance("spider"); !ok {
		t.Fatal("prepared+raised cove must be recorded")
	}
}

// While the config repo manages the default kit, a role with no kit raises the
// kit's current version — a commit to kits/default/ after serve start reaches
// the next raise — not the version wired at serve start.
func TestSupervisorRaisesManagedDefaultKitCurrent(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, fl)
	id := studio.DefaultStudioKitID
	if _, _, err := PushKitFiles(store, id, kittreetest.Files("kit.yml", "kind: studio\negress: [one.example]\n")); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyConfig(ConfigWrite{Marks: []ConfigMark{{Kind: ConfigKindKit, Name: id, Commit: "abc1234", Digest: "d", AppliedAt: time.Unix(1, 0).UTC()}}}); err != nil {
		t.Fatal(err)
	}
	ref, err := EnsureDefaultStudioKit(store)
	if err != nil || ref.Version != 1 {
		t.Fatalf("default ref = %+v, %v", ref, err)
	}
	sup.SetDefaultStudioKit(ref)
	// The next apply pushes v2.
	if _, _, err := PushKitFiles(store, id, kittreetest.Files("kit.yml", "kind: studio\negress: [two.example]\n")); err != nil {
		t.Fatal(err)
	}
	def, have, err := sup.raiseKit("default", Role{Name: "guest"})
	if err != nil || !have {
		t.Fatalf("raiseKit = %v, %v", have, err)
	}
	if def.Ref.Version != 2 || !slices.Contains(def.Kit.Egress, "two.example") {
		t.Fatalf("raise resolved %v egress %v, want v2's", def.Ref, def.Kit.Egress)
	}
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "guest"}); err != nil {
		t.Fatal(err)
	}
	if fl.gotSpec.Kit.ID != id || fl.gotSpec.Kit.Version != 2 {
		t.Fatalf("raise spec.Kit = %v, want %s v2", fl.gotSpec.Kit, id)
	}
	if inst, _ := store.GetInstance("w1"); inst.Kit.Version != 2 {
		t.Fatalf("instance recorded kit %v, want v2", inst.Kit)
	}
}

// An unmanaged default kit raises exactly the version wired at serve start.
func TestSupervisorRaisesUnmanagedDefaultKitWired(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, fl)
	ref, err := EnsureDefaultStudioKit(store)
	if err != nil {
		t.Fatal(err)
	}
	sup.SetDefaultStudioKit(ref)
	if _, _, err := PushKitFiles(store, studio.DefaultStudioKitID, kittreetest.Files("kit.yml", "kind: studio\negress: [two.example]\n")); err != nil {
		t.Fatal(err)
	}
	def, have, err := sup.raiseKit("default", Role{Name: "guest"})
	if err != nil || !have || def.Ref.Version != ref.Version {
		t.Fatalf("raiseKit = %v %v %v, want the wired %v", def.Ref, have, err, ref)
	}
}

// A PrepareKit that is still preparing (async remote build) must NOT block the
// raise: the raise fails cleanly (retried on the next reconcile) and leaves no
// dangling identity or instance.
func TestSupervisorDefersWhenKitPreparing(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive, notReadyOnce: true, prepareState: KitPreparing}
	sup, store, _ := supTestKit(t, fl)
	ref, err := EnsureStudioKit(store, "base", studio.StudioKit{Kind: studio.Kind, Egress: []string{"github.com"}})
	if err != nil {
		t.Fatal(err)
	}
	sup.SetDefaultStudioKit(ref)

	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "spider", Project: "default", Role: "guest"}); err == nil {
		t.Fatal("expected the raise to defer (error) while the kit is preparing")
	}
	if len(fl.raised) != 0 {
		t.Fatal("no cove may be raised while the kit is still preparing")
	}
	if len(store.ListActors()) != 0 {
		t.Fatal("a deferred raise must roll back the identity")
	}
	if _, ok := store.GetInstance("spider"); ok {
		t.Fatal("a deferred raise must record no instance")
	}
}

// A role that names a kit raises from that registered studio kit, not the
// wiring-set default studio kit.
func TestRaiseUsesRoleStudioKit(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, fl)
	sk := studio.StudioKit{Kind: studio.Kind, Egress: []string{"github.com"}}
	if _, err := EnsureStudioKit(store, "web", sk); err != nil {
		t.Fatal(err)
	}
	if err := store.PutRole("default", Role{Name: "dev", Kit: "web", Scope: Scope{TTL: time.Hour}}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "dev"}); err != nil {
		t.Fatal(err)
	}
	if fl.gotSpec.Kit.ID != "web" || fl.gotSpec.Kit.Digest != studio.BuildDigest(sk, harnessinstall.Default()) {
		t.Fatalf("raise spec.Kit = %+v, want the studio ref for web", fl.gotSpec.Kit)
	}
}

// The session context is compiled at raise; the prompt stays the launch text.
// A kit stored with an over-budget prompt (before the budget existed) still
// raises: the push path rejects new ones, Compile truncates old ones.
func TestRaiseStoredOverBudgetKitTruncates(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, fl)
	sk := studio.StudioKit{Kind: studio.Kind, Prompt: strings.Repeat("old kit line\n", 100)}
	text, err := studio.RenderKitYAML(sk)
	if err != nil {
		t.Fatal(err)
	}
	v, err := store.PushKit("legacy", string(text))
	if err != nil {
		t.Fatal(err)
	}
	sup.SetDefaultStudioKit(KitRef{ID: "legacy", Version: v, Digest: studio.BuildDigest(sk, harnessinstall.Default())})
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "guest", Prompt: "P"}); err != nil {
		t.Fatalf("a stored over-budget kit must still raise: %v", err)
	}
	if c := fl.gotSpec.Context; c == nil || !strings.Contains(c.Core, "(truncated — see kit/CORE-full.md)") {
		t.Fatalf("want a truncated kit core: %+v", c)
	}
}

func TestPushStudioKitRejectsOverBudgetPrompt(t *testing.T) {
	_, store, _ := supTestKit(t, &fakeLauncher{})
	cfg := "kind: studio\nprompt: " + strings.Repeat("x", 801) + "\n"
	if _, _, err := PushStudioKit(store, "big", cfg); err == nil || !strings.Contains(err.Error(), "801 bytes") {
		t.Fatalf("push must reject an over-budget prompt, got %v", err)
	}
}

// The unit reaches the boilerplate: with one, `send` defaults to the ticket.
func TestRaiseContextCarriesUnit(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive}
	sup, _, _ := supTestKit(t, fl)
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "guest", Unit: "AET-9", Prompt: "P"}); err != nil {
		t.Fatal(err)
	}
	if c := fl.gotSpec.Context; c == nil || !strings.Contains(c.Core, "Your ticket: keep it current") {
		t.Fatalf("want ticket default with a unit: %+v", c)
	}
}

func TestRaiseCompilesContext(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, fl)
	sk := studio.StudioKit{Kind: studio.Kind, Prompt: "KITLAYER"}
	ref, _ := EnsureStudioKit(store, "web", sk)
	sup.SetDefaultStudioKit(ref)
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "guest", Prompt: "LAUNCHLAYER", Name: "bot", SessionKind: SessionKindStanding}); err != nil {
		t.Fatal(err)
	}
	if fl.gotSpec.Prompt != "LAUNCHLAYER" {
		t.Fatalf("prompt must be the launch text only, got %q", fl.gotSpec.Prompt)
	}
	c := fl.gotSpec.Context
	if c == nil || !strings.Contains(c.Core, "KITLAYER") || !strings.Contains(c.Core, `standing session "bot"`) || !strings.Contains(c.Core, "## Kit — web@v") {
		t.Fatalf("context missing layers: %+v", c)
	}
}

// A raise with no kit still gets the boilerplate.
func TestRaiseContextWithoutKit(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive}
	sup, _, _ := supTestKit(t, fl)
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "guest", Prompt: "P"}); err != nil {
		t.Fatal(err)
	}
	if c := fl.gotSpec.Context; c == nil || !strings.Contains(c.Core, "## Boilerplate") || strings.Contains(c.Core, "## Kit") {
		t.Fatalf("want boilerplate only: %+v", c)
	}
}

func TestRaiseRequiresExistingRole(t *testing.T) {
	sup, _, _ := supTestKit(t, &fakeLauncher{})
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "ghost"}); err == nil {
		t.Fatal("expected fail-closed on unknown role")
	}
}

func TestRaiseBaselinesCommitSeqFromTailReader(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	sup.SetTailReader(&fakeTailReader{seq: 7, ok: true})
	inst, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})
	if err != nil {
		t.Fatal(err)
	}
	if inst.CommitSeq != 7 {
		t.Fatalf("CommitSeq = %d, want 7 (baselined from tail reader)", inst.CommitSeq)
	}
	if inst.CommitCursor != "" {
		t.Fatalf("CommitCursor = %q, want \"\" (an ordering baseline, not an echoable id — the cove has read nothing yet)", inst.CommitCursor)
	}
	got, _ := store.GetInstance("w1")
	if got.CommitSeq != 7 || got.CommitCursor != "" {
		t.Fatalf("persisted commit cursor = %+v, want CommitSeq=7 CommitCursor=\"\"", got)
	}
}

func TestRaiseCommitSeqZeroWithNoTailReader(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive}) // no SetTailReader call
	inst, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})
	if err != nil {
		t.Fatal(err)
	}
	if inst.CommitSeq != 0 || inst.CommitCursor != "" {
		t.Fatalf("commit cursor = %+v, want zero (no tail reader wired)", inst)
	}
	got, _ := store.GetInstance("w1")
	if got.CommitSeq != 0 || got.CommitCursor != "" {
		t.Fatalf("persisted commit cursor = %+v, want zero", got)
	}
}

func TestReportSetsActivityAndRenewsLease(t *testing.T) {
	sup, store, clk := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})
	*clk = clk.Add(10 * time.Second) // now 1010
	if err := sup.Report(context.Background(), "w1", ActivityWaiting); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetInstance("w1")
	if got.Activity != ActivityWaiting {
		t.Fatalf("activity = %s", got.Activity)
	}
	if !got.Lease.Expiry.Equal(time.Unix(1070, 0).UTC()) { // 1010 + 60
		t.Fatalf("lease not renewed: %+v", got.Lease)
	}
	if got.Phase != PhaseLive {
		t.Fatalf("report must not change Phase off Done: %s", got.Phase)
	}
}

func TestReportDoneTearsDown(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, f)
	sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})
	if err := sup.SetEndRequested("w1", "finished"); err != nil { // asked to end: Done ends it
		t.Fatal(err)
	}
	if err := sup.Report(context.Background(), "w1", ActivityDone); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.GetInstance("w1"); ok {
		t.Fatal("Done should tear the instance down")
	}
	if len(store.ListActors()) != 0 {
		t.Fatal("teardown should revoke the identity")
	}
	if len(f.tornDown) != 1 || f.tornDown[0] != "w1" {
		t.Fatalf("launcher teardown not called: %+v", f.tornDown)
	}
}

// Entering Waiting keeps the wake-on baseline: a reply that landed while the
// cove was Running (e.g. during an episode's background hold) and was not yet
// woken for must still wake it once it waits. WaitingSince still restarts.
func TestReportWaitingKeepsWaitSeq(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	tail := &fakeTailReader{seq: 9, ok: true}
	sup.SetTailReader(tail)
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"}); err != nil {
		t.Fatal(err)
	}
	if err := sup.SetWaitSeq("w1", 3); err != nil {
		t.Fatal(err)
	}
	tail.seq = 12 // a reply (Seq 10..12) arrived while Running
	if err := sup.Report(context.Background(), "w1", ActivityWaiting); err != nil {
		t.Fatal(err)
	}
	inst, _ := store.GetInstance("w1")
	if inst.WaitingSince.IsZero() {
		t.Fatal("WaitingSince not set on transition into Waiting")
	}
	if inst.WaitSeq != 3 {
		t.Fatalf("WaitSeq = %d, want 3 (kept on entering Waiting, not re-baselined past replies)", inst.WaitSeq)
	}

	// A second Report(Waiting) while already Waiting must NOT reset
	// WaitingSince, nor touch a cursor set in between.
	first := inst.WaitingSince
	if err := sup.SetWaitSeq("w1", 4); err != nil {
		t.Fatal(err)
	}
	if err := sup.Report(context.Background(), "w1", ActivityWaiting); err != nil {
		t.Fatal(err)
	}
	inst, _ = store.GetInstance("w1")
	if !inst.WaitingSince.Equal(first) {
		t.Fatal("WaitingSince reset while already Waiting")
	}
	if inst.WaitSeq != 4 {
		t.Fatalf("WaitSeq cleared while already Waiting, got %d", inst.WaitSeq)
	}
}

// Entering Running baselines WaitSeq to the log tail: the run that starts now
// reads its inbox itself, so only later replies need a Wake. A Running report
// while already Running leaves the baseline alone.
func TestReportRunningBaselinesWaitSeq(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	tail := &fakeTailReader{seq: 2, ok: true}
	sup.SetTailReader(tail)
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"}); err != nil {
		t.Fatal(err)
	}
	if err := sup.Report(context.Background(), "w1", ActivityWaiting); err != nil {
		t.Fatal(err)
	}
	tail.seq = 7
	if err := sup.Report(context.Background(), "w1", ActivityRunning); err != nil {
		t.Fatal(err)
	}
	inst, _ := store.GetInstance("w1")
	if inst.WaitSeq != 7 {
		t.Fatalf("WaitSeq = %d, want 7 (baselined to the tail on entering Running)", inst.WaitSeq)
	}
	tail.seq = 9
	if err := sup.Report(context.Background(), "w1", ActivityRunning); err != nil {
		t.Fatal(err)
	}
	inst, _ = store.GetInstance("w1")
	if inst.WaitSeq != 7 {
		t.Fatalf("WaitSeq = %d, want 7 (unchanged while already Running)", inst.WaitSeq)
	}
}

// fakeTailReader is a scripted tailReader standing in for a message log's TailSeq.
type fakeTailReader struct {
	seq int64
	ok  bool
}

func (f *fakeTailReader) TailSeq() (int64, bool) { return f.seq, f.ok }

// Raise baselines WaitSeq to the log tail: the cove starts Running and reads
// its inbox itself, so only later replies need a Wake.
func TestRaiseBaselinesWaitSeqFromTailReader(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	sup.SetTailReader(&fakeTailReader{seq: 9, ok: true})
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"}); err != nil {
		t.Fatal(err)
	}
	inst, _ := store.GetInstance("w1")
	if inst.WaitSeq != 9 {
		t.Fatalf("WaitSeq = %d, want 9 (baselined from tail reader at raise)", inst.WaitSeq)
	}
}

func TestReportWaitingWaitSeqZeroWithNoTailReader(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive}) // no SetTailReader call
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"}); err != nil {
		t.Fatal(err)
	}
	if err := sup.Report(context.Background(), "w1", ActivityWaiting); err != nil {
		t.Fatal(err)
	}
	inst, _ := store.GetInstance("w1")
	if inst.WaitSeq != 0 {
		t.Fatalf("WaitSeq = %d, want 0 (no tail reader wired)", inst.WaitSeq)
	}
}

func TestTeardownIsIdempotent(t *testing.T) {
	sup, _, _ := supTestKit(t, &fakeLauncher{})
	sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})
	if err := sup.Teardown(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	if err := sup.Teardown(context.Background(), "w1"); err != nil {
		t.Fatalf("second teardown must be a no-op, got %v", err)
	}
}

// removerLauncher is a fakeLauncher that can remove a studio by actor id.
type removerLauncher struct {
	*fakeLauncher
	removed []string
	err     error
}

func (r *removerLauncher) RemoveStudio(_ context.Context, actorID string) error {
	r.removed = append(r.removed, actorID)
	return r.err
}

// A teardown that finds no instance still removes any studio container
// carrying the id (StudioRemover), and fails while that removal does, so a
// container that outlived its record is not left running (COV-1305).
func TestTeardownWithoutRecordRemovesStudio(t *testing.T) {
	rl := &removerLauncher{fakeLauncher: &fakeLauncher{}}
	sup, _, _ := supTestKit(t, rl)
	if err := sup.Teardown(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rl.removed, []string{"w1"}) || len(rl.tornDown) != 0 {
		t.Fatalf("removed=%v tornDown=%v; want only RemoveStudio(w1)", rl.removed, rl.tornDown)
	}
	rl.err = errors.New("manager m1: docker down")
	if err := sup.Teardown(context.Background(), "w1"); err == nil {
		t.Fatal("want the removal's error")
	}
}

// A teardown of an id whose raise is in flight (an identity, no instance yet)
// leaves the new studio alone (COV-1305).
func TestTeardownWithoutRecordSparesRaiseInFlight(t *testing.T) {
	rl := &removerLauncher{fakeLauncher: &fakeLauncher{}}
	sup, store, _ := supTestKit(t, rl)
	if err := store.AddActor(Actor{ID: "w1", TokenHash: "deadbeef", Grants: []Grant{{Project: "default", Role: "guest"}}}); err != nil {
		t.Fatal(err)
	}
	if err := sup.Teardown(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	if len(rl.removed) != 0 {
		t.Fatalf("removed=%v; want the raising studio left alone", rl.removed)
	}
}

// Teardown keeps the ended session's record, gone, as it removes its
// instance: the rail's lookup and the session view read it (COV-446).
func TestTeardownKeepsEndedSession(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{})
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest", Mission: "Fix the login test"}); err != nil {
		t.Fatal(err)
	}
	if err := sup.Teardown(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.GetInstance("w1"); ok {
		t.Fatal("instance still present after teardown")
	}
	ended, ok := store.EndedSession("w1")
	if !ok || ended.Phase != PhaseGone || ended.Mission != "Fix the login test" || ended.Role != "guest" {
		t.Fatalf("EndedSession = %+v, %v; want w1, gone, with its mission", ended, ok)
	}
}

// revokeFailingStore wraps a real Store and forces RemoveActor to fail with a
// real error (as opposed to "not found") while delegating everything else, so
// tests can exercise Teardown's revoke-before-deregister failure path.
type revokeFailingStore struct {
	Store
	removeActorErr error
}

func (s *revokeFailingStore) RemoveActor(id string) error {
	if s.removeActorErr != nil {
		return s.removeActorErr
	}
	return s.Store.RemoveActor(id)
}

// TestTeardownPropagatesRevokeFailure proves that a genuine identity-revoke
// failure makes Teardown return a non-nil error and leaves the Instance in
// place (not the Actor, which the real store still has) so a retry re-drives
// the whole teardown, including the revoke, instead of silently leaving a
// live token behind.
func TestTeardownPropagatesRevokeFailure(t *testing.T) {
	real := NewMemStore()
	if err := real.PutRole("default", Role{Name: "guest", Scope: Scope{Destinations: []string{"anthropic"}, TTL: time.Hour}}); err != nil {
		t.Fatal(err)
	}
	store := &revokeFailingStore{Store: real, removeActorErr: errors.New("store write failed")}
	clk := time.Unix(1000, 0).UTC()
	clkp := &clk
	f := &fakeLauncher{}
	sup := NewSupervisor(store, f, "holder-A", 60*time.Second, 30*time.Second,
		func() time.Time { return *clkp }, slog.New(slog.NewTextHandler(io.Discard, nil)))

	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"}); err != nil {
		t.Fatal(err)
	}
	if len(store.ListActors()) != 1 {
		t.Fatalf("expected actor to be present before teardown, got %d", len(store.ListActors()))
	}

	if err := sup.Teardown(context.Background(), "w1"); err == nil {
		t.Fatal("expected teardown to fail when identity revocation fails")
	}

	if _, ok := store.GetInstance("w1"); !ok {
		t.Fatal("a failed revoke must leave the Instance in place so a retry re-revokes")
	}
	if len(store.ListActors()) != 1 {
		t.Fatal("actor should still be present after the failed revoke")
	}

	// A retry with the revoke now working should succeed and clean everything up.
	store.removeActorErr = nil
	if err := sup.Teardown(context.Background(), "w1"); err != nil {
		t.Fatalf("retry after revoke recovers should succeed, got %v", err)
	}
	if _, ok := store.GetInstance("w1"); ok {
		t.Fatal("instance should be gone after the successful retry")
	}
	if len(store.ListActors()) != 0 {
		t.Fatal("actor should be revoked after the successful retry")
	}
}

// TestTeardownKeepsState: no teardown purges a session's persisted state;
// PurgeState and StateOwners pass through to the launcher's StateKeeper
// (COV-249).
func TestTeardownKeepsStateStateKeeperPassThrough(t *testing.T) {
	f := &fakeLauncher{owners: []string{"a", "b"}}
	sup, _, _ := supTestKit(t, f)
	ctx := context.Background()
	sup.Raise(ctx, RaiseSpec{ActorID: "w1", Role: "guest"})
	if err := sup.Teardown(ctx, "w1"); err != nil {
		t.Fatal(err)
	}
	if len(f.purged) != 0 {
		t.Fatalf("Teardown must keep state; purged %v", f.purged)
	}
	if err := sup.PurgeState(ctx, "w1"); err != nil || !slices.Equal(f.purged, []string{"w1"}) {
		t.Fatalf("PurgeState: err=%v purged=%v", err, f.purged)
	}
	if got, err := sup.StateOwners(ctx); err != nil || !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("StateOwners = %v, %v", got, err)
	}
}

// TestReconcileLostKeepsState: a Lost cove is torn down without purging its
// state — the standing reconciler's re-raise resumes from it.
func TestReconcileLostKeepsState(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessDead}
	sup, _, clk := supTestKit(t, f)
	sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})
	*clk = clk.Add(2 * time.Minute)
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.tornDown) != 1 || len(f.purged) != 0 {
		t.Fatalf("tornDown=%v purged=%v; want torn down, state kept", f.tornDown, f.purged)
	}
}

// A session raised before recovery existed (Recoverable unset) is reaped when
// found dead; a recoverable one recovers (recovery_test.go).
func TestReconcileReapsExpiredDead(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessDead}
	sup, store, clk := supTestKit(t, f)
	sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})
	sup.patchInstance("w1", func(i *Instance) { i.Recoverable = false })
	*clk = clk.Add(2 * time.Minute) // lease (60s) now expired
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.GetInstance("w1"); ok {
		t.Fatal("expired+dead instance must be reaped")
	}
	if len(store.ListActors()) != 0 {
		t.Fatal("reaped instance must be revoked")
	}
	if len(f.tornDown) != 1 {
		t.Fatalf("launcher teardown expected once, got %d", len(f.tornDown))
	}
}

func TestReconcileAdoptsExpiredAlive(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, clk := supTestKit(t, f)
	sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})
	// Simulate another holder owning it, lease expired.
	inst, _ := store.GetInstance("w1")
	inst.Lease = Lease{Holder: "holder-B", Expiry: time.Unix(900, 0).UTC()}
	store.PutInstance(inst)
	*clk = clk.Add(1 * time.Minute) // now 1060 > 900
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, ok := store.GetInstance("w1")
	if !ok {
		t.Fatal("alive instance must be adopted, not reaped")
	}
	if got.Lease.Holder != "holder-A" || !got.Lease.Expiry.Equal(time.Unix(1120, 0).UTC()) {
		t.Fatalf("lease not stolen+renewed: %+v", got.Lease)
	}
	if len(f.tornDown) != 0 {
		t.Fatal("alive instance must not be torn down")
	}
}

// A connector report landing while Reconcile is probing must survive the
// adopt write: the adopt touches only the lease, on a fresh read.
func TestReconcileAdoptKeepsConcurrentConnectorReport(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, clk := supTestKit(t, f)
	sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})
	inst, _ := store.GetInstance("w1")
	inst.Lease = Lease{Holder: "holder-B", Expiry: time.Unix(900, 0).UTC()}
	store.PutInstance(inst)
	*clk = clk.Add(1 * time.Minute)
	f.onProbe = func(inst Instance) {
		if err := sup.RecordConnector(inst.ActorID, "fp-new"); err != nil {
			t.Fatal(err)
		}
	}
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetInstance("w1")
	if got.Connector != "fp-new" {
		t.Fatalf("connector = %q, want the report that landed mid-pass", got.Connector)
	}
	if got.Lease.Holder != "holder-A" {
		t.Fatalf("lease not adopted: %+v", got.Lease)
	}
}

// A connector report landing while Reconcile re-applies another cove's egress
// must survive that cove's own lease renew (written from the pass's snapshot
// before the fix).
func TestReconcileRenewKeepsConcurrentConnectorReport(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, clk := supTestKit(t, f)
	sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})
	sup.Raise(context.Background(), RaiseSpec{ActorID: "w2", Role: "guest"})
	if err := store.PutRole("default", Role{Name: "guest", Scope: Scope{Destinations: []string{"anthropic"}, TTL: time.Hour,
		Egress: &EgressPolicy{Domains: []string{"a.com"}}}}); err != nil {
		t.Fatal(err)
	}
	*clk = clk.Add(10 * time.Second) // leases still ours and live: the renew path
	once := false
	f.onEgress = func(Instance) {
		if once { // the first re-apply only, so a later one cannot re-record over a clobber
			return
		}
		once = true
		for _, id := range []string{"w1", "w2"} {
			if err := sup.RecordConnector(id, "fp-"+id); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"w1", "w2"} {
		got, _ := store.GetInstance(id)
		if got.Connector != "fp-"+id {
			t.Fatalf("%s connector = %q, want the report that landed mid-pass", id, got.Connector)
		}
		if !got.Lease.Expiry.Equal(time.Unix(1070, 0).UTC()) {
			t.Fatalf("%s lease not renewed: %+v", id, got.Lease)
		}
	}
}

func TestReconcileLeavesHealthyInstance(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, clk := supTestKit(t, f)
	sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})
	*clk = clk.Add(10 * time.Second) // well within the 60s lease
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetInstance("w1")
	// Ours + unexpired ⇒ renewed to now+ttl; never probed/torn down.
	if !got.Lease.Expiry.Equal(time.Unix(1070, 0).UTC()) {
		t.Fatalf("own lease should be renewed: %+v", got.Lease)
	}
	if len(f.tornDown) != 0 {
		t.Fatal("healthy instance must not be torn down")
	}
}

func TestRestartReadoptsLiveInstances(t *testing.T) {
	// Seed a store with a Live instance as if a prior process had raised it, then
	// build a FRESH supervisor over the same store (a restart) and reconcile.
	store := NewMemStore()
	store.PutInstance(Instance{ActorID: "survivor", Project: "default", Role: "guest",
		Phase: PhaseLive, Lease: Lease{Holder: "old-holder", Expiry: time.Unix(100, 0).UTC()}})
	f := &fakeLauncher{liveness: LivenessAlive}
	clk := time.Unix(1000, 0).UTC()
	sup := NewSupervisor(store, f, "holder-NEW", 60*time.Second, 30*time.Second,
		func() time.Time { return clk }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, ok := store.GetInstance("survivor")
	if !ok {
		t.Fatal("a live instance must survive a restart (re-adopted), not be dropped")
	}
	if got.Lease.Holder != "holder-NEW" {
		t.Fatalf("re-adopt should steal the lease, got holder %q", got.Lease.Holder)
	}
}

// TestReconcileResumesTerminating proves that an instance persisted in
// PhaseTerminating or PhaseLost (e.g. Report(Done) or a prior Teardown that
// marked Terminating then crashed before RemoveInstance) is always finished by
// Reconcile — never renewed or adopted — regardless of lease state. This
// covers the worst case (lease still unexpired, held by self) as well as the
// expired-lease case.
func TestReconcileResumesTerminating(t *testing.T) {
	t.Run("unexpired lease", func(t *testing.T) {
		f := &fakeLauncher{liveness: LivenessAlive}
		sup, store, _ := supTestKit(t, f)
		sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})

		// Simulate a persisted-Terminating crash state: Done was reported (or a
		// Teardown got partway through) but RemoveInstance never ran. The lease
		// is left exactly as Raise set it — unexpired, held by us.
		inst, ok := store.GetInstance("w1")
		if !ok {
			t.Fatal("expected instance after raise")
		}
		inst.Phase = PhaseTerminating
		if err := store.PutInstance(inst); err != nil {
			t.Fatal(err)
		}

		if err := sup.Reconcile(context.Background()); err != nil {
			t.Fatal(err)
		}

		if _, ok := store.GetInstance("w1"); ok {
			t.Fatal("Terminating instance must be torn down by Reconcile, not renewed/adopted")
		}
		if len(store.ListActors()) != 0 {
			t.Fatal("resumed teardown must revoke the identity")
		}
		if len(f.tornDown) != 1 || f.tornDown[0] != "w1" {
			t.Fatalf("launcher teardown not called: %+v", f.tornDown)
		}
	})

	t.Run("expired lease", func(t *testing.T) {
		f := &fakeLauncher{liveness: LivenessAlive}
		sup, store, clk := supTestKit(t, f)
		sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})

		inst, ok := store.GetInstance("w1")
		if !ok {
			t.Fatal("expected instance after raise")
		}
		inst.Phase = PhaseLost
		inst.Recoverable = false // a legacy session; a recoverable one recovers
		if err := store.PutInstance(inst); err != nil {
			t.Fatal(err)
		}
		*clk = clk.Add(2 * time.Minute) // lease (60s) now expired

		if err := sup.Reconcile(context.Background()); err != nil {
			t.Fatal(err)
		}

		if _, ok := store.GetInstance("w1"); ok {
			t.Fatal("Lost instance must be torn down by Reconcile even with an expired lease")
		}
		if len(store.ListActors()) != 0 {
			t.Fatal("resumed teardown must revoke the identity")
		}
		if len(f.tornDown) != 1 || f.tornDown[0] != "w1" {
			t.Fatalf("launcher teardown not called: %+v", f.tornDown)
		}
	})
}

func TestRaisePassesCredsToLauncher(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive}
	sup, _, _ := supTestKit(t, fl)
	_, tok, secret, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest", Prompt: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	if fl.gotCreds.IdentityToken != tok || fl.gotCreds.LaunchSecret != secret {
		t.Fatalf("launcher creds = %+v, want token=%q secret=%q", fl.gotCreds, tok, secret)
	}
	if fl.gotSpec.Prompt != "do it" {
		t.Fatalf("launcher spec.Prompt = %q, want %q", fl.gotSpec.Prompt, "do it")
	}
}

func TestRunStartsAndStops(t *testing.T) {
	sup, _, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { sup.Run(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after ctx cancel")
	}
}

// fakeSink records ControlSink calls for assertions.
type fakeSink struct {
	teardowns []string
	wakes     []string
}

func (f *fakeSink) RequestTeardown(id string)       { f.teardowns = append(f.teardowns, id) }
func (f *fakeSink) Wake(id string, _ ...WakeReason) { f.wakes = append(f.wakes, id) }

// fakeReleaser records RecordRelease calls for assertions (the actual-state-out
// half of the Supervisor↔Allocator seam).
type fakeReleaser struct{ calls []string }

func (f *fakeReleaser) RecordRelease(_ context.Context, project, role, id string) error {
	f.calls = append(f.calls, project+"/"+role+"/"+id)
	return nil
}

// TestTeardownRecordsRelease proves that tearing a live instance down records a
// ReservationReleased for its (project, role, actorID) via the releaser — the
// shadow-ledger release wiring (slice 3).
func TestTeardownRecordsRelease(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	if err := store.PutInstance(Instance{ActorID: "cove-AET-1", Project: "acme", Role: "worker", Phase: PhaseLive, Activity: ActivityRunning}); err != nil {
		t.Fatal(err)
	}
	fr := &fakeReleaser{}
	sup.SetReleaser(fr)
	if err := sup.Teardown(context.Background(), "cove-AET-1"); err != nil {
		t.Fatal(err)
	}
	if len(fr.calls) != 1 || fr.calls[0] != "acme/worker/cove-AET-1" {
		t.Fatalf("release calls = %v", fr.calls)
	}
}

func TestRaiseMintsLaunchSecret(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	inst, tok, secret, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})
	if err != nil {
		t.Fatal(err)
	}
	if tok == "" || secret == "" {
		t.Fatalf("expected token AND launch secret, got tok=%q secret=%q", tok, secret)
	}
	// The hash is stored, never the plaintext.
	if inst.LaunchSecretHash != HashToken(secret) {
		t.Fatalf("launch secret hash not stored correctly")
	}
	if inst.LaunchSecretHash == secret {
		t.Fatal("stored the plaintext launch secret")
	}
	got, _ := store.GetInstance("w1")
	if got.LaunchSecretHash != HashToken(secret) {
		t.Fatal("persisted instance missing launch secret hash")
	}
}

func TestHeartbeatRenewsWithoutChangingActivity(t *testing.T) {
	sup, store, clk := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})
	sup.Report(context.Background(), "w1", ActivityWaiting)
	*clk = clk.Add(10 * time.Second) // 1010
	if err := sup.Heartbeat("w1"); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetInstance("w1")
	if got.Activity != ActivityWaiting {
		t.Fatalf("heartbeat changed activity: %s", got.Activity)
	}
	if !got.Lease.Expiry.Equal(time.Unix(1070, 0).UTC()) { // 1010 + 60
		t.Fatalf("heartbeat did not renew lease: %+v", got.Lease)
	}
	if !got.LastSeen.Equal(time.Unix(1010, 0).UTC()) {
		t.Fatalf("heartbeat did not bump LastSeen: %v", got.LastSeen)
	}
}

func TestHeartbeatErrorsForAbsentInstance(t *testing.T) {
	sup, _, _ := supTestKit(t, &fakeLauncher{})
	if err := sup.Heartbeat("ghost"); err == nil {
		t.Fatal("expected error for absent instance")
	}
}

func TestTeardownNudgesSink(t *testing.T) {
	sup, _, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	sink := &fakeSink{}
	sup.SetControlSink(sink)
	sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})
	if err := sup.Teardown(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	if len(sink.teardowns) != 1 || sink.teardowns[0] != "w1" {
		t.Fatalf("teardown did not nudge the sink: %+v", sink.teardowns)
	}
}

func TestIdlePausesAndSetsPhaseIdled(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, f)
	sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})
	if err := sup.Idle(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	if len(f.paused) != 1 || f.paused[0] != "w1" {
		t.Fatalf("launcher Pause not called: %+v", f.paused)
	}
	got, ok := store.GetInstance("w1")
	if !ok {
		t.Fatal("expected instance to still be recorded after Idle")
	}
	if got.Phase != PhaseIdled {
		t.Fatalf("phase = %s, want %s", got.Phase, PhaseIdled)
	}
}

func TestResumeUnpausesSetsLiveAndWaitingSince(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, clk := supTestKit(t, f)
	sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})
	if err := sup.Idle(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	*clk = clk.Add(5 * time.Minute) // now 1300
	if err := sup.Resume(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	if len(f.resumed) != 1 || f.resumed[0] != "w1" {
		t.Fatalf("launcher Unpause not called: %+v", f.resumed)
	}
	got, ok := store.GetInstance("w1")
	if !ok {
		t.Fatal("expected instance to still be recorded after Resume")
	}
	if got.Phase != PhaseLive {
		t.Fatalf("phase = %s, want %s", got.Phase, PhaseLive)
	}
	if !got.WaitingSince.Equal(time.Unix(1300, 0).UTC()) {
		t.Fatalf("WaitingSince = %v, want %v", got.WaitingSince, time.Unix(1300, 0).UTC())
	}
}

// A collaboration wake (SSH, preview, cert) unpauses the cove but keeps its
// WaitingSince, so opening the studio does not restart its wait timers.
func TestResumeForCollabKeepsWaitingSince(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, clk := supTestKit(t, f)
	sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})
	since := time.Unix(900, 0).UTC()
	sup.patchInstance("w1", func(i *Instance) { i.WaitingSince = since })
	if err := sup.Idle(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	*clk = clk.Add(5 * time.Minute)
	if err := sup.ResumeForCollab(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	if len(f.resumed) != 1 || f.resumed[0] != "w1" {
		t.Fatalf("launcher Unpause not called: %+v", f.resumed)
	}
	got, _ := store.GetInstance("w1")
	if got.Phase != PhaseLive {
		t.Fatalf("phase = %s, want %s", got.Phase, PhaseLive)
	}
	if !got.WaitingSince.Equal(since) {
		t.Fatalf("WaitingSince = %v, want it kept at %v", got.WaitingSince, since)
	}
	if !got.CollabResumedAt.Equal(*clk) {
		t.Fatalf("CollabResumedAt = %v, want %v", got.CollabResumedAt, *clk)
	}
}

func TestSetEscalationPersists(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	if err := store.PutInstance(Instance{ActorID: "cove-1", Phase: PhaseLive, Activity: ActivityWaiting}); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1000, 0)
	if err := sup.SetEscalation("cove-1", 2, at); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetInstance("cove-1")
	if got.EscalationTier != 2 || !got.TierPingedAt.Equal(at) {
		t.Fatalf("escalation state not persisted: tier=%d at=%v", got.EscalationTier, got.TierPingedAt)
	}
}

func TestReportResetsEscalationOnEnteringWaiting(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	// a cove that was mid-escalation, currently Running
	if err := store.PutInstance(Instance{ActorID: "cove-1", Phase: PhaseLive, Activity: ActivityRunning, EscalationTier: 3, TierPingedAt: time.Unix(500, 0)}); err != nil {
		t.Fatal(err)
	}
	if err := sup.Report(context.Background(), "cove-1", ActivityWaiting); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetInstance("cove-1")
	if !got.TierPingedAt.IsZero() || got.EscalationTier != 0 {
		t.Fatalf("entering Waiting must reset escalation: tier=%d at=%v", got.EscalationTier, got.TierPingedAt)
	}
}

func TestSetEscalationCategoryPersistsAcrossWaitingEntry(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	if err := store.PutInstance(Instance{ActorID: "cove-1", Phase: PhaseLive, Activity: ActivityRunning}); err != nil {
		t.Fatal(err)
	}
	if err := sup.SetEscalationCategory("cove-1", "infra"); err != nil {
		t.Fatal(err)
	}
	// entering Waiting resets tier state but must NOT clear the category
	if err := sup.Report(context.Background(), "cove-1", ActivityWaiting); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetInstance("cove-1")
	if got.EscalationCategory != "infra" {
		t.Fatalf("category must persist across Waiting-entry, got %q", got.EscalationCategory)
	}
	if !got.TierPingedAt.IsZero() {
		t.Fatal("tier state should still reset on entering Waiting")
	}
}

// TestReconcileSkipsIdledInstance proves that an Idled instance is never
// probed, reaped, or adopted by Reconcile even with an expired lease — a
// paused cove can't heartbeat, so without the skip the reconciler would
// wrongly treat it as dead. The wake-on engine (not Reconcile) owns its
// lifecycle via Resume/Teardown.
func TestReconcileSkipsIdledInstance(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessDead} // would be reaped if probed
	sup, store, clk := supTestKit(t, f)
	sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"})
	if err := sup.Idle(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	*clk = clk.Add(2 * time.Minute) // lease (60s) now expired
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.probed) != 0 {
		t.Fatalf("Idled instance must not be probed: %+v", f.probed)
	}
	if len(f.tornDown) != 0 {
		t.Fatalf("Idled instance must not be torn down: %+v", f.tornDown)
	}
	got, ok := store.GetInstance("w1")
	if !ok {
		t.Fatal("Idled instance must not be reaped by Reconcile")
	}
	if got.Phase != PhaseIdled {
		t.Fatalf("phase = %s, want %s (Reconcile must not adopt/change it)", got.Phase, PhaseIdled)
	}
}

// A personal raise enrolls the cove with an owner-only addressing override
// (least privilege: it may message its owner and nobody else); a raise with no
// owner keeps the role's addressing (no override).
func TestRaisePersonalGetsOwnerOnlyAddressing(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "p1", Role: "guest", Owner: "alice", SessionKind: SessionKindPersonal}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest", Unit: "AET-1"}); err != nil {
		t.Fatal(err)
	}
	grants := map[string][]Grant{}
	for _, a := range store.ListActors() {
		grants[a.ID] = a.Grants
	}
	p := grants["p1"]
	if len(p) != 1 || p[0].Overrides == nil || len(p[0].Overrides.Addressing) != 1 || p[0].Overrides.Addressing[0] != "user:alice" {
		t.Fatalf("personal cove grant = %+v; want an Addressing override of exactly [user:alice] (a name-only owner; ids are user:<usr_id>)", p)
	}
	if w := grants["w1"]; len(w) != 1 || w[0].Overrides != nil {
		t.Fatalf("Requisitioner cove grant = %+v; want no override", w)
	}
}

// RecordNag stamps the nag time and counts the nag on the instance.
func TestRecordNagPersists(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	if err := store.PutInstance(Instance{ActorID: "cove-1", Phase: PhaseLive, Activity: ActivityWaiting}); err != nil {
		t.Fatal(err)
	}
	first, second := time.Unix(5000, 0).UTC(), time.Unix(9000, 0).UTC()
	if err := sup.RecordNag("cove-1", first); err != nil {
		t.Fatal(err)
	}
	if err := sup.RecordNag("cove-1", second); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetInstance("cove-1")
	if !got.LastNagAt.Equal(second) || got.Nags != 2 {
		t.Fatalf("nag state = last %v / nags %d, want %v / 2", got.LastNagAt, got.Nags, second)
	}
	if err := sup.RecordNag("absent", first); err == nil {
		t.Fatal("RecordNag on an absent instance should error")
	}
}

// KeepWaiting restarts a Waiting session's idle period without waking it: the
// wait baseline moves past the owner's "keep" reply and the ladder resets.
func TestKeepWaitingRestartsIdlePeriod(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	if err := store.PutInstance(Instance{ActorID: "cove-1", Phase: PhaseIdled, Activity: ActivityWaiting,
		WaitSeq: 3, WaitingSince: time.Unix(100, 0), LastNagAt: time.Unix(500, 0), Nags: 2}); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(9000, 0).UTC()
	if err := sup.KeepWaiting("cove-1", 7, at); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetInstance("cove-1")
	if got.WaitSeq != 7 || !got.WaitingSince.Equal(at) || !got.LastNagAt.IsZero() || got.Nags != 0 {
		t.Fatalf("after keep: seq %d since %v last %v nags %d", got.WaitSeq, got.WaitingSince, got.LastNagAt, got.Nags)
	}
	if got.Phase != PhaseIdled || got.Activity != ActivityWaiting {
		t.Fatalf("keep must not wake or resume: phase %v activity %v", got.Phase, got.Activity)
	}
	if err := sup.KeepWaiting("absent", 7, at); err == nil {
		t.Fatal("KeepWaiting on an absent instance should error")
	}
	if err := store.PutInstance(Instance{ActorID: "running", Phase: PhaseLive, Activity: ActivityRunning}); err != nil {
		t.Fatal(err)
	}
	if err := sup.KeepWaiting("running", 7, at); err == nil {
		t.Fatal("KeepWaiting on a non-Waiting instance should error")
	}
	if err := store.PutInstance(Instance{ActorID: "gone", Phase: PhaseGone, Activity: ActivityWaiting}); err != nil {
		t.Fatal(err)
	}
	if err := sup.KeepWaiting("gone", 7, at); err == nil {
		t.Fatal("KeepWaiting on a gone instance should error")
	}
}

// A reply runs another turn; the cove's next Waiting period starts a fresh idle
// ladder, so entering Waiting clears the nag state.
func TestReportResetsNagsOnEnteringWaiting(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	if err := store.PutInstance(Instance{ActorID: "cove-1", Phase: PhaseLive, Activity: ActivityRunning, LastNagAt: time.Unix(500, 0), Nags: 3}); err != nil {
		t.Fatal(err)
	}
	if err := sup.Report(context.Background(), "cove-1", ActivityWaiting); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetInstance("cove-1")
	if !got.LastNagAt.IsZero() || got.Nags != 0 {
		t.Fatalf("entering Waiting must reset nags: last %v / nags %d", got.LastNagAt, got.Nags)
	}
	// Staying Waiting (a repeat report) must not clear nags recorded since.
	if err := sup.RecordNag("cove-1", time.Unix(1500, 0)); err != nil {
		t.Fatal(err)
	}
	if err := sup.Report(context.Background(), "cove-1", ActivityWaiting); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.GetInstance("cove-1"); got.Nags != 1 {
		t.Fatalf("repeat Waiting report cleared nags: %d", got.Nags)
	}
}

// Raise fills the spec's egress policy from the role (after enrolling),
// overriding anything the caller set: a role with a policy yields a spec carrying
// it, a role without one yields nil (the kit default).
func TestRaiseCarriesRoleEgress(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, f)
	if err := store.PutRole("default", Role{Name: "fenced", Scope: Scope{Destinations: []string{"anthropic"}, TTL: time.Hour, Egress: &EgressPolicy{Domains: []string{".b.org", "a.com"}}}}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "e1", Role: "fenced"}); err != nil {
		t.Fatal(err)
	}
	if f.gotSpec.Egress == nil || !reflect.DeepEqual(f.gotSpec.Egress.Domains, []string{".b.org", "a.com"}) {
		t.Fatalf("launcher spec egress = %+v, want the role's policy", f.gotSpec.Egress)
	}
	// A caller-set policy never survives: the role (kit default here) wins.
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "e2", Role: "guest", Egress: &EgressPolicy{Domains: []string{"evil.example"}}}); err != nil {
		t.Fatal(err)
	}
	if f.gotSpec.Egress != nil {
		t.Fatalf("launcher spec egress = %+v, want nil (role has no policy)", f.gotSpec.Egress)
	}
}

func TestRaiseHandsTheRolesConnectorToTheLauncher(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, f)
	if err := store.AddDestination(legacyAnthropic); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"}); err != nil {
		t.Fatal(err)
	}
	if c := f.gotSpec.Connector; c == nil || c.Env["ANTHROPIC_API_KEY"] != "{token}" {
		t.Fatalf("launcher got connector %+v", c)
	}
}

func TestRaiseConnectorConflictRollsBack(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, f)
	a := Destination{Name: "anthropic", Endpoints: []Endpoint{{Name: "anthropic", Route: "/anthropic/", Upstream: "https://a"}}, Env: map[string]string{"X": "1"}}
	b := Destination{Name: "b", Endpoints: []Endpoint{{Name: "b", Route: "/b/", Upstream: "https://b"}}, Env: map[string]string{"X": "2"}}
	for _, d := range []Destination{a, b} {
		if err := store.AddDestination(d); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.PutRole("default", Role{Name: "guest", Scope: Scope{Destinations: []string{"anthropic", "b"}}}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"}); err == nil {
		t.Fatal("conflicting connector must fail the raise")
	}
	if len(f.raised) != 0 || len(store.ListActors()) != 0 {
		t.Fatalf("raise must roll back: raised=%v actors=%v", f.raised, store.ListActors())
	}
}

// A personal session's Studio layer names its owner as its one target.
func TestRaiseContextStudioNamesOwner(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, fl)
	if err := AddPerson(store, "default", Human{Name: "alice", Handle: "alice"}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "p1", Project: "default", Role: "guest", Owner: "alice", SessionKind: SessionKindPersonal, Prompt: "P"}); err != nil {
		t.Fatal(err)
	}
	if c := fl.gotSpec.Context; c == nil || !strings.Contains(c.Core, "`user:alice` — started you") {
		t.Fatalf("studio layer must name the owner: %+v", c)
	}
}

// Authored layers reach the session context; a cleared one vanishes.
func TestRaiseCompilesAuthoredLayers(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, fl)
	if err := SetRoleContext(store, "default", "guest", sessionctx.Layer{Core: "ROLE-RULES"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetProjectContext("default", sessionctx.Layer{Core: "PROJECT-GOALS"}, []sessionctx.Resource{{Name: "cove", Kind: "repo", Ref: "aethons-tools/cove"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetJamContext(sessionctx.Layer{Core: "JAM-RULES"}); err != nil {
		t.Fatal(err)
	}
	raise := func(id string) *sessionctx.Bundle {
		if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: id, Project: "default", Role: "guest", Prompt: "P"}); err != nil {
			t.Fatal(err)
		}
		return fl.gotSpec.Context
	}
	c := raise("w1")
	for _, want := range []string{"ROLE-RULES", "PROJECT-GOALS", "JAM-RULES", "project/resources.md"} {
		if !strings.Contains(c.Core, want) {
			t.Errorf("context missing %q", want)
		}
	}
	if !strings.Contains(c.Files["project/resources.md"], "aethons-tools/cove") {
		t.Error("resources leaf missing")
	}
	if err := store.SetJamContext(sessionctx.Layer{}); err != nil {
		t.Fatal(err)
	}
	if c := raise("w2"); strings.Contains(c.Core, "## Jam") {
		t.Error("a cleared layer must vanish")
	}
}

func TestPushStudioKitRejectsReservedNote(t *testing.T) {
	_, store, _ := supTestKit(t, &fakeLauncher{})
	cfg := "kind: studio\nnotes:\n  - name: tools.md\n    read-when: w\n    body: B\n"
	if _, _, err := PushStudioKit(store, "noted", cfg); WriteStatus(err, 0) != http.StatusBadRequest || !strings.Contains(err.Error(), "tools.md") {
		t.Fatalf("push must reject a note named tools.md, got %v", err)
	}
}

// The kit layer carries the kit's notes and a generated tools.md.
func TestRaiseKitNotesAndTools(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, fl)
	sk := studio.StudioKit{Kind: studio.Kind, Prompt: "K", BuildArgs: map[string]string{"GO_VERSION": "1.27.1"},
		Notes: []studio.KitNote{{Name: "release.md", ReadWhen: "you are releasing", Body: "STEPS"}}}
	ref, err := EnsureStudioKit(store, "web", sk)
	if err != nil {
		t.Fatal(err)
	}
	sup.SetDefaultStudioKit(ref)
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "guest", Prompt: "P"}); err != nil {
		t.Fatal(err)
	}
	c := fl.gotSpec.Context
	if !strings.Contains(c.Files["kit/tools.md"], "| go | 1.27.1 |") || !strings.Contains(c.Files["kit/release.md"], "STEPS") {
		t.Fatalf("kit leaves missing: %v", c.Files)
	}
}

// ContextFor recompiles a running session's bundle from current config.
func TestContextForTracksEdits(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, fl)
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "guest", Name: "bot", SessionKind: SessionKindStanding, Prompt: "P"}); err != nil {
		t.Fatal(err)
	}
	raised := *fl.gotSpec.Context
	got, err := sup.ContextFor("w1")
	if err != nil || got.Fingerprint != raised.Fingerprint {
		t.Fatalf("unchanged config must give the raise bundle: %v (%s vs %s)", err, got.Fingerprint, raised.Fingerprint)
	}
	if err := SetRoleContext(store, "default", "guest", sessionctx.Layer{Core: "NEW RULE"}); err != nil {
		t.Fatal(err)
	}
	got, _ = sup.ContextFor("w1")
	if !strings.Contains(got.Core, "NEW RULE") || !strings.Contains(got.Core, `standing session "bot"`) {
		t.Fatalf("edit not reflected, or session facts lost:\n%s", got.Core)
	}
	if _, err := sup.ContextFor("nobody"); !errors.Is(err, ErrNoInstance) {
		t.Fatalf("unknown actor = %v, want ErrNoInstance", err)
	}
}

// A role's scope.observe reaches the session's context — the observe line and
// the bundle's flag — at a raise and, granted or taken away, at a refresh.
func TestContextObserveFollowsTheRole(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, fl)
	setObserve := func(o string) {
		t.Helper()
		r, _ := store.GetRole("default", "guest")
		r.Scope.Observe = o
		if err := store.PutRole("default", r); err != nil {
			t.Fatal(err)
		}
	}
	setObserve(ObserveAll)
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "guest", Name: "bot", SessionKind: SessionKindStanding, Prompt: "P"}); err != nil {
		t.Fatal(err)
	}
	if c := fl.gotSpec.Context; c == nil || !c.Observe || !strings.Contains(c.Core, "`observe_sessions`") {
		t.Fatalf("raised without observe: %+v", c)
	}
	setObserve("")
	if got, err := sup.ContextFor("w1"); err != nil || got.Observe || strings.Contains(got.Core, "observe_") {
		t.Fatalf("refresh kept observe: %v %+v", err, got)
	}
}

// A role's cache.ttl reaches the session's context at a raise ("1h", "5m"),
// and a role without one carries none.
func TestContextCarriesRoleCacheTTL(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, fl)
	setTTL := func(d time.Duration) {
		t.Helper()
		r, _ := store.GetRole("default", "guest")
		r.Cache.TTL = d
		if err := store.PutRole("default", r); err != nil {
			t.Fatal(err)
		}
	}
	setTTL(CacheTTLLong)
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "guest", Name: "bot", SessionKind: SessionKindStanding, Prompt: "P"}); err != nil {
		t.Fatal(err)
	}
	if c := fl.gotSpec.Context; c == nil || c.CacheTTL != "1h" {
		t.Fatalf("raised without the ttl: %+v", c)
	}
	setTTL(CacheTTLShort)
	if got, err := sup.ContextFor("w1"); err != nil || got.CacheTTL != "5m" {
		t.Fatalf("context = %v %q", err, got.CacheTTL)
	}
	setTTL(0)
	if got, err := sup.ContextFor("w1"); err != nil || got.CacheTTL != "" {
		t.Fatalf("context = %v %q", err, got.CacheTTL)
	}
}

// A running session keeps the kit it was raised with: a newer kit version's
// build-args and egress ceiling (the image doesn't have them) never reach its
// refreshed context, while that version's prompt edits do.
func TestContextForKeepsRaisedKitImage(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, fl)
	v1 := studio.StudioKit{Kind: studio.Kind, Prompt: "V1", Egress: []string{"one.example"}, BuildArgs: map[string]string{"GO_VERSION": "1.0"}}
	ref1, _ := EnsureStudioKit(store, "web", v1)
	sup.SetDefaultStudioKit(ref1)
	if err := store.PutRole("default", Role{Name: "dev", Kit: "web", Scope: Scope{TTL: time.Hour}}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "dev", Prompt: "P"}); err != nil {
		t.Fatal(err)
	}
	if inst, _ := store.GetInstance("w1"); inst.Kit.ID != "web" || inst.Kit.Version != ref1.Version {
		t.Fatalf("instance must record the raised kit: %+v", inst.Kit)
	}
	v2 := studio.StudioKit{Kind: studio.Kind, Prompt: "V2", Egress: []string{"two.example"}, BuildArgs: map[string]string{"GO_VERSION": "2.0"}}
	if _, err := EnsureStudioKit(store, "web", v2); err != nil {
		t.Fatal(err)
	}
	got, err := sup.ContextFor("w1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Core, "V2") {
		t.Errorf("the kit's prompt edits must reach the session:\n%s", got.Core)
	}
	if !strings.Contains(got.Files["kit/tools.md"], "| go | 1.0 |") || !strings.Contains(got.Core, "one.example") || strings.Contains(got.Core, "two.example") {
		t.Errorf("build-args and egress must stay the raised image's:\n%s\n%s", got.Core, got.Files["kit/tools.md"])
	}
	if !strings.Contains(got.Core, "## Kit — "+ref1.String()) {
		t.Errorf("the kit header names the raised image: %s", got.Core)
	}
}

// Lint warnings are logged at raise, not on every refresh.
func TestContextForDoesNotRelogLint(t *testing.T) {
	var buf strings.Builder
	store := NewMemStore()
	if err := store.PutRole("default", Role{Name: "guest", Scope: Scope{TTL: time.Hour}}); err != nil {
		t.Fatal(err)
	}
	clk := time.Unix(1000, 0).UTC()
	sup := NewSupervisor(store, &fakeLauncher{liveness: LivenessAlive}, "h", time.Minute, time.Minute, func() time.Time { return clk }, slog.New(slog.NewTextHandler(&buf, nil)))
	if err := store.SetJamContext(sessionctx.Layer{Core: strings.Repeat("x", sessionctx.BudgetJam+50)}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "guest", Prompt: "P"}); err != nil {
		t.Fatal(err)
	}
	n := strings.Count(buf.String(), "session context")
	if n == 0 {
		t.Fatal("raise must log the truncation warning")
	}
	if _, err := sup.ContextFor("w1"); err != nil {
		t.Fatal(err)
	}
	if strings.Count(buf.String(), "session context") != n {
		t.Fatalf("refresh re-logged the warnings:\n%s", buf.String())
	}
}

// End to end through Raise: a credentialed destination in scope never puts its
// credential name or env templates into the session context.
func TestRaiseContextCarriesNoSecrets(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, fl)
	if err := store.AddDestination(Destination{Name: "gh", Endpoints: []Endpoint{{Name: "gh", Route: "/api/v3/", Upstream: "https://api.github.com"}}, CredName: "gh-pat-SECRETNAME",
		Env: map[string]string{"GH_ENTERPRISE_TOKEN": "{token}", "GH_HOST": "{host}"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutRole("default", Role{Name: "dev", Scope: Scope{Destinations: []string{"gh"}, Credentials: map[string]string{"gh": "role-SECRETCRED"}, TTL: time.Hour}}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "dev", Prompt: "P"}); err != nil {
		t.Fatal(err)
	}
	c := fl.gotSpec.Context
	all := c.Core
	for _, f := range c.Files {
		all += f
	}
	if !strings.Contains(all, "GH_ENTERPRISE_TOKEN") {
		t.Fatal("env key names belong in the studio layer")
	}
	for _, secret := range []string{"SECRETNAME", "SECRETCRED", "{token}", "{host}"} {
		if strings.Contains(all, secret) {
			t.Errorf("context leaks %q", secret)
		}
	}
}

// The raise resolves the role's model-spec BEFORE the kit is built: a role
// bound to a spec pinning a non-default harness version raises (and, on a miss,
// prepares) the image keyed on — and built with — that harness (COV-242).
func TestRaiseKeysKitOnRoleModelSpecHarness(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive, notReadyOnce: true, prepareState: KitReady}
	sup, store, _ := supTestKit(t, fl)
	sk := studio.StudioKit{Kind: studio.Kind, Egress: []string{"github.com"}}
	ref, err := EnsureStudioKit(store, "web", sk)
	if err != nil {
		t.Fatal(err)
	}
	pinned := modelspec.Default("anthropic")
	pinned.Name, pinned.Version = "pinned", "2.1.100"
	pinned.Claude.Plugins = nil
	if err := store.PutModelSpec(pinned); err != nil {
		t.Fatal(err)
	}
	if err := store.PutRole("default", Role{Name: "dev", Kit: "web", ModelSpec: "pinned",
		Scope: Scope{Destinations: []string{"anthropic"}, TTL: time.Hour}}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "dev"}); err != nil {
		t.Fatal(err)
	}
	want := harnessinstall.Install{Type: modelspec.HarnessClaude, Version: "2.1.100", Plugins: []string{}}
	wantDigest := studio.BuildDigest(sk, want)
	if fl.gotSpec.Kit.ID != "web" || fl.gotSpec.Kit.Version != ref.Version || fl.gotSpec.Kit.Digest != wantDigest {
		t.Fatalf("raise spec.Kit = %+v, want web@v%d keyed on the pinned harness (%s)", fl.gotSpec.Kit, ref.Version, wantDigest)
	}
	if wantDigest == ref.Digest {
		t.Fatal("a non-default harness must key a different image than claude-default's")
	}
	if fl.prepareCalls != 1 || fl.preparedDef.Harness.Version != "2.1.100" || len(fl.preparedDef.Harness.Plugins) != 0 ||
		fl.preparedDef.Ref.Digest != wantDigest {
		t.Fatalf("PrepareKit got %+v (calls %d), want the pinned harness", fl.preparedDef, fl.prepareCalls)
	}
	if inst, _ := store.GetInstance("w1"); inst.Kit.Digest != wantDigest {
		t.Fatalf("instance kit = %+v, want the harness-keyed digest", inst.Kit)
	}
}

// With no spec delivered (none bound, none seeded) the image is claude-default's.
func TestRaiseWithoutModelSpecUsesDefaultHarness(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive, notReadyOnce: true, prepareState: KitReady}
	sup, store, _ := supTestKit(t, fl)
	ref, err := EnsureStudioKit(store, "base", studio.StudioKit{Kind: studio.Kind})
	if err != nil {
		t.Fatal(err)
	}
	sup.SetDefaultStudioKit(ref)
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "guest"}); err != nil {
		t.Fatal(err)
	}
	if fl.gotSpec.Kit != ref || fl.preparedDef.Harness.Version != modelspec.DefaultClaudeVersion {
		t.Fatalf("kit = %+v, harness = %+v; want claude-default's", fl.gotSpec.Kit, fl.preparedDef.Harness)
	}
}

// kitConfigCounter counts registry reads of a kit version's tree (each one is
// a LoadKitVersion of the kit).
type kitConfigCounter struct {
	Store
	reads int
}

func (c *kitConfigCounter) KitTree(sha string) (kittree.Tree, bool) {
	c.reads++
	return c.Store.KitTree(sha)
}

// A raise parses (and hashes) its kit once: the definition resolved for the
// role's harness serves the image key, the session context and the prepare.
func TestRaiseResolvesKitOnce(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive, notReadyOnce: true, prepareState: KitReady}
	_, store, _ := supTestKit(t, fl)
	if _, err := EnsureStudioKit(store, "web", studio.StudioKit{Kind: studio.Kind, Prompt: "K"}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutRole("default", Role{Name: "dev", Kit: "web", Scope: Scope{Destinations: []string{"anthropic"}, TTL: time.Hour}}); err != nil {
		t.Fatal(err)
	}
	counted := &kitConfigCounter{Store: store}
	sup := NewSupervisor(counted, fl, "holder-A", 60*time.Second, 30*time.Second, time.Now, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "dev"}); err != nil {
		t.Fatal(err)
	}
	if fl.prepareCalls != 1 || fl.gotSpec.Context == nil || !strings.Contains(fl.gotSpec.Context.Core, "K") {
		t.Fatalf("raise did not prepare + compile the kit: prepares=%d ctx=%+v", fl.prepareCalls, fl.gotSpec.Context)
	}
	if counted.reads != 1 {
		t.Fatalf("kit registry read %d times in one raise, want 1", counted.reads)
	}
}

// holding → running is the same run resuming (a delivered Wake or a background
// task's self-started turn), not a new run: WaitSeq must not jump past a reply
// that landed while holding and has not been woken for yet.
func TestReportHoldingToRunningKeepsWaitSeq(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	tail := &fakeTailReader{seq: 2, ok: true}
	sup.SetTailReader(tail)
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"}); err != nil {
		t.Fatal(err)
	}
	if err := sup.Report(context.Background(), "w1", ActivityHolding); err != nil {
		t.Fatal(err)
	}
	tail.seq = 5 // a reply landed while holding
	if err := sup.Report(context.Background(), "w1", ActivityRunning); err != nil {
		t.Fatal(err)
	}
	inst, _ := store.GetInstance("w1")
	if inst.WaitSeq != 2 {
		t.Fatalf("WaitSeq = %d, want 2 (holding→running keeps the baseline)", inst.WaitSeq)
	}
	if !inst.WaitingSince.IsZero() {
		t.Fatal("holding must not stamp WaitingSince")
	}
}

// raiseWithTurnEnd raises w1 under a role carrying the given turn-end policy;
// *now is the supervisor's clock.
func raiseWithTurnEnd(t *testing.T, te TurnEndPolicy) (*Supervisor, Store, *time.Time) {
	t.Helper()
	sup, store, now := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	if err := store.PutRole("default", Role{Name: "te", Scope: Scope{Destinations: []string{"anthropic"}}, TurnEnd: te}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "te"}); err != nil {
		t.Fatal(err)
	}
	return sup, store, now
}

func TestReportTurnEndArmsIdleDeadline(t *testing.T) {
	sup, store, now := raiseWithTurnEnd(t, TurnEndPolicy{IdleTimeout: 30 * time.Minute})
	*now = time.Unix(2000, 0)
	if err := sup.Report(context.Background(), "w1", ActivityWaiting); err != nil {
		t.Fatal(err)
	}
	inst, _ := store.GetInstance("w1")
	if !inst.TurnEndedAt.Equal(time.Unix(2000, 0)) || !inst.IdleDeadline.Equal(time.Unix(2000, 0).Add(30*time.Minute)) {
		t.Fatalf("turn ended %v, deadline %v", inst.TurnEndedAt, inst.IdleDeadline)
	}
}

// holding → waiting is the same turn end: no re-stamp.
func TestReportHoldingToWaitingKeepsTurnEnd(t *testing.T) {
	sup, store, now := raiseWithTurnEnd(t, TurnEndPolicy{IdleTimeout: time.Minute})
	*now = time.Unix(3000, 0)
	_ = sup.Report(context.Background(), "w1", ActivityHolding)
	*now = time.Unix(3500, 0)
	_ = sup.Report(context.Background(), "w1", ActivityWaiting)
	inst, _ := store.GetInstance("w1")
	if !inst.TurnEndedAt.Equal(time.Unix(3000, 0)) || !inst.IdleDeadline.Equal(time.Unix(3060, 0)) {
		t.Fatalf("holding→waiting re-stamped: turn ended %v, deadline %v", inst.TurnEndedAt, inst.IdleDeadline)
	}
}

func TestReportTurnEndNoTimeoutNoDeadline(t *testing.T) {
	sup, store, _ := raiseWithTurnEnd(t, TurnEndPolicy{})
	_ = sup.Report(context.Background(), "w1", ActivityWaiting)
	if inst, _ := store.GetInstance("w1"); !inst.IdleDeadline.IsZero() || inst.TurnEndedAt.IsZero() {
		t.Fatalf("deadline %v turn ended %v; want no deadline, turn end stamped", inst.IdleDeadline, inst.TurnEndedAt)
	}
}

func TestReportTurnEndConsumesNextOverride(t *testing.T) {
	sup, store, now := raiseWithTurnEnd(t, TurnEndPolicy{IdleTimeout: time.Hour})
	if err := sup.SetIdleOverride("w1", IdleOverride{Duration: 5 * time.Minute, Scope: IdleScopeNext}); err != nil {
		t.Fatal(err)
	}
	*now = time.Unix(2000, 0)
	_ = sup.Report(context.Background(), "w1", ActivityWaiting)
	inst, _ := store.GetInstance("w1")
	if !inst.IdleDeadline.Equal(time.Unix(2000, 0).Add(5*time.Minute)) || inst.IdleOverride != nil {
		t.Fatalf("first turn end: deadline %v override %+v", inst.IdleDeadline, inst.IdleOverride)
	}
	_ = sup.Report(context.Background(), "w1", ActivityRunning)
	*now = time.Unix(4000, 0)
	_ = sup.Report(context.Background(), "w1", ActivityWaiting)
	inst, _ = store.GetInstance("w1")
	if !inst.IdleDeadline.Equal(time.Unix(4000, 0).Add(time.Hour)) {
		t.Fatalf("second turn end: deadline %v, want role default", inst.IdleDeadline)
	}
}

func TestReportTurnEndAlwaysOverrideOffPersists(t *testing.T) {
	sup, store, _ := raiseWithTurnEnd(t, TurnEndPolicy{IdleTimeout: time.Hour})
	_ = sup.SetIdleOverride("w1", IdleOverride{Duration: 0, Scope: IdleScopeAlways})
	for i := 0; i < 2; i++ {
		_ = sup.Report(context.Background(), "w1", ActivityWaiting)
		inst, _ := store.GetInstance("w1")
		if !inst.IdleDeadline.IsZero() || inst.IdleOverride == nil {
			t.Fatalf("turn end %d: deadline %v override %+v", i, inst.IdleDeadline, inst.IdleOverride)
		}
		_ = sup.Report(context.Background(), "w1", ActivityRunning)
	}
}

func TestSetEndRequestedFirstWins(t *testing.T) {
	sup, store, _ := raiseWithTurnEnd(t, TurnEndPolicy{})
	_ = sup.SetEndRequested("w1", "done")
	_ = sup.SetEndRequested("w1", "again")
	if inst, _ := store.GetInstance("w1"); inst.EndRequested == nil || inst.EndRequested.Reason != "done" {
		t.Fatalf("end requested = %+v", inst.EndRequested)
	}
}

// Entering Running disarms the idle deadline: the wake (whichever) was answered.
func TestReportRunningClearsIdleDeadline(t *testing.T) {
	sup, store, _ := raiseWithTurnEnd(t, TurnEndPolicy{IdleTimeout: time.Minute})
	_ = sup.Report(context.Background(), "w1", ActivityWaiting)
	if inst, _ := store.GetInstance("w1"); inst.IdleDeadline.IsZero() {
		t.Fatal("deadline not armed")
	}
	_ = sup.Report(context.Background(), "w1", ActivityRunning)
	if inst, _ := store.GetInstance("w1"); !inst.IdleDeadline.IsZero() {
		t.Fatalf("deadline %v survived entering Running", inst.IdleDeadline)
	}
}

// Muting new-message wakes (PUT /mute) lasts until the next turn starts.
func TestRecordActivityClearsMuteAtTurnStart(t *testing.T) {
	sup, store, _ := raiseWithTurnEnd(t, TurnEndPolicy{})
	_ = sup.Report(context.Background(), "w1", ActivityRunning)
	if err := sup.SetMessagesMuted("w1", true); err != nil {
		t.Fatal(err)
	}
	_ = sup.Report(context.Background(), "w1", ActivityWaiting)
	if inst, _ := store.GetInstance("w1"); !inst.MessagesMuted {
		t.Fatal("running→waiting cleared the mute")
	}
	_ = sup.Report(context.Background(), "w1", ActivityRunning)
	if inst, _ := store.GetInstance("w1"); inst.MessagesMuted {
		t.Fatal("the mute survived the next turn starting")
	}
}

func TestSetAlarmSchedulesInRoleZone(t *testing.T) {
	sup, store, now := raiseWithTurnEnd(t, TurnEndPolicy{TimeZone: "America/New_York"})
	*now = time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	a, err := sup.SetAlarm("w1", "standup", "0 9 * * *", "post the standup", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !a.NextAt.Equal(time.Date(2026, 10, 5, 13, 0, 0, 0, time.UTC)) {
		t.Fatalf("NextAt = %v", a.NextAt)
	}
	if inst, _ := store.GetInstance("w1"); len(inst.Alarms) != 1 || inst.Alarms[0].Note != "post the standup" {
		t.Fatalf("alarms = %+v", inst.Alarms)
	}
	if _, err := sup.SetAlarm("w1", "standup", "0 10 * * *", "", "", nil); err != nil {
		t.Fatal(err)
	}
	if inst, _ := store.GetInstance("w1"); len(inst.Alarms) != 1 || inst.Alarms[0].Schedule != "0 10 * * *" {
		t.Fatalf("replace: alarms = %+v", inst.Alarms)
	}
}

func TestSetAlarmLimits(t *testing.T) {
	sup, store, _ := raiseWithTurnEnd(t, TurnEndPolicy{})
	for i := 0; i < MaxAlarms; i++ {
		if _, err := sup.SetAlarm("w1", fmt.Sprintf("a%d", i), "@hourly", "", "", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sup.SetAlarm("w1", "one-more", "@hourly", "", "", nil); !errors.Is(err, ErrAlarmLimit) {
		t.Fatalf("21st alarm: err = %v, want ErrAlarmLimit", err)
	}
	for _, c := range [][3]string{{"BAD", "@hourly", ""}, {"ok", "@every 1s", ""}, {"ok", "@hourly", strings.Repeat("x", 1001)}} {
		if _, err := sup.SetAlarm("w1", c[0], c[1], c[2], "", nil); err == nil {
			t.Errorf("accepted %q", c)
		}
	}
	if inst, _ := store.GetInstance("w1"); len(inst.Alarms) != MaxAlarms {
		t.Fatalf("rejected sets changed the alarms: %d", len(inst.Alarms))
	}
}

func TestClearAlarm(t *testing.T) {
	sup, store, _ := raiseWithTurnEnd(t, TurnEndPolicy{})
	_, _ = sup.SetAlarm("w1", "x", "@hourly", "", "", nil)
	if err := sup.ClearAlarm("w1", "x"); err != nil {
		t.Fatal(err)
	}
	if err := sup.ClearAlarm("w1", "x"); !errors.Is(err, ErrNoSuchAlarm) {
		t.Fatalf("second clear: %v", err)
	}
	if inst, _ := store.GetInstance("w1"); len(inst.Alarms) != 0 {
		t.Fatalf("alarms = %+v", inst.Alarms)
	}
}

func TestFireAlarmsNoCatchUp(t *testing.T) {
	sup, _, now := raiseWithTurnEnd(t, TurnEndPolicy{})
	*now = time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	_, _ = sup.SetAlarm("w1", "hourly", "0 * * * *", "", "", nil)
	_, _ = sup.SetAlarm("w1", "once", "2026-10-05T12:30:00Z", "", "", nil)
	_, _ = sup.SetAlarm("w1", "later", "2026-10-06T00:00:00Z", "", "", nil)
	_ = sup.Report(context.Background(), "w1", ActivityWaiting) // alarms fire once the turn is over
	at := time.Date(2026, 10, 5, 17, 5, 0, 0, time.UTC)         // 5 hourly matches missed
	got, err := sup.FireAlarms("w1", at)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Alarm{}
	for _, a := range got {
		byName[a.Name] = a
	}
	if h := byName["hourly"]; !h.FiredAt.Equal(at) || !h.NextAt.Equal(time.Date(2026, 10, 5, 18, 0, 0, 0, time.UTC)) {
		t.Fatalf("hourly = %+v", h)
	}
	if o := byName["once"]; !o.FiredAt.Equal(at) || !o.NextAt.IsZero() {
		t.Fatalf("once = %+v", o)
	}
	if l := byName["later"]; !l.FiredAt.IsZero() {
		t.Fatalf("later fired early: %+v", l)
	}
	got, _ = sup.FireAlarms("w1", time.Date(2026, 10, 5, 18, 0, 0, 0, time.UTC))
	for _, a := range got {
		if a.Name == "hourly" && !a.FiredAt.Equal(at) {
			t.Fatalf("FiredAt moved to %v", a.FiredAt)
		}
	}
}

func TestReportTurnStartRetiresFiredAlarms(t *testing.T) {
	sup, store, now := raiseWithTurnEnd(t, TurnEndPolicy{})
	*now = time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	_, _ = sup.SetAlarm("w1", "hourly", "0 * * * *", "", "", nil)
	_, _ = sup.SetAlarm("w1", "once", "2026-10-05T12:30:00Z", "", "", nil)
	_ = sup.Report(context.Background(), "w1", ActivityWaiting)
	_, _ = sup.FireAlarms("w1", time.Date(2026, 10, 5, 13, 0, 0, 0, time.UTC))
	_ = sup.Report(context.Background(), "w1", ActivityRunning)
	inst, _ := store.GetInstance("w1")
	if len(inst.Alarms) != 1 || inst.Alarms[0].Name != "hourly" || !inst.Alarms[0].FiredAt.IsZero() {
		t.Fatalf("alarms after the turn started = %+v; want hourly only, un-fired", inst.Alarms)
	}
}

// racyStore runs hook (once) inside the next GetInstance, after the read: a
// concurrent writer squeezed between another writer's read and its write.
type racyStore struct {
	Store
	mu   sync.Mutex
	hook func()
}

func (r *racyStore) GetInstance(id string) (Instance, bool) {
	inst, ok := r.Store.GetInstance(id)
	r.mu.Lock()
	h := r.hook
	r.hook = nil
	r.mu.Unlock()
	if h != nil {
		h()
	}
	return inst, ok
}

// FireAlarms holds alarms for a cove that started a turn since wake-on looked.
func TestFireAlarmsHeldWhileRunning(t *testing.T) {
	sup, _, now := raiseWithTurnEnd(t, TurnEndPolicy{})
	*now = time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	_, _ = sup.SetAlarm("w1", "x", "@hourly", "", "", nil)
	got, err := sup.FireAlarms("w1", time.Date(2026, 10, 5, 14, 0, 0, 0, time.UTC))
	if err != nil || len(got) != 1 || !got[0].FiredAt.IsZero() {
		t.Fatalf("fired while running: %+v %v", got, err)
	}
}

// Instance writers are serialized: a SetAlarm racing FireAlarms (wake-on) is
// not lost to FireAlarms writing back its stale read, and a Report racing it
// does not have its Activity reverted.
func TestInstanceWritersSerialized(t *testing.T) {
	base, _, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	rs := &racyStore{Store: base.store}
	clk := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	sup := NewSupervisor(rs, &fakeLauncher{liveness: LivenessAlive}, "holder-A", 60*time.Second, 30*time.Second,
		func() time.Time { return clk }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"}); err != nil {
		t.Fatal(err)
	}
	_ = sup.Report(context.Background(), "w1", ActivityWaiting)
	if _, err := sup.SetAlarm("w1", "due", "2026-10-05T12:30:00Z", "", "", nil); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	rs.mu.Lock()
	rs.hook = func() {
		go func() {
			defer close(done)
			if _, err := sup.SetAlarm("w1", "added", "@hourly", "", "", nil); err != nil {
				t.Error(err)
			}
			_ = sup.Report(context.Background(), "w1", ActivityRunning)
		}()
		time.Sleep(50 * time.Millisecond) // let the racer run now, if it can
	}
	rs.mu.Unlock()
	if _, err := sup.FireAlarms("w1", time.Date(2026, 10, 5, 13, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	<-done
	inst, _ := rs.GetInstance("w1")
	names := map[string]bool{}
	for _, a := range inst.Alarms {
		names[a.Name] = true
	}
	if !names["added"] || inst.Activity != ActivityRunning {
		t.Fatalf("lost a concurrent write: alarms=%+v activity=%s", inst.Alarms, inst.Activity)
	}
}

func gatedSession(t *testing.T, extra func(*Supervisor)) (*Supervisor, Store, *time.Time) {
	t.Helper()
	sup, store, now := raiseWithTurnEnd(t, TurnEndPolicy{})
	*now = time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	if _, err := sup.SetAlarm("w1", "ci", "*/5 * * * *", "CI changed", "gh run view --exit-status", nil); err != nil {
		t.Fatal(err)
	}
	if extra != nil {
		extra(sup)
	}
	_ = sup.Report(context.Background(), "w1", ActivityWaiting)
	*now = time.Date(2026, 10, 5, 12, 5, 0, 0, time.UTC)
	return sup, store, now
}

func mustAlarm(t *testing.T, store Store, name string) Alarm {
	t.Helper()
	inst, _ := store.GetInstance("w1")
	for _, a := range inst.Alarms {
		if a.Name == name {
			return a
		}
	}
	t.Fatalf("no alarm %q in %+v", name, inst.Alarms)
	return Alarm{}
}

func TestSetAlarmGateLimit(t *testing.T) {
	sup, _, _ := raiseWithTurnEnd(t, TurnEndPolicy{})
	if _, err := sup.SetAlarm("w1", "g", "@hourly", "", strings.Repeat("x", 4097), nil); err == nil {
		t.Fatal("accepted a gate over 4096 bytes")
	}
}

func TestFireAlarmsSkipsGated(t *testing.T) {
	sup, _, now := gatedSession(t, nil)
	got, _ := sup.FireAlarms("w1", *now)
	if !got[0].FiredAt.IsZero() {
		t.Fatalf("a gated alarm fired without its gate: %+v", got[0])
	}
}

func TestStartGateOncePerRun(t *testing.T) {
	sup, _, now := gatedSession(t, nil)
	a, ok, err := sup.StartGate("w1", "ci", "r1", *now)
	if err != nil || !ok || a.GateRun == nil || a.GateRun.RunID != "r1" {
		t.Fatalf("start = %+v %v %v", a, ok, err)
	}
	if _, ok, _ := sup.StartGate("w1", "ci", "r2", *now); ok {
		t.Fatal("a second run started while one is in flight")
	}
}

func TestResolveGatePassFiresWithOutput(t *testing.T) {
	sup, store, now := gatedSession(t, nil)
	_, _, _ = sup.StartGate("w1", "ci", "r1", *now)
	if err := sup.ResolveGate("w1", "r1", GateOutcome{At: *now, Exit: 0, Output: "all green"}); err != nil {
		t.Fatal(err)
	}
	a := mustAlarm(t, store, "ci")
	if a.FiredAt.IsZero() || a.FireKind != WakeAlarm || a.FireDetail != "all green" || a.GateRun != nil || !a.NextAt.Equal(time.Date(2026, 10, 5, 12, 10, 0, 0, time.UTC)) {
		t.Fatalf("alarm = %+v", a)
	}
}

func TestResolveGateFailureWakesWithCause(t *testing.T) {
	for _, o := range []GateOutcome{{Exit: -1, TimedOut: true}, {Exit: 127, Output: "sh: gh: not found"}, {Exit: 126}, {NoResult: true}} {
		sup, store, now := gatedSession(t, nil)
		_, _, _ = sup.StartGate("w1", "ci", "r1", *now)
		o.At = *now
		_ = sup.ResolveGate("w1", "r1", o)
		a := mustAlarm(t, store, "ci")
		if a.FiredAt.IsZero() || a.FireKind != WakeGateFailed || a.FireDetail == "" {
			t.Fatalf("%+v → alarm %+v; want a gate-failed fire with a cause", o, a)
		}
	}
}

func TestResolveGateNotYet(t *testing.T) {
	sup, store, now := gatedSession(t, func(sup *Supervisor) {
		if _, err := sup.SetAlarm("w1", "once", "2026-10-05T12:01:00Z", "", "false", nil); err != nil {
			t.Fatal(err)
		}
	})
	_, _, _ = sup.StartGate("w1", "ci", "r1", *now)
	_, _, _ = sup.StartGate("w1", "once", "r2", *now)
	_ = sup.ResolveGate("w1", "r1", GateOutcome{At: *now, Exit: 1})
	_ = sup.ResolveGate("w1", "r2", GateOutcome{At: *now, Exit: 1})
	inst, _ := store.GetInstance("w1")
	if len(inst.Alarms) != 1 || inst.Alarms[0].Name != "ci" || !inst.Alarms[0].FiredAt.IsZero() || inst.Alarms[0].LastGate == nil ||
		!inst.Alarms[0].NextAt.Equal(time.Date(2026, 10, 5, 12, 10, 0, 0, time.UTC)) {
		t.Fatalf("alarms = %+v; want ci un-fired with LastGate and its next match, the one-shot removed", inst.Alarms)
	}
}

func TestResolveGateIgnoresStaleRun(t *testing.T) {
	sup, store, now := gatedSession(t, nil)
	_, _, _ = sup.StartGate("w1", "ci", "r1", *now)
	_, _ = sup.SetAlarm("w1", "ci", "*/5 * * * *", "CI changed", "true", nil) // re-set while r1 runs
	if err := sup.ResolveGate("w1", "r1", GateOutcome{At: *now, Exit: 0}); err != nil {
		t.Fatal(err)
	}
	if a := mustAlarm(t, store, "ci"); !a.FiredAt.IsZero() {
		t.Fatalf("a stale run's result fired the re-set alarm: %+v", a)
	}
}

func TestSetReport(t *testing.T) {
	sup, store, _ := raiseWithTurnEnd(t, TurnEndPolicy{})
	r := TicketReport{State: ReportDone, Summary: "merged", At: time.Unix(5, 0)}
	if err := sup.SetReport("w1", r); err != nil {
		t.Fatal(err)
	}
	if inst, _ := store.GetInstance("w1"); inst.Report == nil || *inst.Report != r {
		t.Fatalf("report = %+v", inst.Report)
	}
}

type fakeSessionChannels struct{ calls []string }

func (f *fakeSessionChannels) SetUp(inst Instance) error {
	f.calls = append(f.calls, "setup "+inst.ActorID+" "+inst.Unit)
	return nil
}

func (f *fakeSessionChannels) Ended(inst Instance) error {
	f.calls = append(f.calls, "ended "+inst.ActorID+" "+inst.Unit)
	return errors.New("best effort: a failure doesn't fail the teardown")
}

// A session joins its channels when set up and leaves them when it ends.
func TestSupervisorFollowsSessionChannels(t *testing.T) {
	sup, _, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	fc := &fakeSessionChannels{}
	sup.SetSessionChannels(fc)
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest", Unit: "AET-1"}); err != nil {
		t.Fatal(err)
	}
	if err := sup.Teardown(context.Background(), "w1"); err != nil {
		t.Fatalf("Teardown: %v", err)
	}
	if want := []string{"setup w1 AET-1", "ended w1 AET-1"}; !slices.Equal(fc.calls, want) {
		t.Fatalf("calls = %q, want %q", fc.calls, want)
	}
}

// escalate asks for a person until the session is next woken: the ask holds
// through the turn end and is cleared when a new turn starts.
func TestEscalateAsksUntilWoken(t *testing.T) {
	sup, store, _ := raiseWithTurnEnd(t, TurnEndPolicy{})
	_ = sup.Report(context.Background(), "w1", ActivityRunning)
	if err := sup.SetEscalationCategory("w1", "infra"); err != nil {
		t.Fatal(err)
	}
	_ = sup.Report(context.Background(), "w1", ActivityWaiting)
	if inst, _ := store.GetInstance("w1"); !inst.EscalationAsked || inst.EscalationCategory != "infra" {
		t.Fatalf("after escalate + turn end = %+v", inst)
	}
	_ = sup.Report(context.Background(), "w1", ActivityRunning)
	if inst, _ := store.GetInstance("w1"); inst.EscalationAsked || inst.EscalationCategory != "infra" {
		t.Fatalf("a new turn clears the ask but keeps the category: %+v", inst)
	}
}

// An escalate ask made before a Holding stretch (background tasks running
// past the turn) survives the resume: only a wake from Waiting answers it.
func TestEscalateAskSurvivesHolding(t *testing.T) {
	sup, store, _ := raiseWithTurnEnd(t, TurnEndPolicy{})
	_ = sup.Report(context.Background(), "w1", ActivityRunning)
	_ = sup.SetEscalationCategory("w1", "")
	_ = sup.Report(context.Background(), "w1", ActivityHolding)
	_ = sup.Report(context.Background(), "w1", ActivityRunning)
	if inst, _ := store.GetInstance("w1"); !inst.EscalationAsked {
		t.Fatal("resuming from Holding cleared the ask")
	}
}

func TestTeardownRemovesShareGrants(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{})
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest"}); err != nil {
		t.Fatal(err)
	}
	u, err := store.CreateUser(User{Name: "carol"})
	if err != nil {
		t.Fatal(err)
	}
	_ = store.PutShareGrant(ShareGrant{SessionID: "w1", UserID: u.ID, Rights: []string{"ssh"}, ExpiresAt: time.Now().Add(time.Hour)})
	if err := sup.Teardown(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	if got := store.ShareGrants("w1"); len(got) != 0 {
		t.Fatalf("grants survived teardown: %+v", got)
	}
}

func TestSupervisorSetMission(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	if err := store.PutInstance(Instance{ActorID: "cove-1", Phase: PhaseLive, Activity: ActivityRunning}); err != nil {
		t.Fatal(err)
	}
	if err := sup.SetMission("cove-1", " a\nb "); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetInstance("cove-1")
	if got.Mission != "a b" {
		t.Fatalf("Mission = %q, want %q", got.Mission, "a b")
	}
	if err := sup.SetMission("nope", "x"); err == nil {
		t.Fatal("unknown actor should error")
	}
}

func TestSupervisorSetFocus(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	if err := store.PutInstance(Instance{ActorID: "cove-1", Phase: PhaseLive, Activity: ActivityRunning, Mission: "ship it", FocusBy: "assistant"}); err != nil {
		t.Fatal(err)
	}
	if err := sup.SetFocus("cove-1", " a\nb "); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetInstance("cove-1")
	if got.FocusBy != "" { // the agent set this one
		t.Fatalf("FocusBy = %q, want empty", got.FocusBy)
	}
	if got.Focus != "a b" || got.Mission != "ship it" {
		t.Fatalf("Focus, Mission = %q, %q, want %q, %q", got.Focus, got.Mission, "a b", "ship it")
	}
	if err := sup.SetFocus("nope", "x"); err == nil {
		t.Fatal("unknown actor should error")
	}
}

func TestRaiseCopiesMission(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest", Mission: " Ticket\ntitle "}); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetInstance("w1")
	if got.Mission != "Ticket title" {
		t.Fatalf("Mission = %q, want %q", got.Mission, "Ticket title")
	}
}

// Raise hands the launcher the subdomain hosts of the role's granted
// destinations, so the studio resolves them; a caller-set list never survives.
func TestRaiseHandsDestinationHostsToTheLauncher(t *testing.T) {
	withDestinationsDomain(t, "jam.example.com")
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, f)
	linear := Destination{Name: "linear", Endpoints: []Endpoint{{Name: "linear", Subdomain: "linear", Upstream: "https://api.linear.app"}}}
	other := Destination{Name: "other", Endpoints: []Endpoint{{Name: "other", Subdomain: "other", Upstream: "https://other.example"}}}
	for _, d := range []Destination{linear, other} {
		if err := store.AddDestination(d); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.PutRole("default", Role{Name: "lin", Scope: Scope{Destinations: []string{"linear"}, TTL: time.Hour}}); err != nil {
		t.Fatal(err)
	}
	spec := RaiseSpec{ActorID: "h1", Role: "lin", DestinationHosts: []string{"evil.example"}}
	if _, _, _, err := sup.Raise(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	if want := []string{"linear.jam.example.com"}; !reflect.DeepEqual(f.gotSpec.DestinationHosts, want) {
		t.Fatalf("launcher spec hosts = %v, want %v", f.gotSpec.DestinationHosts, want)
	}
}

// An alarm's on filter is parsed, scoped to what the session may name, and
// stored as written (but for short ids: TestSetAlarmOnShortIDs); a refused
// one stores nothing.
func TestSetAlarmOn(t *testing.T) {
	sup, store, now := raiseWithTurnEnd(t, TurnEndPolicy{})
	*now = time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	p, _ := store.GetProject("default")
	if err := store.SetProjectRequisitioner("default", &ProjectRequisitioner{Role: "te", PullRequests: "conn-gh"}); err != nil {
		t.Fatal(err)
	}
	mine, err := store.CreateChannel(Channel{ID: ident.New(ident.Channel), ProjectID: p.ID, Kind: SourceRoom, Key: "ops", Label: "ops", Status: StatusLive})
	if err != nil {
		t.Fatal(err)
	}
	left, _ := store.CreateChannel(Channel{ID: ident.New(ident.Channel), ProjectID: p.ID, Kind: SourceRoom, Key: "dev", Label: "dev", Status: StatusLive})
	other, _ := store.CreateChannel(Channel{ID: ident.New(ident.Channel), ProjectID: p.ID, Kind: SourceRoom, Key: "qa", Label: "qa", Status: StatusLive})
	for _, err := range []error{
		store.JoinChannel(mine.ID, "w1", 0), store.JoinChannel(left.ID, "w1", 0), store.LeaveChannel(left.ID, "w1", 1),
		store.JoinChannel(other.ID, "w2", 0),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w2", Project: "default", Role: "te"}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateProject("elsewhere"); err != nil {
		t.Fatal(err)
	}
	if err := store.PutRole("elsewhere", Role{Name: "te", Scope: Scope{Destinations: []string{"anthropic"}}}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "x1", Project: "elsewhere", Role: "te"}); err != nil {
		t.Fatal(err)
	}

	on := []string{"github:aethons-tools/cove#812 pull_request_review.submitted", "github:aethons-tools/cove@main push",
		"intercom:" + string(mine.ID), "studio:w2 waiting", "studio:w1"}
	a, err := sup.SetAlarm("w1", "pr", "@hourly", "", "./gate.sh", on)
	if err != nil {
		t.Fatal(err)
	}
	if inst, _ := store.GetInstance("w1"); len(inst.Alarms) != 1 || !slices.Equal(inst.Alarms[0].On, on) || !slices.Equal(a.On, on) {
		t.Fatalf("alarms = %+v", inst.Alarms)
	}

	for _, c := range []struct {
		on   []string
		want string
	}{
		{[]string{"linear:COV"}, "Jam reads no tracker"},
		{[]string{"linear:COV-470 Comment"}, "Jam reads no tracker"},
		{[]string{"gitlab:acme/board#3"}, "Jam reads no tracker"},
		{[]string{"intercom:" + string(other.ID)}, "member"},
		{[]string{"intercom:" + string(left.ID)}, "member"},
		{[]string{"intercom:chn_nope"}, "member"},
		{[]string{"studio:x1"}, "project"},
		{[]string{"studio:nobody"}, "project"},
		{[]string{"github:a/*"}, "wildcard"},
		{[]string{"board:brd_1"}, "source"},
		{slices.Repeat([]string{"studio:w1"}, 9), "at most 8"},
		{[]string{"intercom:" + strings.Repeat("x", 200)}, "200 bytes"},
	} {
		if _, err := sup.SetAlarm("w1", "pr", "@hourly", "", "", c.on); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("on %v: err = %v, want %q", c.on, err, c.want)
		}
	}
	if inst, _ := store.GetInstance("w1"); len(inst.Alarms) != 1 || len(inst.Alarms[0].On) != len(on) {
		t.Fatalf("a refused set changed the alarm: %+v", inst.Alarms)
	}
}

// An intercom or studio entry takes a short id (ids.md#where-a-short-id-works),
// stored as the full id signals carry. A short id no thing has is refused as
// one the session may not name is.
func TestSetAlarmOnShortIDs(t *testing.T) {
	ctx := context.Background()
	sup, store, _ := raiseWithTurnEnd(t, TurnEndPolicy{})
	p, _ := store.GetProject("default")
	mine, err := store.CreateChannel(Channel{ID: ident.New(ident.Channel), ProjectID: p.ID, Kind: SourceRoom, Key: "ops", Label: "ops", Status: StatusLive})
	if err != nil {
		t.Fatal(err)
	}
	other, _ := store.CreateChannel(Channel{ID: ident.New(ident.Channel), ProjectID: p.ID, Kind: SourceRoom, Key: "qa", Label: "qa", Status: StatusLive})
	if err := store.JoinChannel(mine.ID, "w1", 0); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := sup.Raise(ctx, RaiseSpec{ActorID: "w2", Project: "default", Role: "te"}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateProject("elsewhere"); err != nil {
		t.Fatal(err)
	}
	if err := store.PutRole("elsewhere", Role{Name: "te", Scope: Scope{Destinations: []string{"anthropic"}}}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := sup.Raise(ctx, RaiseSpec{ActorID: "x1", Project: "elsewhere", Role: "te"}); err != nil {
		t.Fatal(err)
	}
	short := func(id ident.ID) string {
		t.Helper()
		s, err := store.ShortID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	a, err := sup.SetAlarm("w1", "pr", "@hourly", "", "", []string{"intercom:" + strings.ToUpper(short(mine.ID)), "studio:" + short("w2") + " waiting"})
	if want := []string{"intercom:" + string(mine.ID), "studio:w2 waiting"}; err != nil || !slices.Equal(a.On, want) {
		t.Fatalf("SetAlarm = %+v, %v; want on %q", a, err, want)
	}
	if inst, _ := store.GetInstance("w1"); len(inst.Alarms) != 1 || !slices.Equal(inst.Alarms[0].On, a.On) {
		t.Fatalf("stored alarms = %+v", inst.Alarms)
	}
	for _, c := range []struct {
		on   string
		want string
	}{
		{"intercom:" + short(other.ID), "member"}, // not a member
		{"intercom:chn_zz9999", "member"},         // no such channel
		{"intercom:" + short("w2"), "member"},     // a session's short id is no channel
		{"studio:" + short("x1"), "project"},      // another project's
		{"studio:ses_zz9999", "project"},          // no such session
	} {
		if _, err := sup.SetAlarm("w1", "pr", "@hourly", "", "", []string{c.on}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("on %q: err = %v, want %q", c.on, err, c.want)
		}
	}
}

// A github entry needs a github connection: with a GitHub tracker and no
// pull-requests, only the tracker's repo; with pull-requests, any repo;
// with no Requisitioner, none.
func TestSetAlarmOnGitHubScope(t *testing.T) {
	sup, store, _ := raiseWithTurnEnd(t, TurnEndPolicy{})
	if _, err := sup.SetAlarm("w1", "pr", "@hourly", "", "", []string{"github:aethons-tools/cove"}); err == nil || !strings.Contains(err.Error(), "pull-requests") {
		t.Fatalf("no Requisitioner: err = %v", err)
	}
	if err := store.SetProjectRequisitioner("default", &ProjectRequisitioner{Role: "te", Connection: "conn-gh",
		GitHub: &GitHubBlock{Repo: "Aethons-Tools/Cove"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := sup.SetAlarm("w1", "pr", "@hourly", "", "", []string{"github:aethons-tools/cove#1"}); err != nil {
		t.Fatalf("the tracker's repo: %v", err)
	}
	if _, err := sup.SetAlarm("w1", "pr", "@hourly", "", "", []string{"github:aethons-tools/other"}); err == nil {
		t.Fatal("accepted a repo off the tracker")
	}
	if err := store.SetProjectRequisitioner("default", &ProjectRequisitioner{Role: "te", PullRequests: "conn-gh"}); err != nil {
		t.Fatal(err)
	}
	for _, on := range []string{"github:aethons-tools/cove#1", "github:aethons-tools/other"} {
		if _, err := sup.SetAlarm("w1", "pr", "@hourly", "", "", []string{on}); err != nil {
			t.Fatalf("%s on the pull-requests connection: %v", on, err)
		}
	}
}
