package main

import (
	"cmp"
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/userui"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// moreRelationsBlocker is the blocker a held unit shows: its issue has more
// relations than its adapter reads, so it still waits.
var moreRelationsBlocker = status.BoardBlocker{Identifier: "more relations than read", State: "unknown"}

// unitBoard is a project's status.BoardLister over Jam's units: it reads
// the store, never a tracker, and isn't cached
// (the architecture book's status-page.md).
type unitBoard struct {
	units   jam.UnitStore
	project ident.ID
	// canceledSatisfies: a canceled blocker satisfies its dependents (GitHub,
	// closed as not planned), as jam.BlockerSatisfied says.
	canceledSatisfies bool
}

// newUnitBoard is project's board over units, and its own team: its
// requisitioner block's tracker team key or repository (ownTeam), else its
// key-prefix. It is userui.ErrNoBoard for a removed project, and for one
// with no units on its board, no work block, and no requisitioner block.
func newUnitBoard(st jam.Store, units jam.UnitStore, project string) (unitBoard, string, error) {
	p, ok := st.GetProject(project)
	if !ok || p.Status == jam.StatusRemoved {
		return unitBoard{}, "", userui.ErrNoBoard
	}
	b := unitBoard{units: units, project: p.ID}
	own := p.Work.KeyPrefix
	no := false
	if r := p.Requisitioner; r != nil {
		b.canceledSatisfies = r.TrackerKind() == "github"
		own = cmp.Or(ownTeam(*r), own)
	} else if own == "" && len(units.List(jam.UnitFilter{Project: p.ID, Reference: &no, Gone: &no, Limit: 1})) == 0 {
		return unitBoard{}, "", userui.ErrNoBoard
	}
	return b, own, nil
}

// ListBoard implements status.BoardLister: the project's open units that
// aren't gone or reference units, plus those done since doneSince, never
// canceled ones, each with its parent unit's key and project, its owner,
// and its lane.
func (b unitBoard) ListBoard(_ context.Context, doneSince time.Time) ([]status.BoardIssue, error) {
	no := false
	var out []status.BoardIssue
	for _, u := range b.units.List(jam.UnitFilter{Project: b.project, Reference: &no, Gone: &no}) {
		issue := status.BoardIssue{
			Identifier: u.Key(), Title: u.Title, URL: unitURL(u), State: unitState(u), Role: status.BoardRole(u.Status),
			Team: unitTeam(u), Labels: u.Labels, Pages: u.Pages, Owner: u.Owner, Lane: string(u.Lane), Own: u.Own(), Updated: u.Updated,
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
		if u.Parent != "" {
			if pu, ok := b.units.Unit(u.Parent); ok {
				issue.Parent, issue.ParentProject = pu.Key(), string(pu.Project)
			}
		}
		for _, id := range u.Blockers {
			issue.Blockers = append(issue.Blockers, b.blocker(u, id))
		}
		if u.Held {
			issue.Blockers = append(issue.Blockers, moreRelationsBlocker)
		}
		out = append(out, issue)
	}
	return out, nil
}

// blocker is the blocker that unit id is to unit, with its project, which
// the status API reads to show a blocker in another project to its members
// only. A tracker-backed one gone as deleted or unreadable, or one the token
// can't read (a reference unit with no state), shows the state unknown and
// no team.
func (b unitBoard) blocker(unit jam.UnitState, id ident.ID) status.BoardBlocker {
	u, ok := b.units.Unit(id)
	if !ok { // the adapter creates every blocker's unit first
		return status.BoardBlocker{Identifier: string(id), State: "unknown"}
	}
	bb := status.BoardBlocker{
		Identifier: u.Key(), Title: u.Title, URL: unitURL(u), State: unitState(u), Team: unitTeam(u),
		Satisfied: jam.UnitBlockerSatisfied(unit, u, b.canceledSatisfies), Project: string(u.Project),
	}
	if !u.Own() && (u.Gone == jam.GoneDeleted || u.Gone == jam.GoneUnreadable || u.State == "") {
		bb.State, bb.Team = "unknown", ""
	}
	return bb
}

// unitTeam is the prefix of u's key, as ownTeam names the project's: "AET"
// for AET-42, and for a tracker-backed unit's issue key "owner/repo" for
// owner/repo#12, "group/project" for group/project#12; "" for a unit with
// neither key.
func unitTeam(u jam.UnitState) string {
	var k string
	switch {
	case u.UnitKey != "":
		k = u.UnitKey
	case u.Ref != nil:
		k = u.Ref.Key
	default:
		return ""
	}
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

// unitURL is u's page in the Jam app once it is Jam's own, else its
// issue's URL.
func unitURL(u jam.UnitState) string {
	if u.Own() {
		return "/app/user/work/" + url.PathEscape(u.UnitKey)
	}
	return u.URL
}

// unitState is u's status once it is Jam's own, else its tracker's state
// name.
func unitState(u jam.UnitState) string {
	if u.Own() {
		return string(u.Status)
	}
	return u.State
}

var _ status.BoardLister = unitBoard{}
