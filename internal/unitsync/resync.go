package unitsync

import (
	"context"
	"fmt"
	"slices"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/tracker"
)

// issuesBatch is how many keys a resync reads with one Issues call.
const issuesBatch = 50

// Resync reads Snapshot for the last SnapshotWindow and observes each issue
// as Import does, then reads with Issues, archived issues included, each
// unit of the connection missing from the snapshot that is open, gone, or
// a reference unit (every one, done ones included, when all is set: a
// block's change, or the last resync), and applies the place rules to each
// (tracker-adapters.md#the-resync). A unit Issues doesn't return is
// unreadable.
func (e *Engine) Resync(ctx context.Context, all bool) error { return e.resync(ctx, all, false) }

// resync is Resync; retire marks the connection's last (Retire).
func (e *Engine) resync(ctx context.Context, all, retire bool) (err error) {
	e.passMu.Lock()
	defer e.passMu.Unlock()
	defer func() { e.setLastErr(err) }()
	issues, err := e.cfg.Adapter.Snapshot(ctx, e.cfg.Now().Add(-SnapshotWindow))
	if err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}
	p := e.newPass(retire)
	for _, is := range parentsFirst(issues) {
		if _, err := p.sync(ctx, is, createInScope); err != nil {
			return err
		}
	}
	var missing []jam.UnitState
	for _, st := range e.cfg.Units.List(jam.UnitFilter{Connection: e.cfg.Connection}) {
		if !p.seen[st.ID] && (all || open(st) || st.Gone != "" || st.Reference) {
			missing = append(missing, st)
		}
	}
	for batch := range slices.Chunk(missing, issuesBatch) {
		if err := p.reread(ctx, batch); err != nil {
			return err
		}
	}
	return nil
}

// reread reads units with Issues, archived issues included, observes each
// it returns, and settles each it doesn't as unreadable. A unit an earlier
// read of the pass observed, as a blocker, isn't read again.
func (p *pass) reread(ctx context.Context, units []jam.UnitState) error {
	var keys []string
	for _, st := range units {
		if !p.seen[st.ID] {
			keys = append(keys, st.Ref.Key)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	got, err := p.e.cfg.Adapter.Issues(ctx, keys, true)
	if err != nil {
		return fmt.Errorf("read units: %w", err)
	}
	for _, is := range got {
		if _, err := p.sync(ctx, is, createNever); err != nil {
			return err
		}
	}
	for _, st := range units {
		if p.seen[st.ID] {
			continue
		}
		p.seen[st.ID] = true
		if err := p.settle(ctx, st.ID, nil, relations{}); err != nil {
			return err
		}
	}
	return nil
}

// open reports whether st's status is still to be worked.
func open(st jam.UnitState) bool {
	return st.Status != jam.UnitDone && st.Status != jam.UnitCanceled
}

// placeKind is where the resync finds a unit's issue
// (tracker-adapters.md#the-resync), the first that holds.
type placeKind int

const (
	placeDeleted    placeKind = iota // Issues returns it Trashed
	placeUnreadable                  // it was read with Issues, and Issues didn't return it
	placeProject                     // a project on the connection whose scope holds it
	placeOutOfScope                  // none does
)

type place struct {
	kind    placeKind
	project ident.ID // placeProject's
}

// placeOf is the place of the unit in state st, whose issue was read as is
// (nil: Issues didn't return it).
func (p *pass) placeOf(st jam.UnitState, is *tracker.Issue) place {
	switch {
	case is == nil:
		return place{kind: placeUnreadable}
	case is.Trashed:
		return place{kind: placeDeleted}
	}
	if project, ok := p.scopeOf(is.Team, st.Project); ok {
		return place{kind: placeProject, project: project}
	}
	return place{kind: placeOutOfScope}
}

// placeEvents are the events that bring the unit in state st to place pl,
// only what differs from its state: issue.gone, issue.back, unit.moved.
func (p *pass) placeEvents(st jam.UnitState, pl place) []jam.UnitEvent {
	conn, now := p.e.cfg.Connection, p.e.cfg.Now()
	var evs []jam.UnitEvent
	gone := func(reason jam.GoneReason) {
		if st.Gone != reason {
			evs = append(evs, jam.NewUnitEvent(conn, now, jam.IssueGoneData{Reason: reason}))
		}
	}
	back := func() {
		if st.Gone != "" {
			evs = append(evs, jam.NewUnitEvent(conn, now, jam.IssueBackData{}))
		}
	}
	switch pl.kind {
	case placeDeleted:
		gone(jam.GoneDeleted)
	case placeUnreadable:
		gone(jam.GoneUnreadable)
	case placeOutOfScope:
		if st.Reference {
			back() // where a reference unit belongs
		} else {
			gone(jam.GoneOutOfScope)
		}
	case placeProject:
		back()
		if st.Project != pl.project {
			evs = append(evs, jam.NewUnitEvent(conn, now, jam.UnitMovedData{Project: pl.project, From: st.Project}))
		}
	}
	return evs
}
