package main

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/allocator"
	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/dispatcher"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/kit"
	"github.com/aethons-tools/cove/internal/tracker"
)

// fakeTracker is a tracker.Tracker with fixed ready issues that records
// its transitions.
type fakeTracker struct {
	mu          sync.Mutex
	ready       []scheduler.Issue
	transitions []string // "<issue id> <role>"
}

func (f *fakeTracker) ListReady(context.Context) ([]scheduler.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.ready), nil
}

func (*fakeTracker) Comments(context.Context, string) ([]scheduler.Comment, error) { return nil, nil }

func (f *fakeTracker) Transition(_ context.Context, id string, role scheduler.Role) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.transitions = append(f.transitions, id+" "+roleName(role))
	return nil
}

func (*fakeTracker) IssueByIdentifier(_ context.Context, key string) (string, error) {
	return "id-" + key, nil
}
func (*fakeTracker) PostComment(context.Context, string, string) error { return nil }
func (*fakeTracker) CommentFeed(context.Context, time.Time, int) ([]tracker.FeedComment, error) {
	return nil, nil
}
func (*fakeTracker) Viewer(context.Context) (string, error) { return "", nil }

func (f *fakeTracker) moves() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.transitions)
}

// recordingRaiser is a dispatcher.Raiser that records its raises and puts
// each raised instance in the store, as the supervisor does.
type recordingRaiser struct {
	st    *jam.MemStore
	mu    sync.Mutex
	specs []jam.RaiseSpec
}

func (r *recordingRaiser) Raise(_ context.Context, spec jam.RaiseSpec) (jam.Instance, string, string, error) {
	r.mu.Lock()
	r.specs = append(r.specs, spec)
	r.mu.Unlock()
	inst := jam.Instance{ActorID: spec.ActorID, Project: spec.Project, Role: spec.Role, Unit: spec.Unit, UnitTitle: spec.UnitTitle, Phase: jam.PhaseLive, RaisedAt: time.Now()}
	return inst, "", "", r.st.PutInstance(inst)
}

func (r *recordingRaiser) raised() []jam.RaiseSpec {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.specs)
}

// grantAll is a dispatcher.Admitter that grants every request.
type grantAll struct{}

func (grantAll) Grant(context.Context, allocator.Request) (bool, error)      { return true, nil }
func (grantAll) RecordRelease(context.Context, string, string, string) error { return nil }

// reqFixture is a requisitionerSet over a MemStore whose opener hands out a
// fake tracker per Linear team, its Requisitioners polled by hand.
type reqFixture struct {
	st     *jam.MemStore
	lookup *trackerLookup
	set    *requisitionerSet
	raiser *recordingRaiser
	teams  map[string]*fakeTracker
	opens  []string // the teams opened, in order
	openFn func(team string) error
	ctxs   map[string]context.Context // each started Requisitioner's run context, by project
	relays []relayRun                 // each relay start, in order
}

// relayRun is one start of a project's relays: on team's tracker, until ctx
// ends.
type relayRun struct {
	team string
	prs  ident.ID // its block's pull-requests
	ctx  context.Context
}

func newReqFixture(t *testing.T) *reqFixture {
	t.Helper()
	f := &reqFixture{st: jam.NewMemStore(), teams: map[string]*fakeTracker{}, ctxs: map[string]context.Context{}}
	f.lookup = newTrackerLookup(f.st, 10*time.Minute)
	f.lookup.instances = f.st.ListInstances
	f.raiser = &recordingRaiser{st: f.st}
	open := func(project string, r jam.ProjectRequisitioner) (jam.Connection, tracker.Tracker, error) {
		team := r.Linear.Team
		if f.openFn != nil {
			if err := f.openFn(team); err != nil {
				return jam.Connection{}, nil, err
			}
		}
		f.opens = append(f.opens, team)
		trk, ok := f.teams[team]
		if !ok {
			trk = &fakeTracker{}
			f.teams[team] = trk
		}
		return jam.Connection{ID: r.Connection, Kind: "linear"}, trk, nil
	}
	f.set = newRequisitionerSet(f.st, f.lookup, f.raiser, grantAll{}, open, nil)
	t.Cleanup(func() { // the set records each project's tracker connection in jam's registry
		for _, name := range f.st.ListProjects() {
			id, _ := jam.ProjectIDOf(f.st, name)
			jam.SetProjectTracker(id, "")
		}
	})
	f.set.relays = func(ctx context.Context, pt projectTracker) (func(), error) {
		ctx, cancel := context.WithCancel(ctx)
		f.relays = append(f.relays, relayRun{team: pt.config.Linear.Team, prs: pt.config.PullRequests, ctx: ctx})
		return cancel, nil
	}
	f.set.run = func(ctx context.Context, d *dispatcher.Dispatcher) {
		for p, r := range f.set.running {
			if r.disp == d {
				f.ctxs[p] = ctx
			}
		}
	}
	return f
}

