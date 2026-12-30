package jam

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/books"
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

// Tracker names the tracker the project leaves: "linear COV", or "its
// tracker" for a project whose block no longer names it.
func (c CutoverPlan) Tracker() string {
	if !c.Block.NamesTracker() {
		return "its tracker"
	}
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
// its units, c (work-cutover.md): it is a cutover when now has a key prefix
// and no tracker, and was named a tracker, or named none but has units a
// tracker backed (Tracked, or Own while was's config doesn't own them: a
// cutover that converted some of its units before its apply failed). Only
// a config apply runs one (byPlan); elsewhere it is refused. It refuses a
// change that would leave the project's units stranded: a tracker, or no
// key prefix, for a project whose units are Jam's own (a cutover is final).
func checkWorkChange(was, now Project, c ProjectUnitCounts, byPlan bool) (cutover bool, err error) {
	switch {
	case namesTracker(now) && !namesTracker(was) && (ownsUnits(was) || c.Own > 0):
		return false, errCutoverFinal(now.Name)
	case now.Work.KeyPrefix == "" && was.Work.KeyPrefix != "" && c.Own > 0:
		return false, fmt.Errorf("work.key-prefix: project %s's units are Jam's own (%s-<n>); it keeps its key prefix (work-cutover.md)", now.Name, was.Work.KeyPrefix)
	case !ownsUnits(now) || ownsUnits(was):
		return false, nil // the change doesn't make its units Jam's own
	case !namesTracker(was) && c.Tracked == 0 && c.Own == 0:
		return false, nil // no unit to convert: the project starts on Jam's units
	case byPlan:
		return true, nil
	case namesTracker(was):
		return false, errCutoverByPlan(now.Name)
	}
	return false, errCutoverUnitsByPlan(now.Name, c)
}

// errCutoverUnitsByPlan refuses a console write that gives project, whose
// block names no tracker, a key prefix while c.Tracked of its units a
// tracker backs, or while c.Own of them a cutover converted before its
// apply failed: it cuts the project over, or ends that cutover, which a
// config apply runs.
func errCutoverUnitsByPlan(project string, c ProjectUnitCounts) error {
	if c.Tracked == 0 {
		return fmt.Errorf("work.key-prefix: project %s has %d units a cutover converted before its apply failed, so setting work.key-prefix ends that cutover; commit it to the config repo, where the config plan runs the cutover (work-cutover.md)", project, c.Own)
	}
	return fmt.Errorf("work.key-prefix: project %s still has %d units a tracker backs, so setting work.key-prefix cuts it over to Jam's units; commit it to the config repo, where the config plan runs the cutover (work-cutover.md)", project, c.Tracked)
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
		c := CutoverPlan{Project: was.ID, Name: was.Name, KeyPrefix: now.Work.KeyPrefix, Units: counts.Tracked, Open: counts.Open}
		if was.Requisitioner != nil {
			c.Block = *copyRequisitioner(was.Requisitioner)
		}
		// A project whose block names no tracker has none to read: its
		// steps convert its units as they are.
		if f := p.in.Env.CutoverReady; f != nil && c.Block.NamesTracker() {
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

// UnitCutover is the serve's CutoverRunner now that Jam reads no tracker:
// a project's tracker can't be read, so it skips the tracker steps (the
// outbox's drain, the last resync and the comments) and runs step 5 on
// the units as they are, then step 6 (work-cutover.md, "What Jam does on
// apply").
type UnitCutover struct {
	Units UnitStore
	// Owners says whether owner may own a unit of project
	// (ProjectUnitOwners); nil: none may.
	Owners func(project ident.ID, owner string) bool
	// PageAlias gives the id of the page of project's books that had label
	// (books.TreeStore.PageAliasByLabel); nil: none had any.
	PageAlias func(ctx context.Context, project, label string) (string, error)
	// Applied has the Requisitioners take the project's new block at once
	// (step 6); nil: at their next reconcile.
	Applied func()
	Now     func() time.Time
}

var _ CutoverRunner = (*UnitCutover)(nil)

// Cutover implements CutoverRunner: step 5.
func (c *UnitCutover) Cutover(ctx context.Context, p CutoverPlan) (CutoverReport, error) {
	rep := CutoverReport{Project: p.Name, Tracker: p.Tracker()}
	n, err := c.convert(ctx, p)
	rep.Units = n
	if err != nil {
		return rep, fmt.Errorf("unit.cutover: %w", err)
	}
	return rep, nil
}

// CutoverDone implements CutoverRunner: once the apply wrote the project's
// new block, the Requisitioners take it (step 6).
func (c *UnitCutover) CutoverDone(_ ident.ID, applied bool) {
	if applied && c.Applied != nil {
		c.Applied()
	}
}

func (c *UnitCutover) clock() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// projectUnits are project's units, by key, and the units with no project
// that block one of them (the unit.cutover gives each the project).
func (c *UnitCutover) projectUnits(project ident.ID) (own, blockers []UnitState) {
	own = c.Units.List(UnitFilter{Project: project})
	slices.SortFunc(own, func(a, b UnitState) int { return strings.Compare(a.Key(), b.Key()) })
	seen := map[ident.ID]bool{}
	for _, u := range own {
		for _, id := range u.Blockers {
			if b, ok := c.Units.Unit(id); ok && b.Project == "" && !seen[id] {
				seen[id] = true
				blockers = append(blockers, b)
			}
		}
	}
	return own, blockers
}

// convert appends unit.cutover to each of the project's units and each
// unit with no project that blocks one of them, each from its current
// state, which stands in for the last resync (step 5); a unit that is
// Jam's own already is left alone. It returns how many of them are Jam's
// own after it.
func (c *UnitCutover) convert(ctx context.Context, p CutoverPlan) (int, error) {
	prefixes := cutoverLabelPrefixes(p.Block)
	owner := CutoverOwner(c.Owners, p.Project)
	own, blockers := c.projectUnits(p.Project)
	n := 0
	for _, set := range []struct {
		units   []UnitState
		project ident.ID // the project a unit with none takes
	}{{own, ""}, {blockers, p.Project}} {
		for _, u := range set.units {
			own, err := c.convertOne(ctx, u, prefixes, owner, set.project)
			if err != nil {
				return n, err
			}
			if own {
				n++
			}
		}
	}
	return n, nil
}

// cutoverTries bounds how often a unit's unit.cutover is written again
// because its unit moved since it was read.
const cutoverTries = 10

// convertOne appends u's unit.cutover, from its state as read: written at
// that state's seq, so a change that lands meanwhile is never overwritten.
// The unit is read again and its cutover worked out anew when it moved. It
// reports whether u is Jam's own after it (false: no issue backs it).
func (c *UnitCutover) convertOne(ctx context.Context, u UnitState, prefixes LabelPrefixes, owner func(string) string, project ident.ID) (bool, error) {
	for try := 1; ; try++ {
		switch {
		case u.Own():
			return true, nil
		case u.Ref == nil:
			return false, nil // no issue backs it: nothing to convert
		}
		page, err := c.pageLabels(ctx, u, cmp.Or(u.Project, project))
		if err != nil {
			return false, fmt.Errorf("unit %s: %w", u.Key(), err)
		}
		ev := NewUnitEvent(UnitSourceJam, c.clock(), CutoverOf(u, prefixes, owner, page, project))
		_, err = c.Units.AppendAt(ctx, u.ID, u.Seq, ev)
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, ErrUnitMoved) || try == cutoverTries {
			return false, fmt.Errorf("unit %s: %w", u.Key(), err)
		}
		fresh, ok := c.Units.Unit(u.ID)
		if !ok {
			return false, fmt.Errorf("unit %s: gone from the store", u.Key())
		}
		u = fresh
	}
}

// pageLabels is CutoverOf's page lookup for u, a unit of project: each of
// its page: labels' page label as the id of the page of project's books
// that had it, by book_page_aliases ("" = none); nil when it has no
// PageAlias.
func (c *UnitCutover) pageLabels(ctx context.Context, u UnitState, project ident.ID) (func(label string) string, error) {
	if c.PageAlias == nil {
		return nil, nil
	}
	ids := map[string]string{}
	for _, l := range u.Labels {
		label, ok := strings.CutPrefix(l, PageLabelPrefix)
		if !ok {
			continue
		}
		id, err := c.PageAlias(ctx, string(project), label)
		if err != nil && !errors.Is(err, books.ErrNotFound) {
			return nil, fmt.Errorf("page label %s: %w", label, err)
		}
		ids[label] = id
	}
	return func(label string) string { return ids[label] }, nil
}

// cutoverLabelPrefixes is a tracker block's label prefixes (none for a
// block that names no tracker: CutoverOf's defaults).
func cutoverLabelPrefixes(r ProjectRequisitioner) LabelPrefixes {
	switch {
	case r.Linear != nil:
		return LabelPrefixes{Dispatch: r.Linear.DispatchLabelPrefix, Class: r.Linear.ClassLabelPrefix}
	case r.GitHub != nil:
		return LabelPrefixes{Dispatch: r.GitHub.DispatchLabelPrefix, Class: r.GitHub.ClassLabelPrefix}
	case r.GitLab != nil:
		return LabelPrefixes{Dispatch: r.GitLab.DispatchLabelPrefix, Class: r.GitLab.ClassLabelPrefix}
	}
	return LabelPrefixes{}
}
