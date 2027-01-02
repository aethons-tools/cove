package jam

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

// tearLauncher is a fake manager for stuck-teardown tests, safe across the
// goroutines a reconcile pass starts: a Teardown of an id in hang blocks
// until its context ends or release closes; fail makes a Teardown fail.
type tearLauncher struct {
	fakeLauncher
	mu        sync.Mutex
	hang      map[string]bool
	release   chan struct{}
	fail      error
	teardowns map[string]int
	forced    []string
}

func newTearLauncher() *tearLauncher {
	return &tearLauncher{fakeLauncher: fakeLauncher{liveness: LivenessAlive}, hang: map[string]bool{},
		release: make(chan struct{}), teardowns: map[string]int{}}
}

func (f *tearLauncher) Teardown(ctx context.Context, inst Instance) error {
	f.mu.Lock()
	f.teardowns[inst.ActorID]++
	hang, fail := f.hang[inst.ActorID], f.fail
	f.mu.Unlock()
	if hang {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-f.release:
		}
	}
	return fail
}

func (f *tearLauncher) ForceStop(_ context.Context, inst Instance) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.forced = append(f.forced, inst.ActorID)
	return nil
}

func (f *tearLauncher) calls(id string) (teardowns int, forced []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.teardowns[id], append([]string(nil), f.forced...)
}

// terminating raises id and marks it terminating, as a Done report does.
func terminating(t *testing.T, sup *Supervisor, store Store, id string) {
	t.Helper()
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: id, Role: "guest"}); err != nil {
		t.Fatal(err)
	}
	inst, _ := store.GetInstance(id)
	inst.Phase = PhaseTerminating
	if err := store.PutInstance(inst); err != nil {
		t.Fatal(err)
	}
}

// An attempt waits at most its timeout for a manager that doesn't answer:
// the studio stays terminating, with when its teardown began and the error.
func TestTeardownAttemptTimesOut(t *testing.T) {
	f := newTearLauncher()
	f.hang["w1"] = true
	sup, store, clk := supTestKit(t, f)
	sup.tearWait = 50 * time.Millisecond
	terminating(t, sup, store, "w1")

	start := time.Now()
	err := sup.Teardown(context.Background(), "w1")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Teardown = %v, want a deadline exceeded", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Teardown took %v, want about the attempt timeout", d)
	}
	inst, ok := store.GetInstance("w1")
	if !ok || inst.Phase != PhaseTerminating {
		t.Fatalf("instance = %+v (ok %v), want still terminating", inst, ok)
	}
	if !inst.TeardownSince.Equal(*clk) || !strings.Contains(inst.TeardownError, "deadline exceeded") {
		t.Fatalf("teardown since %v, error %q; want %v and the deadline", inst.TeardownSince, inst.TeardownError, *clk)
	}
	if len(store.ListActors()) != 1 {
		t.Fatal("a failed teardown must leave the identity for the retry")
	}
}

// A failed attempt is retried on the next pass, keeping when the teardown
// began; a later success ends the session.
func TestReconcileRetriesFailedTeardown(t *testing.T) {
	f := newTearLauncher()
	f.fail = errors.New("manager m1: docker rm: exit 1")
	sup, store, clk := supTestKit(t, f)
	terminating(t, sup, store, "w1")
	began := *clk

	for pass := 1; pass <= 2; pass++ {
		if err := sup.Reconcile(context.Background()); err != nil {
			t.Fatal(err)
		}
		inst, ok := store.GetInstance("w1")
		if !ok || inst.Phase != PhaseTerminating || !inst.TeardownSince.Equal(began) || !strings.Contains(inst.TeardownError, "docker rm") {
			t.Fatalf("pass %d: instance = %+v (ok %v), want terminating since %v with the error", pass, inst, ok, began)
		}
		*clk = clk.Add(30 * time.Second)
	}
	f.mu.Lock()
	f.fail = nil
	f.mu.Unlock()
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.GetInstance("w1"); ok {
		t.Fatal("a teardown that succeeds on a retry must end the session")
	}
	if n, forced := f.calls("w1"); n != 3 || len(forced) != 0 {
		t.Fatalf("teardowns = %d, force-stops = %v; want 3 and none", n, forced)
	}
}

// A studio still terminating TeardownStuckAfter after its teardown began is
// force-stopped, and the teardown finishes; its state is kept.
func TestReconcileForceStopsStuckTeardown(t *testing.T) {
	f := newTearLauncher()
	f.fail = errors.New("manager m1: context deadline exceeded")
	sup, store, clk := supTestKit(t, f)
	terminating(t, sup, store, "w1")

	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	*clk = clk.Add(TeardownStuckAfter - time.Second)
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, forced := f.calls("w1"); len(forced) != 0 {
		t.Fatalf("force-stopped at %v: too early", TeardownStuckAfter-time.Second)
	}
	*clk = clk.Add(time.Second)
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	n, forced := f.calls("w1")
	if len(forced) != 1 || forced[0] != "w1" || n != 2 {
		t.Fatalf("teardowns = %d, force-stops = %v; want 2 plain attempts, then one force-stop", n, forced)
	}
	if _, ok := store.GetInstance("w1"); ok {
		t.Fatal("a force-stop must finish the teardown")
	}
	if len(store.ListActors()) != 0 {
		t.Fatal("a force-stopped session's identity must be revoked")
	}
	if len(f.purged) != 0 {
		t.Fatalf("a force-stop must keep the session's state, purged %v", f.purged)
	}
}

// A manager that never answers holds up neither the pass nor the other
// studios: their leases are renewed and their teardowns finish, and the
// stuck studio has at most one attempt in flight.
func TestReconcileNotHeldUpByHangingTeardown(t *testing.T) {
	f := newTearLauncher()
	f.hang["stuck"] = true
	store := NewMemStore()
	if err := store.PutRole("default", Role{Name: "guest", Scope: Scope{Destinations: []string{"anthropic"}, TTL: time.Hour}}); err != nil {
		t.Fatal(err)
	}
	clk := time.Unix(1000, 0).UTC()
	sup := NewSupervisor(store, f, "holder-A", 60*time.Second, 200*time.Millisecond,
		func() time.Time { return clk }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { close(f.release) })

	terminating(t, sup, store, "stuck")
	terminating(t, sup, store, "done")
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "live", Role: "guest"}); err != nil {
		t.Fatal(err)
	}
	// The live studio's lease was set by an earlier clock: renewing it moves
	// the expiry.
	live, _ := store.GetInstance("live")
	live.Lease.Expiry = clk.Add(time.Second)
	if err := store.PutInstance(live); err != nil {
		t.Fatal(err)
	}

	for pass := 1; pass <= 2; pass++ {
		start := time.Now()
		if err := sup.Reconcile(context.Background()); err != nil {
			t.Fatal(err)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Fatalf("pass %d took %v: a hanging teardown held it up", pass, d)
		}
	}
	if got, _ := store.GetInstance("live"); !got.Lease.Expiry.Equal(clk.Add(60 * time.Second)) {
		t.Fatalf("live lease expiry = %v, want renewed to %v", got.Lease.Expiry, clk.Add(60*time.Second))
	}
	if _, ok := store.GetInstance("done"); ok {
		t.Fatal("the other terminating studio's teardown must finish")
	}
	if got, ok := store.GetInstance("stuck"); !ok || got.Phase != PhaseTerminating {
		t.Fatalf("stuck = %+v (ok %v), want still terminating", got, ok)
	}
	if n, _ := f.calls("stuck"); n != 1 {
		t.Fatalf("stuck teardown attempts = %d, want 1 in flight across both passes", n)
	}
}