// project creates project name with role and returns its id.
func (f *reqFixture) project(t *testing.T, name, role string) string {
	t.Helper()
	mustCreateProject(t, f.st, name)
	if err := f.st.PutRole(name, jam.Role{Name: role}); err != nil {
		t.Fatal(err)
	}
	id, _ := jam.ProjectIDOf(f.st, name)
	return string(id)
}

// block sets project's requisitioner block (nil removes it).
func (f *reqFixture) block(t *testing.T, project string, r *jam.ProjectRequisitioner) {
	t.Helper()
	if err := f.st.SetProjectRequisitioner(project, r); err != nil {
		t.Fatal(err)
	}
}

func (f *reqFixture) reconcile(t *testing.T) {
	t.Helper()
	if err := f.set.reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// poll runs one poll of project's Requisitioner; it fails when none runs.
func (f *reqFixture) poll(t *testing.T, project string) {
	t.Helper()
	r, ok := f.set.running[project]
	if !ok || r.disp == nil {
		t.Fatalf("no Requisitioner runs for %s", project)
	}
	r.disp.Poll(t.Context())
}

func linearBlock(role, team string, max int) *jam.ProjectRequisitioner {
	return &jam.ProjectRequisitioner{Role: role, MaxConcurrent: max, Connection: ident.ID("con_lin"), Linear: &kit.LinearTracker{Team: team}}
}

func readyIssue(key string) scheduler.Issue {
	return scheduler.Issue{ID: "id-" + key, Identifier: key, Title: "do " + key, DispatchLabeled: true}
}

// Two projects with blocks on different Linear teams each raise their own
// ready tickets, with their own role, in their own project.
func TestRequisitionersRaiseEachProjectsTickets(t *testing.T) {
	f := newReqFixture(t)
	alpha := f.project(t, "alpha", "a-worker")
	bravo := f.project(t, "bravo", "b-worker")
	lin, err := f.st.CreateConnection(jam.Connection{Kind: "linear", Name: "lin"})
	if err != nil {
		t.Fatal(err)
	}
	a, b := linearBlock("a-worker", "ALP", 2), linearBlock("b-worker", "BRV", 5)
	a.Connection, b.Connection = lin.ID, lin.ID
	f.block(t, "alpha", a)
	f.block(t, "bravo", b)
	f.teams["ALP"] = &fakeTracker{ready: []scheduler.Issue{readyIssue("ALP-1")}}
	f.teams["BRV"] = &fakeTracker{ready: []scheduler.Issue{readyIssue("BRV-7"), readyIssue("BRV-8")}}
	f.reconcile(t)
	for _, p := range []string{alpha, bravo} { // its sessions' ticket channels key on it
		if c, ok := jam.ProjectTracker(f.st, ident.ID(p)); !ok || c.ID != lin.ID {
			t.Errorf("project %s tracker connection = %v %v, want %s", p, c.ID, ok, lin.ID)
		}
	}
	f.poll(t, alpha)
	f.poll(t, bravo)

	got := map[string]string{}
	for _, s := range f.raiser.raised() {
		got[s.Unit] = s.Project + " " + s.Role
	}
	want := map[string]string{"ALP-1": alpha + " a-worker", "BRV-7": bravo + " b-worker", "BRV-8": bravo + " b-worker"}
	if len(got) != len(want) {
		t.Fatalf("raised %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s raised as %q, want %q", k, got[k], v)
		}
	}
	if m := f.teams["ALP"].moves(); !slices.Equal(m, []string{"id-ALP-1 in-progress"}) {
		t.Errorf("ALP moves = %q", m)
	}
	if m := f.teams["BRV"].moves(); len(m) != 2 {
		t.Errorf("BRV moves = %q", m)
	}

	// Each block's max-concurrent is the Allocator's fallback for its own
	// (project, role) only.
	for _, c := range []struct {
		project, role string
		max           int
		ok            bool
	}{{alpha, "a-worker", 2, true}, {bravo, "b-worker", 5, true}, {alpha, "b-worker", 0, false}} {
		pol, ok := f.set.Policy(c.project, c.role)
		if ok != c.ok || pol.MaxEphemeral != c.max {
			t.Errorf("fallback %s/%s = %+v, %v", c.project, c.role, pol, ok)
		}
	}

	// The status counts each project's own.
	st, ok := f.lookup.status(t.Context(), bravo)
	if !ok || st.Status.Running != 2 || st.Status.Cap != 5 || len(st.Tickets) != 2 || st.Status.LastResult != "ok" || st.Status.LastPoll.IsZero() {
		t.Errorf("bravo status = %+v, %v", st, ok)
	}
	if st.Tickets[0].Ticket != "BRV-7" || st.Tickets[0].Title != "do BRV-7" || !strings.HasPrefix(st.Tickets[0].Agent, "ses_") {
		t.Errorf("bravo tickets = %+v", st.Tickets)
	}
}

