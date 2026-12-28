package dispatcher

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/allocator"
	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/signal"
)

// Units is a project's Requisitioner working from the units' state
// (the architecture book's requisitioner.md#the-flow-per-poll,
// as request COV-719 changes it): a pass reads only the UnitStore, and the
// tracker adapter only for the comments of a unit it raises. A claim and a
// raise failure are events on the unit, which the adapter pushes to the
// tracker.
//
// A project whose block names no tracker (UnitsConfig.Tracker "") is one
// cut over to work items of Jam's own (spec COV-1005): it raises the units
// in todo and the autonomous lane, and builds the brief from the unit's
// work log, not its issue's comments (requisitioner.md, "The brief").
type Units struct {
	units    jam.UnitStore
	comments Commenter
	raiser   Raiser
	registry Registry
	admitter Admitter
	requests jam.RequestReader // the project's requests (nil: no request holds a unit)
	signals  signal.Bus        // nil: the poll alone
	briefs   SpecBriefer       // adds the unit's specs to its brief (nil: none)
	logs     WorkLogs          // a unit's work log, for a native brief (nil: none)
	pages    Pages             // the book pages a unit names, for a native brief (nil: each by its id)
	log      *slog.Logger
	now      func() time.Time // the clock (a test's fake)
	settle   time.Duration    // how long a burst of unit signals gathers; 0: unitSignalSettle

	passMu sync.Mutex // held by each pass

	mu         sync.Mutex
	cfg        UnitsConfig
	lastPoll   time.Time // when the last pass started; zero before the first
	lastResult string    // "ok", or why the last pass failed
	held       bool      // its project's cutover holds it: a pass raises nothing
}

// Hold holds the Requisitioner (held) or releases it: while held, a pass
// claims and raises nothing; sessions already raised go on. Holding waits
// for a pass under way to end, so once it returns no new claim is made
// (work-cutover.md, the apply's step 1).
func (u *Units) Hold(held bool) {
	u.mu.Lock()
	u.held = held
	u.mu.Unlock()
	if held {
		u.passMu.Lock()
		u.passMu.Unlock() //nolint:staticcheck // waits out the pass under way
	}
}

// SpecBriefer answers the part of a ticket session's brief that holds the
// specs the unit builds ("" for none); satisfied by *jam.BookRequests.
type SpecBriefer interface {
	SpecBrief(ctx context.Context, u jam.UnitState) (string, error)
}

// SetBriefs has the Requisitioner add b's section to each brief it raises.
func (u *Units) SetBriefs(b SpecBriefer) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.briefs = b
}

// WorkLogs reads a unit's work log, for a native project's ticket session's
// brief.
type WorkLogs interface {
	// Recent is the last n entries of u's work log, oldest first (none
	// when it has no log).
	Recent(u jam.UnitState, n int) ([]LogEntry, error)
}

// LogEntry is one work log entry as a brief shows it.
type LogEntry struct {
	Author string // its author, as people name them
	At     time.Time
	Body   string
}

// SetLogs has the Requisitioner read a native unit's brief's work log
// entries through l.
func (u *Units) SetLogs(l WorkLogs) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.logs = l
}

// Pages reads the book pages a unit names, for a native project's ticket
// session's brief (satisfied by jam.BookPages).
type Pages interface {
	UnitPages(ctx context.Context, project string, ids []string) ([]jam.UnitPage, error)
}

// SetPages has the Requisitioner name a native unit's brief's pages by
// their titles, read through p.
func (u *Units) SetPages(p Pages) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.pages = p
}

// Commenter reads an issue's comments, for a ticket session's brief
// (satisfied by tracker.Adapter).
type Commenter interface {
	Comments(ctx context.Context, key string) ([]scheduler.Comment, error)
}

