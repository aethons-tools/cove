// Package dispatcher is the Requisitioner (Jam's resident intake; the package
// keeps its pre-rename name): an always-on poll loop that
// turns ready tracker tickets into managed-cove raises, admitting each raise
// through the Allocator (Jam's capacity authority) rather than counting
// instances against a cap itself. It lives outside internal/jam core (it
// imports the tracker + kit + supervisor) and is wired from cmd/jam.
package dispatcher

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/allocator"
	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// Raiser is the supervisor's raise entrypoint (satisfied by *jam.Supervisor).
type Raiser interface {
	Raise(ctx context.Context, spec jam.RaiseSpec) (jam.Instance, string, string, error)
}

// Registry reads the durable Instance registry (satisfied by jam.Store).
type Registry interface {
	GetInstance(actorID string) (jam.Instance, bool)
	ListInstances() []jam.Instance
}

// Tracker is the subset of tracker.Tracker the Requisitioner needs (satisfied by *linear.Client and *githubissues.Client).
type Tracker interface {
	ListReady(ctx context.Context) ([]scheduler.Issue, error)
	Comments(ctx context.Context, issueID string) ([]scheduler.Comment, error)
	Transition(ctx context.Context, issueID string, role scheduler.Role) error
	PostComment(ctx context.Context, issueID, body string) error
}

// Admitter is Jam's capacity authority: the Requisitioner no longer counts
// instances against a cap itself. Satisfied by *allocator.Allocator.
type Admitter interface {
	// Grant atomically admits and reserves a slot for req's (project, role) — the
	// OCC admission gate. The Requisitioner always asks for an ephemeral session. It
	// returns true when a slot was reserved (the caller must then compensate with
	// RecordRelease on any later failure), false when at capacity, and an error on
	// store trouble.
	Grant(ctx context.Context, req allocator.Request) (bool, error)
	// RecordRelease frees a slot Grant reserved (compensation for a post-grant
	// failure); a failure is logged, never fatal.
	RecordRelease(ctx context.Context, project, role, reservationID string) error
}

// Config is the Requisitioner's behavior configuration.
type Config struct {
	Role         string        // role raised coves get (must grant anthropic + git)
	Project      string        // optional
	PollInterval time.Duration // default 30s if <= 0
	// Interval, when set, is read before each wait instead of PollInterval:
	// the poll interval in use now (the backstop while the tracker's webhooks
	// are healthy). A result <= 0 falls back to PollInterval.
	Interval func() time.Duration
}

const defaultPollInterval = 30 * time.Second

// turnEndProtocol tells a ticket studio how it finishes (see
// metafore/books/architecture/usage/jam/turn-end.md#reporting-a-ticket): it owns its branch and PR
// through merge, reports the ticket's state with `report`, and ends with
// `end` only once its work has landed; when stuck it waits for people rather
// than exiting. The cove's agent wrapper reads no result file.
const turnEndProtocol = `---
Your task is described above. Do the work in this repository: make the changes and run the project's tests.
You own this ticket through merge:
- Work on a branch, push it, and open a pull request yourself (gh pr create).
- Use the intercom ` + "`report`" + ` tool to keep the ticket's state current: in-review with the PR link once it is up, needs-input with your question when you are blocked on a person, blocked if you cannot proceed, done once it has merged.
- While the PR is open, set an alarm (` + "`alarm_set`" + `) whose gate checks the PR (new review comments, failing CI, branch behind main, merged) so you are woken only when there is something to do; address review comments and keep the branch mergeable.
- Call ` + "`end`" + ` only once your work has landed (merged, reported done). Never end with work that is not pushed.
If you need a person, ` + "`call_in`" + ` them into your channel (or ` + "`send`" + ` to them) and end your turn: their reply wakes you. If you are stuck, report needs-input or blocked and wait; escalation brings people to you.`

// logHistory tells a ticket session its unit's work log holds the ticket's
// history — an earlier session's reports, people's replies — and how to read
// it (metafore/books/architecture/usage/jam/work-log-history.md). %s is the unit key.
const logHistory = "If this ticket was worked before, its log `work:%[1]s` holds that history (earlier sessions' reports, people's replies): read it from the start with the intercom `read` tool and `channel: work:%[1]s`."