// Adding, changing and removing a block take effect on the next reconcile,
// with no restart; a removed block's tracker stays open for its sessions'
// reports until the last of them ends.
func TestRequisitionersFollowTheirBlocks(t *testing.T) {
	f := newReqFixture(t)
	alpha := f.project(t, "alpha", "a-worker")
	if err := f.st.PutRole("alpha", jam.Role{Name: "a-lead"}); err != nil {
		t.Fatal(err)
	}
	f.reconcile(t)
	if len(f.set.running) != 0 {
		t.Fatalf("running without a block: %v", f.set.running)
	}
	if _, ok := f.lookup.status(t.Context(), alpha); ok {
		t.Fatal("a status without a block")
	}

	// Added: it starts.
	f.block(t, "alpha", linearBlock("a-worker", "ALP", 2))
	f.teams["ALP"] = &fakeTracker{ready: []scheduler.Issue{readyIssue("ALP-1")}}
	f.reconcile(t)
	f.poll(t, alpha)
	if r := f.raiser.raised(); len(r) != 1 || r[0].Role != "a-worker" {
		t.Fatalf("raised %+v", r)
	}
	d := f.set.running[alpha].disp
	if len(f.relays) != 1 || f.relays[0].team != "ALP" {
		t.Fatalf("relays at start = %+v", f.relays)
	}

	// Unchanged: nothing reopens or restarts.
	f.reconcile(t)
	if f.set.running[alpha].disp != d || len(f.opens) != 1 {
		t.Errorf("an unchanged block restarted: opens %v", f.opens)
	}

	// Changed role and cap on the same tracker: the same Requisitioner and
	// tracker client, the new role from its next poll.
	f.block(t, "alpha", linearBlock("a-lead", "ALP", 4))
	f.teams["ALP"].ready = []scheduler.Issue{readyIssue("ALP-2")}
	f.reconcile(t)
	if f.set.running[alpha].disp != d || len(f.opens) != 1 || len(f.relays) != 1 {
		t.Errorf("a role change restarted: opens %v, relays %+v", f.opens, f.relays)
	}
	f.poll(t, alpha)
	if r := f.raiser.raised(); len(r) != 2 || r[1].Unit != "ALP-2" || r[1].Role != "a-lead" {
		t.Fatalf("raised after the change %+v", r)
	}
	if pol, ok := f.set.Policy(alpha, "a-lead"); !ok || pol.MaxEphemeral != 4 {
		t.Errorf("fallback after the change = %+v, %v", pol, ok)
	}
	if _, ok := f.set.Policy(alpha, "a-worker"); ok {
		t.Error("the old role keeps a fallback")
	}

	// Changed team: a new tracker client, polled from the next poll.
	f.block(t, "alpha", linearBlock("a-lead", "ALX", 4))
	f.teams["ALX"] = &fakeTracker{ready: []scheduler.Issue{readyIssue("ALX-1")}}
	f.reconcile(t)
	if !slices.Equal(f.opens, []string{"ALP", "ALX"}) || f.set.running[alpha].disp != d {
		t.Errorf("a team change: opens %v", f.opens)
	}
	// Its relays move to the new tracker.
	if len(f.relays) != 2 || f.relays[0].ctx.Err() == nil || f.relays[1].team != "ALX" || f.relays[1].ctx.Err() != nil {
		t.Errorf("relays after the team change = %+v", f.relays)
	}
	f.poll(t, alpha)
	if r := f.raiser.raised(); len(r) != 3 || r[2].Unit != "ALX-1" {
		t.Fatalf("raised after the team change %+v", r)
	}

	// Removed: it stops raising, but its sessions still report to it.
	f.block(t, "alpha", nil)
	f.reconcile(t)
	if f.ctxs[alpha].Err() == nil {
		t.Error("the removed block's Requisitioner still runs")
	}
	if f.relays[1].ctx.Err() != nil {
		t.Error("the removed block's relays ended with its sessions still live")
	}
	if _, ok := f.lookup.status(t.Context(), alpha); ok {
		t.Error("a status for a removed block")
	}
	if _, ok := f.set.Policy(alpha, "a-lead"); ok {
		t.Error("a removed block keeps its fallback")
	}
	tickets := &ticketHolder{lookup: f.lookup, store: f.st}
	live := f.st.ListInstances()
	if len(live) != 3 {
		t.Fatalf("instances = %+v", live)
	}
	for _, inst := range live {
		if err := tickets.Report(t.Context(), inst, jam.TicketReport{State: "in-review"}); err != nil {
			t.Errorf("report from %s after removal: %v", inst.Unit, err)
		}
	}

	// The last ticket session ends: the tracker closes.
	for i, inst := range live {
		inst.Phase = jam.PhaseGone
		if err := f.st.PutInstance(inst); err != nil {
			t.Fatal(err)
		}
		f.reconcile(t)
		_, open := f.lookup.forProject(alpha)
		if want := i < len(live)-1; open != want {
			t.Errorf("after %d of %d ended: tracker open = %v", i+1, len(live), open)
		}
	}
	if f.relays[1].ctx.Err() == nil {
		t.Error("the relays outlive the closed tracker")
	}
	if err := tickets.Report(t.Context(), live[0], jam.TicketReport{State: "done"}); !errors.Is(err, jam.ErrNoTracker) {
		t.Errorf("report after the tracker closed: %v", err)
	}

	// Added again: a fresh Requisitioner.
	f.block(t, "alpha", linearBlock("a-worker", "ALP", 2))
	f.reconcile(t)
	if r := f.set.running[alpha]; r == nil || r.disp == nil || r.disp == d {
		t.Errorf("re-added: %+v", r)
	}
}