// UnitsConfig is a project's requisitioner block, as Units reads it.
type UnitsConfig struct {
	Role       string   // role raised coves get (must grant anthropic + git)
	Project    string   // the project, as a raise and the Allocator name it
	ProjectID  ident.ID // the project, as its units name it
	Connection string   // the block's tracker connection, as the units' refs name it ("" for none)
	// Tracker is the block's tracker kind: linear, github or gitlab; ""
	// for a block that names none, a project whose units are Jam's own.
	Tracker string
	// Scope is the block's tracker scope: the Linear team, the GitHub repo,
	// or the GitLab project's path.
	Scope        string
	PollInterval time.Duration // default 30s if <= 0
	// Interval, when set, is read before each wait instead of PollInterval;
	// a result <= 0 falls back to PollInterval.
	Interval func() time.Duration
}

// native reports whether the block names no tracker: the project's units
// are Jam's own.
func (c UnitsConfig) native() bool { return c.Tracker == "" }

// claimLostAfter is how old a claim with no live or recovering session
// must be before a pass releases it as lost (work-unit-stream.md#events).
const claimLostAfter = 5 * time.Minute

// unitSignalSettle is how long a burst of unit signals gathers into one pass.
const unitSignalSettle = 200 * time.Millisecond

// NewUnits returns a project's Requisitioner over units. reqs, when set,
// holds a unit whose parent unit's request isn't approved; signals, when
// set, carries the unit signals that make it pass at once.
func NewUnits(units jam.UnitStore, c Commenter, r Raiser, reg Registry, adm Admitter, reqs jam.RequestReader, signals signal.Bus, cfg UnitsConfig, log *slog.Logger) *Units {
	if log == nil {
		log = slog.New(slog.NewTextHandler(discard{}, nil))
	}
	return &Units{units: units, comments: c, raiser: r, registry: reg, admitter: adm, requests: reqs, signals: signals, log: log, now: time.Now, cfg: unitsDefaults(cfg)}
}

func unitsDefaults(cfg UnitsConfig) UnitsConfig {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = defaultPollInterval
	}
	return cfg
}

// Update has the Requisitioner use cfg from its next pass (a changed
// requisitioner block); a pass under way finishes with the old one.
func (u *Units) Update(cfg UnitsConfig) {
	u.mu.Lock()
	u.cfg = unitsDefaults(cfg)
	u.mu.Unlock()
}

// LastPoll is when the last pass started and its result: "ok", or why it
// failed. Zero and "" before the first.
func (u *Units) LastPoll() (time.Time, string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.lastPoll, u.lastResult
}

// Run makes passes until ctx is cancelled: one at once, one on each burst
// of unit signals naming its project, and one each interval after the last.
func (u *Units) Run(ctx context.Context) {
	var batches <-chan []signal.Signal
	if u.signals != nil {
		ch, cancel := u.signals.Subscribe(signal.Filter{Sources: []signal.Source{signal.SourceUnit}})
		batches = signal.Coalesce(ch, cmp.Or(u.settle, unitSignalSettle))
		drain := batches
		defer func() {
			cancel()
			for range drain { // Coalesce closes it once ch closes
			}
		}()
	}
	for {
		u.Pass(ctx)
		t := time.NewTimer(u.interval())
	wait:
		for {
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
				break wait
			case b, ok := <-batches:
				if !ok {
					batches = nil
					continue
				}
				if slices.ContainsFunc(b, u.names) {
					t.Stop()
					break wait
				}
			}
		}
	}
}

// names reports whether s is a unit signal for the Requisitioner's project.
func (u *Units) names(s signal.Signal) bool {
	if s.Unit == nil {
		return false
	}
	if s.Unit.Truncated {
		return true // the project may be among those cut
	}
	u.mu.Lock()
	project := string(u.cfg.ProjectID)
	u.mu.Unlock()
	return slices.Contains(s.Unit.Projects, project)
}

func (u *Units) interval() time.Duration {
	u.mu.Lock()
	cfg := u.cfg
	u.mu.Unlock()
	if cfg.Interval != nil {
		if v := cfg.Interval(); v > 0 {
			return v
		}
	}
	return cfg.PollInterval
}

