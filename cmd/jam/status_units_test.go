package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/userui"
	"github.com/aethons-tools/cove/internal/kit"
	"github.com/aethons-tools/cove/internal/tracker"
)

// unitBoardFixture is a store with project acme, whose Requisitioner reads
// Linear team COV, and project beta, with none; and their units.
type unitBoardFixture struct {
	st         *jam.MemStore
	units      *jam.MemUnitStore
	acme, beta ident.ID
	now        time.Time
}

func newUnitBoardFixture(t *testing.T) *unitBoardFixture {
	t.Helper()
	f := &unitBoardFixture{st: jam.NewMemStore(), units: jam.NewMemUnitStore(nil, nil), now: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)}
	for _, name := range []string{"acme", "beta"} {
		mustCreateProject(t, f.st, name)
	}
	f.acme, _ = jam.ProjectIDOf(f.st, "acme")
	f.beta, _ = jam.ProjectIDOf(f.st, "beta")
	f.block(t, "acme", &jam.ProjectRequisitioner{Linear: &kit.LinearTracker{Team: "COV"}})
	return f
}

func (f *unitBoardFixture) block(t *testing.T, project string, r *jam.ProjectRequisitioner) {
	t.Helper()
	if err := f.st.SetProjectRequisitioner(project, r); err != nil {
		t.Fatal(err)
	}
}

// unit creates the unit of key in project ("" = a reference unit), observes
// obs, and appends evs' data.
func (f *unitBoardFixture) unit(t *testing.T, project ident.ID, key string, obs jam.IssueObservedData, evs ...any) ident.ID {
	t.Helper()
	ctx := context.Background()
	u, err := f.units.CreateRef(ctx, project, &jam.UnitRef{Connection: "linear", Key: key, URL: "https://linear.app/x/issue/" + key}, project == "")
	if err != nil {
		t.Fatal(err)
	}
	obs.Updated = f.now.Add(-2 * time.Hour)
	all := []jam.UnitEvent{jam.NewUnitEvent("linear", obs.Updated, obs)}
	for _, d := range evs {
		all = append(all, jam.NewUnitEvent(jam.UnitSourceJam, f.now, d))
	}
	if _, err := f.units.Append(ctx, u.ID, all...); err != nil {
		t.Fatal(err)
	}
	return u.ID
}

