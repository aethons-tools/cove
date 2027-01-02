// Package wakeon is Jam's resident wake-on engine: it watches Waiting managed
// coves and wakes them (over the Attach ControlSink) when an external-origin
// reply lands in the message Log addressed to them (and, with SetRunningWake,
// Running ones too, so a reply reaches an agent holding a live episode open), or tears them down past a
// max-wait (personal sessions excepted — they wait on their owner, and instead
// climb the idle ladder: nag the owner, optionally reclaim; the owner answers a
// nag with "keep" or "release", which Jam acts on without waking). With
// SetTurnEnd it also enforces turn end: a session that asked to end is torn
// down once Waiting and never woken again, an armed idle deadline wakes the
// session or tears it down per its role, and due alarms fire for a Holding or
// Waiting session (held while it runs). Wired from cmd/jam; not
// imported by internal/jam core.
package wakeon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/condition"
	"github.com/aethons-tools/cove/internal/signal"
)

type Registry interface{ ListInstances() []jam.Instance }
type Waker interface {
	Wake(actorID string, reasons ...jam.WakeReason)
}
type Reaper interface {
	Teardown(ctx context.Context, actorID string) error
}

// Inbox is the read side of the intercom the engine uses to detect replies:
// a session's inbox after a seq (jam.SessionInbox — its deliveries, and the
// legacy squawks addressed to it before the cutover). May be nil (no log →
// no reply-waking; teardown and pause still run).
type Inbox interface {
	Since(p ident.ID, afterSeq int64, limit int) []intercom.Squawk
}

// ChannelHistory reads a channel's recent squawks (intercom.Store's
// ChannelBefore: ascending, the last limit before a seq, or the tail at 0) —
// what the agent-to-agent limit counts.
type ChannelHistory interface {
	ChannelBefore(ch ident.ID, beforeSeq int64, limit int) []intercom.Squawk
}

// Conversations is the channel registry the wake rules read (jam.Store): a
// message's conversation, its kind and current worker, and its members' wake
// modes.
type Conversations interface {
	GetChannel(id ident.ID) (jam.Channel, bool)
	ChannelMembers(id ident.ID) []jam.ChannelMember
}

// Resumes holds each conversation's last Resume of the agent-to-agent limit
// (jam.Channel.ResumedAt): the jam.ChannelStore.
type Resumes interface {
	GetChannel(id ident.ID) (jam.Channel, bool)
	SetChannelResumed(id ident.ID, at time.Time) error
}

// AgentWakes is the agent-to-agent limit (conversations.adoc#rate-limit):
// a session message wakes no session once the Count messages before it in
// its conversation are all session-authored and, with it, all within Window.
type AgentWakes struct {
	Count  int
	Window time.Duration
}

// Idler pauses/unpauses a Live cove going through its warm-idle window (B2).
// Backed by the supervisor's Idle/Resume — never the Launcher/backend
// directly (see internal/jam.Supervisor.Idle/Resume).
type Idler interface {
	Idle(ctx context.Context, actorID string) error
	Resume(ctx context.Context, actorID string) error
}

// Tunnels reports how many port tunnels (SSH connections, studio
// collaboration) a studio has in use, and closes them once a hold passes
// Config.CollabHoldMax — implemented by *attach.TunnelBroker.
type Tunnels interface {
	Live(actorID string) int
	CloseAll(actorID string)
	Reopen(actorID string)
}

// HoldNotifier tells a session's channel that Jam closed its studio's tunnels
// because they held it open past Config.CollabHoldMax. Implemented in cmd/jam
// over the intercom.
type HoldNotifier interface {
	NotifyHoldEnded(ctx context.Context, inst jam.Instance, held time.Duration) error
}

// RoleLookup reads a Role's idle settings (RoleAllocation.PersonalIdle). Satisfied
// by jam.Store. A missing role gets the defaults.
type RoleLookup interface {
	GetRole(project, name string) (jam.Role, bool)
}

// NagRecorder persists the idle ladder's state on a personal session: that an
// owner was nagged (Supervisor.RecordNag), and that the owner replied "keep" —
// restart the idle period past the reply without waking (Supervisor.KeepWaiting).
type NagRecorder interface {
	RecordNag(actorID string, at time.Time) error
	KeepWaiting(actorID string, afterSeq int64, at time.Time) error
}

// Nagger tells a personal session's owner their session is idle, or that it was
// reclaimed, and confirms their "keep"/"release" reply to a nag. Implemented in
// cmd/jam over the intercom log.
type Nagger interface {
	Nag(ctx context.Context, inst jam.Instance, idle time.Duration) error
	NotifyReclaimed(ctx context.Context, inst jam.Instance, idle time.Duration) error
	NotifyKept(ctx context.Context, inst jam.Instance, next time.Duration) error
	NotifyReleased(ctx context.Context, inst jam.Instance) error
}

// Cursor advances a cove's wake-on baseline (Supervisor.SetWaitSeq) past the
// replies it was just woken for while Running, so the next tick does not wake
// it again for the same reply.
type Cursor interface {
	SetWaitSeq(actorID string, seq int64) error
}

// Ender tells a session's owner that it ended itself (the `end` tool).
// Implemented in cmd/jam over the intercom log.
type Ender interface {
	NotifyEnded(ctx context.Context, inst jam.Instance, reason string) error
}

// AlarmFirer marks a cove's due alarms fired and returns its alarms
// (Supervisor.FireAlarms). Fired alarms stay pending — their Wake re-sent each
// tick — until the cove next runs and Report retires them.
type AlarmFirer interface {
	FireAlarms(actorID string, now time.Time) ([]jam.Alarm, error)
}

// GateState records and resolves alarm gate runs (Supervisor.StartGate /
// ResolveGate).
type GateState interface {
	StartGate(actorID, name, runID string, now time.Time) (jam.Alarm, bool, error)
	ResolveGate(actorID, runID string, o jam.GateOutcome) error
}

// SignalAlarms brings due a cove's alarms whose on list a signal matches
// (Supervisor.SignalAlarms), reporting whether one came due by now.
type SignalAlarms interface {
	SignalAlarms(actorID string, s signal.Signal, now time.Time) (bool, error)
}

// GateRunner asks a cove to run a gate (attach.Server). RunGate is sent only
// while Connected: a request to a cove with no stream would be dropped.
type GateRunner interface {
	Connected(actorID string) bool
	RunGate(actorID, runID, alarm, command string, timeout time.Duration)
}

// TicketCloser marks a ticket session's ticket blocked when Jam ends the
// session without a final report (implemented in cmd/jam; a no-op for a
// ticketless or terminally-reported session).
type TicketCloser interface {
	BlockUnfinished(ctx context.Context, inst jam.Instance, reason string) error
}

// ReportRecorder stamps a session's ticket report (Supervisor.SetReport).
type ReportRecorder interface {
	SetReport(actorID string, r jam.TicketReport) error
}

