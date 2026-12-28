package unitsync

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/tracker"
)

// Import reads Changes from the connection's cursor, observes each issue it
// returns, and persists the cursor it gets back, whether or not anything
// was appended (tracker-adapters.md#import). A failed append keeps the old
// cursor, so the next read tries the same issues again; re-reading one
// appends nothing, by the event's id.
func (e *Engine) Import(ctx context.Context) (err error) {
	e.passMu.Lock()
	defer e.passMu.Unlock()
	defer func() { e.setLastErr(err) }()
	cur, err := e.cfg.Cursors.Cursor(ctx, e.cfg.Connection)
	if err != nil {
		return fmt.Errorf("read cursor: %w", err)
	}
	issues, next, err := e.cfg.Adapter.Changes(ctx, cur)
	if err != nil {
		return fmt.Errorf("changes: %w", err)
	}
	p := e.newPass(false)
	for _, is := range parentsFirst(issues) {
		if _, err := p.sync(ctx, is, createInScope); err != nil {
			return err
		}
	}
	if err := e.cfg.Cursors.SetCursor(ctx, e.cfg.Connection, next); err != nil {
		return fmt.Errorf("save cursor: %w", err)
	}
	return nil
}

// pass is one Import or Resync: the projects as it started, whether it is
// the connection's last (Retire), and what it has read, so a blocker or a
// reference unit is read once a pass however many issues name it.
type pass struct {
	e        *Engine
	projects []Project
	retire   bool
	read     map[string]bool   // keys read with Issues, or asked for
	seen     map[ident.ID]bool // units observed
}

func (e *Engine) newPass(retire bool) *pass {
	return &pass{e: e, projects: e.cfg.Projects(), retire: retire, read: map[string]bool{}, seen: map[ident.ID]bool{}}
}

// createPolicy is when sync creates a unit for an issue that has none.
type createPolicy int

const (
	createInScope createPolicy = iota // Changes and Snapshot: an issue a project's scope holds, not trashed
	createAlways                      // a blocker: every one has a unit, a trashed one too
	createNever                       // the resync's read of the units it already has
)

// sync finds or creates is's unit, makes sure its blockers have units, and
// appends what differs from the unit's state: the place rules' events and
// the observation. It returns the unit's id ("" = none: the policy made
// none, or another unit holds the issue's ref, which is logged).
func (p *pass) sync(ctx context.Context, is tracker.Issue, create createPolicy) (ident.ID, error) {
	st, ok := p.unitFor(is)
	if ok && st.Own() {
		// Cut over (work-cutover.md): Jam's own now, which no tracker event
		// changes. A project still on the tracker may name it, as a blocker
		// or a parent, and finds its unit.
		p.read[is.Key] = true
		p.seen[st.ID] = true
		return st.ID, nil
	}
	if !ok {
		// Not marked read: an issue this pass makes no unit for may still be
		// a blocker, which gets one.
		if create == createNever || create == createInScope && !p.inScope(is) {
			return "", nil
		}
		var err error
		if st, err = p.create(ctx, is); err != nil {
			return "", err
		}
	}
	p.read[is.Key] = true
	p.seen[st.ID] = true
	// A connection no project uses any more makes no units: its last resync
	// keeps each unit's blockers as they are.
	rel := relations{blockers: st.Observed.Blockers, parent: st.Observed.Parent}
	if !p.retire {
		var err error
		if rel.blockers, err = p.blockers(ctx, is); err != nil {
			return "", err
		}
		rel.parent = p.parent(is)
	}
	if err := p.settle(ctx, st.ID, &is, rel); err != nil {
		if errors.Is(err, jam.ErrUnitRefTaken) {
			p.e.cfg.Log.Warn("tracker adapter: issue's key is another unit's", "connection", p.e.cfg.Connection, "key", is.Key, "unit", st.ID, "err", err)
			return st.ID, nil
		}
		return "", err
	}
	return st.ID, nil
}

// inScope reports whether a project on the connection has is in scope, and
// is isn't trashed: only then do Changes and Snapshot create its unit. A
// reference unit is only ever a blocker's.
func (p *pass) inScope(is tracker.Issue) bool {
	_, ok := p.scopeOf(is.Team, "")
	return ok && !is.Trashed
}

// unitFor finds is's unit: by its ref (whatever the unit's tracker id, when
// is has none, as a deleted GitHub issue has none), then by the tracker's
// id, then, for a unit that no observation has given the tracker's id yet,
// by the id as its key (a blocker the token couldn't read, which the
// adapter named by its id) or by a key the issue had before (a backfilled
// unit).
func (p *pass) unitFor(is tracker.Issue) (jam.UnitState, bool) {
	conn := p.e.cfg.Connection
	if st, ok := p.e.cfg.Units.UnitByRef(conn, is.Key); ok && (issueID(st) == "" || is.ID == "" || issueID(st) == is.ID) {
		return st, true
	}
	if is.ID != "" {
		if st, ok := p.e.cfg.Units.UnitByIssue(conn, is.ID); ok {
			return st, true
		}
		if st, ok := p.e.cfg.Units.UnitByRef(conn, is.ID); ok && issueID(st) == "" {
			return st, true
		}
	}
	for _, k := range is.PreviousKeys {
		if st, ok := p.e.cfg.Units.UnitByRef(conn, k); ok && issueID(st) == "" {
			return st, true
		}
	}
	return jam.UnitState{}, false
}

