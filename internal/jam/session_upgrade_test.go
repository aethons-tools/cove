package jam

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/studio"
)

// sessionUpgradeKit: role default/dev (kit "web") on managers m0 and m1, and
// a session of kind raised on m1 and now waiting, whose image has gone stale
// on every manager (prepares report ready). The supervisor runs prepares
// inline and has no standing reconciler.
func sessionUpgradeKit(t *testing.T, kind string) (*Supervisor, Store, *placingFake, string) {
	t.Helper()
	p := newPlacingFake("m0", "m1")
	sup, store, _ := supTestKit(t, p)
	if _, err := EnsureStudioKit(store, "web", studio.StudioKit{Kind: studio.Kind, Egress: []string{"github.com"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutRole("default", Role{Name: "dev", Kit: "web", Scope: Scope{Destinations: []string{"anthropic"}, TTL: time.Hour}}); err != nil {
		t.Fatal(err)
	}
	const id = "w-up"
	spec := RaiseSpec{ActorID: id, Project: "default", Role: "dev", SessionKind: kind, Placement: Placement{Managers: []string{"m1"}}}
	if kind == SessionKindPersonal {
		spec.Owner, spec.OwnerID = "alice", "usr_alice"
	}
	if _, _, _, err := sup.Raise(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	setActivity(t, store, id, PhaseLive, ActivityWaiting)
	for _, fl := range p.by {
		fl.asm, fl.prepareState = "asm2", KitReady
	}
	sup.spawn = func(f func()) { f() }
	return sup, store, p, id
}

// An ephemeral and a personal session each upgrade through recovery: the
// image is prepared on the session's own manager only, its studio is torn
// down with its state kept, and the reconcile loop re-raises it under the
// same id on the same manager, on the current image.
func TestSessionUpgradeRestartsInPlace(t *testing.T) {
	for name, kind := range map[string]string{"ephemeral": "", "personal": SessionKindPersonal} {
		t.Run(name, func(t *testing.T) {
			sup, store, p, id := sessionUpgradeKit(t, kind)
			ctx := context.Background()
			if err := sup.QueueUpgrade(id, false); err != nil {
				t.Fatal(err)
			}
			sup.AdvanceUpgrades(ctx) // prepares
			sup.AdvanceUpgrades(ctx) // restarts
			if p.by["m1"].prepareCalls != 1 || p.by["m0"].prepareCalls != 0 {
				t.Fatalf("prepares m0=%d m1=%d, want only on m1", p.by["m0"].prepareCalls, p.by["m1"].prepareCalls)
			}
			got, _ := store.GetInstance(id)
			if got.Phase != PhaseRecovering || got.Recovery.Reason != "restarted" || sup.UpgradeState(id) != "" {
				t.Fatalf("after the restart pass: phase %s recovery %+v upgrade %q", got.Phase, got.Recovery, sup.UpgradeState(id))
			}
			if err := sup.Reconcile(ctx); err != nil {
				t.Fatal(err)
			}
			got, _ = store.GetInstance(id)
			if got.Phase != PhaseLive || got.Manager != "m1" || got.SessionKind != kind || !strings.HasSuffix(got.ImageTag, "-asm2") {
				t.Fatalf("re-raised = %+v, want live on m1 on the current image", got)
			}
			if !slices.Equal(p.by["m1"].raised, []string{id, id}) || len(p.by["m0"].raised) != 0 {
				t.Fatalf("raises m0=%v m1=%v, want both on m1", p.by["m0"].raised, p.by["m1"].raised)
			}
			if len(p.purged) != 0 {
				t.Fatalf("purged %v: an upgrade keeps the session's volumes", p.purged)
			}
		})
	}
}

// A busy session waits for idle; force skips the wait.
func TestSessionUpgradeWaitsForIdleUnlessForced(t *testing.T) {
	sup, store, p, id := sessionUpgradeKit(t, "")
	ctx := context.Background()
	setActivity(t, store, id, PhaseLive, ActivityRunning)
	_ = sup.QueueUpgrade(id, false)
	sup.AdvanceUpgrades(ctx)
	sup.AdvanceUpgrades(ctx)
	if st := sup.UpgradeState(id); st != UpgradeWaitingIdle+": live, activity running" || len(p.tornDown) != 0 {
		t.Fatalf("busy: state=%q torn=%v", st, p.tornDown)
	}
	_ = sup.QueueUpgrade(id, true)
	sup.AdvanceUpgrades(ctx)
	if got, _ := store.GetInstance(id); got.Phase != PhaseRecovering || sup.UpgradeState(id) != "" {
		t.Fatalf("forced: phase %s, upgrade %q", got.Phase, sup.UpgradeState(id))
	}
}

// A waiting session with an open SSH or preview connection waits for it to
// close; force skips the wait (COV-262).
func TestSessionUpgradeWaitsForOpenConnectionsUnlessForced(t *testing.T) {
	for _, force := range []bool{false, true} {
		sup, store, p, id := sessionUpgradeKit(t, SessionKindPersonal)
		ctx := context.Background()
		rc := &recCloser{live: map[string]int{id: 1}}
		sup.SetTunnelCloser(rc)
		_ = sup.QueueUpgrade(id, force)
		sup.AdvanceUpgrades(ctx)
		sup.AdvanceUpgrades(ctx)
		if force {
			if got, _ := store.GetInstance(id); got.Phase != PhaseRecovering || sup.UpgradeState(id) != "" {
				t.Fatalf("forced: phase %s, upgrade %q", got.Phase, sup.UpgradeState(id))
			}
			continue
		}
		if st := sup.UpgradeState(id); st != UpgradeWaitingIdle+": 1 open connection(s)" || len(p.tornDown) != 0 {
			t.Fatalf("connected: state=%q torn=%v", st, p.tornDown)
		}
		rc.live[id] = 0
		sup.AdvanceUpgrades(ctx)
		if got, _ := store.GetInstance(id); got.Phase != PhaseRecovering || sup.UpgradeState(id) != "" {
			t.Fatalf("once closed: phase %s, upgrade %q", got.Phase, sup.UpgradeState(id))
		}
	}
}

// A manager that drops out after the prepare pass keeps the upgrade pending
// as waiting-for-manager, and the session isn't restarted; once it is back
// the upgrade goes ahead.
func TestSessionUpgradeWaitsForManager(t *testing.T) {
	sup, store, p, id := sessionUpgradeKit(t, "")
	ctx := context.Background()
	setActivity(t, store, id, PhaseLive, ActivityRunning)
	_ = sup.QueueUpgrade(id, false)
	sup.AdvanceUpgrades(ctx) // prepared
	sup.AdvanceUpgrades(ctx) // waiting for idle
	m1 := p.by["m1"]
	delete(p.by, "m1")
	setActivity(t, store, id, PhaseLive, ActivityWaiting)
	sup.AdvanceUpgrades(ctx)
	if st := sup.UpgradeState(id); st != UpgradeWaitingManager+": m1 is not configured" || len(p.tornDown) != 0 {
		t.Fatalf("manager gone: state=%q torn=%v", st, p.tornDown)
	}
	if got, _ := store.GetInstance(id); got.Phase != PhaseLive {
		t.Fatalf("manager gone: phase %s, want untouched", got.Phase)
	}
	p.by["m1"] = m1
	sup.AdvanceUpgrades(ctx)
	if got, _ := store.GetInstance(id); got.Phase != PhaseRecovering {
		t.Fatalf("manager back: phase %s, want restarted", got.Phase)
	}
}

// A failed teardown stays pending as teardown-failed and is retried.
func TestSessionUpgradeTeardownFailedRetries(t *testing.T) {
	sup, store, p, id := sessionUpgradeKit(t, "")
	ctx := context.Background()
	p.teardownErr = errors.New("manager timed out")
	_ = sup.QueueUpgrade(id, false)
	sup.AdvanceUpgrades(ctx)
	sup.AdvanceUpgrades(ctx)
	if st := sup.UpgradeState(id); st != UpgradeTeardownFailed+": manager timed out" {
		t.Fatalf("state = %q", st)
	}
	p.teardownErr = nil
	sup.AdvanceUpgrades(ctx)
	if got, _ := store.GetInstance(id); got.Phase != PhaseRecovering || sup.UpgradeState(id) != "" {
		t.Fatalf("retried: phase %s, upgrade %q", got.Phase, sup.UpgradeState(id))
	}
}

// An End that lands while the upgrade is pending drops it, with no restart.
func TestSessionUpgradeDroppedOnEnd(t *testing.T) {
	sup, store, p, id := sessionUpgradeKit(t, SessionKindPersonal)
	setActivity(t, store, id, PhaseLive, ActivityRunning)
	_ = sup.QueueUpgrade(id, false)
	sup.AdvanceUpgrades(context.Background())
	sup.patchInstance(id, func(i *Instance) { i.EndRequested = &EndRequest{} })
	setActivity(t, store, id, PhaseLive, ActivityWaiting)
	sup.AdvanceUpgrades(context.Background())
	if st := sup.UpgradeState(id); st != "" || len(p.tornDown) != 0 {
		t.Fatalf("ended: state=%q torn=%v, want dropped untouched", st, p.tornDown)
	}
}

// QueueUpgrade refuses a session that asked to end (ErrEnding) or was raised
// before recovery existed (ErrNotRestartable), both 409, and one that ended
// (ErrNoSession) or never was, both 404.
func TestSessionUpgradeRefusals(t *testing.T) {
	sup, store, _, id := sessionUpgradeKit(t, "")
	for _, tc := range []struct {
		patch func(*Instance)
		want  error
	}{
		{func(i *Instance) { i.EndRequested = &EndRequest{} }, ErrEnding},
		{func(i *Instance) { i.Recoverable = false }, ErrNotRestartable},
		{func(i *Instance) { i.Phase = PhaseGone }, ErrNoSession},
	} {
		inst, _ := store.GetInstance(id)
		was := inst
		tc.patch(&inst)
		if err := store.PutInstance(inst); err != nil {
			t.Fatal(err)
		}
		if err := sup.QueueUpgrade(id, false); !errors.Is(err, tc.want) {
			t.Fatalf("queue = %v, want %v", err, tc.want)
		}
		if _, err := UpgradeSession(context.Background(), store, sup, id, true); WriteStatus(err, 0) != map[error]int{ErrEnding: 409, ErrNotRestartable: 409, ErrNoSession: 404}[tc.want] {
			t.Fatalf("UpgradeSession (%v) = %v", tc.want, err)
		}
		if err := store.PutInstance(was); err != nil {
			t.Fatal(err)
		}
	}
	if err := sup.QueueUpgrade("nobody", false); !errors.Is(err, ErrStandingNotDeclared) {
		t.Fatalf("unknown = %v", err)
	}
	if _, err := UpgradeSession(context.Background(), store, sup, "nobody", true); WriteStatus(err, 0) != 404 {
		t.Fatalf("unknown UpgradeSession = %v", err)
	}
	if len(sup.upgrades) != 0 {
		t.Fatalf("a refused upgrade must not queue; queued %v", sup.upgrades)
	}
}

// An upgraded ticket worker is the same session: its instance (so its
// ticket and slot) stays through the restart, the unit's stream gains no
// turn, and a message sent while it restarts is read once it's back.
func TestSessionUpgradeKeepsTicketWorker(t *testing.T) {
	f := newSqFixture(t, "user:*")
	fl := &fakeLauncher{liveness: LivenessAlive}
	clk := time.Unix(1000, 0).UTC()
	sup := NewSupervisor(f.store, fl, "holder-A", 60*time.Second, 30*time.Second,
		func() time.Time { return clk }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	sup.SetSessionChannels(f.ic)
	units, u := f.withUnits()
	sup.spawn = func(fn func()) { fn() }
	ctx := context.Background()
	const id = "w-ticket"
	_, tok, _, err := sup.Raise(ctx, RaiseSpec{ActorID: id, Project: "acme", Role: "impl", Unit: "ACME-7", UnitID: u.ID, Prompt: "do ACME-7"})
	if err != nil {
		t.Fatal(err)
	}
	worker, _ := f.store.GetInstance(id)
	read := func(tok string) []string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/squawks", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, req)
		var r readResp
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &r) != nil {
			t.Fatalf("read = %d %s", rec.Code, rec.Body)
		}
		return bodiesOf(r.Squawks)
	}
	// The worker reads and commits what it has so far.
	before := f.reply(worker, f.alice.ID, "before")
	if got := read(tok); !slices.Equal(got, []string{"before"}) {
		t.Fatalf("first read = %q", got)
	}
	sup.patchInstance(id, func(i *Instance) { i.CommitSeq, i.CommitCursor = before.Seq, before.ID })
	setActivity(t, f.store, id, PhaseLive, ActivityWaiting)

	if err := sup.QueueUpgrade(id, true); err != nil {
		t.Fatal(err)
	}
	sup.AdvanceUpgrades(ctx)
	got, ok := f.store.GetInstance(id)
	if !ok || got.Phase != PhaseRecovering || got.Unit != "ACME-7" {
		t.Fatalf("restarting: %+v, %v; want its instance kept, ticket and all", got, ok)
	}
	f.reply(worker, f.alice.ID, "during")
	if err := sup.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.store.GetInstance(id); got.Phase != PhaseLive || got.Unit != "ACME-7" {
		t.Fatalf("re-raised = %+v", got)
	}
	if got := read(fl.gotCreds.IdentityToken); !slices.Equal(got, []string{"during"}) {
		t.Fatalf("read after the restart = %q, want the message sent during it", got)
	}
	unit, ok := units.Unit(u.ID)
	if !ok || len(unit.Workers) != 1 || unit.Workers[0].Session != ident.ID(id) || unit.Workers[0].Stopped {
		t.Fatalf("unit's workers = %+v, want the one turn, still current", unit.Workers)
	}
	if ch := f.workLog(); ch.Worker != ident.ID(id) {
		t.Fatalf("work log's worker = %s, want %s", ch.Worker, id)
	}
}

// A session whose role's placement no longer lists its manager keeps its
// upgrade pending as waiting-for-manager rather than restarting into a
// recovery that would move it off its state; once the role lists the manager again the
// upgrade goes ahead.
func TestSessionUpgradeWaitsWhileRoleDropsManager(t *testing.T) {
	sup, store, p, id := sessionUpgradeKit(t, "")
	ctx := context.Background()
	setPlacement(t, store, "default", "dev", PlacementPolicy{Managers: []string{"m0"}})
	_ = sup.QueueUpgrade(id, false)
	sup.AdvanceUpgrades(ctx)
	if st := sup.UpgradeState(id); st != UpgradeWaitingManager+": m1 is not in role dev's placement" || len(p.tornDown) != 0 {
		t.Fatalf("unlisted: state=%q torn=%v", st, p.tornDown)
	}
	if got, ok := store.GetInstance(id); !ok || got.Phase != PhaseLive {
		t.Fatalf("unlisted: instance %+v, %v; want untouched", got, ok)
	}
	setPlacement(t, store, "default", "dev", PlacementPolicy{Managers: []string{"m0", "m1"}})
	sup.AdvanceUpgrades(ctx) // prepared
	sup.AdvanceUpgrades(ctx)
	if got, _ := store.GetInstance(id); got.Phase != PhaseRecovering {
		t.Fatalf("listed again: phase %s, want restarted", got.Phase)
	}
}

// flipStore runs flip once, at the Nth GetInstance after it is armed.
type flipStore struct {
	Store
	n    int
	flip func()
}

func (f *flipStore) GetInstance(id string) (Instance, bool) {
	if f.n--; f.n == 0 {
		f.flip()
	}
	return f.Store.GetInstance(id)
}

// The upgrade pass checks the session's placement again when it restarts it:
// a role that drops the session's manager after the pass's first check (here,
// as Restart reads the session) skips the session, waiting-for-manager and
// logged, rather than moving it off its state; the next pass retries.
func TestSessionUpgradeSkipsWhenPlacementChangesBeforeRestart(t *testing.T) {
	sup, store, p, id := sessionUpgradeKit(t, "")
	var logs strings.Builder
	sup.log = slog.New(slog.NewTextHandler(&logs, nil))
	ctx := context.Background()
	_ = sup.QueueUpgrade(id, false)
	sup.AdvanceUpgrades(ctx) // prepared
	// The pass reads the session twice: advanceUpgrade, then Restart.
	fs := &flipStore{Store: store, n: 2, flip: func() {
		setPlacement(t, store, "default", "dev", PlacementPolicy{Managers: []string{"m0"}})
	}}
	sup.store = fs
	sup.AdvanceUpgrades(ctx)
	sup.store = store
	if fs.n > 0 {
		t.Fatalf("placement never changed (%d reads short)", fs.n)
	}
	if st := sup.UpgradeState(id); st != UpgradeWaitingManager+": m1 is not in role dev's placement" || len(p.tornDown) != 0 {
		t.Fatalf("state=%q torn=%v", st, p.tornDown)
	}
	if got, _ := store.GetInstance(id); got.Phase != PhaseLive || got.Recovery != nil {
		t.Fatalf("instance %+v; want untouched", got)
	}
	if !strings.Contains(logs.String(), "upgrade restart skipped") {
		t.Fatalf("the skip isn't logged:\n%s", logs.String())
	}
	setPlacement(t, store, "default", "dev", PlacementPolicy{Managers: []string{"m0", "m1"}})
	sup.AdvanceUpgrades(ctx)
	if got, _ := store.GetInstance(id); got.Phase != PhaseRecovering {
		t.Fatalf("listed again: phase %s, want restarted", got.Phase)
	}
}

// An operator's Restart still moves a session its role's placement no longer
// lists; only the upgrade pass's restart refuses.
func TestRestartInPlaceRefusesAMove(t *testing.T) {
	sup, store, _, id := sessionUpgradeKit(t, "")
	setPlacement(t, store, "default", "dev", PlacementPolicy{Managers: []string{"m0"}})
	var moved wouldMoveError
	if err := sup.restartInPlace(context.Background(), id); !errors.As(err, &moved) || moved.why != "m1 is not in role dev's placement" {
		t.Fatalf("restartInPlace = %v, want a refused move", err)
	}
	if got, _ := store.GetInstance(id); got.Phase != PhaseLive {
		t.Fatalf("after the refusal: phase %s, want live", got.Phase)
	}
	if err := sup.Restart(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.GetInstance(id); got.Phase != PhaseRecovering {
		t.Fatalf("operator's restart: phase %s, want recovering", got.Phase)
	}
}

// An upgrade's restart holds the session on its manager until it is
// re-raised: a role that drops the manager after the restart, before the
// reconcile pass, leaves it recovering there (no attempt used) rather than
// moved with empty state; listed again, it is re-raised there. An operator's
// Restart of the held session still moves it.
func TestSessionUpgradeHoldsItsManagerUntilReraised(t *testing.T) {
	for _, operator := range []bool{false, true} {
		t.Run(map[bool]string{false: "relisted", true: "operator"}[operator], func(t *testing.T) {
			sup, store, p, id := sessionUpgradeKit(t, "")
			clk := time.Unix(1000, 0).UTC()
			sup.now = func() time.Time { return clk }
			ctx := context.Background()
			_ = sup.QueueUpgrade(id, false)
			sup.AdvanceUpgrades(ctx) // prepares
			sup.AdvanceUpgrades(ctx) // restarts
			setPlacement(t, store, "default", "dev", PlacementPolicy{Managers: []string{"m0"}})
			if err := sup.Reconcile(ctx); err != nil {
				t.Fatal(err)
			}
			got, _ := store.GetInstance(id)
			if got.Phase != PhaseRecovering || got.Manager != "m1" || got.Recovery == nil || !got.Recovery.InPlace || got.Recovery.Attempts != 0 {
				t.Fatalf("placement dropped m1: %+v recovery %+v; want held recovering on m1", got, got.Recovery)
			}
			if want := "m1 is not in role dev's placement"; got.Recovery.Held != want {
				t.Fatalf("Held = %q; want %q", got.Recovery.Held, want)
			}
			if len(p.by["m0"].raised) != 0 {
				t.Fatalf("raised on m0: %v", p.by["m0"].raised)
			}
			if operator {
				if err := sup.Restart(ctx, id); err != nil {
					t.Fatal(err)
				}
			} else {
				setPlacement(t, store, "default", "dev", PlacementPolicy{Managers: []string{"m0", "m1"}})
				clk = clk.Add(RecoveryBackoffInitial)
			}
			if err := sup.Reconcile(ctx); err != nil {
				t.Fatal(err)
			}
			want := map[bool]string{false: "m1", true: "m0"}[operator]
			if got, _ := store.GetInstance(id); got.Phase != PhaseLive || got.Manager != want {
				t.Fatalf("re-raised = phase %s manager %s; want live on %s", got.Phase, got.Manager, want)
			}
		})
	}
}

// A held in-place recovery is logged once, not every pass, and ends at the
// recovery age limit rather than move: its ticket, marked blocked, says it
// was held and why.
func TestSessionUpgradeHeldRecoveryEndsAtTheAgeLimit(t *testing.T) {
	sup, store, p, id := sessionUpgradeKit(t, "")
	var logs strings.Builder
	sup.log = slog.New(slog.NewTextHandler(&logs, nil))
	tb := &fakeTicketBlocker{}
	sup.SetTicketBlocker(tb)
	sup.patchInstance(id, func(i *Instance) { i.Unit = "AET-1" })
	clk := time.Unix(1000, 0).UTC()
	sup.now = func() time.Time { return clk }
	ctx := context.Background()
	_ = sup.QueueUpgrade(id, false)
	sup.AdvanceUpgrades(ctx) // prepares
	sup.AdvanceUpgrades(ctx) // restarts
	setPlacement(t, store, "default", "dev", PlacementPolicy{Managers: []string{"m0"}})
	for range 3 {
		if err := sup.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		clk = clk.Add(RecoveryBackoffInitial)
	}
	if n := strings.Count(logs.String(), "recovery: held on its manager"); n != 1 {
		t.Fatalf("logged the hold %d times; want once:\n%s", n, logs.String())
	}
	clk = clk.Add(RecoveryMaxAge)
	if err := sup.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if got, ok := store.GetInstance(id); ok && got.Phase != PhaseGone {
		t.Fatalf("past the age limit: phase %s manager %s; want ended", got.Phase, got.Manager)
	}
	if len(p.by["m0"].raised) != 0 {
		t.Fatalf("raised on m0: %v", p.by["m0"].raised)
	}
	want := "AET-1:held on its manager past the recovery age limit rather than moved: m1 is not in role dev's placement"
	if len(tb.calls) != 1 || tb.calls[0] != want {
		t.Fatalf("ticket blocked %q; want [%q]", tb.calls, want)
	}
}

// A session whose kit now asks for docker its manager lacks waits
// waiting-for-manager before its image is prepared, and the pass logs no
// skip: the restart it would need moves it.
func TestSessionUpgradeWaitsForDockerBeforePreparing(t *testing.T) {
	sup, store, p, id := sessionUpgradeKit(t, "")
	var logs strings.Builder
	sup.log = slog.New(slog.NewTextHandler(&logs, nil))
	if _, err := EnsureStudioKit(store, "web", studio.StudioKit{Kind: studio.Kind, Egress: []string{"github.com"}, Docker: true}); err != nil {
		t.Fatal(err)
	}
	_ = sup.QueueUpgrade(id, false)
	sup.AdvanceUpgrades(context.Background())
	sup.AdvanceUpgrades(context.Background())
	if st := sup.UpgradeState(id); st != UpgradeWaitingManager+": m1 has no docker, which its kit asks for" {
		t.Fatalf("state=%q", st)
	}
	if p.by["m1"].prepareCalls != 0 || len(p.tornDown) != 0 {
		t.Fatalf("prepares=%d torn=%v; want neither", p.by["m1"].prepareCalls, p.tornDown)
	}
	if strings.Contains(logs.String(), "upgrade restart skipped") {
		t.Fatalf("logged a skip:\n%s", logs.String())
	}
}
