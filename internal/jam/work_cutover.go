package jam

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
)

// A project's cutover from its issue tracker to Jam's own units
// (work-cutover.md): the config plan's cutover action, and the steps an
// apply runs, through the serve's CutoverRunner, before it writes the
// project's new block.

// ConfigCutover is the plan action of a project that sets work.key-prefix
// and drops its tracker: an update that runs the cutover first.
const ConfigCutover = "cutover"

// CutoverTimeout bounds one project's cutover steps on an apply: the
// outbox's drain (at most 10 minutes), the last resync and the comments.
const CutoverTimeout = 30 * time.Minute

// CutoverPlan is one project's cutover as the plan found it.
type CutoverPlan struct {
	Project ident.ID `json:"project"`
	Name    string   `json:"name"`
	// Block is the tracker block the project leaves, as Jam holds it.
	Block     ProjectRequisitioner `json:"block"`
	KeyPrefix string               `json:"key_prefix"`
	Units     int                  `json:"units"` // the project's units of the tracker, when planned
	Open      int                  `json:"open"`  // those neither done nor canceled
}

// Tracker names the tracker the project leaves: "linear COV".
func (c CutoverPlan) Tracker() string {
	return c.Block.TrackerKind() + " " + c.Block.TrackerScope()
}

// Summary is the plan line's note: "linear COV: 812 units, 64 open".
func (c CutoverPlan) Summary() string {
	return fmt.Sprintf("%s: %d units, %d open", c.Tracker(), c.Units, c.Open)
}

// CutoverReport is what one project's cutover did, for the Config page and
// the log (`work: cutover`).
type CutoverReport struct {
	Project  string `json:"project"`
	Tracker  string `json:"tracker"`
	Units    int    `json:"units"`    // the units it appended unit.cutover to
	Comments int    `json:"comments"` // the comments it copied to work logs
	// Dropped are the outbox rows still pending (or held) when the drain
	// ended, which the cutover dropped: each its unit's key and the change.
	Dropped []string `json:"dropped,omitempty"`
}

// CutoverRunner runs a project's cutover steps for an apply: the serve's
// requisitioners, tracker adapters and relays.
type CutoverRunner interface {
	// Cutover runs steps 1 to 5 (work-cutover.md, "What Jam does on
	// apply"): it holds the project's dispatch, drains its outbox, runs the
	// last resync, copies the undelivered comments and appends unit.cutover
	// to its units. A step that fails ends it with its error; each step is
	// safe to run again.
	Cutover(ctx context.Context, c CutoverPlan) (CutoverReport, error)
	// CutoverDone ends project's cutover once the apply has written the
	// project's new block (applied), or failed: it releases the held
	// dispatch, and on applied the project's comment relay and tracker
	// adapter stop (step 6) as its Requisitioner takes the new block.
	CutoverDone(project ident.ID, applied bool)
}

// TrackerScope is the block's tracker scope: the Linear team, the GitHub
// repo, or the GitLab project's path ("" for none).
func (r ProjectRequisitioner) TrackerScope() string {
	switch {
	case r.GitHub != nil:
		return r.GitHub.Repo
	case r.GitLab != nil:
		return r.GitLab.Project
	case r.Linear != nil:
		return r.Linear.Team
	}
	return ""
}

// ownsUnits reports whether p's units are Jam's own: it has a
// work.key-prefix and no block that names a tracker.
func ownsUnits(p Project) bool {
	return p.Work.KeyPrefix != "" && !namesTracker(p)
}

// namesTracker reports whether p has a requisitioner block that names a
// tracker.
func namesTracker(p Project) bool {
	return p.Requisitioner != nil && p.Requisitioner.NamesTracker()
}

// ProjectUnitCounts are a project's units as its cutover is decided on
// them.
type ProjectUnitCounts struct {
	Tracked int // units an issue backs
	Open    int // of those, the ones neither done nor canceled
	Own     int // units of Jam's own (cut over, or made in Jam)
}

// CountProjectUnits counts project's units in units (nil: none).
func CountProjectUnits(units UnitStore, project ident.ID) ProjectUnitCounts {
	var c ProjectUnitCounts
	if units == nil {
		return c
	}
	for _, u := range units.List(UnitFilter{Project: project}) {
		switch {
		case u.Own():
			c.Own++
		case u.Ref != nil:
			c.Tracked++
			if u.Status != UnitDone && u.Status != UnitCanceled {
				c.Open++
			}
		}
	}
	return c
}

// checkWorkChange decides a change of a project from was to now against
// its units, c (work-cutover.md): it is a cutover when was names a tracker
// and now has a key prefix and none (only a config apply runs one: byPlan;
// elsewhere it is refused). It refuses a change that would leave the
// project's units stranded: a tracker, or no key prefix, for a project
// whose units are Jam's own (a cutover is final), and a change to a key
// prefix with no tracker, from a was that names no tracker, while units a
// tracker backs remain: it would skip the cutover's steps.
func checkWorkChange(was, now Project, c ProjectUnitCounts, byPlan bool) (cutover bool, err error) {
	switch {
	case namesTracker(now) && !namesTracker(was) && (ownsUnits(was) || c.Own > 0):
		return false, errCutoverFinal(now.Name)
	case now.Work.KeyPrefix == "" && was.Work.KeyPrefix != "" && c.Own > 0:
		return false, fmt.Errorf("work.key-prefix: project %s's units are Jam's own (%s-<n>); it keeps its key prefix (work-cutover.md)", now.Name, was.Work.KeyPrefix)
	case !ownsUnits(now) || ownsUnits(was):
		return false, nil // the change doesn't make its units Jam's own
	case namesTracker(was) && byPlan:
		return true, nil
	case namesTracker(was):
		return false, errCutoverByPlan(now.Name)
	case c.Tracked > 0:
		return false, fmt.Errorf("project %s still has %d units its tracker backs: put its tracker's requisitioner block back, then set work.key-prefix and drop the tracker in one change, which cuts it over (work-cutover.md)", now.Name, c.Tracked)
	}
	return false, nil
}