// issueID is the tracker's id of st's issue: its ref's, or, for a unit cut
// over from its tracker, which has none, its imported issue's.
func issueID(st jam.UnitState) string {
	switch {
	case st.Ref != nil:
		return st.Ref.Issue
	case st.Imported != nil:
		return st.Imported.Issue
	}
	return ""
}

// create makes is's unit: in the project whose scope holds it, else a
// reference unit of the connection.
func (p *pass) create(ctx context.Context, is tracker.Issue) (jam.UnitState, error) {
	ref := &jam.UnitRef{Connection: p.e.cfg.Connection, Key: is.Key, Issue: is.ID, URL: is.URL}
	project, inScope := p.scopeOf(is.Team, "")
	st, err := p.e.cfg.Units.CreateRef(ctx, project, ref, !inScope)
	if err != nil {
		return jam.UnitState{}, fmt.Errorf("create unit for %s: %w", is.Key, err)
	}
	return st, nil
}

// scopeOf is the project on the connection whose scope is team: current
// when its scope is, else the first that takes units in (not Keeps;
// ok=false: none).
func (p *pass) scopeOf(team string, current ident.ID) (ident.ID, bool) {
	var first ident.ID
	for _, pr := range p.projects {
		if pr.Scope != team {
			continue
		}
		if pr.ID == current {
			return current, true
		}
		if !pr.Keeps {
			first = cmp.Or(first, pr.ID)
		}
	}
	return first, first != ""
}