// ContextSize is what a session's events say about its context
// (sessionevents.Totals): the input of its last model call, cache reads and
// writes included (0 = unknown, or a compaction or Clear since), and how many
// compactions and Clears they show.
type ContextSize struct {
	Tokens int64
	Resets int
}

// ContextSizes reads a session's ContextSize from its events.
type ContextSizes interface {
	ContextSize(actorID string) (ContextSize, error)
}

// WarmState records the keep-warm schedule's progress on a session
// (Supervisor.MarkWarmWake and CancelWarm).
type WarmState interface {
	MarkWarmWake(actorID, kind string, resets int) error
	CancelWarm(actorID string) error
}

// Compactor compacts a session as the session view's Compact does.
type Compactor interface {
	Compact(ctx context.Context, inst jam.Instance) error
}

// compactCheckDelay is how long after a compact-due turn ends Jam waits for
// its events (a compaction it ran) before compacting the session itself.
const compactCheckDelay = 15 * time.Second

// blockTimeout bounds the tracker call made before a teardown, so a stalled
// tracker can't freeze the wake-on tick.
const blockTimeout = 15 * time.Second

// Config tunes the engine. MaxWait is deprecated and ignored: no session is
// torn down for waiting (serve warns when wait-max is set). CollabHoldMax caps
// how long open tunnels hold a waiting studio's timers (see SetTunnels); 0 is
// no cap. NotWakingAfter is how long a standing session's message may wait
// unanswered before SetNotWaking's condition opens; 0 is off.
type Config struct {
	PollInterval, MaxWait, WarmTimeout, CollabHoldMax, NotWakingAfter time.Duration
}

// DefaultCollabHoldMax is runtime.wake.collaboration-hold-max when unset.
const DefaultCollabHoldMax = 8 * time.Hour

const (
	defaultPollInterval = 15 * time.Second
	defaultWarmTimeout  = 60 * time.Second
	// defaultKickDelay is how long a Kick waits before its tick, so a burst
	// of appends (a relay batch, a busy channel) is answered by one sweep.
	defaultKickDelay = 200 * time.Millisecond
)

type Engine struct {
	reg   Registry
	wake  Waker
	reap  Reaper
	idler Idler
	inbox Inbox
	cfg   Config
	now   func() time.Time
	log   *slog.Logger

	// The personal-session idle ladder (SetIdleLadder); off while roles or
	// nags is nil.
	roles  RoleLookup
	nags   NagRecorder
	nagger Nagger // nil = no nags or notices (reclaim still runs)

	// cursor, when set (SetRunningWake), lets the engine wake Running coves too.
	cursor Cursor

	// Turn-end enforcement (SetTurnEnd); off until set.
	turnEnd bool
	ender   Ender      // nil = no end notices
	alarms  AlarmFirer // nil = no alarms

	tickets TicketCloser   // nil = no ticket updates on teardown
	reports ReportRecorder // records the blocked report so it is made once

	// Tunnels in use (SetTunnels); nil = none ever.
	tunnels Tunnels
	notices HoldNotifier // nil = no notice when a hold is cut off
	// holds tracks each waiting studio's tunnel hold (tunnelsInUse); only
	// tick touches it.
	holds map[string]hold
	// ended holds each session that asked to end whose teardown wake-on began
	// (or found under way), by actor: it is torn down here once, and its
	// ended notice posted once it leaves the registry. Only tick touches it.
	ended map[string]jam.Instance

	// Alarm gates (SetGates); off while either is nil.
	gates      GateState
	gateRunner GateRunner

	// Alarm signals (SetSignals); off while either is nil.
	bus          signal.Bus
	signalAlarms SignalAlarms

	// Sessions waking sessions (SetSessionWakes); off while history is nil.
	history ChannelHistory
	resumes Resumes // nil = no Resume
	limit   AgentWakes
	// tripped caches each session delivery's verdict by seq, with the Resume
	// it was decided under (it can't otherwise change: every earlier seq is
	// settled), so a suppressed delivery is checked against the log once per
	// Resume, not every tick; cleared when it grows large.
	trippedMu sync.Mutex
	tripped   map[int64]verdict

	// The wake rules per conversation kind (SetConversations); nil: every
	// delivery wakes.
	convs Conversations

	// The session assistant's triage (SetTriage); off while triager is nil.
	// triaged caches each result by session and seq, and marks a triage
	// still running.
	triager  Triager
	triageMu sync.Mutex
	triaged  map[triageKey]triaged

	// The keep-warm schedule (SetKeepWarm); off while warm is nil.
	sizes     ContextSizes
	warm      WarmState
	compactor Compactor

	// Standing sessions that stop waking (SetNotWaking); off while nil.
	// notWakingAt is when the check last ran, notWakingSeen when it first
	// saw each session with a waking message; only tick touches them.
	notWaking     *condition.Tracker
	notWakingAt   time.Time
	notWakingSeen map[string]time.Time

	// kick holds one pending Kick; Run ticks kickDelay after it.
	kick      chan struct{}
	kickDelay time.Duration
}

func New(reg Registry, wake Waker, reap Reaper, idler Idler, inbox Inbox, cfg Config, log *slog.Logger) *Engine {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = defaultPollInterval
	}
	if cfg.WarmTimeout <= 0 {
		cfg.WarmTimeout = defaultWarmTimeout
	}
	if log == nil {
		log = slog.New(slog.NewTextHandler(discard{}, nil))
	}
	return &Engine{reg: reg, wake: wake, reap: reap, idler: idler, inbox: inbox, cfg: cfg, now: time.Now, log: log,
		kick: make(chan struct{}, 1), kickDelay: defaultKickDelay}
}

// Kick asks Run for a tick now rather than at the next poll — wired to every
// `intercom` and `studio` signal (KickOn) and every activity a cove reports,
// so a reply wakes its session within kickDelay instead of up to
// PollInterval later. Kicks within
// kickDelay coalesce into one tick; the poll still runs as the backstop (alarms,
// deadlines, a missed signal). Safe from any goroutine; never blocks.
func (e *Engine) Kick() {
	select {
	case e.kick <- struct{}{}:
	default: // one already pending: coalesce
	}
}

// KickOn kicks the engine on every `intercom` and `studio` signal on bus
// (signal-hub.md#what-consumes-a-signal) until ctx ends. It subscribes before it
// returns.
func (e *Engine) KickOn(ctx context.Context, bus signal.Bus) {
	ch, cancel := bus.Subscribe(signal.Filter{Sources: []signal.Source{signal.SourceIntercom, signal.SourceStudio}})
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-ch:
				if !ok {
					return
				}
				e.Kick()
			}
		}
	}()
}

// SetSessionWakes lets another session's post wake a waiting session — up
// to the agent-to-agent limit: past it, session posts in a conversation are
// delivered but wake no session, until the window slides past, a person or
// account posts there, or someone presses Resume (recorded in resumes). Jam
// sends no notice when it trips. Call before Run.
func (e *Engine) SetSessionWakes(history ChannelHistory, resumes Resumes, limit AgentWakes) {
	e.history, e.resumes, e.limit = history, resumes, limit
}