// A block whose tracker doesn't open is refused, logged once, and retried
// once the block changes; the other projects run meanwhile.
func TestRequisitionersTrackerThatDoesNotOpen(t *testing.T) {
	f := newReqFixture(t)
	alpha := f.project(t, "alpha", "a-worker")
	bravo := f.project(t, "bravo", "b-worker")
	f.block(t, "alpha", linearBlock("a-worker", "BAD", 2))
	f.block(t, "bravo", linearBlock("b-worker", "BRV", 2))
	tries := 0
	f.openFn = func(team string) error {
		if team == "BAD" {
			tries++
			return errors.New("no token")
		}
		return nil
	}
	err := f.set.reconcile(t.Context())
	if err == nil || !strings.Contains(err.Error(), "no token") {
		t.Fatalf("reconcile = %v", err)
	}
	if _, ok := f.set.running[alpha]; ok {
		t.Error("a Requisitioner without its tracker")
	}
	if _, ok := f.set.running[bravo]; !ok {
		t.Error("the other project doesn't run")
	}
	_ = f.set.reconcile(t.Context())
	if tries != 1 {
		t.Errorf("tries = %d, want the unchanged block tried once", tries)
	}
	f.block(t, "alpha", linearBlock("a-worker", "ALP", 2))
	f.reconcile(t)
	if _, ok := f.set.running[alpha]; !ok {
		t.Error("the fixed block doesn't run")
	}

	// A change whose tracker doesn't open keeps the last good block running,
	// with its fallback.
	f.block(t, "alpha", linearBlock("a-worker", "BAD", 9))
	if err := f.set.reconcile(t.Context()); err == nil {
		t.Fatal("no error for the bad change")
	}
	if r := f.set.running[alpha]; r == nil || r.disp == nil || r.pt.config.Linear.Team != "ALP" {
		t.Errorf("after a bad change: %+v", r)
	}
	if pol, ok := f.set.Policy(alpha, "a-worker"); !ok || pol.MaxEphemeral != 2 {
		t.Errorf("fallback after a bad change = %+v, %v", pol, ok)
	}
}

