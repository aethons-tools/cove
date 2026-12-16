package main

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/userui"
	"github.com/aethons-tools/cove/internal/tracker"
)

// moreRelationsBlocker is the blocker a held unit shows: its issue has more
// relations than its adapter reads, so it still waits.
var moreRelationsBlocker = tracker.BoardBlocker{Identifier: "more relations than read", State: "unknown"}

// unitBoard is a project's tracker.BoardLister over Jam's units: it reads
// the store, never a tracker, and isn't cached
// (metafore/books/architecture/usage/jam/status-page.md).
type unitBoard struct {
	units   jam.UnitStore
	project ident.ID
	// canceledSatisfies: a canceled blocker satisfies its dependents (GitHub,
	// closed as not planned), as jam.BlockerSatisfied says.
	canceledSatisfies bool
}

// newUnitBoard is project's board over units, and its own team as
// ownTeam names it; userui.ErrNoBoard when the project has no
// Requisitioner, or its block was removed.
func newUnitBoard(st jam.Store, units jam.UnitStore, project string) (unitBoard, string, error) {
	p, ok := st.GetProject(project)
	if !ok || p.Status == jam.StatusRemoved || p.Requisitioner == nil {
		return unitBoard{}, "", userui.ErrNoBoard
	}
	r := *p.Requisitioner
	return unitBoard{units: units, project: p.ID, canceledSatisfies: r.TrackerKind() == "github"}, ownTeam(r), nil
}

// ListBoard implements tracker.BoardLister: the project's open units that
// aren't gone or reference units, plus those done since doneSince, never
// canceled ones.
func (b unitBoard) ListBoard(_ context.Context, doneSince time.Time) ([]tracker.BoardIssue, error) {
	no := false
	var out []tracker.BoardIssue
	for _, u := range b.units.List(jam.UnitFilter{Project: b.project, Reference: &no, Gone: &no}) {
		issue := tracker.BoardIssue{
			Identifier: unitKey(u), Title: u.Title, URL: u.URL, State: u.State, Role: boardRoleOf(u.Status),
			Team: unitTeam(u), Labels: u.Labels, Updated: u.Updated,
		}
		switch u.Status {
		case jam.UnitCanceled:
			continue
		case jam.UnitDone:
			issue.DoneAt = unitDoneAt(u)
			if issue.DoneAt.Before(doneSince) {
				continue
			}
		}
		for _, id := range u.Blockers {
			issue.Blockers = append(issue.Blockers, b.blocker(id))
		}
		if u.Held {
			issue.Blockers = append(issue.Blockers, moreRelationsBlocker)
		}
		out = append(out, issue)
	}
	return out, nil
}

// blocker is the blocker that unit id is. One gone as deleted or
// unreadable, or one the token can't read (a reference unit with no
// state), shows the state unknown and no team.
func (b unitBoard) blocker(id ident.ID) tracker.BoardBlocker {
	u, ok := b.units.Unit(id)
	if !ok { // the adapter creates every blocker's unit first
		return tracker.BoardBlocker{Identifier: string(id), State: "unknown"}
	}
	bb := tracker.BoardBlocker{
		Identifier: unitKey(u), Title: u.Title, URL: u.URL, State: u.State, Team: unitTeam(u),
		Satisfied: jam.BlockerSatisfied(u, b.canceledSatisfies),
	}
	if u.Gone == jam.GoneDeleted || u.Gone == jam.GoneUnreadable || u.State == "" {
		bb.State, bb.Team = "unknown", ""
	}
	return bb
}

// unitKey is u's issue key, else its tracker id (an unreadable blocker's),
// else its unit id (a native unit).
func unitKey(u jam.UnitState) string {
	if u.Ref != nil {
		if k := cmp.Or(u.Ref.Key, u.Ref.Issue); k != "" {
			return k
		}
	}
	return string(u.ID)
}

// unitTeam is the tracker team key or repository u's issue key names, as
// ownTeam names the project's: "AET" for AET-42, "owner/repo" for
// owner/repo#12, "group/project" for group/project#12; "" for a native unit.
func unitTeam(u jam.UnitState) string {
	if u.Ref == nil {
		return ""
	}
	k := u.Ref.Key
	if i := strings.LastIndexByte(k, '#'); i >= 0 {
		return k[:i]
	}
	if i := strings.LastIndexByte(k, '-'); i > 0 {
		return k[:i]
	}
	return ""
}

// unitDoneAt is when done unit u was done: its tracker's, else the later of
// when it was last observed and when it was reported.
func unitDoneAt(u jam.UnitState) time.Time {
	last := u.Updated
	if u.Reported != nil && u.Reported.At.After(last) {
		last = u.Reported.At
	}
	return cmp.Or(u.DoneAt, last)
}

// boardRoleOf is the board role of a unit's status: the status view's roles
// are the statuses, and backlog is an open ticket in no mapped state.
func boardRoleOf(s jam.UnitStatus) tracker.BoardRole {
	if s == jam.UnitBacklog {
		return tracker.RoleUnmapped
	}
	return tracker.BoardRole(s)
}

var _ tracker.BoardLister = unitBoard{}