// SetConversations turns on the wake rules per conversation kind
// (conversations.adoc#wake): a room's message wakes only the sessions it
// mentions and those that joined it with wake: all, and a work log's only
// its current worker. The rest still get it in their inbox. Call before Run.
func (e *Engine) SetConversations(c Conversations) { e.convs = c }

// SetIdleLadder turns on the personal-session idle ladder: roles supplies each
// role's idle settings, nags records sent nags, and nagger delivers them (nil =
// no intercom: no nags or reclaim notices, but a configured reclaim still
// happens). Call before Run.
func (e *Engine) SetIdleLadder(roles RoleLookup, nags NagRecorder, nagger Nagger) {
	e.roles, e.nags, e.nagger = roles, nags, nagger
}

// SetRunningWake turns on waking Running coves: a reply to a Live, Running
// cove Wakes it at once — its agent may be holding a live episode open for a
// background task, between turns, where the Wake is written straight in (or,
// mid-turn, coalesced into one resume at turn end) — and cursor advances its
// baseline past the reply. Without it a reply landing while the cove runs only
// wakes it once it reports Waiting. Call before Run.
func (e *Engine) SetRunningWake(cursor Cursor) { e.cursor = cursor }

// SetTurnEnd turns on turn-end enforcement: end(reason) and the idle
// deadline. roles supplies each role's on-idle action (nil keeps any set by
// SetIdleLadder); ender (may be nil) notifies an owner that a session ended
// itself; alarms (may be nil) fires due alarms. The idle deadline and fired
// alarms are retired by the supervisor when the cove next runs, so their Wake
// is re-sent every tick until it is answered. Call before Run.
// SetGates turns on alarm gates: a due gated alarm's gate is run in the cove
// (resuming a paused one first) and its verdict decides whether it fires; a
// run with no result within GateTimeout+GateGrace fails. Call before Run.
func (e *Engine) SetGates(state GateState, runner GateRunner) { e.gates, e.gateRunner = state, runner }

// SetSignals turns on alarm signals (alarms.md#alarm-signals-on): Run
// subscribes to bus, and each signal brings due the alarms whose on list it
// matches (alarms), then kicks a tick, so a due gate runs as soon as the
// session's turn is over. Call before Run.
func (e *Engine) SetSignals(bus signal.Bus, alarms SignalAlarms) { e.bus, e.signalAlarms = bus, alarms }

// SetTunnels makes a studio's open tunnels count as activity: while one is in
// use the studio is not paused at warm-timeout, not torn down for waiting
// (wait-max, an on-idle teardown) and its personal idle ladder neither nags
// nor reclaims — a person is working in it. Wakes still happen. A hold lasts
// at most Config.CollabHoldMax: past it Jam closes the studio's tunnels,
// posts a notice through notices (may be nil), and the tunnels hold nothing
// for the rest of that wait. Call before Run.
func (e *Engine) SetTunnels(t Tunnels, notices HoldNotifier) { e.tunnels, e.notices = t, notices }

// hold is a waiting studio's tunnel hold: when tunnels first held off one
// of its timers, the turn end its wait began at (TurnEndedAt, which only an
// agent turn moves — not a gate's or a collaboration resume), and whether it
// passed CollabHoldMax. Holds live in memory only: a Jam restart starts every
// hold afresh and forgets that one was cut off.
type hold struct {
	since, turnEnded time.Time
	capped           bool
}

// tunnelsInUse reports whether inst has a tunnel in use that holds its timers
// (see SetTunnels). The first time it does in a wait starts the hold; a check
// that finds none ends it, unless it was cut off (a reconnect then holds
// nothing until the agent next runs). Past CollabHoldMax it closes the
// tunnels and reports false. Call it only where a tunnel holds off a timer
// that would otherwise run, so the hold counts from then.
func (e *Engine) tunnelsInUse(ctx context.Context, inst jam.Instance) bool {
	if e.tunnels == nil {
		return false
	}
	h, ok := e.holds[inst.ActorID]
	if ok && !h.turnEnded.Equal(inst.TurnEndedAt) {
		h, ok = hold{}, false // the agent ran since: a new hold
		delete(e.holds, inst.ActorID)
	}
	if e.tunnels.Live(inst.ActorID) == 0 {
		if ok && !h.capped {
			delete(e.holds, inst.ActorID)
		}
		return false
	}
	if ok && h.capped {
		return false
	}
	now := e.now()
	if !ok {
		h = hold{since: now, turnEnded: inst.TurnEndedAt}
		if e.holds == nil {
			e.holds = map[string]hold{}
		}
		e.holds[inst.ActorID] = h
	}
	held := now.Sub(h.since)
	if e.cfg.CollabHoldMax <= 0 || held <= e.cfg.CollabHoldMax {
		return true
	}
	h.capped = true
	e.holds[inst.ActorID] = h
	e.log.Info("wakeon: collaboration hold past its cap, closing tunnels", "actor", inst.ActorID, "held", held.String())
	// CloseAll ends every tunnel; Reopen lets a person connect again (a
	// pause closes them anyway, and its resume reopens).
	e.tunnels.CloseAll(inst.ActorID)
	e.tunnels.Reopen(inst.ActorID)
	if e.notices != nil {
		if err := e.notices.NotifyHoldEnded(ctx, inst, held); err != nil {
			e.log.Warn("wakeon: hold notice failed", "actor", inst.ActorID, "error", err.Error())
		}
	}
	return false
}

// closeCapped closes inst's tunnels before a pause when its hold was cut off:
// Idle refuses while any tunnel is live, so a reconnect after the cap would
// otherwise hold off the pause until the agent next runs. They stay closed
// until the studio resumes: Idle closes them anyway, a failed pause reopens
// them, and an Idle refused before the closed tunnels released their slots is
// retried next tick.
func (e *Engine) closeCapped(inst jam.Instance) {
	if h, ok := e.holds[inst.ActorID]; ok && h.capped && e.tunnels.Live(inst.ActorID) > 0 {
		e.tunnels.CloseAll(inst.ActorID)
	}
}

// pruneHolds forgets the holds of studios no longer waiting (waiting maps
// the waiting ones' ids).
func (e *Engine) pruneHolds(waiting map[string]bool) {
	for id := range e.holds {
		if !waiting[id] {
			delete(e.holds, id)
		}
	}
}

// SetTickets has every teardown wake-on performs (end, idle timeout,
// wait-max) first mark an unfinished ticket blocked, and record that as the
// session's report (so a teardown retried next tick doesn't mark it again).
// Call before Run.
func (e *Engine) SetTickets(t TicketCloser, reports ReportRecorder) {
	e.tickets, e.reports = t, reports
}