// The deprecated runtime.requisitioner block runs through the same path, on
// the tracker serve opened for it, beside the project.yml blocks.
func TestRequisitionersRunTheLegacyBlock(t *testing.T) {
	f := newReqFixture(t)
	legacy := f.project(t, "legacy", "worker")
	bravo := f.project(t, "bravo", "b-worker")
	f.block(t, "bravo", linearBlock("b-worker", "BRV", 2))
	trk := &fakeTracker{ready: []scheduler.Issue{readyIssue("LEG-1")}}
	f.set.legacy = &projectTracker{project: legacy, config: *linearBlock("worker", "LEG", 3), tracker: trk}
	f.reconcile(t)
	if !slices.Equal(f.opens, []string{"BRV"}) {
		t.Errorf("opens = %v: the legacy tracker is serve's", f.opens)
	}
	f.poll(t, legacy)
	if r := f.raiser.raised(); len(r) != 1 || r[0].Project != legacy || r[0].Role != "worker" || r[0].Unit != "LEG-1" {
		t.Errorf("raised %+v", r)
	}
	if pol, ok := f.set.Policy(legacy, "worker"); !ok || pol.MaxEphemeral != 3 {
		t.Errorf("legacy fallback = %+v, %v", pol, ok)
	}
	if _, ok := f.set.running[bravo]; !ok {
		t.Error("the project.yml block doesn't run beside it")
	}
}

// A changed pull-requests or poll-interval restarts the project's relays on
// the same tracker (the PR watcher reads both), the old ones first; a role
// change doesn't.
func TestRequisitionersRestartRelaysOnTheirSettings(t *testing.T) {
	f := newReqFixture(t)
	f.project(t, "alpha", "a-worker")
	if err := f.st.PutRole("alpha", jam.Role{Name: "a-lead"}); err != nil {
		t.Fatal(err)
	}
	b := linearBlock("a-worker", "ALP", 2)
	f.block(t, "alpha", b)
	f.reconcile(t)

	steps := []struct {
		name    string
		change  func(*jam.ProjectRequisitioner)
		restart bool
	}{
		{"pull-requests added", func(r *jam.ProjectRequisitioner) { r.PullRequests = "con_gh" }, true},
		{"pull-requests changed", func(r *jam.ProjectRequisitioner) { r.PullRequests = "con_gh2" }, true},
		{"poll-interval changed", func(r *jam.ProjectRequisitioner) { r.PollInterval = 2 * time.Minute }, true},
		{"role changed", func(r *jam.ProjectRequisitioner) { r.Role = "a-lead" }, false},
		{"pull-requests removed", func(r *jam.ProjectRequisitioner) { r.PullRequests = "" }, true},
	}
	for _, step := range steps {
		before := len(f.relays)
		step.change(b)
		f.block(t, "alpha", b)
		f.reconcile(t)
		if len(f.opens) != 1 {
			t.Fatalf("%s: reopened the tracker: %v", step.name, f.opens)
		}
		last := f.relays[len(f.relays)-1]
		switch {
		case !step.restart && len(f.relays) != before:
			t.Errorf("%s: relays restarted", step.name)
		case step.restart && len(f.relays) != before+1:
			t.Errorf("%s: relays = %d, want %d", step.name, len(f.relays), before+1)
		case step.restart && (f.relays[before-1].ctx.Err() == nil || last.ctx.Err() != nil || last.prs != b.PullRequests):
			t.Errorf("%s: relays = %+v", step.name, f.relays)
		}
	}
}