type Dispatcher struct {
	raiser   Raiser
	registry Registry
	admitter Admitter
	log      *slog.Logger
	kick     chan struct{}    // a pending Kick (buffered 1: kicks coalesce)
	now      func() time.Time // the clock (a test's fake)

	mu         sync.Mutex
	tracker    Tracker
	cfg        Config
	lastPoll   time.Time // when the last poll started; zero before the first
	lastResult string    // "ok", or why the last poll failed
}

func New(t Tracker, r Raiser, reg Registry, adm Admitter, cfg Config, log *slog.Logger) *Dispatcher {
	if log == nil {
		log = slog.New(slog.NewTextHandler(discard{}, nil))
	}
	return &Dispatcher{tracker: t, raiser: r, registry: reg, admitter: adm, cfg: withDefaults(cfg), log: log, kick: make(chan struct{}, 1), now: time.Now}
}

func withDefaults(cfg Config) Config {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = defaultPollInterval
	}
	return cfg
}

// Update has the Requisitioner poll t with cfg from its next poll (a
// changed requisitioner block); a poll under way finishes with the old ones.
func (d *Dispatcher) Update(t Tracker, cfg Config) {
	d.mu.Lock()
	d.tracker, d.cfg = t, withDefaults(cfg)
	d.mu.Unlock()
}

// LastPoll is when the last poll started and its result: "ok", or why it
// failed. Zero and "" before the first.
func (d *Dispatcher) LastPoll() (time.Time, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lastPoll, d.lastResult
}

// Poll runs one poll now, as Run does each interval.
func (d *Dispatcher) Poll(ctx context.Context) { d.tick(ctx) }

// pass is one poll: the tracker and config it started with.
type pass struct {
	*Dispatcher
	t   Tracker
	cfg Config
}

// begin starts a poll: it records its start and snapshots the tracker and
// config an Update may replace meanwhile.
func (d *Dispatcher) begin() pass {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastPoll = d.now()
	return pass{Dispatcher: d, t: d.tracker, cfg: d.cfg}
}

// result records the result of the poll under way.
func (d *Dispatcher) result(r string) {
	d.mu.Lock()
	d.lastResult = r
	d.mu.Unlock()
}

// Run polls until ctx is cancelled: an immediate tick, then one each
// interval (see Config.Interval) after the last, and one at once on a Kick.
func (d *Dispatcher) Run(ctx context.Context) {
	for {
		d.tick(ctx)
		t := time.NewTimer(d.interval())
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		case <-d.kick:
			t.Stop()
		}
	}
}

// Kick asks Run to poll now (a webhook nudge); kicks while a poll is pending
// coalesce into one. It never blocks.
func (d *Dispatcher) Kick() {
	select {
	case d.kick <- struct{}{}:
	default:
	}
}

// interval is the wait before the next poll.
func (d *Dispatcher) interval() time.Duration {
	d.mu.Lock()
	cfg := d.cfg
	d.mu.Unlock()
	if cfg.Interval != nil {
		if v := cfg.Interval(); v > 0 {
			return v
		}
	}
	return cfg.PollInterval
}

// tick runs one poll pass: list ready → dedup → grant → claim → prompt → raise.
// The grant reserves the slot atomically (OCC admission) before the raise, so
// admission cannot overshoot the budget under concurrency; any failure after a
// successful grant compensates by releasing the reserved slot.
//
// Known gap (Slice 5): a crash between a successful grant and the raise leaks the
// reserved slot (no compensation runs). A reconcile sweep that releases granted
// reservations with no live instance closes it; the cap stays ≤ budget meanwhile.
func (d *Dispatcher) tick(ctx context.Context) {
	d.begin().run(ctx)
}

