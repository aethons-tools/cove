package unitsync

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/tracker"
)

const conn = "lin"

// fakeAdapter is a tracker.Adapter over an in-memory tracker: every issue
// by key, whatever its scope. Changes and Snapshot see the issues whose
// Team is in scopes; Issues sees any, an archived one only when asked.
type fakeAdapter struct {
	mu       sync.Mutex
	issues   map[string]tracker.Issue
	scopes   []string
	archived map[string]bool   // archived issues, by key
	renamed  map[string]string // a key the issue had before → its key now
	calls    []string          // "changes", "snapshot", "issues:<keys>,archived"
}

func newFake(scopes ...string) *fakeAdapter {
	return &fakeAdapter{issues: map[string]tracker.Issue{}, scopes: scopes, archived: map[string]bool{}, renamed: map[string]string{}}
}

// put adds or replaces an issue in the tracker.
func (f *fakeAdapter) put(is tracker.Issue) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.issues[is.Key] = is
}

// rekey moves the issue at old to the key now, keeping old as a previous key.
func (f *fakeAdapter) rekey(old, now, team string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	is := f.issues[old]
	delete(f.issues, old)
	is.PreviousKeys = append(is.PreviousKeys, old)
	is.Key, is.Team = now, team
	is.Updated = is.Updated.Add(time.Minute)
	f.issues[now] = is
	f.renamed[old] = now
}

func (f *fakeAdapter) remove(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.issues, key)
}

func (f *fakeAdapter) setScopes(scopes ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scopes = scopes
}

func (f *fakeAdapter) inScope(is tracker.Issue) bool {
	return slices.Contains(f.scopes, is.Team) && !is.Trashed && !f.archived[is.Key]
}

func (f *fakeAdapter) Changes(_ context.Context, since tracker.Cursor) ([]tracker.Issue, tracker.Cursor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "changes")
	var out []tracker.Issue
	next := since
	for _, is := range f.sorted() {
		if f.inScope(is) && !is.Updated.Before(since.Updated) {
			out = append(out, is)
			if is.Updated.After(next.Updated) {
				next.Updated = is.Updated
			}
		}
	}
	return out, next, nil
}

func (f *fakeAdapter) Snapshot(_ context.Context, doneSince time.Time) ([]tracker.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "snapshot")
	var out []tracker.Issue
	for _, is := range f.sorted() {
		done := is.Status == status.RoleDone || is.Status == status.RoleCanceled
		if f.inScope(is) && (!done || !is.DoneAt.Before(doneSince)) {
			out = append(out, is)
		}
	}
	return out, nil
}

func (f *fakeAdapter) Issues(_ context.Context, keys []string, archived bool) ([]tracker.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := "issues:" + strings.Join(keys, ",")
	if archived {
		call += ",archived"
	}
	f.calls = append(f.calls, call)
	var out []tracker.Issue
	for _, k := range keys {
		if now, ok := f.renamed[k]; ok {
			k = now
		}
		for key, is := range f.issues {
			if is.ID == k {
				k = key // Linear's Issues reads an issue by its id too
			}
		}
		is, ok := f.issues[k]
		if ok && (archived || !f.archived[k]) {
			out = append(out, is)
		}
	}
	return out, nil
}

func (f *fakeAdapter) Comments(context.Context, string) ([]scheduler.Comment, error) { return nil, nil }
func (f *fakeAdapter) Push(context.Context, tracker.Op) error                        { return nil }

func (f *fakeAdapter) sorted() []tracker.Issue {
	var out []tracker.Issue
	for _, is := range f.issues {
		out = append(out, is)
	}
	slices.SortFunc(out, func(a, b tracker.Issue) int { return cmp.Or(a.Updated.Compare(b.Updated), cmp.Compare(a.Key, b.Key)) })
	return out
}

func (f *fakeAdapter) takeCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls
	f.calls = nil
	return c
}

var _ tracker.Adapter = (*fakeAdapter)(nil)

// t0 is when the tests' tracker starts.
var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// issue is an open issue key in team, updated at t0 plus minutes.
func issue(key, team string, minutes int) tracker.Issue {
	return tracker.Issue{
		Key: key, ID: "id-" + key, Team: team, Title: "Title of " + key, URL: "https://linear.app/x/issue/" + key,
		State: "Todo", Status: status.RoleReady, Created: t0, Updated: t0.Add(time.Duration(minutes) * time.Minute),
	}
}

// rig is an Engine over a fake tracker and the in-memory stores.
type rig struct {
	t        *testing.T
	fake     *fakeAdapter
	units    *jam.MemUnitStore
	cursors  *MemCursors
	projects []Project
	eng      *Engine
}

const (
	projP  ident.ID = "prj_P"
	projP2 ident.ID = "prj_P2"
	projQ  ident.ID = "prj_Q"
)

func newRig(t *testing.T, projects ...Project) *rig {
	t.Helper()
	r := &rig{t: t, units: jam.NewMemUnitStore(nil, nil), cursors: &MemCursors{}, projects: projects}
	var scopes []string
	for _, p := range projects {
		scopes = append(scopes, p.Scope)
	}
	r.fake = newFake(scopes...)
	r.eng = New(Config{
		Connection: conn, Adapter: r.fake, Units: r.units, Cursors: r.cursors,
		Projects: func() []Project { return slices.Clone(r.projects) },
		Now:      func() time.Time { return t0.Add(24 * time.Hour) },
	})
	return r
}

// setProjects changes the blocks on the connection, and so the scopes the
// tracker's Changes and Snapshot see.
func (r *rig) setProjects(projects ...Project) {
	r.projects = projects
	var scopes []string
	for _, p := range projects {
		scopes = append(scopes, p.Scope)
	}
	r.fake.setScopes(scopes...)
}

func (r *rig) importOnce() {
	r.t.Helper()
	if err := r.eng.Import(context.Background()); err != nil {
		r.t.Fatalf("Import: %v", err)
	}
}

func (r *rig) resync(all bool) {
	r.t.Helper()
	if err := r.eng.Resync(context.Background(), all); err != nil {
		r.t.Fatalf("Resync: %v", err)
	}
}

// unit is the unit whose ref holds key.
func (r *rig) unit(key string) jam.UnitState {
	r.t.Helper()
	st, ok := r.units.UnitByRef(conn, key)
	if !ok {
		r.t.Fatalf("no unit for %s", key)
	}
	return st
}

// kinds lists the kinds of the unit's events after seq.
func (r *rig) kinds(id ident.ID, after int64) []jam.UnitEventKind {
	var out []jam.UnitEventKind
	for _, ev := range r.units.Events(id, after, 0) {
		out = append(out, ev.Kind)
	}
	return out
}

// backfill makes a unit as migration 0034 does: a ref with no tracker id,
// and an observation of its title and URL with no updated.
func (r *rig) backfill(project ident.ID, key string) jam.UnitState {
	r.t.Helper()
	ctx := context.Background()
	st, err := r.units.CreateRef(ctx, project, &jam.UnitRef{Connection: conn, Key: key}, false)
	if err != nil {
		r.t.Fatal(err)
	}
	title, url := "Title of "+key, "https://linear.app/x/issue/"+key
	ev := jam.NewUnitEvent(conn, t0, jam.IssueObservedData{Title: &title, URL: &url})
	ev.ID = "backfill:" + key
	st, err = r.units.Append(ctx, st.ID, ev)
	if err != nil {
		r.t.Fatal(err)
	}
	return st
}