// planCutovers decides each project update against its units
// (checkWorkChange): a cutover becomes the cutover action, with its units
// counted, refused when its last resync would fail (its connection's rate
// limit, or its last read; not checked when ready is false, the re-plan
// after the steps, which read the tracker themselves).
func (p *planner) planCutovers() {
	for i := range p.plan.Ops {
		op := &p.plan.Ops[i]
		if op.Kind != ConfigKindProject || op.Action != ConfigUpdate {
			continue
		}
		was, ok := p.before[op.Name]
		now := p.m.projects[op.Name]
		if !ok || was.Status == StatusRemoved || now.Status == StatusRemoved {
			continue
		}
		var counts ProjectUnitCounts
		if f := p.in.Env.ProjectUnits; f != nil {
			counts = f(was.ID)
		}
		cutover, err := checkWorkChange(was, now, counts, true)
		if err != nil {
			p.refuse("%s: %s", op.Path, err)
			continue
		}
		if !cutover {
			continue
		}
		c := CutoverPlan{Project: was.ID, Name: was.Name, Block: *copyRequisitioner(was.Requisitioner), KeyPrefix: now.Work.KeyPrefix,
			Units: counts.Tracked, Open: counts.Open}
		if f := p.in.Env.CutoverReady; f != nil {
			if err := f(c.Block.Connection); err != nil {
				p.refuse("%s: cutover: the last resync of %s would fail: %s", op.Path, c.Tracker(), err)
			}
		}
		op.Action, op.Summary = ConfigCutover, c.Summary()
		p.plan.Cutovers = append(p.plan.Cutovers, c)
	}
}

// CheckWorkWrite refuses a console write that changes project p to now
// (its block, or its work block) when the config plan would refuse it, or
// would make it a cutover, which only a config apply runs
// (checkWorkChange). units are the project's units (nil: none).
func CheckWorkWrite(p, now Project, units UnitStore) error {
	_, err := checkWorkChange(p, now, CountProjectUnits(units, p.ID), false)
	return err
}

// runCutovers runs plan's cutovers through r, in order, each under
// CutoverTimeout and not ended by ctx's deadline (the apply's fetch
// deadline, or a request's), and logs each report. It stops at the first
// that fails; done lists the projects whose steps ran, so the caller ends
// each (CutoverDone).
func runCutovers(ctx context.Context, r CutoverRunner, plan []CutoverPlan, log *slog.Logger) (reports []CutoverReport, done []ident.ID, err error) {
	for _, c := range plan {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), CutoverTimeout)
		rep, err := r.Cutover(cctx, c)
		cancel()
		done = append(done, c.Project)
		if err != nil {
			if log != nil {
				log.Warn("work: cutover failed; the project keeps its tracker, and the next apply tries again", "project", c.Name, "tracker", c.Tracker(), "err", err.Error())
			}
			return reports, done, fmt.Errorf("project %s: cutover: %w", c.Name, err)
		}
		reports = append(reports, rep)
	}
	return reports, done, nil
}

// logCutover logs one cutover's report (`work: cutover`).
func logCutover(log *slog.Logger, rep CutoverReport) {
	if log == nil {
		return
	}
	args := []any{"project", rep.Project, "tracker", rep.Tracker, "units", rep.Units, "comments", rep.Comments, "dropped", len(rep.Dropped)}
	if len(rep.Dropped) > 0 {
		args = append(args, "dropped_rows", strings.Join(rep.Dropped, "; "))
	}
	log.Info("work: cutover", args...)
}

// CutoverLine is rep as the apply's message says it: "project cove cut
// over from linear COV: 812 units, 9 comments copied, 1 outbox rows
// dropped (COV-12: move to in-review)".
func CutoverLine(rep CutoverReport) string {
	line := fmt.Sprintf("project %s cut over from %s: %d units, %d comments copied, %d outbox rows dropped", rep.Project, rep.Tracker, rep.Units, rep.Comments, len(rep.Dropped))
	if len(rep.Dropped) > 0 {
		line += " (" + strings.Join(rep.Dropped, "; ") + ")"
	}
	return line
}

// CutoverOwner is CutoverOf's owner lookup for project's units: an owner:
// label's name as session:<name> when a standing session of the project
// has it, else user:<name> when a member does ("" = neither).
func CutoverOwner(isOwner func(project ident.ID, owner string) bool, project ident.ID) func(name string) string {
	return func(name string) string {
		for _, o := range []string{"session:" + name, "user:" + name} {
			if isOwner != nil && isOwner(project, o) {
				return o
			}
		}
		return ""
	}
}