func (f *unitBoardFixture) list(t *testing.T, project string) (map[string]tracker.BoardIssue, string) {
	t.Helper()
	b, own, err := newUnitBoard(f.st, f.units, project)
	if err != nil {
		t.Fatal(err)
	}
	issues, err := b.ListBoard(context.Background(), f.now.Add(-48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]tracker.BoardIssue{}
	for _, i := range issues {
		got[i.Identifier] = i
	}
	return got, own
}

func ptr[T any](v T) *T { return &v }

func observed(title, state string, status jam.UnitStatus) jam.IssueObservedData {
	return jam.IssueObservedData{Title: &title, State: &state, Status: &status}
}

func TestUnitBoardLists(t *testing.T) {
	f := newUnitBoardFixture(t)
	done := f.unit(t, f.acme, "COV-2", observed("Done blocker", "Done", jam.UnitDone))
	ref := f.unit(t, "", "OTH-9", observed("Other team's", "In Progress", jam.UnitInProgress))
	deleted := f.unit(t, "", "OTH-10", observed("Deleted", "Todo", jam.UnitReady), jam.IssueGoneData{Reason: jam.GoneDeleted})
	unreadable := f.unit(t, "", "4b1e-id", jam.IssueObservedData{Title: ptr("4b1e-id"), Status: ptr(jam.UnitUnmapped)})
	canceled := f.unit(t, f.acme, "COV-11", observed("Canceled blocker", "Canceled", jam.UnitCanceled))

	ready := observed("Ready one", "Todo", jam.UnitReady)
	ready.Labels = &[]string{"dispatch:go"}
	ready.Blockers = &[]ident.ID{done, ref, deleted, unreadable, canceled}
	f.unit(t, f.acme, "COV-1", ready)
	held := observed("Held one", "Backlog", jam.UnitBacklog)
	held.Held = ptr(true)
	f.unit(t, f.acme, "COV-3", held)
	recent := observed("Done lately", "Done", jam.UnitDone)
	recent.DoneAt = ptr(f.now.Add(-time.Hour))
	f.unit(t, f.acme, "COV-4", recent)
	old := observed("Done long ago", "Done", jam.UnitDone)
	old.DoneAt = ptr(f.now.Add(-72 * time.Hour))
	f.unit(t, f.acme, "COV-5", old)
	f.unit(t, f.acme, "COV-6", observed("Canceled", "Canceled", jam.UnitCanceled))
	f.unit(t, f.acme, "COV-7", observed("Gone", "Todo", jam.UnitReady), jam.IssueGoneData{Reason: jam.GoneOutOfScope})
	f.unit(t, f.beta, "COV-8", observed("Moved in", "In Review", jam.UnitInReview), jam.UnitMovedData{Project: f.acme, From: f.beta})
	f.unit(t, f.acme, "COV-12", observed("Moved out", "Todo", jam.UnitReady), jam.UnitMovedData{Project: f.beta, From: f.acme})
	f.unit(t, f.beta, "COV-13", observed("Beta's", "Todo", jam.UnitReady))

	got, own := f.list(t, string(f.acme))
	if own != "COV" {
		t.Errorf("own team = %q; want COV", own)
	}
	for _, k := range []string{"COV-5", "COV-6", "COV-7", "COV-11", "COV-12", "COV-13", "OTH-9", "OTH-10", "4b1e-id"} {
		if _, ok := got[k]; ok {
			t.Errorf("%s is on the board; want it left off", k)
		}
	}
	for _, k := range []string{"COV-1", "COV-2", "COV-3", "COV-4", "COV-8"} {
		if _, ok := got[k]; !ok {
			t.Errorf("%s isn't on the board; want it there", k)
		}
	}
	if len(got) != 5 {
		t.Errorf("board has %d issues; want 5", len(got))
	}

	one := got["COV-1"]
	if one.Title != "Ready one" || one.State != "Todo" || one.Role != tracker.RoleReady || one.Team != "COV" ||
		one.URL != "https://linear.app/x/issue/COV-1" || len(one.Labels) != 1 || !one.DoneAt.IsZero() || !one.Updated.Equal(f.now.Add(-2*time.Hour)) {
		t.Errorf("COV-1 = %+v; want the ready unit on team COV", one)
	}
	want := []tracker.BoardBlocker{
		{Identifier: "COV-2", Title: "Done blocker", URL: "https://linear.app/x/issue/COV-2", State: "Done", Team: "COV", Satisfied: true},
		{Identifier: "OTH-9", Title: "Other team's", URL: "https://linear.app/x/issue/OTH-9", State: "In Progress", Team: "OTH"},
		{Identifier: "OTH-10", Title: "Deleted", URL: "https://linear.app/x/issue/OTH-10", State: "unknown"},
		{Identifier: "4b1e-id", Title: "4b1e-id", URL: "https://linear.app/x/issue/4b1e-id", State: "unknown"},
		{Identifier: "COV-11", Title: "Canceled blocker", URL: "https://linear.app/x/issue/COV-11", State: "Canceled", Team: "COV"},
	}
	if len(one.Blockers) != len(want) {
		t.Fatalf("COV-1 blockers = %+v; want %+v", one.Blockers, want)
	}
	for i := range want {
		if one.Blockers[i] != want[i] {
			t.Errorf("COV-1 blocker %d = %+v; want %+v", i, one.Blockers[i], want[i])
		}
	}

	if h := got["COV-3"]; h.Role != tracker.RoleUnmapped || len(h.Blockers) != 1 || h.Blockers[0] != moreRelationsBlocker {
		t.Errorf("held COV-3 = %+v; want unmapped with the more-relations blocker", h)
	}
	if d := got["COV-4"]; d.Role != tracker.RoleDone || !d.DoneAt.Equal(f.now.Add(-time.Hour)) {
		t.Errorf("COV-4 = %+v; want done an hour ago", d)
	}
	if m := got["COV-8"]; m.Role != tracker.RoleInReview {
		t.Errorf("moved COV-8 = %+v; want it in review on acme's board", m)
	}
}

// A unit's board issue names its parent unit by key, and its project.
func TestUnitBoardParent(t *testing.T) {
	f := newUnitBoardFixture(t)
	parent := f.unit(t, f.acme, "COV-20", observed("The request's unit", "Backlog", jam.UnitBacklog))
	child := observed("A build unit", "Todo", jam.UnitReady)
	child.Parent = &parent
	f.unit(t, f.acme, "COV-21", child)

	got, _ := f.list(t, string(f.acme))
	if p := got["COV-21"]; p.Parent != "COV-20" || p.ParentProject != string(f.acme) {
		t.Errorf("COV-21's parent = %q in %q; want COV-20 in %q", p.Parent, p.ParentProject, f.acme)
	}
	if p := got["COV-20"].Parent; p != "" {
		t.Errorf("COV-20's parent = %q; want none", p)
	}
}

// A GitHub board's canceled blocker (closed as not planned) is satisfied,
// and a unit's team is its repository.
func TestUnitBoardGitHub(t *testing.T) {
	f := newUnitBoardFixture(t)
	f.block(t, "beta", &jam.ProjectRequisitioner{GitHub: &kit.GitHubTracker{Repo: "acme/app"}})
	b := f.unit(t, f.beta, "acme/app#2", observed("Not planned", "closed", jam.UnitCanceled))
	open := observed("Open", "open", jam.UnitReady)
	open.Blockers = &[]ident.ID{b}
	f.unit(t, f.beta, "acme/app#1", open)

	got, own := f.list(t, string(f.beta))
	i, ok := got["acme/app#1"]
	if own != "acme/app" || !ok || i.Team != "acme/app" || len(i.Blockers) != 1 || !i.Blockers[0].Satisfied || i.Blockers[0].Team != "acme/app" {
		t.Fatalf("board = %+v, own team %q; want acme/app#1 with its satisfied blocker", got, own)
	}
}

// The board reads the store each time: a change shows at once.
func TestUnitBoardNotCached(t *testing.T) {
	f := newUnitBoardFixture(t)
	id := f.unit(t, f.acme, "COV-1", observed("One", "Todo", jam.UnitReady))
	b, _, err := newUnitBoard(f.st, f.units, string(f.acme))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := b.ListBoard(context.Background(), f.now.Add(-48*time.Hour)); len(got) != 1 || got[0].Role != tracker.RoleReady {
		t.Fatalf("board = %+v; want COV-1 ready", got)
	}
	if _, err := f.units.Append(context.Background(), id, jam.NewUnitEvent(jam.UnitSourceJam, f.now, jam.UnitClaimedData{Session: ident.New(ident.Session), Role: "coder"})); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.ListBoard(context.Background(), f.now.Add(-48*time.Hour)); len(got) != 1 || got[0].Role != tracker.RoleInProgress {
		t.Fatalf("board after the claim = %+v; want COV-1 in progress", got)
	}
}

func TestUnitBoardNoBoard(t *testing.T) {
	f := newUnitBoardFixture(t)
	for name, project := range map[string]string{"no requisitioner": string(f.beta), "unknown project": string(ident.New(ident.Project))} {
		if _, _, err := newUnitBoard(f.st, f.units, project); !errors.Is(err, userui.ErrNoBoard) {
			t.Errorf("%s: err = %v; want ErrNoBoard", name, err)
		}
	}
	f.block(t, "acme", nil)
	if _, _, err := newUnitBoard(f.st, f.units, string(f.acme)); !errors.Is(err, userui.ErrNoBoard) {
		t.Errorf("block removed: err = %v; want ErrNoBoard", err)
	}
}

func TestUnitDoneAt(t *testing.T) {
	t0 := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		u    jam.UnitState
		want time.Time
	}{
		{"tracker's", jam.UnitState{DoneAt: t0, Updated: t0.Add(time.Hour), Reported: &jam.UnitReport{At: t0.Add(2 * time.Hour)}}, t0},
		{"reported after observed", jam.UnitState{Updated: t0.Add(-72 * time.Hour), Reported: &jam.UnitReport{At: t0}}, t0},
		{"observed after reported", jam.UnitState{Updated: t0, Reported: &jam.UnitReport{At: t0.Add(-time.Hour)}}, t0},
		{"reported only", jam.UnitState{Reported: &jam.UnitReport{At: t0}}, t0},
		{"observed only", jam.UnitState{Updated: t0}, t0},
	} {
		if got := unitDoneAt(tc.u); !got.Equal(tc.want) {
			t.Errorf("%s: unitDoneAt = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A removed project's tombstone keeps its block but has no board.
func TestUnitBoardRemovedProject(t *testing.T) {
	f := newUnitBoardFixture(t)
	if err := f.st.RemoveProject("acme"); err != nil {
		t.Fatal(err)
	}
	p, ok := f.st.GetProject(string(f.acme))
	if !ok || p.Status != jam.StatusRemoved || p.Requisitioner == nil {
		t.Fatalf("acme = %+v, %v; want its tombstone with its block", p, ok)
	}
	if _, _, err := newUnitBoard(f.st, f.units, string(f.acme)); !errors.Is(err, userui.ErrNoBoard) {
		t.Errorf("removed project: err = %v; want ErrNoBoard", err)
	}
}

// A blocker gone as unreadable shows the state unknown and no team, even
// with the state it was last observed in.
func TestUnitBoardUnreadableBlocker(t *testing.T) {
	f := newUnitBoardFixture(t)
	gone := f.unit(t, "", "OTH-20", observed("Now unreadable", "In Progress", jam.UnitInProgress), jam.IssueGoneData{Reason: jam.GoneUnreadable})
	if u, _ := f.units.Unit(gone); u.State == "" || u.Gone != jam.GoneUnreadable {
		t.Fatalf("blocker = %+v; want it unreadable with a state", u)
	}
	open := observed("Open", "Todo", jam.UnitReady)
	open.Blockers = &[]ident.ID{gone}
	f.unit(t, f.acme, "COV-1", open)

	got, _ := f.list(t, string(f.acme))
	want := tracker.BoardBlocker{Identifier: "OTH-20", Title: "Now unreadable", URL: "https://linear.app/x/issue/OTH-20", State: "unknown"}
	if b := got["COV-1"].Blockers; len(b) != 1 || b[0] != want {
		t.Errorf("COV-1 blockers = %+v; want [%+v]", b, want)
	}
}