// blockUnfinished marks inst's ticket blocked before Jam ends it (best-effort
// and time-bounded: a failure is logged and the teardown goes ahead).
func (e *Engine) blockUnfinished(ctx context.Context, inst jam.Instance, reason string) {
	if e.tickets == nil || inst.Unit == "" || (inst.Report != nil && inst.Report.Terminal()) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, blockTimeout)
	defer cancel()
	if err := e.tickets.BlockUnfinished(ctx, inst, reason); err != nil {
		e.log.Warn("wakeon: mark ticket blocked failed; tearing down anyway", "actor", inst.ActorID, "ticket", inst.Unit, "error", err.Error())
		return
	}
	if e.reports != nil {
		r := jam.TicketReport{State: jam.ReportBlocked, Summary: "session ended without a final report: " + reason, At: e.now()}
		if err := e.reports.SetReport(inst.ActorID, r); err != nil {
			e.log.Warn("wakeon: record blocked report failed", "actor", inst.ActorID, "error", err.Error())
		}
	}
}

// SetKeepWarm turns on the keep-warm schedule the supervisor arms at a
// turn's end (prompt-cache.md#keeping-it-warm): while a session waits and
// its context (sizes) is at least its role's threshold, a keep-warm wake every
// ttl less a minute, then compact-due a minute before keep-warm runs out; a
// compact-due turn that didn't compact is compacted by compactor. Any other
// wake cancels the schedule (warm). Roles come from SetTurnEnd or
// SetIdleLadder. Call before Run.
func (e *Engine) SetKeepWarm(sizes ContextSizes, warm WarmState, compactor Compactor) {
	e.sizes, e.warm, e.compactor = sizes, warm, compactor
}

func (e *Engine) SetTurnEnd(roles RoleLookup, ender Ender, alarms AlarmFirer) {
	if roles != nil {
		e.roles = roles
	}
	e.turnEnd, e.ender, e.alarms = true, ender, alarms
}

func (e *Engine) Run(ctx context.Context) {
	if e.bus != nil && e.signalAlarms != nil {
		ch, cancel := e.bus.Subscribe(signal.Filter{})
		defer cancel()
		go func() {
			for s := range ch {
				e.signal(s)
			}
		}()
	}
	e.tick(ctx)
	tk := time.NewTicker(e.cfg.PollInterval)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			e.tick(ctx)
		case <-e.kick:
			select {
			case <-ctx.Done():
				return
			case <-time.After(e.kickDelay):
			}
			// This tick answers every kick so far; one landing during it
			// queues the next.
			select {
			case <-e.kick:
			default:
			}
			e.tick(ctx)
		}
	}
}

func (e *Engine) tick(ctx context.Context) {
	waiting := map[string]bool{}
	defer e.pruneHolds(waiting)
	insts := e.reg.ListInstances()
	e.checkNotWaking(insts)
	// A session raised again under an ended one's id: the old one is gone.
	e.notifyEnded(ctx, insts)
	defer func() {
		if len(e.ended) > 0 {
			e.notifyEnded(ctx, e.reg.ListInstances()) // a teardown that landed this tick
		}
	}()
	for _, inst := range insts {
		if e.turnEnd && inst.EndRequested != nil {
			// Asked to end: never woken again; torn down once its turn is
			// over, and only once: once its teardown is under way, the
			// supervisor's reconcile loop alone retries it.
			if ending(inst) {
				e.markEnded(inst)
			} else if inst.Activity == jam.ActivityWaiting {
				e.endSession(ctx, inst)
			}
			continue
		}
		if ending(inst) {
			// Its teardown or recovery is the supervisor's: no stream takes a
			// Wake (dropped, then resent every tick), and nothing here pauses it.
			continue
		}
		if inst.Activity == jam.ActivityRunning || inst.Activity == jam.ActivityHolding {
			// holding (turn over, background tasks running) is woken like running
			// and, like running, never paused or reaped here.
			// Alarms are held while it runs; a Holding cove's turn is over.
			var alarms []jam.WakeReason
			if inst.Activity == jam.ActivityHolding {
				e.runGates(ctx, inst)
				alarms = e.alarmReasons(inst)
			}
			if !e.wakeRunning(inst, alarms) && inst.Activity == jam.ActivityHolding && e.idleDue(inst) && e.idleAction(inst) == jam.OnIdleWake {
				// A teardown action waits for Waiting: never end a cove mid-hold.
				e.log.Info("wakeon: idle timeout, waking", "actor", inst.ActorID)
				e.send(inst, jam.WakeReason{Kind: jam.WakeIdle})
			}
			continue
		}
		if inst.Activity != jam.ActivityWaiting {
			continue
		}
		waiting[inst.ActorID] = true
		// No session is torn down for waiting, whatever its kind: one waiting
		// for help keeps its studio and its work. The role's idle timeout and
		// on-idle action (fireIdle), end, and operators end sessions.
		resumed, started := e.runGates(ctx, inst)
		if resumed {
			continue // resumed to run a gate; it runs on a later tick
		}
		// One Wake carries every reason: a pending reply and each fired alarm.
		reasons := e.alarmReasons(inst)
		if rs := e.replies(inst); len(rs) > 0 {
			// A personal session's owner may answer a nag with "keep" or
			// "release" instead of waking it (see command).
			if inst.SessionKind == jam.SessionKindPersonal && e.command(ctx, inst, rs) {
				continue
			}
			if !inst.MessagesMuted { // muted (PUT /mute): alarms and idle still wake
				reasons = append([]jam.WakeReason{{Kind: jam.WakeSquawk}}, reasons...)
			}
		}
		if len(reasons) > 0 {
			if inst.Phase == jam.PhaseIdled {
				if err := e.idler.Resume(ctx, inst.ActorID); err != nil {
					e.log.Warn("wakeon: resume failed", "actor", inst.ActorID, "error", err.Error())
				} else {
					e.Kick()
				}
				// Wake is sent on a later tick, once it's Live+Waiting and the
				// stream has reconnected: the kick runs one shortly, and the
				// cove's reconnect status report kicks again.
				continue
			}
			e.log.Info("wakeon: waking", "actor", inst.ActorID, "reasons", len(reasons))
			e.send(inst, reasons...)
			continue
		}
		if e.idleDue(inst) {
			e.fireIdle(ctx, inst)
			continue
		}
		if e.keepWarm(ctx, inst) {
			continue
		}
		// no reply. The idle ladder is personal-only: a standing session has no
		// owner to nag.
		// Tunnels are checked first, so a personal session's hold starts on
		// its first waiting tick with one open, even within the warm window:
		// from then they hold off its nags and reclaim.
		if inst.SessionKind == jam.SessionKindPersonal && !e.tunnelsInUse(ctx, inst) && e.idleLadder(ctx, inst) {
			continue // reclaimed
		}
		// Kept processes (keep_start) keep running while it waits: never frozen.
		// Nor is a gate: inst predates runGates, so a gate started this tick is
		// not yet in gateInFlight(inst). A collaboration wake keeps WaitingSince,
		// so it gets its own warm window from CollabResumedAt.
		// Tunnels are checked last: they hold off the pause only when nothing
		// else does, and only then does a hold start.
		if inst.Phase != jam.PhaseIdled && e.now().Sub(inst.WaitingSince) > e.cfg.WarmTimeout && e.now().Sub(inst.CollabResumedAt) > e.cfg.WarmTimeout && !started && !gateInFlight(inst) && inst.KeptProcesses == 0 && !e.tunnelsInUse(ctx, inst) {
			e.closeCapped(inst)
			// ErrStudioInUse: a tunnel opened since the check above; not a failure.
			if err := e.idler.Idle(ctx, inst.ActorID); err != nil && !errors.Is(err, jam.ErrStudioInUse) {
				e.log.Warn("wakeon: idle (pause) failed", "actor", inst.ActorID, "error", err.Error())
			}
		}
	}
}

