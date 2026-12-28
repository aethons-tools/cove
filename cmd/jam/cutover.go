package main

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
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/relay"
	"github.com/aethons-tools/cove/internal/tracker"
)

// outboxDrain is how long a cutover pushes its project's outbox rows
// before it drops those still pending (work-cutover.md, step 2).
const outboxDrain = 10 * time.Minute

// cutoverRunner runs a project's cutover steps for a config apply
// (jam.CutoverRunner; work-cutover.md, "What Jam does on apply"): it holds
// the project's Requisitioner, drains the project's outbox rows on its
// tracker connection, runs the connection's last resync, copies the open
// units' comments the relay hasn't delivered to their work logs, and
// appends unit.cutover to the project's units. The apply then writes the
// project's new block, and the requisitioners' reconcile stops its comment
// relay and, when no other block names the connection, its adapter (step
// 6). Every step is safe to run again: a retry repeats nothing.
type cutoverRunner struct {
	reqs     *requisitionerSet
	adapters *adapterSet
	units    jam.UnitStore
	outbox   jam.UnitOutbox
	// dir routes and posts a copied comment as the project's tracker relay
	// would have (trackerRelay over it).
	dir *directory
	// workLog gives an open unit with no work log one (Intercom.UnitWorkLog).
	workLog func(u jam.UnitState) error
	// owners says whether owner may own a unit of project (jam.UnitOwners).
	owners func(project ident.ID, owner string) bool
	// pageAlias gives the id of the page of project's books that had label
	// (books.TreeStore.PageAliasByLabel); nil: none had any.
	pageAlias func(ctx context.Context, project, label string) (string, error)
	drain     time.Duration // how long the outbox drains; 0: outboxDrain
	poll      time.Duration // how often the drain looks at the rows; 0: a second
	now       func() time.Time
	log       *slog.Logger
}

var _ jam.CutoverRunner = (*cutoverRunner)(nil)

// Cutover implements jam.CutoverRunner: steps 1 to 5.
func (c *cutoverRunner) Cutover(ctx context.Context, p jam.CutoverPlan) (jam.CutoverReport, error) {
	project := string(p.Project)
	rep := jam.CutoverReport{Project: p.Name, Tracker: p.Tracker()}
	c.reqs.hold(project) // 1: CutoverDone releases it
	pt, ok := c.reqs.tracker(project)
	if !ok {
		return rep, errors.New("its tracker isn't open: its requisitioner block doesn't run")
	}
	rep.Dropped = c.drainOutbox(ctx, pt, p.Project) // 2
	if err := c.adapters.lastResync(ctx, pt.conn.ID); err != nil {
		return rep, fmt.Errorf("the last resync: %w", err) // 3
	}
	n, err := c.copyComments(ctx, pt, p.Project) // 4
	rep.Comments = n
	if err != nil {
		return rep, fmt.Errorf("the comments: %w", err)
	}
	if rep.Units, err = c.convert(ctx, p); err != nil { // 5
		return rep, fmt.Errorf("unit.cutover: %w", err)
	}
	return rep, nil
}

// CutoverDone implements jam.CutoverRunner: it releases the project's
// Requisitioner and, once the apply wrote its new block, has the
// requisitioners take it at once (step 6).
func (c *cutoverRunner) CutoverDone(project ident.ID, applied bool) {
	c.reqs.release(string(project))
	if applied {
		c.reqs.Kick()
	}
}

func (c *cutoverRunner) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// projectUnits are project's units, by key, and the units with no project
// that block one of them (the unit.cutover gives each the project).
func (c *cutoverRunner) projectUnits(project ident.ID) (own, blockers []jam.UnitState) {
	own = c.units.List(jam.UnitFilter{Project: project})
	slices.SortFunc(own, func(a, b jam.UnitState) int { return strings.Compare(a.Key(), b.Key()) })
	seen := map[ident.ID]bool{}
	for _, u := range own {
		for _, id := range u.Blockers {
			if b, ok := c.units.Unit(id); ok && b.Project == "" && !seen[id] {
				seen[id] = true
				blockers = append(blockers, b)
			}
		}
	}
	return own, blockers
}

