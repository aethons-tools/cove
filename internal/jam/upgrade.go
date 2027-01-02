package jam

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime/debug"
	"time"
)

// Pending-upgrade states (Supervisor.UpgradeState's prefix).
const (
	UpgradeQueued         = "queued"
	UpgradePreparing      = "preparing"
	UpgradeWaitingIdle    = "waiting-for-idle"
	UpgradeTeardownFailed = "teardown-failed"
	UpgradeError          = "error"
	// UpgradeWaitingManager: the manager holding a session's state (not a
	// standing one's) is no longer configured, its role's placement no
	// longer lists it, or it lacks the docker the session's kit asks for, so
	// it isn't restarted.
	UpgradeWaitingManager = "waiting-for-manager"
)

// UpgradeResult is an upgrade request's answer (the architecture book's standing-upgrade.md#the-requests).
// Pending: the upgrade is queued with the supervisor, State its current
// pending state (watch it in the standing list). Not pending: there is
// nothing to do (Reason), e.g. the session already runs the current image
// (Image, Reason "already current").
type UpgradeResult struct {
	Pending bool   `json:"pending"`
	State   string `json:"state,omitempty"`
	Image   string `json:"image,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// StandingUpgradeTarget is the declaration a standing session currently is,
// for its upgrade's passes: its project's current name, role and name, and
// the manager holding its state ("" = not yet pinned).
type StandingUpgradeTarget struct {
	Project, Role, Name, Manager string
}

// StandingUpgrades is the standing reconciler's part in a standing session's
// upgrade (COV-251, COV-457). The supervisor owns the queue and its passes;
// the reconciler says which declaration a session is and raises it again
// after the restart pass's teardown.
type StandingUpgrades interface {
	// StandingUpgradeTarget resolves a session id to the declaration it
	// currently is. Errors wrap ErrStandingNotDeclared (no declaration's
	// current session: dismissed, or not standing) or ErrStandingResetPending;
	// either drops a pending upgrade.
	StandingUpgradeTarget(sessionID string) (StandingUpgradeTarget, error)
	// RaiseUpgraded raises the session again right after its upgrade's
	// teardown (or at once when it had no studio), clearing its backoff; a
	// failed raise backs it off as usual.
	RaiseUpgraded(ctx context.Context, sessionID string) error
}

// pendingUpgrade is one session's pending upgrade.
type pendingUpgrade struct {
	force         bool
	state, detail string // Upgrade* state and why
	readyKey      string // the image key PrepareImage last reported ready
	preparing     bool   // a PrepareImage is in flight
	prepErr       string // the last prepare's failure
	kit           KitRef // the kit the prepare in flight builds
	manager       string // and the manager it builds on ("": the default, any manager's build counts)
}

func (u *pendingUpgrade) status() string {
	if u.detail == "" {
		return u.state
	}
	return u.state + ": " + u.detail
}

// SetStandingUpgrades wires the standing reconciler into the upgrade queue
// (jam.UpgradeStanding queues into it). Call before serving (Run may
// already run: its passes read it only for a queued upgrade); nil leaves
// standing upgrades unavailable (503).
func (s *Supervisor) SetStandingUpgrades(u StandingUpgrades) { s.standingUp = u }

// SetKitActivity lets a preparing upgrade's state show its kit build's step
// ("preparing: building step 7/12"): managers.Hub.KitActivity. Call before
// serving, like SetStandingUpgrades.
func (s *Supervisor) SetKitActivity(f KitActivityFunc) { s.kits = f }

// ErrNoSession is an upgrade of a session that has ended.
var ErrNoSession = errors.New("no such session")

// QueueUpgrade records a pending upgrade of the session sessionID: the
// supervisor's passes restart it on the current image, keeping its state
// (see advanceUpgrade). It only records intent and never waits on a pass. A
// re-queue keeps the one upgrade, OR-ing force. Errors wrap
// ErrStandingNotDeclared (no such session, or a standing one no
// declaration's) or ErrStandingResetPending; a session that isn't standing is
// refused with ErrNoSession once it ended, ErrEnding once it asked to end, or
// ErrNotRestartable.
func (s *Supervisor) QueueUpgrade(sessionID string, force bool) error {
	if err := s.upgradeRefusal(sessionID); err != nil {
		return err
	}
	s.upgMu.Lock()
	if s.upgrades == nil {
		s.upgrades = map[string]*pendingUpgrade{}
	}
	if u, ok := s.upgrades[sessionID]; ok {
		u.force = u.force || force
	} else {
		s.upgrades[sessionID] = &pendingUpgrade{force: force, state: UpgradeQueued}
	}
	s.upgMu.Unlock()
	s.logInfo("upgrade queued", "id", sessionID, "force", force)
	s.kickUpgrades()
	return nil
}

// upgradeRefusal is QueueUpgrade's refusal of sessionID, or nil when it
// would queue it: a standing session must be a declaration's current session
// (standingUpgradeTarget); any other must exist, not be ending, and be
// recoverable.
func (s *Supervisor) upgradeRefusal(sessionID string) error {
	err := s.standingUpgradeTarget(sessionID)
	if err == nil {
		return nil
	}
	inst, ok := s.store.GetInstance(sessionID)
	switch {
	case !ok || inst.SessionKind == SessionKindStanding:
		return err
	case inst.Phase == PhaseGone:
		return fmt.Errorf("%w: %s", ErrNoSession, sessionID)
	case inst.EndRequested != nil:
		return ErrEnding
	case !inst.Recoverable:
		return ErrNotRestartable
	}
	return nil
}

// UpgradeState is the session's pending upgrade state — queued, preparing,
// waiting-for-idle, waiting-for-manager, teardown-failed or error, with a
// detail after ": " — or "" when none is pending. Nil-safe: the UI holds a possibly-nil *Supervisor.
func (s *Supervisor) UpgradeState(sessionID string) string {
	if s == nil || sessionID == "" {
		return ""
	}
	s.upgMu.Lock()
	u, ok := s.upgrades[sessionID]
	if !ok {
		s.upgMu.Unlock()
		return ""
	}
	c := *u
	s.upgMu.Unlock()
	// A prepare in flight shows its build's step, when a manager reports one.
	if c.state == UpgradePreparing && c.preparing && s.kits != nil {
		if a, ok := s.kits(c.kit, c.manager); ok && a.Progress() != "" {
			return c.state + ": " + a.Progress()
		}
	}
	return c.status()
}

// UpgradeSession queues an upgrade of session id, of any kind, with the
// supervisor (POST /admin/coves/{id}/upgrade; see QueueUpgrade). QueueUpgrade's
// refusals come first, so a refused request doesn't wait for the resolve; then
// it resolves the session's plugins again (resolveSessionPlugins); then a session
// already on the current image (status ok) is left alone unless force. Errors
// are *WriteError: 404 for no such session or one that ended, 409 when it
// asked to end, a reset of it is pending, or it is not restartable, 503
// without a supervisor (or, for a standing session, its reconciler).
func UpgradeSession(ctx context.Context, store Store, sup *Supervisor, id string, force bool) (UpgradeResult, error) {
	if sup == nil {
		return UpgradeResult{}, writeErr(http.StatusServiceUnavailable, "runtime supervisor not configured")
	}
	inst, ok := store.GetInstance(id)
	switch {
	case !ok || inst.Phase == PhaseGone:
		return UpgradeResult{}, writeErr(http.StatusNotFound, "no session %q", id)
	case inst.EndRequested != nil:
		return UpgradeResult{}, writeErr(http.StatusConflict, "%s", ErrEnding.Error())
	case inst.SessionKind == SessionKindStanding && sup.standingUp == nil:
		return UpgradeResult{}, writeErr(http.StatusServiceUnavailable, "standing reconciler not running")
	}
	if err := sup.upgradeRefusal(id); err != nil {
		return UpgradeResult{}, sessionUpgradeErr(err)
	}
	sup.resolveSessionPlugins(ctx, inst)
	if !force && ImageStatus(sup, inst) == "ok" {
		return UpgradeResult{Image: inst.ImageTag, Reason: "already current"}, nil
	}
	if err := sup.QueueUpgrade(id, force); err != nil {
		return UpgradeResult{}, sessionUpgradeErr(err)
	}
	st := sup.UpgradeState(id)
	if st == "" {
		st = UpgradeQueued
	}
	return UpgradeResult{Pending: true, State: st}, nil
}

// sessionUpgradeErr is QueueUpgrade's refusal of a session as a *WriteError:
// 404 for no such session or a dismissed standing name, 409 while a reset of
// it is pending, when it asked to end, or when it is not restartable; any
// other error as is.
func sessionUpgradeErr(err error) error {
	switch {
	case errors.Is(err, ErrNoSession), errors.Is(err, ErrStandingNotDeclared):
		return writeErr(http.StatusNotFound, "%s", err.Error())
	case errors.Is(err, ErrStandingResetPending):
		return writeErr(http.StatusConflict, "%s; it raises the session fresh on the current image once done", err.Error())
	case errors.Is(err, ErrNotRestartable), errors.Is(err, ErrEnding):
		return writeErr(http.StatusConflict, "%s", err.Error())
	}
	return err
}

// pluginResolveTimeout bounds how long an upgrade request waits for its
// plugin resolve, so a slow git host, or a resolver busy with its own check,
// never holds the request up for long. A var so tests can shorten it.
var pluginResolveTimeout = 10 * time.Second

// pluginLateResolveTimeout bounds the resolve itself, which goes on after the
// request stops waiting for it. A var so tests can shorten it.
var pluginLateResolveTimeout = 2 * time.Minute

// resolveSessionPlugins resolves the plugins of inst's role's model-spec again
// and stores each commit, before an upgrade request decides whether the image
// is current: a request right after a plugin release finds it stale
// (standing-upgrade.md#the-requests). It waits at most pluginResolveTimeout,
// and not past ctx, even for a resolver that ignores its context: past that
// the request goes on with the stored resolutions, and the resolve finishes on
// its own context, detached from ctx and bounded by pluginLateResolveTimeout.
// A plugin it can't resolve keeps its last resolution, with a warning naming
// it; a resolver panic is logged, not fatal. Without a resolver it does
// nothing.
func (s *Supervisor) resolveSessionPlugins(ctx context.Context, inst Instance) {
	if s.plugins == nil {
		return
	}
	role, ok := s.store.GetRole(inst.Project, inst.Role)
	if !ok {
		return
	}
	h, err := s.raiseHarness(inst.Project, role)
	if err != nil || len(h.Plugins) == 0 {
		return
	}
	rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), pluginLateResolveTimeout)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer rcancel()
		defer func() {
			if r := recover(); r != nil {
				s.logWarn("upgrade: plugin resolver panicked; keeping the stored resolutions",
					"id", inst.ActorID, "plugins", h.Plugins, "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
			}
		}()
		commits, errs := s.plugins.Resolve(rctx, h.Plugins)
		s.storePluginResolutions(commits, errs)
	}()
	wctx, wcancel := context.WithTimeout(ctx, pluginResolveTimeout)
	defer wcancel()
	select {
	case <-done:
	case <-wctx.Done():
		if errors.Is(wctx.Err(), context.DeadlineExceeded) {
			s.logWarn("upgrade: plugin resolve did not finish in time; going on with the stored resolutions",
				"id", inst.ActorID, "plugins", h.Plugins, "timeout", pluginResolveTimeout)
		} else {
			s.logWarn("upgrade: request cancelled while resolving plugins; the resolve goes on",
				"id", inst.ActorID, "plugins", h.Plugins, "error", wctx.Err())
		}
	}
}

// storePluginResolutions stores each resolved commit and warns, naming the
// plugin, for each plugin that couldn't be resolved (it keeps its last
// resolution).
func (s *Supervisor) storePluginResolutions(commits map[string]string, errs map[string]error) {
	for p, c := range commits {
		if err := s.store.PutPluginRev(PluginRev{Plugin: p, Commit: c, ResolvedAt: s.now()}); err != nil {
			s.logWarn("upgrade: could not store a plugin's resolution", "plugin", p, "error", err)
		}
	}
	for p, err := range errs {
		s.logWarn("upgrade: could not resolve a plugin; keeping its last resolution", "plugin", p, "error", err)
	}
}

// standingUpgradeTarget is the standing reconciler's check that sessionID is
// a declaration's current session (StandingUpgrades.StandingUpgradeTarget).
func (s *Supervisor) standingUpgradeTarget(sessionID string) error {
	if s.standingUp == nil {
		return fmt.Errorf("%w: %s (standing reconciler not running)", ErrStandingNotDeclared, sessionID)
	}
	_, err := s.standingUp.StandingUpgradeTarget(sessionID)
	return err
}

// DropUpgrade forgets the session's pending upgrade, if any (a reset raises
// it fresh on the current image anyway).
func (s *Supervisor) DropUpgrade(sessionID string) {
	s.upgMu.Lock()
	delete(s.upgrades, sessionID)
	s.upgMu.Unlock()
}

// kickUpgrades asks the upgrade loop for a pass now, without blocking.
func (s *Supervisor) kickUpgrades() {
	select {
	case s.upgradeKick <- struct{}{}:
	default:
	}
}

// runUpgrades runs the upgrade passes until ctx is cancelled: every reconcile
// interval, and at once when an upgrade is queued or a prepare ends without failing. It
// runs beside Reconcile, not in it, so a slow restart never holds up lease
// renewals.
func (s *Supervisor) runUpgrades(ctx context.Context) {
	t := time.NewTicker(s.reconcile)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.upgradeKick:
		}
		s.AdvanceUpgrades(ctx)
	}
}

// setUpgrade records id's pending state and why (if it's still pending),
// reporting whether either changed.
func (s *Supervisor) setUpgrade(id, state, detail string) (changed bool) {
	s.upgMu.Lock()
	defer s.upgMu.Unlock()
	if u, ok := s.upgrades[id]; ok && (u.state != state || u.detail != detail) {
		u.state, u.detail = state, detail
		return true
	}
	return false
}

// AdvanceUpgrades runs one pass over every pending upgrade (runUpgrades calls
// it; exported for tests driving the passes by hand).
func (s *Supervisor) AdvanceUpgrades(ctx context.Context) {
	s.upgMu.Lock()
	pending := make([]pendingUpgrade, 0, len(s.upgrades))
	ids := make([]string, 0, len(s.upgrades))
	for id, u := range s.upgrades {
		ids, pending = append(ids, id), append(pending, *u)
	}
	s.upgMu.Unlock()
	if len(ids) == 0 {
		return
	}
	insts := map[string]Instance{}
	for _, inst := range s.store.ListInstances() {
		if inst.Phase != PhaseGone {
			insts[inst.ActorID] = inst
		}
	}
	for i, id := range ids {
		s.advanceUpgrade(ctx, id, pending[i], insts)
	}
}

// advanceUpgrade takes one pending upgrade (a snapshot u) as far as it can go
// this pass (the architecture book's standing-upgrade.md#the-passes).
//
//  1. Prepare first: until the image a raise would run now is ready, start (or
//     await) an off-pass PrepareImage and stay "preparing". Nothing is torn
//     down and the session's backoff is untouched.
//  2. Re-check right before teardown: the studio (if any) must be this
//     session's and idle (upgradeBusy) unless forced; a busy one stays
//     "waiting-for-idle".
//  3. Restart: a plain Teardown (state kept); a failure stays
//     "teardown-failed" and the next pass retries. Then drop the upgrade and
//     hand the session to the standing reconciler, which raises it again.
//
// A session that isn't standing takes advanceSessionUpgrade's passes instead.
func (s *Supervisor) advanceUpgrade(ctx context.Context, id string, u pendingUpgrade, insts map[string]Instance) {
	var t StandingUpgradeTarget
	err := errors.New("standing reconciler not running")
	if s.standingUp != nil {
		t, err = s.standingUp.StandingUpgradeTarget(id)
	}
	if err != nil {
		if inst, ok := s.store.GetInstance(id); ok && inst.SessionKind != SessionKindStanding {
			s.advanceSessionUpgrade(ctx, id, u, inst)
			return
		}
		if s.standingUp == nil {
			return
		}
		s.DropUpgrade(id)
		s.logInfo("upgrade dropped (name dismissed or reset)", "id", id, "err", err.Error())
		return
	}
	pin := t.Manager
	if inst, live := insts[id]; live && pin == "" && inst.SessionKind == SessionKindStanding && inst.Role == t.Role && inst.Name == t.Name {
		// Raised before pins existed: its state is where its studio runs
		// (raised before managers existed: it ran locally).
		pin = cmp.Or(inst.Manager, LocalManager)
	}
	cur, ok := s.imageReady(ctx, id, u, t.Project, t.Role, pin)
	if !ok {
		return
	}
	if inst, live := insts[id]; live {
		if inst.SessionKind != SessionKindStanding || !SameProject(s.store, inst.Project, t.Project) || inst.Role != t.Role || inst.Name != t.Name {
			s.setUpgrade(id, UpgradeError, "actor id held by another cove")
			return
		}
		if busy := s.upgradeBusy(inst); busy != "" && !u.force {
			s.setUpgrade(id, UpgradeWaitingIdle, busy)
			return
		}
		if err := s.Teardown(ctx, id); err != nil {
			s.logWarn("upgrade teardown failed; retrying next pass", "id", id, "err", err.Error())
			s.setUpgrade(id, UpgradeTeardownFailed, err.Error())
			return
		}
	}
	s.DropUpgrade(id)
	if err := s.standingUp.RaiseUpgraded(ctx, id); err != nil {
		s.logWarn("upgrade re-raise failed", "id", id, "err", err.Error())
		return
	}
	s.logInfo("session upgraded", "id", id, "image", cur.Key())
}

// upgradeBusy is UpgradeBusy, and a live studio with open tunnels: an SSH or
// preview connection is a person working in it, whom a teardown would cut
// off. It names the count, "N open connection(s)".
func (s *Supervisor) upgradeBusy(inst Instance) string {
	if busy := UpgradeBusy(inst); busy != "" || inst.Phase != PhaseLive || s.tunnels == nil {
		return busy
	}
	if n := s.tunnels.Live(inst.ActorID); n > 0 {
		return fmt.Sprintf("%d open connection(s)", n)
	}
	return ""
}

// imageReady reports whether the image a raise of project/role would run now
// is ready on manager for id's upgrade (u, a snapshot). Until it is, it
// starts (or awaits) an off-pass PrepareImage and keeps the upgrade
// "preparing"; an image it can't resolve keeps it "error".
func (s *Supervisor) imageReady(ctx context.Context, id string, u pendingUpgrade, project, role, manager string) (CurrentImage, bool) {
	cur, err := s.CurrentImage(project, role, manager)
	if err != nil {
		s.setUpgrade(id, UpgradeError, "resolving the current image: "+err.Error())
		return cur, false
	}
	if key := cur.Key(); cur.HasKit && u.readyKey != key {
		if !u.preparing {
			s.startPrepare(ctx, id, project, role, manager, cur.Kit)
		}
		s.upgMu.Lock()
		if p, ok := s.upgrades[id]; ok {
			p.state, p.detail = UpgradePreparing, p.prepErr // the latest prepare's outcome
		}
		s.upgMu.Unlock()
		return cur, false
	}
	return cur, true
}

// advanceSessionUpgrade takes the pending upgrade (a snapshot u) of inst, a
// session that isn't standing (personal or ephemeral, a ticket worker
// included), as far as it can go this pass
// (the architecture book's standing-upgrade.md#the-passes). Its state
// is on its own manager, where recovery re-raises it.
//
//  1. A session that ended, or asked to, drops the upgrade.
//  2. Its manager must still be configured, listed by its role's placement,
//     and have the docker its kit asks for; otherwise the upgrade waits
//     "waiting-for-manager", so a restart never lands it on a manager
//     without its volumes.
//  3. Prepare on that manager, as advanceUpgrade does.
//  4. Wait until it is idle (upgradeBusy) unless forced.
//  5. Restart through recovery (restartInPlace): its studio is torn down and
//     the reconcile loop re-raises it under the same id on the same manager,
//     keeping its instance, volumes, ticket and record. The restart checks
//     the placement again: one that would move the session off its state
//     (its placement changed since step 2) is skipped, "waiting-for-manager",
//     and retried next pass. Its recovery is in place (Recovery.InPlace): a
//     change before the re-raise holds it on its manager rather than move it
//     (Recovery.Held), until the recovery age limit ends it. A failed
//     teardown stays "teardown-failed", retried next pass; a failed re-raise
//     is recovery's.
func (s *Supervisor) advanceSessionUpgrade(ctx context.Context, id string, u pendingUpgrade, inst Instance) {
	if inst.Phase == PhaseGone || inst.Phase == PhaseTerminating || !recoverable(inst) {
		s.DropUpgrade(id)
		s.logInfo("upgrade dropped (session ended)", "id", id)
		return
	}
	manager := cmp.Or(inst.Manager, LocalManager) // raised before managers existed: it ran locally
	if pl, ok := s.launcher.(PlacingLauncher); ok && !pl.HasManager(manager) {
		s.setUpgrade(id, UpgradeWaitingManager, manager+" is not configured")
		return
	}
	if why := s.moveReason(inst); why != "" {
		s.setUpgrade(id, UpgradeWaitingManager, why)
		return
	}
	cur, ok := s.imageReady(ctx, id, u, inst.Project, inst.Role, manager)
	if !ok {
		return
	}
	if busy := s.upgradeBusy(inst); busy != "" && !u.force {
		s.setUpgrade(id, UpgradeWaitingIdle, busy)
		return
	}
	var moved wouldMoveError
	if err := s.restartInPlace(ctx, id); errors.As(err, &moved) {
		// Its placement changed since the check above: skip it rather than
		// move it off its state.
		if s.setUpgrade(id, UpgradeWaitingManager, moved.why) {
			s.logWarn("upgrade restart skipped: the session would move off its state; retrying next pass", "id", id, "why", moved.why)
		}
		return
	} else if err != nil {
		s.logWarn("upgrade restart failed; retrying next pass", "id", id, "err", err.Error())
		s.setUpgrade(id, UpgradeTeardownFailed, err.Error())
		return
	}
	s.DropUpgrade(id)
	s.logInfo("session upgrading through recovery", "id", id, "image", cur.Key())
}

// startPrepare runs PrepareImage for (project, role) on manager off the pass,
// recording the outcome on id's upgrade and, unless it failed, kicking a
// pass. kit is the kit it builds (UpgradeState looks up its progress).
func (s *Supervisor) startPrepare(ctx context.Context, id, project, role, manager string, kit KitRef) {
	s.upgMu.Lock()
	if p, ok := s.upgrades[id]; ok {
		// The build's manager, for the progress lookup: the legacy local
		// pin names none (PrepareImage builds on the default manager).
		lookup := manager
		if lookup == LocalManager {
			lookup = ""
		}
		p.preparing, p.kit, p.manager = true, kit, lookup
	}
	s.upgMu.Unlock()
	spawn := s.spawn
	if spawn == nil {
		spawn = func(f func()) { go f() }
	}
	spawn(func() {
		cur, st, err := s.PrepareImage(ctx, project, role, manager)
		s.upgMu.Lock()
		if p, ok := s.upgrades[id]; ok {
			p.preparing = false
			switch {
			case err != nil:
				p.prepErr = "last attempt failed: " + err.Error()
			case st.State == KitReady:
				p.readyKey, p.prepErr = cur.Key(), ""
			case st.Err != "":
				p.prepErr = st.Err
			}
		}
		s.upgMu.Unlock()
		// A failure waits for the next regular pass: a kick would start the
		// prepare again at once, and one that fails at once (its manager not
		// connected) would spin the loop.
		switch {
		case errors.Is(err, ErrManagerUnavailable):
			if s.log != nil { // the manager's disconnect is logged once, by the hub
				s.log.Debug("upgrade prepare deferred: manager unavailable", "id", id, "manager", manager)
			}
		case err != nil:
			s.logWarn("upgrade prepare failed; retrying next pass", "id", id, "err", err.Error())
		case st.Err == "":
			s.kickUpgrades()
		}
	})
}

func (s *Supervisor) logInfo(msg string, args ...any) {
	if s.log != nil {
		s.log.Info(msg, args...)
	}
}

func (s *Supervisor) logWarn(msg string, args ...any) {
	if s.log != nil {
		s.log.Warn(msg, args...)
	}
}