// unitsPass is one pass: the config it started with, and the specs it
// has read (nil without requests).
type unitsPass struct {
	*Units
	cfg   UnitsConfig
	specs *jam.SpecCache
}

// Pass makes one pass now: sweep → list ready → gate → dedup → cap → claim
// → raise.
func (u *Units) Pass(ctx context.Context) {
	u.passMu.Lock()
	defer u.passMu.Unlock()
	u.mu.Lock()
	if u.held {
		u.lastResult = "held: its project's cutover is under way"
		u.mu.Unlock()
		return
	}
	u.lastPoll = u.now()
	p := unitsPass{Units: u, cfg: u.cfg}
	if u.requests != nil {
		p.specs = jam.NewSpecCache(u.requests)
	}
	u.mu.Unlock()
	p.run(ctx)
}

func (u *Units) result(r string) {
	u.mu.Lock()
	u.lastResult = r
	u.mu.Unlock()
}

func (p unitsPass) run(ctx context.Context) {
	p.result("ok")
	live := p.liveSessions()
	p.sweep(ctx, live)
	busy := p.busyUnits(live)
	for _, unit := range p.ready(ctx) {
		if !p.cfg.native() && !unit.Dispatch {
			continue // not tagged for dispatch — never claimed, counted, or raised
		}
		if unit.Claim != nil || busy[unit.ID] {
			continue // claimed, or a session is already on it (dedup)
		}
		if ctx.Err() != nil {
			return // stopped: it claims nothing more
		}
		// From the grant on, the unit is raised or released even if the
		// Requisitioner is stopped meanwhile.
		ctx := context.WithoutCancel(ctx)
		// Each dispatch starts a new session (a re-dispatch is a new one too).
		session := ident.New(ident.Session)
		granted, err := p.admitter.Grant(ctx, allocator.Request{
			Project: p.cfg.Project, Role: p.cfg.Role, ReservationID: string(session), Kind: allocator.SessionEphemeral,
		})
		if err != nil {
			p.log.Warn("requisitioner: grant failed", "actor", session, "err", err.Error())
			p.result("grant failed: " + err.Error())
			return // store trouble — back off this pass
		}
		if !granted {
			p.log.Info("requisitioner: at capacity, deferring", "project", p.cfg.Project, "role", p.cfg.Role)
			return // backpressure — the rest wait for a slot
		}
		// slot reserved — any failure from here must release it (compensation)
		if !p.raise(ctx, unit, session) {
			p.release(ctx, session)
		}
	}
}

// ready lists the project's ready units whose blockers are all satisfied,
// that aren't held, and that no draft or proposed spec holds, in priority
// order: urgent to low, then none, the oldest first within a priority. A
// tracker project's ready units are those in ready on the block's
// connection and in its scope; a native project's, those in todo and the
// autonomous lane.
func (p unitsPass) ready(ctx context.Context) []jam.UnitState {
	no := false
	f := jam.UnitFilter{
		Project: p.cfg.ProjectID, Connection: p.cfg.Connection, Statuses: []jam.UnitStatus{jam.UnitReady},
		Reference: &no, Gone: &no,
	}
	if p.cfg.native() {
		lane := jam.LaneAutonomous
		f.Connection, f.Statuses, f.Lane = "", []jam.UnitStatus{jam.UnitTodo}, &lane
	}
	units := p.units.List(f)
	units = slices.DeleteFunc(units, func(s jam.UnitState) bool {
		return s.Held || !p.cfg.native() && !p.inScope(s.Ref.Key) || !p.unblocked(s) || !p.approved(ctx, s)
	})
	slices.SortStableFunc(units, func(a, b jam.UnitState) int {
		return cmp.Or(cmp.Compare(priorityRank(a.Priority), priorityRank(b.Priority)), a.Created.Compare(b.Created))
	})
	return units
}