// drainOutbox has the connection's outbox push the rows of the project's
// units (and of the units with no project that block them) until none is
// pending, for at most c.drain, and returns the rows left then, pending or
// held: the unit.cutover drops them (step 2).
func (c *cutoverRunner) drainOutbox(ctx context.Context, pt projectTracker, project ident.ID) []string {
	deadline := c.clock().Add(cmp.Or(c.drain, outboxDrain))
	for {
		own, blockers := c.projectUnits(project)
		keys := map[ident.ID]string{}
		for _, u := range append(own, blockers...) {
			keys[u.ID] = u.Key()
		}
		var left []jam.OutboxRow
		pending := 0
		for _, r := range c.outbox.OutboxOpen(string(pt.conn.ID)) {
			if _, ok := keys[r.Unit]; ok {
				left = append(left, r)
				if !r.Held {
					pending++
				}
			}
		}
		wait := min(cmp.Or(c.poll, time.Second), deadline.Sub(c.clock()))
		if pending == 0 || wait <= 0 || !sleepCtx(ctx, wait) {
			out := make([]string, 0, len(left))
			for _, r := range left {
				out = append(out, keys[r.Unit]+": "+describeOp(r.Op))
			}
			return out
		}
		c.adapters.pushNow()
	}
}

// describeOp is an outbox row's change as a cutover's report lists it.
func describeOp(op tracker.Op) string {
	if op.IsMove() {
		return "move to " + string(op.Status)
	}
	return "comment"
}

// copyComments posts to each open unit's work log the comments on its
// issue that the relay hasn't delivered, as the relay would have: Jam's own
// dropped, by its author's account, at its time, under the relay's id, so
// none is posted twice (step 4). An open unit with no work log gets one.
// It returns how many it posted.
func (c *cutoverRunner) copyComments(ctx context.Context, pt projectTracker, project ident.ID) (int, error) {
	self, err := pt.tracker.Viewer(ctx)
	if err != nil && !errors.Is(err, tracker.ErrNoViewer) {
		return 0, fmt.Errorf("Jam's identity on the tracker: %w", err)
	}
	trel := &trackerRelay{directory: c.dir, project: string(project), conn: pt.conn.ID, kind: pt.config.TrackerKind(), selfIdentity: self}
	service := trel.service()
	own, _ := c.projectUnits(project)
	posted := 0
	for _, u := range own {
		key := issueKey(u)
		if key == "" || u.Gone != "" || u.Status == jam.UnitDone || u.Status == jam.UnitCanceled {
			continue
		}
		if u.Log == "" && c.workLog != nil {
			if err := c.workLog(u); err != nil {
				return posted, fmt.Errorf("unit %s: its work log: %w", key, err)
			}
		}
		cs, err := c.adapters.issueComments(ctx, pt.conn.ID, key)
		if err != nil {
			return posted, fmt.Errorf("unit %s: %w", key, err)
		}
		for _, cm := range cs {
			ev := relay.Event{ForeignID: cm.ID, Surface: key, Author: cm.Author, AuthorID: cm.AuthorID, AuthorBot: cm.AuthorBot,
				Body: cm.Body, ReplyToForeign: cm.ParentID, At: cm.CreatedAt, ContentType: intercom.ContentMarkdown}
			r, ok := trel.Route(service, string(project), ev)
			if !ok {
				continue // Jam's own, a bot's, or nowhere to go: the relay drops it too
			}
			m := intercom.Squawk{ID: "in:" + service + ":" + cm.ID, From: r.From, Body: cm.Body, At: cm.CreatedAt, ReplyTo: r.ReplyTo,
				ContentType: intercom.ContentMarkdown, Origin: r.Origin, OriginRef: r.OriginRef}
			switch err := c.dir.Post(r, m); {
			case err == nil:
				posted++
			case errors.Is(err, intercom.ErrDuplicateID):
				// The relay delivered it.
			case errors.Is(err, relay.ErrPermanent):
				c.log.Warn("work: cutover: a comment can't be posted; skipped", "unit", key, "comment", cm.ID, "err", err.Error())
			default:
				return posted, fmt.Errorf("unit %s: comment %s: %w", key, cm.ID, err)
			}
		}
	}
	return posted, nil
}