// blockers makes sure each of is's blockers has a unit, and returns their
// ids, in is's order. It reads with Issues, archived issues included, each
// blocker that has no unit and each that is a reference unit, once a pass,
// and observes it, in scope or not (tracker-adapters.md#reference-units).
// A blocker Issues doesn't return, and that has no unit, gets a reference
// unit with status unmapped and its key as its title.
func (p *pass) blockers(ctx context.Context, is tracker.Issue) ([]ident.ID, error) {
	if len(is.Blockers) == 0 {
		return nil, nil
	}
	var toRead []string
	for _, k := range is.Blockers {
		if p.read[k] {
			continue
		}
		if st, ok := p.unitByKey(k); !ok || st.Reference {
			toRead = append(toRead, k)
			p.read[k] = true // before the read, so a cycle of blockers ends
		}
	}
	resolved := map[string]ident.ID{}
	if len(toRead) > 0 {
		got, err := p.e.cfg.Adapter.Issues(ctx, toRead, true)
		if err != nil {
			return nil, fmt.Errorf("read blockers of %s: %w", is.Key, err)
		}
		for _, g := range got {
			id, err := p.sync(ctx, g, createAlways)
			if err != nil {
				return nil, err
			}
			for _, k := range append([]string{g.Key, g.ID}, g.PreviousKeys...) {
				resolved[k] = cmp.Or(resolved[k], id)
			}
		}
		for _, k := range toRead {
			if _, ok := resolved[k]; ok {
				continue
			}
			if _, ok := p.unitByKey(k); !ok {
				if err := p.unreadableBlocker(ctx, k); err != nil {
					return nil, err
				}
			}
		}
	}
	var ids []ident.ID
	for _, k := range is.Blockers {
		id := resolved[k]
		if id == "" {
			if st, ok := p.unitByKey(k); ok {
				id = st.ID
			}
		}
		if id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// parent is the unit of is's parent: none when is has no parent, or when
// its parent has no unit, or is outside every scope the connection's
// projects use (a reference unit, or one gone out of scope). Unlike a
// blocker, a parent with no unit isn't read (tracker-adapters.md#import).
func (p *pass) parent(is tracker.Issue) ident.ID {
	if is.Parent == "" {
		return ""
	}
	if st, ok := p.unitByKey(is.Parent); ok && !st.Reference && st.Gone != jam.GoneOutOfScope {
		return st.ID
	}
	return ""
}

// parentsFirst orders issues so that an issue comes after its parent when
// both are in issues, and otherwise as they were: syncing the parent first
// gives it its unit before its children are observed.
func parentsFirst(issues []tracker.Issue) []tracker.Issue {
	byKey := map[string]int{}
	for i, is := range issues {
		for _, k := range append([]string{is.Key, is.ID}, is.PreviousKeys...) {
			if _, ok := byKey[k]; k != "" && !ok {
				byKey[k] = i
			}
		}
	}
	out := make([]tracker.Issue, 0, len(issues))
	placed := make([]bool, len(issues))
	var place func(i int)
	place = func(i int) {
		if placed[i] {
			return
		}
		placed[i] = true // before its parent, so a cycle of parents ends
		if j, ok := byKey[issues[i].Parent]; ok && issues[i].Parent != "" {
			place(j)
		}
		out = append(out, issues[i])
	}
	for i := range issues {
		place(i)
	}
	return out
}

// unitByKey finds a blocker's unit by the key an issue names it by: its
// tracker key, or its tracker id when the adapter can't read it.
func (p *pass) unitByKey(k string) (jam.UnitState, bool) {
	if st, ok := p.e.cfg.Units.UnitByRef(p.e.cfg.Connection, k); ok {
		return st, true
	}
	return p.e.cfg.Units.UnitByIssue(p.e.cfg.Connection, k)
}

// unreadableBlocker makes the reference unit of a blocker the token can't
// read: status unmapped, and its key as its title.
func (p *pass) unreadableBlocker(ctx context.Context, key string) error {
	conn := p.e.cfg.Connection
	st, err := p.e.cfg.Units.CreateRef(ctx, "", &jam.UnitRef{Connection: conn, Key: key}, true)
	if err != nil {
		return fmt.Errorf("create unit for blocker %s: %w", key, err)
	}
	unmapped := jam.UnitUnmapped
	ev := jam.NewUnitEvent(conn, p.e.cfg.Now(), jam.IssueObservedData{Title: &key, Status: &unmapped})
	ev.ID = jam.ObservedEventID(conn, key, time.Time{})
	if _, err := p.e.cfg.Units.Append(ctx, st.ID, ev); err != nil {
		return fmt.Errorf("observe blocker %s: %w", key, err)
	}
	p.seen[st.ID] = true
	return nil
}

// maxSettleTries bounds settle's retries when the unit's stream moves
// between its read and its append.
const maxSettleTries = 5

// relations are an issue's blockers and parent as unit ids.
type relations struct {
	blockers []ident.ID
	parent   ident.ID
}

// settle appends, under AppendAt, what differs from the unit's state: the
// place rules' events for is's place, and is's observation with rel.
// A nil is is a unit that Issues didn't return: its place is unreadable.
func (p *pass) settle(ctx context.Context, unit ident.ID, is *tracker.Issue, rel relations) error {
	for range maxSettleTries {
		st, ok := p.e.cfg.Units.Unit(unit)
		if !ok {
			return fmt.Errorf("unit %s: %w", unit, jam.ErrNotFound)
		}
		evs := p.placeEvents(st, p.placeOf(st, is))
		if is != nil {
			if ev, ok := p.observation(st, *is, rel); ok {
				evs = append(evs, ev)
			}
		}
		if len(evs) == 0 {
			return nil
		}
		_, err := p.e.cfg.Units.AppendAt(ctx, unit, st.Seq, evs...)
		if !errors.Is(err, jam.ErrUnitMoved) {
			return err
		}
	}
	return fmt.Errorf("unit %s: kept moving: %w", unit, jam.ErrUnitMoved)
}

// observation is is's issue.observed for the unit in state st: the fields
// that changed since the adapter's previous observation (st.Observed). It
// is none (ok=false) when no field other than updated did, or when is is
// older than what the unit holds.
func (p *pass) observation(st jam.UnitState, is tracker.Issue, rel relations) (jam.UnitEvent, bool) {
	if is.Updated.Before(st.Updated) {
		return jam.UnitEvent{}, false
	}
	o := st.Observed
	d := jam.IssueObservedData{Updated: is.Updated}
	changed := false
	diff := func(dst **string, old, now string) {
		if old != now {
			*dst, changed = &now, true
		}
	}
	diff(&d.Key, o.Key, is.Key)
	if is.ID != "" { // an issue read without its id keeps the one the unit has
		diff(&d.Issue, o.Issue, is.ID)
	}
	diff(&d.Title, o.Title, is.Title)
	diff(&d.Body, o.Body, is.Body)
	diff(&d.URL, o.URL, is.URL)
	diff(&d.State, o.State, is.State)
	if status := jam.UnitStatus(is.Status); status != "" && status != o.Status {
		d.Status, changed = &status, true
	}
	if is.Priority != o.Priority {
		d.Priority, changed = &is.Priority, true
	}
	if !slices.Equal(is.Labels, o.Labels) {
		labels := slices.Clone(is.Labels)
		d.Labels, changed = &labels, true
	}
	if !slices.Equal(rel.blockers, o.Blockers) {
		d.Blockers, changed = &rel.blockers, true
	}
	if rel.parent != o.Parent {
		d.Parent, changed = &rel.parent, true
	}
	if is.Held != o.Held {
		d.Held, changed = &is.Held, true
	}
	if !is.Created.Equal(o.Created) {
		d.Created, changed = &is.Created, true
	}
	if !is.DoneAt.Equal(o.DoneAt) {
		d.DoneAt, changed = &is.DoneAt, true
	}
	if !changed {
		return jam.UnitEvent{}, false
	}
	conn := p.e.cfg.Connection
	ev := jam.NewUnitEvent(conn, is.Updated, d)
	ev.ID = jam.ObservedEventID(conn, cmp.Or(is.ID, is.Key), is.Updated)
	return ev, true
}