// priorityRank orders priorities: 1 (urgent) to 4 (low), then 0 (none).
func priorityRank(p int) int {
	if p <= 0 {
		return 5
	}
	return p
}

// inScope reports whether key is an issue in the block's tracker scope: a
// Linear key's team, or a GitHub or GitLab key's path, is the scope.
func (p unitsPass) inScope(key string) bool {
	sep := "#"
	if p.cfg.Tracker == "linear" {
		sep = "-"
	}
	i := strings.LastIndex(key, sep)
	return i > 0 && strings.EqualFold(key[:i], p.cfg.Scope)
}

// unblocked reports whether every blocker of s is satisfied: done, or
// canceled on GitHub and GitLab, where any closed issue satisfies; in a
// native project, only done.
func (p unitsPass) unblocked(s jam.UnitState) bool {
	for _, id := range s.Blockers {
		b, ok := p.units.Unit(id)
		if !ok || !jam.BlockerSatisfied(b, !p.cfg.native() && p.cfg.Tracker != "linear") {
			return false
		}
	}
	return true
}

// approved reports whether no spec holds s: neither its own spec nor that
// of any unit over it is draft or proposed (specs.md, "The approval gate").
// A spec that can't be read holds s until a later pass.
func (p unitsPass) approved(ctx context.Context, s jam.UnitState) bool {
	if p.specs == nil {
		return true
	}
	_, held, err := jam.HoldingSpec(ctx, p.units, p.specs, s)
	if err != nil {
		p.log.Warn("requisitioner: reading a unit's spec failed; holding it", "unit", s.Key(), "err", err.Error())
		return false
	}
	return !held
}

// liveSessions are the sessions with a live or recovering Instance: any
// not yet gone.
func (p unitsPass) liveSessions() map[ident.ID]jam.Instance {
	live := map[ident.ID]jam.Instance{}
	for _, inst := range p.registry.ListInstances() {
		if inst.Phase != jam.PhaseGone {
			live[ident.ID(inst.ActorID)] = inst
		}
	}
	return live
}

// busyUnits are the units a live or recovering session is on: by its
// UnitID, or, for a session without one (raised before units, or by hand),
// by the unit its key names: on the block's connection, or, in a native
// project, by the unit's key.
func (p unitsPass) busyUnits(live map[ident.ID]jam.Instance) map[ident.ID]bool {
	busy := map[ident.ID]bool{}
	for _, inst := range live {
		switch {
		case inst.UnitID != "":
			busy[inst.UnitID] = true
		case inst.Unit != "" && p.cfg.native():
			if s, ok := p.units.UnitByKey(inst.Unit); ok {
				busy[s.ID] = true
			}
		case inst.Unit != "":
			if s, ok := p.units.UnitByRef(p.cfg.Connection, inst.Unit); ok {
				busy[s.ID] = true
			}
		}
	}
	return busy
}

// sweep releases the project's lost claims (older than claimLostAfter, their
// session with no live or recovering Instance) and stops its lost workers.
func (p unitsPass) sweep(ctx context.Context, live map[ident.ID]jam.Instance) {
	now := p.now()
	for _, s := range p.units.List(jam.UnitFilter{Project: p.cfg.ProjectID, Busy: true}) {
		var evs []jam.UnitEvent
		if c := s.Claim; c != nil && now.Sub(c.At) > claimLostAfter {
			if _, ok := live[c.Session]; !ok {
				evs = append(evs, jam.NewUnitEvent(jam.UnitSourceJam, now, jam.ClaimReleasedData{Session: c.Session, Reason: jam.ReleaseLost}))
			}
		}
		if w, ok := s.CurrentWorker(); ok {
			if _, ok := live[w.Session]; !ok {
				evs = append(evs, jam.NewUnitEvent(jam.UnitSourceJam, now, jam.WorkerStoppedData{Session: w.Session, Reason: jam.ReleaseLost}))
			}
		}
		if len(evs) == 0 {
			continue
		}
		if _, err := p.units.Append(ctx, s.ID, evs...); err != nil {
			p.log.Warn("requisitioner: releasing a lost session failed", "unit", s.ID, "err", err.Error())
			continue
		}
		p.log.Info("requisitioner: released a lost session", "unit", s.ID, "events", len(evs))
	}
}