// ending reports whether inst is past Live: its teardown or recovery is in
// flight, or done.
func ending(inst jam.Instance) bool {
	switch inst.Phase {
	case jam.PhaseTerminating, jam.PhaseLost, jam.PhaseRecovering, jam.PhaseGone:
		return true
	}
	return false
}

// signal brings due the alarms signal s matches, on every session with an
// on list, and kicks a tick when one came due.
func (e *Engine) signal(s signal.Signal) {
	due := false
	for _, inst := range e.reg.ListInstances() {
		if !slices.ContainsFunc(inst.Alarms, func(a jam.Alarm) bool { return len(a.On) > 0 }) {
			continue
		}
		ok, err := e.signalAlarms.SignalAlarms(inst.ActorID, s, e.now())
		if err != nil {
			e.log.Warn("wakeon: alarm signal failed", "actor", inst.ActorID, "signal", s.ID, "error", err.Error())
			continue
		}
		due = due || ok
	}
	if due {
		e.Kick()
	}
}

// wakeRunning Wakes a Live, Running or Holding cove that has replies past its baseline and
// advances the baseline past them (see SetRunningWake), reporting whether it
// woke it; extra reasons (a Holding cove's fired alarms) ride along, or wake
// it alone. A failed advance is logged; the next tick then wakes again, which
// the cove coalesces.
func (e *Engine) wakeRunning(inst jam.Instance, extra []jam.WakeReason) bool {
	if e.cursor == nil || inst.Phase != jam.PhaseLive {
		return false
	}
	rs := e.replies(inst)
	if inst.MessagesMuted {
		rs = nil // muted (PUT /mute): only the extra reasons wake it
	}
	if len(rs) == 0 {
		if len(extra) == 0 {
			return false
		}
		e.log.Info("wakeon: alarm for a holding cove, waking", "actor", inst.ActorID)
		e.send(inst, extra...)
		return true
	}
	last := inst.WaitSeq
	for _, m := range rs {
		last = max(last, m.Seq)
	}
	e.log.Info("wakeon: reply to a running cove, waking", "actor", inst.ActorID)
	e.send(inst, append([]jam.WakeReason{{Kind: jam.WakeSquawk}}, extra...)...)
	if err := e.cursor.SetWaitSeq(inst.ActorID, last); err != nil {
		e.log.Warn("wakeon: advance wait baseline failed", "actor", inst.ActorID, "error", err.Error())
	}
	return true
}

// runGates starts the gates of inst's due gated alarms, and fails any run
// that got no result within GateTimeout+GateGrace. A paused cove is resumed
// first, and its gates run on a later tick. It reports whether it resumed the
// cove and whether it started a gate: the caller must not pause a cove it just
// asked to run one.
func (e *Engine) runGates(ctx context.Context, inst jam.Instance) (resumed, started bool) {
	if e.gates == nil || e.gateRunner == nil {
		return false, false
	}
	now := e.now()
	for _, a := range inst.Alarms {
		if a.Gate == "" || !a.Due(now) {
			continue
		}
		if r := a.GateRun; r != nil {
			if !now.Before(r.StartedAt.Add(jam.GateTimeout + jam.GateGrace)) {
				e.log.Warn("wakeon: gate got no result; failing it", "actor", inst.ActorID, "alarm", a.Name, "run", r.RunID)
				if err := e.gates.ResolveGate(inst.ActorID, r.RunID, jam.GateOutcome{At: now, NoResult: true}); err != nil {
					e.log.Warn("wakeon: resolve gate failed", "actor", inst.ActorID, "error", err.Error())
				}
			}
			continue
		}
		if inst.Phase == jam.PhaseIdled {
			if err := e.idler.Resume(ctx, inst.ActorID); err != nil {
				e.log.Warn("wakeon: resume for gate failed", "actor", inst.ActorID, "error", err.Error())
			}
			return true, false
		}
		if !e.gateRunner.Connected(inst.ActorID) {
			continue // the stream is (re)connecting: run it on a later tick
		}
		runID := newRunID()
		if _, ok, err := e.gates.StartGate(inst.ActorID, a.Name, runID, now); err != nil {
			e.log.Warn("wakeon: start gate failed", "actor", inst.ActorID, "alarm", a.Name, "error", err.Error())
		} else if ok {
			e.log.Info("wakeon: running gate", "actor", inst.ActorID, "alarm", a.Name, "run", runID)
			e.gateRunner.RunGate(inst.ActorID, runID, a.Name, a.Gate, jam.GateTimeout)
			started = true
		}
	}
	return false, started
}

// gateInFlight reports whether any of inst's alarms has a gate running: the
// cove must not be paused under it.
func gateInFlight(inst jam.Instance) bool {
	for _, a := range inst.Alarms {
		if a.GateRun != nil {
			return true
		}
	}
	return false
}

// newRunID is a random gate-run id.
func newRunID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// alarmReasons fires inst's due alarms and returns a reason for every alarm
// fired and not yet answered (re-sent until the cove runs).
func (e *Engine) alarmReasons(inst jam.Instance) []jam.WakeReason {
	if e.alarms == nil {
		return nil
	}
	alarms, now := inst.Alarms, e.now()
	for _, a := range alarms {
		if a.Due(now) {
			fired, err := e.alarms.FireAlarms(inst.ActorID, now)
			if err != nil {
				e.log.Warn("wakeon: fire alarms failed", "actor", inst.ActorID, "error", err.Error())
				break
			}
			alarms = fired
			break
		}
	}
	var out []jam.WakeReason
	for _, a := range alarms {
		if !a.FiredAt.IsZero() {
			kind := a.FireKind
			if kind == "" {
				kind = jam.WakeAlarm
			}
			out = append(out, jam.WakeReason{Kind: kind, Alarm: a.Name, Note: a.Note, Detail: a.FireDetail, Signal: a.FireSignal})
		}
	}
	return out
}

// idleArmed reports whether inst has an idle deadline this engine enforces.
func (e *Engine) idleArmed(inst jam.Instance) bool {
	return e.turnEnd && !inst.IdleDeadline.IsZero()
}

// idleDue reports whether inst's armed idle deadline has passed.
func (e *Engine) idleDue(inst jam.Instance) bool {
	return e.idleArmed(inst) && !e.now().Before(inst.IdleDeadline)
}

