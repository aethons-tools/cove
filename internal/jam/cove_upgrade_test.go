package jam

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// coveUpgradeKit is upgradeKit (standing session "bot" of default/dev,
// raised on image asm1) plus a hand-raised session of the same role, labelled
// "spider-42" and waiting. Returns the hand raise's id.
func coveUpgradeKit(t *testing.T) (http.Handler, Store, *Supervisor, *fakeLauncher, *fakeStanding, string, string) {
	t.Helper()
	h, store, sup, fl, up, standingID := upgradeKit(t)
	const id = "w-spider"
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: id, Project: "default", Role: "dev", Name: "spider-42"}); err != nil {
		t.Fatal(err)
	}
	setActivity(t, store, id, PhaseLive, ActivityWaiting)
	return h, store, sup, fl, up, standingID, id
}

func coveUpgradePath(ref string) string { return "/admin/coves/" + ref + "/upgrade" }

// A stale session of any kind, named by id or label, is queued (202
// {pending, state:queued}) without tearing anything down; a re-queue ORs
// force. A non-standing session's upgrade stays queued through the passes
// until its own passes land (COV-458).
func TestAdminCoveUpgradeQueues(t *testing.T) {
	h, _, sup, fl, _, standingID, id := coveUpgradeKit(t)
	fl.asm = "asm2" // stale
	for _, ref := range []string{"spider-42", standingID} {
		code, res, body := postUpgrade(t, h, coveUpgradePath(ref))
		if code != http.StatusAccepted || !res.Pending || res.State != UpgradeQueued {
			t.Fatalf("%s: upgrade = %d %s, want 202 queued", ref, code, body)
		}
	}
	if u, ok := sup.upgrades[id]; !ok || u.force {
		t.Fatalf("queued = %v, want %s unforced", sup.upgrades, id)
	}
	if code, _, body := postUpgrade(t, h, coveUpgradePath(id)+"?force=true"); code != http.StatusAccepted || !sup.upgrades[id].force {
		t.Fatalf("forced re-queue = %d %s (queued %v)", code, body, sup.upgrades)
	}
	if len(fl.tornDown) != 0 || len(fl.purged) != 0 {
		t.Fatalf("the request must not tear down or purge; torn=%v purged=%v", fl.tornDown, fl.purged)
	}

	sup.SetStandingUpgrades(nil) // the standing pass waits; only the hand raise is checked
	sup.AdvanceUpgrades(context.Background())
	if st := sup.UpgradeState(id); st != UpgradeQueued || len(fl.tornDown) != 0 {
		t.Fatalf("after a pass: state=%q torn=%v, want still queued", st, fl.tornDown)
	}
}

// An already-current session is 200 "already current" and not queued; force
// queues it anyway.
func TestAdminCoveUpgradeAlreadyCurrent(t *testing.T) {
	h, _, sup, _, _, _, id := coveUpgradeKit(t)
	code, res, body := postUpgrade(t, h, coveUpgradePath(id))
	if code != http.StatusOK || res.Pending || res.Reason != "already current" || !strings.HasSuffix(res.Image, "-asm1") {
		t.Fatalf("already current = %d %s", code, body)
	}
	if len(sup.upgrades) != 0 {
		t.Fatalf("already current must not queue; queued %v", sup.upgrades)
	}
	if code, res, body := postUpgrade(t, h, coveUpgradePath(id)+"?force=true"); code != http.StatusAccepted || !res.Pending || !sup.upgrades[id].force {
		t.Fatalf("forced = %d %s (queued %v)", code, body, sup.upgrades)
	}
}

// Error mapping: 404 for no such session or one that has ended; 409 when it
// asked to end, is not restartable, or (standing) has a pending reset; 503
// without a supervisor.
func TestAdminCoveUpgradeErrors(t *testing.T) {
	h, store, sup, fl, up, standingID, id := coveUpgradeKit(t)
	fl.asm = "asm2"
	patch := func(id string, f func(*Instance)) {
		t.Helper()
		inst, _ := store.GetInstance(id)
		f(&inst)
		if err := store.PutInstance(inst); err != nil {
			t.Fatal(err)
		}
	}
	want := func(ref string, code int) {
		t.Helper()
		if got, _, body := postUpgrade(t, h, coveUpgradePath(ref)); got != code {
			t.Fatalf("%s = %d %s, want %d", ref, got, body, code)
		}
	}

	want("nobody", http.StatusNotFound)

	up.err = fmt.Errorf("%w: x", ErrStandingResetPending)
	want(standingID, http.StatusConflict)
	up.err = nil

	patch(id, func(i *Instance) { i.Recoverable = false })
	want(id, http.StatusConflict)
	patch(id, func(i *Instance) { i.Recoverable = true; i.EndRequested = &EndRequest{} })
	want(id, http.StatusConflict)
	patch(id, func(i *Instance) { i.Phase = PhaseGone })
	want(id, http.StatusNotFound)
	if len(sup.upgrades) != 0 {
		t.Fatalf("a refused upgrade must not queue; queued %v", sup.upgrades)
	}

	h2, _ := newTestAdmin(t)
	if got, _, body := postUpgrade(t, h2, coveUpgradePath(id)); got != http.StatusServiceUnavailable {
		t.Fatalf("no supervisor = %d %s, want 503", got, body)
	}
}

// A non-standing session's pending upgrade is dropped once it asks to end.
func TestCoveUpgradeDroppedOnEnd(t *testing.T) {
	_, store, sup, fl, _, _, id := coveUpgradeKit(t)
	fl.asm = "asm2"
	if err := sup.QueueUpgrade(id, false); err != nil {
		t.Fatal(err)
	}
	inst, _ := store.GetInstance(id)
	inst.EndRequested = &EndRequest{}
	if err := store.PutInstance(inst); err != nil {
		t.Fatal(err)
	}
	sup.AdvanceUpgrades(context.Background())
	if st := sup.UpgradeState(id); st != "" {
		t.Fatalf("ending: state = %q, want dropped", st)
	}
}

// Only operators may request an upgrade: the admin API's gate refuses anyone
// else before the route runs.
func TestAdminCoveUpgradeOperatorsOnly(t *testing.T) {
	h, _, sup, fl, _, _, id := coveUpgradeKit(t)
	fl.asm = "asm2"
	req := httptest.NewRequest("POST", coveUpgradePath(id), nil)
	req.RemoteAddr = "203.0.113.9:1000" // off-loopback: not an operator
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || len(sup.upgrades) != 0 {
		t.Fatalf("non-operator upgrade = %d (queued %v), want 403 and nothing queued", rec.Code, sup.upgrades)
	}
}

// GET /admin/coves carries each cove's pending upgrade state.
func TestAdminCovesShowUpgrade(t *testing.T) {
	h, _, sup, _, _, standingID, id := coveUpgradeKit(t)
	sup.upgrades[id] = &pendingUpgrade{state: UpgradeWaitingIdle, detail: "live, activity running"}
	var list []CoveSummary
	getJSON(t, h, "/admin/coves", &list)
	got := map[string]string{}
	for _, c := range list {
		got[c.ID] = c.Upgrade
	}
	if got[id] != UpgradeWaitingIdle+": live, activity running" || got[standingID] != "" {
		t.Fatalf("upgrade states = %v", got)
	}
	if CoveSummaries(NewMemStore(), nil) != nil {
		t.Fatal("no coves, no summaries")
	}
}
