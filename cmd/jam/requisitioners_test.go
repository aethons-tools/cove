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
	"github.com/aethons-tools/cove/internal/dispatcher"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
)

// recordingRaiser is a dispatcher.Raiser that records its raises and puts
// each raised instance in the store, as the supervisor does.
type recordingRaiser struct {
	st    *jam.MemStore
	mu    sync.Mutex
	specs []jam.RaiseSpec
	err   error // each raise fails with it
}

func (r *recordingRaiser) Raise(_ context.Context, spec jam.RaiseSpec) (jam.Instance, string, string, error) {
	r.mu.Lock()
	r.specs = append(r.specs, spec)
	err := r.err
	r.mu.Unlock()
	if err != nil {
		return jam.Instance{}, "", "", err
	}
	inst := jam.Instance{ActorID: spec.ActorID, Project: spec.Project, Role: spec.Role, Unit: spec.Unit, UnitID: spec.UnitID, UnitTitle: spec.UnitTitle, Phase: jam.PhaseLive, RaisedAt: time.Now()}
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

// reqFixture is a requisitionerSet over a MemStore and a MemUnitStore; the
// Requisitioners are driven by hand (poll).
type reqFixture struct {
	st     *jam.MemStore
	units  *jam.MemUnitStore
	set    *requisitionerSet
	raiser *recordingRaiser
	ctxs   map[string]context.Context // each started Requisitioner's run context, by project
}

func newReqFixture(t *testing.T) *reqFixture {
	t.Helper()
	f := &reqFixture{st: jam.NewMemStore(), units: jam.NewMemUnitStore(nil, nil), ctxs: map[string]context.Context{}}
	// Each project's units are keyed by its name's first three letters.
	f.units.KeyPrefixes(func(id ident.ID) (string, bool) {
		name := jam.ProjectName(f.st, string(id))
		return strings.ToUpper(name[:min(3, len(name))]), name != ""
	})
	f.raiser = &recordingRaiser{st: f.st}
	f.set = newRequisitionerSet(f.st, f.units, f.raiser, grantAll{}, nil)
	f.set.run = func(ctx context.Context, d *dispatcher.Units) {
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

// poll has project's Requisitioner make one pass; it fails when none runs.
func (f *reqFixture) poll(t *testing.T, project string) {
	t.Helper()
	r, ok := f.set.running[project]
	if !ok || r.disp == nil {
		t.Fatalf("no Requisitioner runs for %s", project)
	}
	r.disp.Pass(t.Context())
}

// ready makes autonomous todo units in project (an id), titled each of
// titles, and returns their keys.
func (f *reqFixture) ready(t *testing.T, project string, titles ...string) []string {
	t.Helper()
	var keys []string
	for _, title := range titles {
		u, err := f.units.Create(t.Context(), ident.ID(project), jam.UnitFields{Title: title, Lane: jam.LaneAutonomous, Status: jam.UnitTodo}, "user:ann")
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, u.Key())
	}
	return keys
}

func reqBlock(role string, max int) *jam.ProjectRequisitioner {
	return &jam.ProjectRequisitioner{Role: role, MaxConcurrent: max}
}

// Two projects with blocks each raise their own ready units, with their own
// role, in their own project.
func TestRequisitionersRaiseEachProjectsTickets(t *testing.T) {
	f := newReqFixture(t)
	alpha := f.project(t, "alpha", "a-worker")
	bravo := f.project(t, "bravo", "b-worker")
	f.block(t, "alpha", reqBlock("a-worker", 2))
	f.block(t, "bravo", reqBlock("b-worker", 5))
	a := f.ready(t, alpha, "do one")
	b := f.ready(t, bravo, "do seven", "do eight")
	f.reconcile(t)
	f.poll(t, alpha)
	f.poll(t, bravo)

	got := map[string]string{}
	for _, s := range f.raiser.raised() {
		got[s.Unit] = s.Project + " " + s.Role
	}
	want := map[string]string{a[0]: alpha + " a-worker", b[0]: bravo + " b-worker", b[1]: bravo + " b-worker"}
	if len(got) != len(want) {
		t.Fatalf("raised %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s raised as %q, want %q", k, got[k], v)
		}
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
	st, ok := f.set.status(t.Context(), bravo)
	if !ok || st.Status.Running != 2 || st.Status.Cap != 5 || len(st.Tickets) != 2 || st.Status.LastResult != "ok" || st.Status.LastPoll.IsZero() {
		t.Errorf("bravo status = %+v, %v", st, ok)
	}
	if st.Status.Webhooks != jam.WebhooksOff || st.Status.PollInterval != st.Config.Poll() {
		t.Errorf("bravo status run = %+v", st.Status)
	}
	// Its webhooks are its pull-requests connection's.
	f.set.webhooks = func(pr ident.ID) string { return "for " + string(pr) }
	if st, _ := f.set.status(t.Context(), bravo); st.Status.Webhooks != "for "+string(st.Config.PullRequests) {
		t.Errorf("bravo webhooks = %q", st.Status.Webhooks)
	}
	if st.Tickets[0].Ticket != b[0] || st.Tickets[0].Title != "do seven" || !strings.HasPrefix(st.Tickets[0].Agent, "ses_") {
		t.Errorf("bravo tickets = %+v", st.Tickets)
	}
}

// Adding, changing and removing a block take effect on the next reconcile,
// with no restart; a removed block drains until the last session on one of
// its project's tickets ends.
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
	if _, ok := f.set.status(t.Context(), alpha); ok {
		t.Fatal("a status without a block")
	}

	// Added: it starts.
	f.block(t, "alpha", reqBlock("a-worker", 2))
	f.ready(t, alpha, "one")
	f.reconcile(t)
	f.poll(t, alpha)
	if r := f.raiser.raised(); len(r) != 1 || r[0].Role != "a-worker" {
		t.Fatalf("raised %+v", r)
	}
	d := f.set.running[alpha].disp

	// Unchanged: nothing restarts.
	f.reconcile(t)
	if f.set.running[alpha].disp != d {
		t.Error("an unchanged block restarted")
	}

	// Changed role and cap: the same Requisitioner, the new role from its
	// next pass.
	f.block(t, "alpha", reqBlock("a-lead", 4))
	two := f.ready(t, alpha, "two")
	f.reconcile(t)
	if f.set.running[alpha].disp != d {
		t.Error("a role change restarted")
	}
	f.poll(t, alpha)
	if r := f.raiser.raised(); len(r) != 2 || r[1].Unit != two[0] || r[1].Role != "a-lead" {
		t.Fatalf("raised after the change %+v", r)
	}
	if pol, ok := f.set.Policy(alpha, "a-lead"); !ok || pol.MaxEphemeral != 4 {
		t.Errorf("fallback after the change = %+v, %v", pol, ok)
	}
	if _, ok := f.set.Policy(alpha, "a-worker"); ok {
		t.Error("the old role keeps a fallback")
	}

	// Removed: it stops raising, and drains while its sessions live.
	f.block(t, "alpha", nil)
	f.reconcile(t)
	if f.ctxs[alpha].Err() == nil {
		t.Error("the removed block's Requisitioner still runs")
	}
	if _, ok := f.set.status(t.Context(), alpha); ok {
		t.Error("a status for a removed block")
	}
	if _, ok := f.set.Policy(alpha, "a-lead"); ok {
		t.Error("a removed block keeps its fallback")
	}
	if r := f.set.running[alpha]; r == nil || r.disp != nil {
		t.Fatalf("the removed block isn't draining: %+v", r)
	}

	// The last ticket session ends: the block closes.
	live := f.st.ListInstances()
	if len(live) != 2 {
		t.Fatalf("instances = %+v", live)
	}
	for i, inst := range live {
		inst.Phase = jam.PhaseGone
		if err := f.st.PutInstance(inst); err != nil {
			t.Fatal(err)
		}
		f.reconcile(t)
		_, draining := f.set.running[alpha]
		if want := i < len(live)-1; draining != want {
			t.Errorf("after %d of %d ended: draining = %v", i+1, len(live), draining)
		}
	}

	// Added again: a fresh Requisitioner.
	f.block(t, "alpha", reqBlock("a-worker", 2))
	f.reconcile(t)
	if r := f.set.running[alpha]; r == nil || r.disp == nil || r.disp == d {
		t.Errorf("re-added: %+v", r)
	}
}

// A block whose role isn't in its project doesn't run until the role is
// back.
func TestRequisitionersWaitForTheirRole(t *testing.T) {
	f := newReqFixture(t)
	alpha := f.project(t, "alpha", "a-worker")
	f.block(t, "alpha", reqBlock("a-lead", 2))
	f.reconcile(t)
	if _, ok := f.set.running[alpha]; ok {
		t.Fatal("a block runs without its role")
	}
	if err := f.st.PutRole("alpha", jam.Role{Name: "a-lead"}); err != nil {
		t.Fatal(err)
	}
	f.reconcile(t)
	if r := f.set.running[alpha]; r == nil || r.disp == nil {
		t.Fatal("the block doesn't run once its role is back")
	}
}

// An older instance holds its project by name: it still keeps a removed
// block draining, and counts in its status.
func TestRequisitionersCountSessionsByProjectName(t *testing.T) {
	f := newReqFixture(t)
	alpha := f.project(t, "alpha", "a-worker")
	f.block(t, "alpha", reqBlock("a-worker", 2))
	f.reconcile(t)
	inst := jam.Instance{ActorID: "act_old", Project: alpha, Role: "a-worker", Unit: "ALP-9", Phase: jam.PhaseLive, RaisedAt: time.Now()}
	if err := f.st.PutInstance(inst); err != nil {
		t.Fatal(err)
	}
	// The store writes ids; an older row read back holds the name.
	f.set.store = byNameStore{f.st}
	st, ok := f.set.status(t.Context(), alpha)
	if !ok || st.Status.Running != 1 || len(st.Tickets) != 1 {
		t.Errorf("status = %+v, %v", st, ok)
	}
	f.block(t, "alpha", nil)
	f.reconcile(t)
	if _, draining := f.set.running[alpha]; !draining {
		t.Error("the block closed under a live session that holds its project by name")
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

// reqConfig is a config tree: project donuts with role jam-go, and the
// requisitioner block block (none when "").
func reqConfig(block string) map[string]string {
	project := "kind: project\nversion: 1\nwork: {key-prefix: DON}\n"
	if block != "" {
		project += "requisitioner:\n" + block
	}
	return map[string]string{
		"projects/donuts/project.yml":      project,
		"projects/donuts/roles/jam-go.yml": "kind: role\nversion: 1\n",
	}
}

const donBlock = `  role: jam-go
  max-concurrent: 3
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
// run ended, and a pass on what was its run context claims none of its
// ready units, a new one among them.
func (f *reqFixture) stoppedClaimingNothing(t *testing.T, project string, d *dispatcher.Units) {
	t.Helper()
	if r := f.set.running[project]; r != nil && r.disp != nil {
		t.Fatal("its Requisitioner still runs")
	}
	ctx := f.ctxs[project]
	if ctx.Err() == nil {
		t.Fatal("its Requisitioner's run didn't end")
	}
	f.ready(t, project, "ready")
	before := len(f.raiser.raised())
	d.Pass(ctx)
	if r := f.raiser.raised(); len(r) != before {
		t.Errorf("a stopped Requisitioner raised: %+v", r[before:])
	}
	for _, u := range f.units.List(jam.UnitFilter{Project: ident.ID(project)}) {
		if u.Claim != nil {
			t.Errorf("a stopped Requisitioner claimed %s", u.Key())
		}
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

	files := reqConfig(donBlock)
	delete(files, "projects/donuts/project.yml")
	delete(files, "projects/donuts/roles/jam-go.yml")
	f.applyFiles(t, files)
	if p, ok := f.st.GetProject(project); ok && p.Status != jam.StatusRemoved {
		t.Fatalf("donuts wasn't removed: %+v", p)
	}
	f.stoppedClaimingNothing(t, project, d)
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
	f.applyFiles(t, reqConfig(""))
	f.stoppedClaimingNothing(t, project, d)
}

type fakeChannelLog map[ident.ID][]intercom.Squawk

func (f fakeChannelLog) ChannelBeforeErr(ch ident.ID, _ int64, limit int) ([]intercom.Squawk, error) {
	m := f[ch]
	return m[max(0, len(m)-limit):], nil
}

// failingChannelLog is a channel log whose every read fails.
type failingChannelLog struct{}

func (failingChannelLog) ChannelBeforeErr(ident.ID, int64, int) ([]intercom.Squawk, error) {
	return nil, errors.New("the log is down")
}

type fakeNames struct{}

func (fakeNames) Resolve(id ident.ID) (jam.Entry, bool) {
	if id == "usr_alice" {
		return jam.Entry{ID: id, Name: "alice"}, true
	}
	return jam.Entry{}, false
}

func (fakeNames) GetInstance(id string) (jam.Instance, bool) {
	return jam.Instance{ActorID: id, Name: "j.pm"}, id == "ses_live"
}

func (fakeNames) EndedSession(id string) (jam.Instance, bool) {
	return jam.Instance{ActorID: id}, id == "ses_gone"
}

// A native unit's brief reads its work log's last entries, each author by
// name.
func TestUnitLogsRecent(t *testing.T) {
	at := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	l := unitLogs{log: fakeChannelLog{"chn_log": {
		{From: "usr_old", Body: "cut", At: at},
		{From: "usr_alice", Body: "one", At: at},
		{From: "ses_live", Body: "two", At: at},
		{From: "ses_gone", Body: "three", At: at},
		{From: "usr_who", Body: "four", At: at},
	}}, names: fakeNames{}}
	got, err := l.Recent(jam.UnitState{Log: "chn_log"}, 4)
	if err != nil {
		t.Fatal(err)
	}
	want := []dispatcher.LogEntry{
		{Author: "alice", At: at, Body: "one"}, {Author: "j.pm", At: at, Body: "two"},
		{Author: "ses_gone", At: at, Body: "three"}, {Author: "usr_who", At: at, Body: "four"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Recent = %+v, want %+v", got, want)
	}
	if got, err := l.Recent(jam.UnitState{}, 4); got != nil || err != nil {
		t.Fatalf("Recent without a log = %+v, want none", got)
	}
	// A read that fails is Recent's error, for the brief to warn of.
	down := unitLogs{log: failingChannelLog{}, names: fakeNames{}}
	if got, err := down.Recent(jam.UnitState{Log: "chn_log"}, 4); got != nil || err == nil || err.Error() != "the log is down" {
		t.Fatalf("Recent on a failing log = %+v, %v, want its error", got, err)
	}
}