// A relay start that fails isn't retried until the block changes; the
// Requisitioner keeps running meanwhile, and the old block put back starts
// its relays again.
func TestRequisitionersRelayStartFailure(t *testing.T) {
	f := newReqFixture(t)
	alpha := f.project(t, "alpha", "a-worker")
	b := linearBlock("a-worker", "ALP", 2)
	f.block(t, "alpha", b)
	f.reconcile(t)
	starts := 0
	relays := f.set.relays
	f.set.relays = func(context.Context, projectTracker) (func(), error) {
		starts++
		return nil, errors.New("no such connection")
	}
	b.PullRequests = "con_gone"
	f.block(t, "alpha", b)
	for range 2 {
		if err := f.set.reconcile(t.Context()); err == nil {
			t.Error("reconcile hid the relay failure")
		}
	}
	if starts != 1 {
		t.Errorf("relay starts = %d, want 1 (not retried until the block changes)", starts)
	}
	if f.set.running[alpha].disp == nil || f.relays[0].ctx.Err() == nil {
		t.Errorf("after the failure: running %+v, old relays ended %v", f.set.running[alpha], f.relays[0].ctx.Err() != nil)
	}

	// The old block put back: its relays start again.
	f.set.relays = relays
	b.PullRequests = ""
	f.block(t, "alpha", b)
	f.reconcile(t)
	if len(f.relays) != 2 || f.relays[1].ctx.Err() != nil {
		t.Errorf("relays after the old block came back = %+v", f.relays)
	}
}

// An older instance holds its project by name: it still keeps a removed
// block's tracker open, and counts in its status.
func TestRequisitionersCountSessionsByProjectName(t *testing.T) {
	f := newReqFixture(t)
	alpha := f.project(t, "alpha", "a-worker")
	f.block(t, "alpha", linearBlock("a-worker", "ALP", 2))
	f.reconcile(t)
	inst := jam.Instance{ActorID: "act_old", Project: alpha, Role: "a-worker", Unit: "ALP-9", Phase: jam.PhaseLive, RaisedAt: time.Now()}
	if err := f.st.PutInstance(inst); err != nil {
		t.Fatal(err)
	}
	// The store writes ids; an older row read back holds the name.
	byName := byNameStore{f.st}
	f.set.store = byName
	f.lookup.instances = byName.ListInstances
	st, ok := f.lookup.status(t.Context(), alpha)
	if !ok || st.Status.Running != 1 || len(st.Tickets) != 1 {
		t.Errorf("status = %+v, %v", st, ok)
	}
	f.block(t, "alpha", nil)
	f.reconcile(t)
	if _, open := f.lookup.forProject(alpha); !open {
		t.Error("the tracker closed under a live session that holds its project by name")
	}
}

// byNameStore reads every instance's project back by name, as an older
// instance holds it.
type byNameStore struct{ *jam.MemStore }

func (s byNameStore) ListInstances() []jam.Instance {
	out := s.MemStore.ListInstances()
	for i := range out {
		out[i].Project = jam.ProjectName(s.MemStore, out[i].Project)
	}
	return out
}

// reqConfig is a config tree: project donuts with role jam-go, the
// requisitioner block block (none when ""), and a Linear connection.
func reqConfig(block string) map[string]string {
	project := "kind: project\nversion: 1\n"
	if block != "" {
		project += "requisitioner:\n" + block
	}
	return map[string]string{
		"connections/linear-don.yml":       "kind: connection\nversion: 1\nservice: linear\ncred: linear-don-bot\n",
		"projects/donuts/project.yml":      project,
		"projects/donuts/roles/jam-go.yml": "kind: role\nversion: 1\n",
	}
}

const donBlock = `  role: jam-go
  max-concurrent: 3
  connection: linear-don
  linear:
    team: DON
    states: {ready: Todo, in-progress: In Progress, in-review: In Review, done: Done, needs-input: Needs Input, blocked: Blocked}
`

// applyFiles applies the config tree files to f's store, as config-follow
// does, and reconciles the Requisitioners, as its Kick has serve do.
func (f *reqFixture) applyFiles(t *testing.T, files map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for p, body := range files {
		mustWrite(t, filepath.Join(dir, p), body, 0o644)
	}
	applyDir(t, f.st, dir)
	f.reconcile(t)
}