// idleAction is the role's on-idle action for inst (wake when unknown).
func (e *Engine) idleAction(inst jam.Instance) string {
	if e.roles != nil {
		if r, ok := e.roles.GetRole(inst.Project, inst.Role); ok {
			return r.TurnEnd.Action()
		}
	}
	return jam.OnIdleWake
}

// fireIdle applies a Waiting cove's on-idle action once its deadline passed:
// teardown ends it; wake resumes a paused cove first (woken on a later tick,
// once it is Live again) and otherwise wakes it with the idle reason — again
// every tick until the cove runs (a Wake to a cove with no stream is dropped).
func (e *Engine) fireIdle(ctx context.Context, inst jam.Instance) {
	if e.idleAction(inst) == jam.OnIdleTeardown {
		if e.tunnelsInUse(ctx, inst) {
			return // held while a person is connected (see SetTunnels)
		}
		e.log.Info("wakeon: idle timeout, tearing down", "actor", inst.ActorID)
		e.blockUnfinished(ctx, inst, "idle timeout")
		if err := e.reap.Teardown(ctx, inst.ActorID); err != nil {
			e.log.Warn("wakeon: teardown (idle) failed", "actor", inst.ActorID, "error", err.Error())
		}
		return
	}
	if inst.Phase == jam.PhaseIdled {
		if err := e.idler.Resume(ctx, inst.ActorID); err != nil {
			e.log.Warn("wakeon: resume failed", "actor", inst.ActorID, "error", err.Error())
		}
		return
	}
	e.log.Info("wakeon: idle timeout, waking", "actor", inst.ActorID)
	e.send(inst, jam.WakeReason{Kind: jam.WakeIdle})
}

// send Wakes inst for reasons other than keep-warm's, which cancels its
// keep-warm schedule first: the turn they start is an ordinary one.
func (e *Engine) send(inst jam.Instance, reasons ...jam.WakeReason) {
	if e.warm != nil && inst.Warm.Armed() {
		if err := e.warm.CancelWarm(inst.ActorID); err != nil {
			e.log.Warn("wakeon: cancel keep-warm failed", "actor", inst.ActorID, "error", err.Error())
		}
	}
	e.wake.Wake(inst.ActorID, reasons...)
}

// keepWarm runs a Waiting session's keep-warm schedule and reports whether it
// acted on it (the session must not be paused this tick). A keep-warm or
// compact-due wake that is due is sent, and re-sent every tick until the
// session runs, while the session's context is at least its role's
// threshold; otherwise the schedule ends. A paused studio is resumed first,
// as for the idle wake. Once a compact-due turn has ended and its events are
// in, a session they show didn't compact is compacted.
func (e *Engine) keepWarm(ctx context.Context, inst jam.Instance) bool {
	k := inst.Warm
	if e.warm == nil || e.sizes == nil || !k.Armed() {
		return false
	}
	now := e.now()
	if !k.CompactCheck.IsZero() {
		if now.Sub(k.CompactCheck) < compactCheckDelay {
			return true
		}
		e.cancelWarm(inst)
		cs, err := e.sizes.ContextSize(inst.ActorID)
		if err != nil {
			e.log.Warn("wakeon: context size unknown; not compacting", "actor", inst.ActorID, "error", err.Error())
			return false
		}
		if cs.Resets > k.Resets || e.compactor == nil {
			return false // it compacted
		}
		e.log.Info("wakeon: compact-due ignored, compacting", "actor", inst.ActorID)
		if err := e.compactor.Compact(ctx, inst); err != nil {
			e.log.Warn("wakeon: compact failed", "actor", inst.ActorID, "error", err.Error())
		}
		return true
	}
	kind := k.Due(now)
	if kind == "" {
		return false
	}
	cs, err := e.sizes.ContextSize(inst.ActorID)
	if err != nil || cs.Tokens == 0 || cs.Tokens < int64(e.cacheOf(inst).Threshold) {
		// Too small to keep warm, or compacted (turn_end next: compact).
		e.cancelWarm(inst)
		return false
	}
	if inst.Phase == jam.PhaseIdled {
		if err := e.idler.Resume(ctx, inst.ActorID); err != nil {
			e.log.Warn("wakeon: resume failed", "actor", inst.ActorID, "error", err.Error())
		} else {
			e.Kick()
		}
		return true
	}
	if err := e.warm.MarkWarmWake(inst.ActorID, kind, cs.Resets); err != nil {
		e.log.Warn("wakeon: mark keep-warm wake failed", "actor", inst.ActorID, "error", err.Error())
		return true // sent on a later tick: unmarked, its turn would count as work
	}
	e.log.Info("wakeon: keeping warm", "actor", inst.ActorID, "reason", kind)
	e.wake.Wake(inst.ActorID, jam.WakeReason{Kind: kind})
	return true
}

func (e *Engine) cancelWarm(inst jam.Instance) {
	if err := e.warm.CancelWarm(inst.ActorID); err != nil {
		e.log.Warn("wakeon: cancel keep-warm failed", "actor", inst.ActorID, "error", err.Error())
	}
}

// cacheOf is inst's role's cache profile (none when unknown).
func (e *Engine) cacheOf(inst jam.Instance) jam.CachePolicy {
	if e.roles == nil {
		return jam.CachePolicy{}
	}
	r, _ := e.roles.GetRole(inst.Project, inst.Role)
	return r.Cache
}

// endSession tears down a Waiting session that asked to end. It is not
// tried again once the session is terminating: a failed teardown leaves it
// so, for the supervisor's reconcile loop to retry (one that fails before
// that, still live, is tried again next tick). notifyEnded tells its owner
// once the teardown lands.
func (e *Engine) endSession(ctx context.Context, inst jam.Instance) {
	e.log.Info("wakeon: session ended itself", "actor", inst.ActorID, "reason", inst.EndRequested.Reason)
	e.markEnded(inst)
	e.blockUnfinished(ctx, inst, inst.EndRequested.Reason)
	if err := e.reap.Teardown(ctx, inst.ActorID); err != nil {
		e.log.Warn("wakeon: teardown (end) failed; left to the supervisor", "actor", inst.ActorID, "error", err.Error())
	}
}

// markEnded records inst, which asked to end, as being torn down.
func (e *Engine) markEnded(inst jam.Instance) {
	if e.ended == nil {
		e.ended = map[string]jam.Instance{}
	}
	e.ended[inst.ActorID] = inst
}

// notifyEnded tells the owner of each session in ended that is no longer in
// live — its teardown finished, or a new session was raised under its id —
// that it ended itself (best-effort, once).
func (e *Engine) notifyEnded(ctx context.Context, live []jam.Instance) {
	if len(e.ended) == 0 {
		return
	}
	raised := make(map[string]time.Time, len(live))
	for _, inst := range live {
		raised[inst.ActorID] = inst.RaisedAt
	}
	for id, inst := range e.ended {
		if at, ok := raised[id]; ok && at.Equal(inst.RaisedAt) {
			continue
		}
		delete(e.ended, id)
		if e.ender == nil {
			continue
		}
		if err := e.ender.NotifyEnded(ctx, inst, inst.EndRequested.Reason); err != nil {
			e.log.Warn("wakeon: end notice failed", "actor", id, "error", err.Error())
		}
	}
}