// raise claims unit for session, while its stream is where the list read
// it, then raises the session. It reports whether the session was raised;
// on a raise failure it appends raise.failed.
func (p unitsPass) raise(ctx context.Context, unit jam.UnitState, session ident.ID) bool {
	key := p.key(unit)
	claim := jam.NewUnitEvent(jam.UnitSourceJam, p.now(), jam.UnitClaimedData{Session: session, Role: p.cfg.Role})
	if _, err := p.units.AppendAt(ctx, unit.ID, unit.Seq, claim); err != nil {
		if errors.Is(err, jam.ErrUnitMoved) {
			p.log.Info("requisitioner: unit changed since the list; skipped", "issue", key)
		} else {
			p.log.Warn("requisitioner: claim failed", "issue", key, "error", err.Error())
		}
		return false
	}
	err := p.raiseClaimed(ctx, unit, session)
	if err == nil {
		p.log.Info("requisitioner: raised cove", "issue", key, "actor", session)
		return true
	}
	p.log.Warn("requisitioner: raise failed", "issue", key, "error", err.Error())
	failed := jam.NewUnitEvent(jam.UnitSourceJam, p.now(), jam.RaiseFailedData{Session: session, Role: p.cfg.Role, Error: err.Error()})
	if _, err := p.units.Append(ctx, unit.ID, failed); err != nil {
		p.log.Warn("requisitioner: recording the raise failure failed", "issue", key, "error", err.Error())
	}
	return false
}

// key is unit's ticket key: its issue's on a tracker project, else its own.
func (p unitsPass) key(unit jam.UnitState) string {
	if !p.cfg.native() && unit.Ref != nil {
		return unit.Ref.Key
	}
	return unit.Key()
}

// raiseClaimed builds the brief for unit and raises session on it.
func (p unitsPass) raiseClaimed(ctx context.Context, unit jam.UnitState, session ident.ID) error {
	key := p.key(unit)
	p.mu.Lock()
	briefs, logs := p.briefs, p.logs
	p.mu.Unlock()
	var prompt string
	if p.cfg.native() {
		prompt = p.nativeBrief(ctx, unit, logs) + "\n\n"
	} else {
		comments, err := p.comments.Comments(ctx, key)
		if err != nil {
			return fmt.Errorf("comments: %w", err)
		}
		iss := scheduler.Issue{ID: unit.Ref.Issue, Identifier: key, Title: unit.Title, URL: unit.URL, Description: unit.Body, Class: unit.Class, DispatchLabeled: true}
		prompt = scheduler.AssembleBrief(iss, comments) + "\n\n"
	}
	if briefs != nil {
		if sec, err := briefs.SpecBrief(ctx, unit); err != nil {
			p.log.Warn("requisitioner: the spec brief failed; left out", "issue", key, "error", err.Error())
		} else if sec != "" {
			prompt += sec + "\n\n"
		}
	}
	prompt += fmt.Sprintf(logHistory, key) + "\n\n" + turnEndProtocol
	_, _, _, err := p.raiser.Raise(ctx, jam.RaiseSpec{
		ActorID: string(session), Role: p.cfg.Role, Project: p.cfg.Project, Unit: key, UnitID: unit.ID,
		UnitTitle: unit.Title, UnitURL: unit.URL, Mission: unit.Title, Prompt: prompt,
	})
	return err
}

// release compensates a reserved-but-not-raised slot (best-effort).
func (p unitsPass) release(ctx context.Context, session ident.ID) {
	if err := p.admitter.RecordRelease(ctx, p.cfg.Project, p.cfg.Role, string(session)); err != nil {
		p.log.Warn("requisitioner: compensating release failed", "actor", session, "err", err.Error())
	}
}