// stoppedClaimingNothing checks project's Requisitioner was stopped: its
// run ended, and a poll on what was its run context claims none of the ready
// tickets on trk.
func (f *reqFixture) stoppedClaimingNothing(t *testing.T, project string, d *dispatcher.Dispatcher, trk *fakeTracker) {
	t.Helper()
	if r := f.set.running[project]; r != nil && r.disp != nil {
		t.Fatal("its Requisitioner still runs")
	}
	ctx := f.ctxs[project]
	if ctx.Err() == nil {
		t.Fatal("its Requisitioner's run didn't end")
	}
	before := len(trk.moves())
	d.Poll(ctx)
	if m := trk.moves(); len(m) != before {
		t.Errorf("a stopped Requisitioner claimed: %q", m[before:])
	}
}

// A config that removes a project stops its Requisitioner, with no restart.
func TestRequisitionersStopWhenConfigRemovesTheProject(t *testing.T) {
	f := newReqFixture(t)
	f.applyFiles(t, reqConfig(donBlock))
	id, _ := jam.ProjectIDOf(f.st, "donuts")
	project := string(id)
	r := f.set.running[project]
	if r == nil || r.disp == nil {
		t.Fatal("the block's Requisitioner doesn't run")
	}
	d := r.disp
	f.teams["DON"].ready = []scheduler.Issue{readyIssue("DON-1")}

	files := reqConfig(donBlock)
	delete(files, "projects/donuts/project.yml")
	delete(files, "projects/donuts/roles/jam-go.yml")
	f.applyFiles(t, files)
	if p, ok := f.st.GetProject(project); ok && p.Status != jam.StatusRemoved {
		t.Fatalf("donuts wasn't removed: %+v", p)
	}
	f.stoppedClaimingNothing(t, project, d, f.teams["DON"])
}

// A config that removes only the project's requisitioner block stops its
// Requisitioner.
func TestRequisitionersStopWhenConfigRemovesTheBlock(t *testing.T) {
	f := newReqFixture(t)
	f.applyFiles(t, reqConfig(donBlock))
	id, _ := jam.ProjectIDOf(f.st, "donuts")
	project := string(id)
	r := f.set.running[project]
	if r == nil || r.disp == nil {
		t.Fatal("the block's Requisitioner doesn't run")
	}
	d := r.disp
	f.teams["DON"].ready = []scheduler.Issue{readyIssue("DON-1")}
	f.applyFiles(t, reqConfig(""))
	f.stoppedClaimingNothing(t, project, d, f.teams["DON"])
}

// The deprecated runtime.requisitioner block (whose project's config holds
// none) stops when a config removes its project, or the role it raises;
// it runs again when the role is back.
func TestRequisitionersStopTheLegacyBlockWithItsProjectOrRole(t *testing.T) {
	for _, c := range []struct {
		name   string
		remove []string
	}{
		{"project", []string{"projects/donuts/project.yml", "projects/donuts/roles/jam-go.yml"}},
		{"role", []string{"projects/donuts/roles/jam-go.yml"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newReqFixture(t)
			f.applyFiles(t, reqConfig(""))
			id, _ := jam.ProjectIDOf(f.st, "donuts")
			project := string(id)
			trk := &fakeTracker{}
			f.set.legacy = &projectTracker{project: project, config: *linearBlock("jam-go", "LEG", 3), tracker: trk}
			f.reconcile(t)
			r := f.set.running[project]
			if r == nil || r.disp == nil {
				t.Fatal("the legacy block's Requisitioner doesn't run")
			}
			d := r.disp
			trk.ready = []scheduler.Issue{readyIssue("LEG-1")}

			files := reqConfig("")
			for _, p := range c.remove {
				delete(files, p)
			}
			f.applyFiles(t, files)
			f.stoppedClaimingNothing(t, project, d, trk)
			if _, ok := f.set.Policy(project, "jam-go"); ok {
				t.Error("a stopped block keeps its fallback")
			}
			if c.name != "role" {
				return
			}
			f.applyFiles(t, reqConfig(""))
			if r := f.set.running[project]; r == nil || r.disp == nil {
				t.Fatal("the legacy block doesn't run again with its role back")
			}
			f.poll(t, project)
			if m := trk.moves(); !slices.Equal(m, []string{"id-LEG-1 in-progress"}) {
				t.Errorf("moves = %q", m)
			}
		})
	}
}