// idleLadder runs one step of a Waiting personal session's idle ladder: once it
// has waited on its owner for idle-after, nag the owner every nag-every; once
// reclaim-after (if set) passes, tell the owner and tear it down. Reports
// whether the session was reclaimed. A failed nag is logged and retried on the
// next tick; a failed reclaim notice defers the reclaim to the next tick, so a
// session is never reclaimed without telling its owner (unless there is no
// nagger at all).
func (e *Engine) idleLadder(ctx context.Context, inst jam.Instance) bool {
	if e.roles == nil || e.nags == nil || inst.WaitingSince.IsZero() {
		return false
	}
	role, _ := e.roles.GetRole(inst.Project, inst.Role) // missing role → defaults
	idleAfter, nagEvery, reclaimAfter := role.Allocation.PersonalIdle()
	now := e.now()
	idle := now.Sub(inst.WaitingSince)
	if reclaimAfter > 0 && idle >= reclaimAfter {
		if e.nagger != nil {
			if err := e.nagger.NotifyReclaimed(ctx, inst, idle); err != nil {
				e.log.Warn("wakeon: reclaim notice failed; reclaim deferred", "actor", inst.ActorID, "error", err.Error())
				return false
			}
		}
		e.log.Info("wakeon: reclaiming idle personal session", "actor", inst.ActorID, "owner", inst.Owner, "idle", idle.String())
		if err := e.reap.Teardown(ctx, inst.ActorID); err != nil {
			e.log.Warn("wakeon: teardown (reclaim) failed", "actor", inst.ActorID, "error", err.Error())
		}
		return true
	}
	if e.nagger == nil || idle < idleAfter {
		return false
	}
	if !inst.LastNagAt.IsZero() && now.Sub(inst.LastNagAt) < nagEvery {
		return false
	}
	if err := e.nagger.Nag(ctx, inst, idle); err != nil {
		e.log.Warn("wakeon: idle nag failed; retrying next tick", "actor", inst.ActorID, "error", err.Error())
		return false
	}
	if err := e.nags.RecordNag(inst.ActorID, now); err != nil {
		e.log.Warn("wakeon: record nag failed", "actor", inst.ActorID, "error", err.Error())
	}
	return false
}

// replies returns the external-origin inbound messages addressed to the cove
// after its WaitSeq position (the log tail's append-order Seq, baselined when
// its run started and advanced past each reply it was woken for while Running). Seq is append order, not a lexical id compare — so this
// is correct regardless of which id-namespaced source (tracker ingress,
// the app, etc.) produced a reply's id (COV-184: a lexical-id compare could
// wrongly treat a later reply as "before" the baseline when the two ids come
// from different, non-interleaved namespaces). A nil inbox (squawk log
// unconfigured) always returns none — reply-waking is off, but the max-wait
// teardown and warm-timeout Idle above still run.
func (e *Engine) replies(inst jam.Instance) []intercom.Squawk {
	if e.inbox == nil {
		return nil
	}
	var out []intercom.Squawk
	for _, m := range e.inbox.Since(ident.ID(inst.ActorID), inst.WaitSeq, 0) {
		// A person's or an account's post wakes the session. Another
		// session's wakes it only with session wakes on, and not past its
		// conversation's agent-to-agent limit (two sessions would otherwise
		// wake each other turn after turn) — it waits in the inbox for the
		// next read. A legacy squawk from another session never wakes.
		if m.From == ident.ID(inst.ActorID) || strings.HasPrefix(string(m.From), "actor:") {
			continue
		}
		if isSession(m.From) && intercom.IsTurnEnd(m) {
			continue // another session's auto-posted turn end: a `send` wakes, a reply doesn't
		}
		if isSession(m.From) && intercom.By(m) == intercom.ByAssistant {
			continue // another session's assistant's reply wakes no session
		}
		if isSession(m.From) && (e.history == nil || jam.IsNotice(m.ID) && !jam.IsCallInNotice(m.ID) || e.loopTripped(m)) {
			continue // a session's notice (a nag, an old breaker's) is for people
		}
		if !e.wakes(inst, m) {
			continue // not named in a room, or not the work log's worker: it waits in the inbox
		}
		if e.holdForTriage(inst, m) {
			continue // quiet, or still being triaged: it waits in the inbox
		}
		out = append(out, m)
	}
	return out
}

// wakes reports whether m's conversation's wake rule wakes inst
// (conversations.adoc#wake). In a dm or a group, every
// session member wakes. In a room, only the sessions m mentions, or calls
// in, and those that joined with wake: all; in a work log, only the current
// worker, or a session m calls in. A message in no conversation Jam knows
// (a legacy squawk) wakes as before.
func (e *Engine) wakes(inst jam.Instance, m intercom.Squawk) bool {
	if e.convs == nil || m.Channel == "" {
		return true
	}
	ch, ok := e.convs.GetChannel(m.Channel)
	if !ok {
		return true
	}
	self := ident.ID(inst.ActorID)
	if invitee, ok := jam.CallInInvitee(m.ID); ok && invitee == self {
		return true
	}
	switch ch.Kind {
	case jam.SourceRoom:
		if slices.Contains(intercom.Mentions(m), self) {
			return true
		}
		return slices.ContainsFunc(e.convs.ChannelMembers(ch.ID), func(mem jam.ChannelMember) bool {
			return mem.ParticipantID == self && !mem.Left && mem.Wake == jam.WakeAll
		})
	case jam.SourceWork:
		return ch.Worker == self
	}
	return true
}

// verdict is a cached loopTripped decision and the Resume it was made under.
type verdict struct {
	tripped bool
	resumed time.Time
}

// loopTripped reports whether m (a session's post) is past its channel's
// agent-to-agent limit.
func (e *Engine) loopTripped(m intercom.Squawk) bool {
	if m.Channel == "" {
		return false
	}
	resumed := e.resumedAt(m.Channel)
	e.trippedMu.Lock()
	v, known := e.tripped[m.Seq]
	e.trippedMu.Unlock()
	if known && v.resumed.Equal(resumed) {
		return v.tripped
	}
	v = verdict{tripped: e.limitReached(m.Channel, m.Seq, m.At, resumed), resumed: resumed}
	e.trippedMu.Lock()
	if e.tripped == nil || len(e.tripped) >= trippedCacheMax {
		e.tripped = map[int64]verdict{}
	}
	e.tripped[m.Seq] = v
	e.trippedMu.Unlock()
	return v.tripped
}

// trippedCacheMax bounds the limit's verdict cache.
const trippedCacheMax = 10000