func (d pass) run(ctx context.Context) {
	issues, err := d.t.ListReady(ctx)
	if err != nil {
		d.log.Warn("requisitioner: list ready failed", "project", d.cfg.Project, "error", err.Error())
		d.result("list ready failed: " + err.Error())
		return
	}
	d.result("ok")
	for _, iss := range issues {
		if !iss.DispatchLabeled {
			continue // not tagged for dispatch — never claimed, counted, or raised
		}
		if d.working(iss.Identifier) {
			continue // a session is already on this ticket (dedup)
		}
		if ctx.Err() != nil {
			return // stopped: it claims nothing more
		}
		// From the grant on, the ticket is raised or released even if the
		// Requisitioner is stopped meanwhile: never left In Progress with no
		// session.
		ctx := context.WithoutCancel(ctx)
		// Each dispatch starts a new session (a re-dispatch is a new one too).
		actorID := string(ident.New(ident.Session))
		granted, err := d.admitter.Grant(ctx, allocator.Request{
			Project: d.cfg.Project, Role: d.cfg.Role, ReservationID: actorID, Kind: allocator.SessionEphemeral,
		})
		if err != nil {
			d.log.Warn("requisitioner: grant failed", "actor", actorID, "err", err.Error())
			d.result("grant failed: " + err.Error())
			break // store trouble — back off this tick
		}
		if !granted {
			d.log.Info("requisitioner: at capacity, deferring", "project", d.cfg.Project, "role", d.cfg.Role)
			break // backpressure — wait for a slot next tick
		}
		// slot reserved — any failure from here must release it (compensation)
		if err := d.t.Transition(ctx, iss.ID, scheduler.RoleInProgress); err != nil {
			d.log.Warn("requisitioner: claim failed", "issue", iss.Identifier, "error", err.Error())
			d.release(ctx, actorID)
			continue
		}
		prompt, err := d.buildPrompt(ctx, iss)
		if err != nil {
			d.log.Warn("requisitioner: build prompt failed", "issue", iss.Identifier, "error", err.Error())
			d.needsInput(ctx, iss)
			d.release(ctx, actorID)
			continue
		}
		if _, _, _, err := d.raiser.Raise(ctx, jam.RaiseSpec{
			ActorID: actorID, Role: d.cfg.Role, Project: d.cfg.Project, Unit: iss.Identifier, UnitTitle: iss.Title, UnitURL: iss.URL, Mission: iss.Title, Prompt: prompt,
		}); err != nil {
			d.log.Warn("requisitioner: raise failed", "issue", iss.Identifier, "error", err.Error())
			d.commentRaiseFailed(ctx, iss, err)
			d.needsInput(ctx, iss)
			d.release(ctx, actorID)
			continue
		}
		d.log.Info("requisitioner: raised cove", "issue", iss.Identifier, "actor", actorID)
	}
}

// working reports whether a session is live on the ticket unit: a raised,
// not yet gone instance whose Unit is it.
func (d *Dispatcher) working(unit string) bool {
	for _, inst := range d.registry.ListInstances() {
		if inst.Unit == unit && inst.Phase != jam.PhaseGone {
			return true
		}
	}
	return false
}

// release compensates a reserved-but-not-raised slot (best-effort; the teardown
// path releases normally-completed sessions). It is a no-op in file-store mode,
// where Grant reserved nothing.
func (d pass) release(ctx context.Context, actorID string) {
	if err := d.admitter.RecordRelease(ctx, d.cfg.Project, d.cfg.Role, actorID); err != nil {
		d.log.Warn("requisitioner: compensating release failed", "actor", actorID, "err", err.Error())
	}
}

func (d pass) buildPrompt(ctx context.Context, iss scheduler.Issue) (string, error) {
	comments, err := d.t.Comments(ctx, iss.ID)
	if err != nil {
		return "", fmt.Errorf("comments: %w", err)
	}
	return scheduler.AssembleBrief(iss, comments) + "\n\n" + fmt.Sprintf(logHistory, iss.Identifier) + "\n\n" + turnEndProtocol, nil
}

// commentRaiseFailed tells the ticket why it stopped: the raise error and
// the requisitioner (project, role) that tried. A failed post is logged,
// never fatal.
func (d pass) commentRaiseFailed(ctx context.Context, iss scheduler.Issue, raiseErr error) {
	body := fmt.Sprintf("Jam's requisitioner (project `%s`, role `%s`) could not raise a session for this ticket, so it moved it to Needs Input:\n\n```\n%s\n```\n\nFix the cause, then move the ticket back to ready.",
		d.cfg.Project, d.cfg.Role, raiseErr.Error())
	if err := d.t.PostComment(ctx, iss.ID, body); err != nil {
		d.log.Warn("requisitioner: raise-failure comment failed", "issue", iss.Identifier, "error", err.Error())
	}
}

func (d pass) needsInput(ctx context.Context, iss scheduler.Issue) {
	if err := d.t.Transition(ctx, iss.ID, scheduler.RoleNeedsInput); err != nil {
		d.log.Warn("requisitioner: move to needs-input failed", "issue", iss.Identifier, "error", err.Error())
	}
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