// issueKey is the key of the issue u came from: its ref's, or, once it is
// Jam's own, the one it was imported from ("" for none).
func issueKey(u jam.UnitState) string {
	switch {
	case u.Ref != nil:
		return u.Ref.Key
	case u.Imported != nil:
		return u.Imported.Key
	}
	return ""
}

// convert appends unit.cutover to each of the project's units and each
// unit with no project that blocks one of them, as the last resync left
// it (step 5); a unit that is Jam's own already is left alone. It returns
// how many of them are Jam's own after it.
func (c *cutoverRunner) convert(ctx context.Context, p jam.CutoverPlan) (int, error) {
	prefixes := labelPrefixes(p.Block)
	owner := jam.CutoverOwner(c.owners, p.Project)
	own, blockers := c.projectUnits(p.Project)
	n := 0
	for _, set := range []struct {
		units   []jam.UnitState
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
// that state's seq, so an import that lands meanwhile (the adapter still
// reads the tracker) is never overwritten. The unit is read again and its
// cutover worked out anew when it moved. It reports whether u is Jam's own
// after it (false: no issue backs it).
func (c *cutoverRunner) convertOne(ctx context.Context, u jam.UnitState, prefixes jam.LabelPrefixes, owner func(string) string, project ident.ID) (bool, error) {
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
		ev := jam.NewUnitEvent(jam.UnitSourceJam, c.clock(), jam.CutoverOf(u, prefixes, owner, page, project))
		_, err = c.units.AppendAt(ctx, u.ID, u.Seq, ev)
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, jam.ErrUnitMoved) || try == cutoverTries {
			return false, fmt.Errorf("unit %s: %w", u.Key(), err)
		}
		fresh, ok := c.units.Unit(u.ID)
		if !ok {
			return false, fmt.Errorf("unit %s: gone from the store", u.Key())
		}
		u = fresh
	}
}

// pageLabels is CutoverOf's page lookup for u, a unit of project: each of
// its page: labels' page label as the id of the page of project's books
// that had it, by book_page_aliases ("" = none); nil when it has no
// pageAlias.
func (c *cutoverRunner) pageLabels(ctx context.Context, u jam.UnitState, project ident.ID) (func(label string) string, error) {
	if c.pageAlias == nil {
		return nil, nil
	}
	ids := map[string]string{}
	for _, l := range u.Labels {
		label, ok := strings.CutPrefix(l, jam.PageLabelPrefix)
		if !ok {
			continue
		}
		id, err := c.pageAlias(ctx, string(project), label)
		if err != nil && !errors.Is(err, books.ErrNotFound) {
			return nil, fmt.Errorf("page label %s: %w", label, err)
		}
		ids[label] = id
	}
	return func(label string) string { return ids[label] }, nil
}

// labelPrefixes is a tracker block's label prefixes.
func labelPrefixes(r jam.ProjectRequisitioner) jam.LabelPrefixes {
	switch {
	case r.Linear != nil:
		return jam.LabelPrefixes{Dispatch: r.Linear.DispatchLabelPrefix, Class: r.Linear.ClassLabelPrefix}
	case r.GitHub != nil:
		return jam.LabelPrefixes{Dispatch: r.GitHub.DispatchLabelPrefix, Class: r.GitHub.ClassLabelPrefix}
	case r.GitLab != nil:
		return jam.LabelPrefixes{Dispatch: r.GitLab.DispatchLabelPrefix, Class: r.GitLab.ClassLabelPrefix}
	}
	return jam.LabelPrefixes{}
}