// limitReached reports whether a session message at time at, before seq
// (0: after the tail), is past ch's limit: the limit's count of messages
// before it are all session-authored, all after the last Resume, and all
// within the window of at.
func (e *Engine) limitReached(ch ident.ID, beforeSeq int64, at, resumed time.Time) bool {
	prior := e.counted(ch, beforeSeq, e.limit.Count)
	if len(prior) < e.limit.Count {
		return false
	}
	for _, w := range prior {
		if !isSession(w.From) || !w.At.After(resumed) || at.Sub(w.At) > e.limit.Window {
			return false
		}
	}
	return true
}

// counted is up to n of ch's messages before seq (0: after the tail), newest
// first, that count toward the limit: an assistant's reply doesn't.
func (e *Engine) counted(ch ident.ID, beforeSeq int64, n int) []intercom.Squawk {
	var out []intercom.Squawk
	for len(out) < n {
		page := e.history.ChannelBefore(ch, beforeSeq, n)
		for _, w := range slices.Backward(page) {
			if len(out) < n && intercom.By(w) != intercom.ByAssistant {
				out = append(out, w)
			}
		}
		if len(page) < n || page[0].Seq <= 0 {
			break
		}
		beforeSeq = page[0].Seq
	}
	return out
}

// resumedAt is ch's last Resume (zero: none).
func (e *Engine) resumedAt(ch ident.ID) time.Time {
	if e.resumes == nil {
		return time.Time{}
	}
	c, _ := e.resumes.GetChannel(ch)
	return c.ResumedAt
}

// Tripped reports whether the agent-to-agent limit is tripped in ch now: a
// session message posted there would wake no session. The session view
// offers Resume where it is.
func (e *Engine) Tripped(ch ident.ID) bool {
	if e.history == nil {
		return false
	}
	return e.limitReached(ch, 0, e.now(), e.resumedAt(ch))
}

// Resume lifts the agent-to-agent limit in ch: messages from before now
// never count toward the next trip. It kicks a tick, so a delivery the limit
// held wakes its session.
func (e *Engine) Resume(ch ident.ID) error {
	if e.resumes == nil {
		return errors.New("wakeon: no conversation store to record a Resume in")
	}
	if err := e.resumes.SetChannelResumed(ch, e.now()); err != nil {
		return err
	}
	e.Kick()
	return nil
}

// Reply-to-act command words (see command).
const (
	cmdKeep    = "keep"
	cmdRelease = "release"
)

// command acts on a Waiting personal session's owner's "keep"/"release" reply
// to one of its nags, and reports whether it handled the replies (the caller
// then skips the wake and the rest of the tick for this instance).
//
// A reply is a command only when all hold: it replies to one of THIS session's
// nags (jam.IsNagReply), it is from the owner — the sender Jam compares is
// the user signed in to the Jam app, and the dm has only the owner and the
// session — and its trimmed, lowercased body (trailing
// "." / "!" ignored) is exactly "keep" or "release". Anything else is an
// ordinary reply; a command-shaped reply from anyone but the owner is logged at
// warn and treated as ordinary. Everything fails toward waking, never teardown.
//
// Precedence across the pending replies: any "release" releases (teardown, then
// a best-effort confirmation; a failed teardown is logged and retried next tick
// because the reply is still past the baseline). Otherwise any ordinary reply
// wakes as usual (a "keep" beside it is just text the agent reads). Otherwise —
// only "keep"s — the wait baseline moves past them and the idle ladder restarts
// (KeepWaiting) before a best-effort confirmation, so a keep acts once; the
// session is not woken, and an Idled one stays paused.
func (e *Engine) command(ctx context.Context, inst jam.Instance, rs []intercom.Squawk) bool {
	if e.nags == nil || (inst.OwnerID == "" && inst.Owner == "") {
		return false // ladder off: there are no nags to answer
	}
	// The owner: their user id, or — for a reply from before the cutover —
	// the legacy log's human:<name>.
	isOwner := func(from ident.ID) bool {
		return (inst.OwnerID != "" && from == inst.OwnerID) || (inst.Owner != "" && from == ident.ID("human:"+inst.Owner))
	}
	var release, other bool
	var lastKeep int64
	for _, m := range rs {
		word := commandWord(m.Body)
		if word == "" || !jam.IsNagReply(m.ReplyTo, inst.ActorID) {
			other = true
			continue
		}
		if !isOwner(m.From) {
			e.log.Warn("wakeon: ignoring a nag command from someone other than the owner", "actor", inst.ActorID, "command", word)
			other = true
			continue
		}
		if word == cmdRelease {
			release = true
		} else {
			lastKeep = max(lastKeep, m.Seq)
		}
	}
	switch {
	case release:
		e.log.Info("wakeon: owner released personal session", "actor", inst.ActorID, "owner", inst.Owner, "command", cmdRelease)
		if err := e.reap.Teardown(ctx, inst.ActorID); err != nil {
			e.log.Warn("wakeon: teardown (release) failed; retrying next tick", "actor", inst.ActorID, "error", err.Error())
			return true
		}
		if e.nagger != nil {
			if err := e.nagger.NotifyReleased(ctx, inst); err != nil {
				e.log.Warn("wakeon: release confirmation failed", "actor", inst.ActorID, "error", err.Error())
			}
		}
		return true
	case other:
		return false
	}
	// only keeps
	var idleAfter time.Duration
	if e.roles != nil {
		role, _ := e.roles.GetRole(inst.Project, inst.Role) // missing role → defaults
		idleAfter, _, _ = role.Allocation.PersonalIdle()
	} else {
		idleAfter, _, _ = jam.RoleAllocation{}.PersonalIdle()
	}
	e.log.Info("wakeon: owner kept personal session", "actor", inst.ActorID, "owner", inst.Owner, "command", cmdKeep)
	if err := e.nags.KeepWaiting(inst.ActorID, lastKeep, e.now()); err != nil {
		e.log.Warn("wakeon: keep failed; retrying next tick", "actor", inst.ActorID, "error", err.Error())
		return true
	}
	if e.nagger != nil {
		if err := e.nagger.NotifyKept(ctx, inst, idleAfter); err != nil {
			e.log.Warn("wakeon: keep confirmation failed", "actor", inst.ActorID, "error", err.Error())
		}
	}
	return true
}

// commandWord returns cmdKeep or cmdRelease when body is exactly that word
// (case-insensitive, surrounding whitespace and trailing "."/"!" ignored), else "".
func commandWord(body string) string {
	w := strings.ToLower(strings.TrimSpace(strings.TrimRight(strings.TrimSpace(body), ".! ")))
	if w == cmdKeep || w == cmdRelease {
		return w
	}
	return ""
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

// isSession reports whether a participant is a session: a ses_ id, or a
// grandfathered one (the only participant ids that aren't registry ids). A
// legacy squawk's "kind:ref" author is not one.
func isSession(id ident.ID) bool {
	if strings.Contains(string(id), ":") {
		return false
	}
	_, err := ident.Parse(string(id))
	return err != nil || id.Kind() == ident.Session
}
