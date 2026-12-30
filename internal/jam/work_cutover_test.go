package jam

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/ident"
)

// cutoverFiles is project donuts on Linear team DON (connection
// linear-don), with role jam-go; project is its project.yml after the
// requisitioner block's head.
func cutoverFiles(project string) map[string]string {
	return map[string]string{
		"connections/linear-don.yml":       "kind: connection\nversion: 1\nservice: linear\ncred: linear-don-bot\n",
		"connections/gh-don.yml":           "kind: connection\nversion: 1\nservice: github\ncred: gh-don-bot\n",
		"projects/donuts/project.yml":      "kind: project\nversion: 1\n" + project,
		"projects/donuts/roles/jam-go.yml": "kind: role\nversion: 1\n",
	}
}

const (
	donTracker = "requisitioner:\n  role: jam-go\n  max-concurrent: 3\n  connection: linear-don\n  pull-requests: gh-don\n  linear: {team: DON}\n"
	donJam     = "work: {key-prefix: DON}\nrequisitioner:\n  role: jam-go\n  max-concurrent: 3\n  pull-requests: gh-don\n"
	// noTracker is the config plan's refusal of donTracker.
	noTracker = "projects/donuts/project.yml: requisitioner.linear: Jam holds the units; remove the tracker (work-cutover.md)"
)

// cutoverStore is a Jam with donuts on its tracker.
func cutoverStore(t *testing.T) *MemStore {
	t.Helper()
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, cutoverFiles(""))))
	putDonTracker(t, st)
	return st
}

// putDonTracker puts donuts back on its tracker, donTracker's block, as the
// release before the trackers' removal left it: the config plan refuses
// the block now.
func putDonTracker(t *testing.T, st *MemStore) {
	t.Helper()
	lin, _ := st.LookupName(ident.Connection, "linear-don")
	gh, _ := st.LookupName(ident.Connection, "gh-don")
	if err := st.SetProjectRequisitioner("donuts", &ProjectRequisitioner{Role: "jam-go", MaxConcurrent: 3, Connection: lin, PullRequests: gh,
		Linear: &LinearBlock{Team: "DON"}}); err != nil {
		t.Fatal(err)
	}
}

func planEnv(t *testing.T, st *MemStore, files map[string]string, env ConfigEnv) ConfigPlan {
	t.Helper()
	env.CredExists = allCreds.CredExists
	return PlanConfig(ConfigPlanInput{Tree: treeOf(t, files), Snapshot: st.ExportConfig(), Instances: st.ListInstances(),
		Marks: st.ListConfigMarks(), Env: env, Commit: ConfigDirCommit, Now: planNow})
}

// A requisitioner block that names no tracker is a project's whose units
// are Jam's own: it is accepted with a work.key-prefix, stored with no
// tracker, and re-plans unchanged.
func TestPlanRequisitionerWithNoTracker(t *testing.T) {
	st := NewMemStore()
	files := cutoverFiles(donJam + "  gitlab-url: https://gl.example.com\n")
	files["connections/gh-don.yml"] = "kind: connection\nversion: 1\nservice: gitlab\ncred: gl-don-bot\n"
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	p, _ := st.GetProject("donuts")
	r := p.Requisitioner
	if r == nil || r.NamesTracker() || r.Connection != "" || r.PullRequests == "" || r.GitLabURL != "https://gl.example.com" || r.TrackerKind() != "" {
		t.Fatalf("stored = %+v", r)
	}
	if again := planOn(t, st, treeOf(t, files)); opOf(again, ConfigKindProject, "donuts").Action != ConfigUnchanged || len(again.Refusals) > 0 {
		t.Fatalf("re-plan: %+v, refusals %v", opOf(again, ConfigKindProject, "donuts"), again.Refusals)
	}
}

// A project that sets work.key-prefix and drops its tracker (its tracker
// fields, or its whole block) is one cutover action, with its units
// counted; a change that keeps the tracker is an update.
func TestPlanCutover(t *testing.T) {
	st := cutoverStore(t)
	p, _ := st.GetProject("donuts")
	env := ConfigEnv{ProjectUnits: func(project ident.ID) ProjectUnitCounts {
		if project != p.ID {
			t.Errorf("counted project %s", project)
		}
		return ProjectUnitCounts{Tracked: 812, Open: 64}
	}}
	for name, project := range map[string]string{
		"trackerless block": donJam,
		"no block":          "work: {key-prefix: DON}\n",
	} {
		plan := planEnv(t, st, cutoverFiles(project), env)
		op := opOf(plan, ConfigKindProject, "donuts")
		if len(plan.Refusals) > 0 || op.Action != ConfigCutover || op.Summary != "linear DON: 812 units, 64 open" {
			t.Errorf("%s: op %+v, refusals %v", name, op, plan.Refusals)
		}
		if len(plan.Cutovers) != 1 || plan.Cutovers[0].Project != p.ID || plan.Cutovers[0].KeyPrefix != "DON" || plan.Cutovers[0].Block.Linear == nil {
			t.Errorf("%s: cutovers %+v", name, plan.Cutovers)
		}
		if ConfigChanges(plan) != 1 {
			t.Errorf("%s: %d changes, want the cutover", name, ConfigChanges(plan))
		}
	}
	// The counts aren't in the digest: they move as the tracker is read.
	a := planEnv(t, st, cutoverFiles(donJam), env)
	b := planEnv(t, st, cutoverFiles(donJam), ConfigEnv{ProjectUnits: func(ident.ID) ProjectUnitCounts { return ProjectUnitCounts{Tracked: 1} }})
	if a.Digest != b.Digest {
		t.Error("the unit counts changed the digest")
	}
	if plan := planEnv(t, st, cutoverFiles(""), env); opOf(plan, ConfigKindProject, "donuts").Action != ConfigUpdate || len(plan.Cutovers) > 0 {
		t.Errorf("the block dropped, no prefix: op %+v, cutovers %+v", opOf(plan, ConfigKindProject, "donuts"), plan.Cutovers)
	}
	// Keeping the tracker is refused: Jam no longer reads it.
	if plan := planEnv(t, st, cutoverFiles("work: {key-prefix: DON}\n"+donTracker), env); !slices.Contains(plan.Refusals, noTracker) || len(plan.Cutovers) > 0 {
		t.Errorf("the tracker kept: refusals %v, cutovers %+v", plan.Refusals, plan.Cutovers)
	}
}

// The plan refuses a cutover whose last resync would fail, one whose key
// prefix another project's units have, and a tracker on a project whose
// units are Jam's own: a cutover is final.
func TestPlanCutoverRefusals(t *testing.T) {
	st := cutoverStore(t)
	p, _ := st.GetProject("donuts")
	ready := func(conn ident.ID) error {
		if conn != p.Requisitioner.Connection {
			t.Errorf("checked connection %s", conn)
		}
		return errors.New("a rate limit is in force until 2026-12-28T10:00:00Z")
	}
	plan := planEnv(t, st, cutoverFiles(donJam), ConfigEnv{CutoverReady: ready})
	want := "projects/donuts/project.yml: cutover: the last resync of linear DON would fail: a rate limit is in force until 2026-12-28T10:00:00Z"
	if !slices.Contains(plan.Refusals, want) {
		t.Errorf("refusals %v, want %q", plan.Refusals, want)
	}

	plan = planEnv(t, st, cutoverFiles(donJam), ConfigEnv{UnitKeyProjects: func(string) []string { return []string{"other"} }})
	want = "projects/donuts/project.yml: work.key-prefix: project other's units have keys DON-<n>"
	if !slices.Contains(plan.Refusals, want) {
		t.Errorf("refusals %v, want %q", plan.Refusals, want)
	}

	plan = planEnv(t, st, cutoverFiles("work: {key-prefix: don}\n"), ConfigEnv{})
	if !slices.ContainsFunc(plan.Refusals, func(r string) bool {
		return strings.Contains(r, `work.key-prefix: "don" isn't 1 to 10 capital letters`)
	}) {
		t.Errorf("refusals %v, want the prefix's", plan.Refusals)
	}

	applyPlan(t, st, planEnv(t, st, cutoverFiles(donJam), ConfigEnv{}))
	plan = planEnv(t, st, cutoverFiles("work: {key-prefix: DON}\n"+donTracker), ConfigEnv{})
	if !slices.Contains(plan.Refusals, noTracker) {
		t.Errorf("refusals %v, want %q", plan.Refusals, noTracker)
	}
}

// fakeCutovers is a CutoverRunner that records its calls and fails while
// fail is set.
type fakeCutovers struct {
	st    *MemStore
	fail  error
	calls []string
}

func (f *fakeCutovers) Cutover(_ context.Context, c CutoverPlan) (CutoverReport, error) {
	p, _ := f.st.GetProject(c.Name)
	f.calls = append(f.calls, "cutover "+c.Name+" tracker:"+p.Requisitioner.TrackerKind()) // the block is still the tracker's
	if f.fail != nil {
		return CutoverReport{}, f.fail
	}
	return CutoverReport{Project: c.Name, Tracker: c.Tracker(), Units: 3, Comments: 2, Dropped: []string{"DON-1: move to in-review"}}, nil
}

func (f *fakeCutovers) CutoverDone(project ident.ID, applied bool) {
	f.calls = append(f.calls, "done "+string(project)+map[bool]string{true: " applied", false: " failed"}[applied])
}

// An apply that cuts a project over runs its steps before it writes the
// project's new block, and ends them with whether it did; a failed step
// writes nothing, the project keeps its tracker, and the next apply runs
// them again.
func TestApplyCutover(t *testing.T) {
	st := cutoverStore(t)
	p, _ := st.GetProject("donuts")
	runner := &fakeCutovers{st: st, fail: errors.New("the last resync: rate limited")}
	env := allCreds
	env.Cutover = runner
	tr := treeOf(t, cutoverFiles(donJam))

	_, err := ApplyConfigTree(context.Background(), st, nil, tr, env, dirOpts(), nil, "local")
	if err == nil || !strings.Contains(err.Error(), "project donuts: cutover: the last resync: rate limited") {
		t.Fatalf("failed apply = %v", err)
	}
	if got, _ := st.GetProject("donuts"); got.Requisitioner == nil || !got.Requisitioner.NamesTracker() || got.Work.KeyPrefix != "" {
		t.Fatalf("after a failed step: %+v, %+v; want the tracker kept", got.Requisitioner, got.Work)
	}
	wantCalls := []string{"cutover donuts tracker:linear", "done " + string(p.ID) + " failed"}
	if !slices.Equal(runner.calls, wantCalls) {
		t.Fatalf("calls %v, want %v", runner.calls, wantCalls)
	}

	runner.fail, runner.calls = nil, nil
	res, err := ApplyConfigTree(context.Background(), st, nil, tr, env, dirOpts(), nil, "local")
	if err != nil || !res.Applied {
		t.Fatalf("retry = %+v, %v", res, err)
	}
	if got, _ := st.GetProject("donuts"); got.Requisitioner == nil || got.Requisitioner.NamesTracker() || got.Work.KeyPrefix != "DON" {
		t.Fatalf("after the cutover: %+v, %+v", got.Requisitioner, got.Work)
	}
	wantCalls = []string{"cutover donuts tracker:linear", "done " + string(p.ID) + " applied"}
	if !slices.Equal(runner.calls, wantCalls) {
		t.Fatalf("calls %v, want %v", runner.calls, wantCalls)
	}
	if len(res.Cutovers) != 1 || res.Cutovers[0].Units != 3 || res.Cutovers[0].Tracker != "linear DON" {
		t.Fatalf("reports %+v", res.Cutovers)
	}
	if line := CutoverLine(res.Cutovers[0]); line != "project donuts cut over from linear DON: 3 units, 2 comments copied, 1 outbox rows dropped (DON-1: move to in-review)" {
		t.Fatalf("line %q", line)
	}

	// A dry run (config diff) runs no step.
	runner.calls = nil
	if _, err := ApplyConfigTree(context.Background(), cutoverStore(t), nil, tr, env, ConfigApplyOptions{DryRun: true}, nil, "local"); err != nil || len(runner.calls) > 0 {
		t.Fatalf("dry run: %v, calls %v", err, runner.calls)
	}
}

// The console's Dispatch write can't cut a project over, or put one whose
// units are Jam's own back on a tracker; it sets a block with no tracker on
// a project with a key prefix.
func TestSetRequisitionerCutover(t *testing.T) {
	creds := func(string) bool { return true }
	st := cutoverStore(t)
	if err := st.SetProjectWork("donuts", ProjectWork{KeyPrefix: "DON"}); err != nil {
		t.Fatal(err)
	}
	none := &RequisitionerFile{Role: "jam-go", MaxConcurrent: 2}
	want := "dropping project donuts's tracker cuts it over to Jam's units; commit it to the config repo"
	for name, f := range map[string]*RequisitionerFile{"no tracker": none, "no block": nil} {
		if err := SetRequisitioner(st, "donuts", f, creds, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := st.SetProjectRequisitioner("donuts", nil); err != nil {
		t.Fatal(err)
	}
	if err := SetRequisitioner(st, "donuts", none, creds, nil); err != nil {
		t.Fatalf("a block with no tracker = %v", err)
	}
	back := &RequisitionerFile{Role: "jam-go", MaxConcurrent: 2, Connection: "linear-don", Linear: &LinearBlock{Team: "DON"}}
	if err := SetRequisitioner(st, "donuts", back, creds, nil); err == nil || err.Error() != "requisitioner.linear: Jam holds the units; remove the tracker (work-cutover.md)" {
		t.Errorf("back on a tracker: %v", err)
	}
	if err := st.SetProjectWork("donuts", ProjectWork{}); err != nil {
		t.Fatal(err)
	}
	if err := SetRequisitioner(st, "donuts", none, creds, nil); err == nil || !strings.Contains(err.Error(), "needs work.key-prefix") {
		t.Errorf("no key prefix: %v", err)
	}
}

// The cutover's rules are decided from the project's units, so splitting
// the change can't get around them: a project whose units are Jam's own
// keeps its key prefix and gets no tracker back, and a project whose block
// went without its cutover can't take a key prefix while units its tracker
// backs remain.
func TestPlanCutoverDecidedByUnits(t *testing.T) {
	own := ConfigEnv{ProjectUnits: func(ident.ID) ProjectUnitCounts { return ProjectUnitCounts{Own: 3} }}
	st := cutoverStore(t)
	applyPlan(t, st, planEnv(t, st, cutoverFiles(donJam), own))
	for name, tc := range map[string]struct{ project, want string }{
		"the prefix dropped":   {"", "projects/donuts/project.yml: work.key-prefix: project donuts's units are Jam's own (DON-<n>); it keeps its key prefix (work-cutover.md)"},
		"a tracker, no prefix": {donTracker, noTracker},
	} {
		plan := planEnv(t, st, cutoverFiles(tc.project), own)
		if !slices.ContainsFunc(plan.Refusals, func(r string) bool { return strings.HasPrefix(r, tc.want) }) {
			t.Errorf("%s: refusals %v, want %q", name, plan.Refusals, tc.want)
		}
	}

	tracked := ConfigEnv{ProjectUnits: func(ident.ID) ProjectUnitCounts { return ProjectUnitCounts{Tracked: 4, Open: 1} }}
	st = cutoverStore(t)
	applyPlan(t, st, planEnv(t, st, cutoverFiles(""), tracked)) // the block dropped, no prefix: as before
	for name, project := range map[string]string{"a trackerless block": donJam, "a prefix alone": "work: {key-prefix: DON}\n"} {
		plan := planEnv(t, st, cutoverFiles(project), tracked)
		op := opOf(plan, ConfigKindProject, "donuts")
		if len(plan.Refusals) > 0 || len(plan.Cutovers) != 1 || op.Action != ConfigCutover || op.Summary != "its tracker: 4 units, 1 open" {
			t.Errorf("%s: op %+v, refusals %v, cutovers %+v", name, op, plan.Refusals, plan.Cutovers)
		}
	}
	// No unit a tracker backs: the prefix is an update.
	if plan := planEnv(t, st, cutoverFiles(donJam), ConfigEnv{}); len(plan.Refusals) > 0 || len(plan.Cutovers) > 0 || opOf(plan, ConfigKindProject, "donuts").Action != ConfigUpdate {
		t.Errorf("no units: refusals %v, cutovers %+v", plan.Refusals, plan.Cutovers)
	}
	// Units a cutover converted before its apply failed: the next apply
	// cuts the project over still.
	part := ConfigEnv{ProjectUnits: func(ident.ID) ProjectUnitCounts { return ProjectUnitCounts{Tracked: 1, Own: 3} }}
	if plan := planEnv(t, st, cutoverFiles(donJam), part); len(plan.Refusals) > 0 || len(plan.Cutovers) != 1 {
		t.Errorf("partly converted: refusals %v, cutovers %+v", plan.Refusals, plan.Cutovers)
	}
}

// A project whose block went without its cutover, and which still has units
// a tracker backs, done and canceled ones included, takes a key prefix by
// the config plan as a cutover: with no tracker to read, the apply appends
// unit.cutover to each of them, and to a unit with no project that blocks
// one, from its state as it is.
func TestApplyCutoverWithNoTracker(t *testing.T) {
	ctx := context.Background()
	st := cutoverStore(t)
	p, _ := st.GetProject("donuts")
	conn := string(p.Requisitioner.Connection)
	units := NewMemUnitStore(nil, nil)
	unit := func(project ident.ID, key string, st UnitStatus, labels []string, blockers ...ident.ID) UnitState {
		t.Helper()
		u, err := units.CreateRef(ctx, project, &UnitRef{Connection: conn, Key: key, Issue: "uuid-" + key}, false)
		if err != nil {
			t.Fatal(err)
		}
		d := IssueObservedData{Updated: minute(1), Status: &st, Labels: &labels}
		if len(blockers) > 0 {
			d.Blockers = &blockers
		}
		if u, err = units.Append(ctx, u.ID, NewUnitEvent("linear", minute(1), d)); err != nil {
			t.Fatal(err)
		}
		return u
	}
	blocker := unit("", "DON-9", UnitTodo, nil)
	// Its owner: label names a member; its page: labels a page the books had
	// and one they never had.
	open := unit(p.ID, "DON-1", UnitReady, []string{"dispatch:go", "bug", "owner:bob", "owner:ann", "page:help/start.md", "page:help/gone.md"}, blocker.ID)
	done := unit(p.ID, "DON-2", UnitDone, nil)
	canceled := unit(p.ID, "DON-3", UnitCanceled, nil)

	// The block goes with no prefix, as before: the tracker is gone.
	env := allCreds
	env.ProjectUnits = func(project ident.ID) ProjectUnitCounts { return CountProjectUnits(units, project) }
	applyPlan(t, st, planEnv(t, st, cutoverFiles(""), env))
	if p, _ = st.GetProject("donuts"); p.Requisitioner != nil {
		t.Fatalf("block = %+v", p.Requisitioner)
	}

	tr := treeOf(t, cutoverFiles(donJam))
	dry := dirOpts()
	dry.DryRun = true
	res, err := ApplyConfigTree(ctx, st, nil, tr, env, dry, nil, "local")
	if op := opOf(res.Plan, ConfigKindProject, "donuts"); err != nil || len(res.Plan.Refusals) > 0 || op.Action != ConfigCutover || op.Summary != "its tracker: 3 units, 1 open" {
		t.Fatalf("plan: op %+v, refusals %v, %v", op, res.Plan.Refusals, err)
	}

	var kicked int
	member := func(project ident.ID, owner string) bool { return project == p.ID && owner == "user:ann" }
	units.CheckOwners(member)
	bks := books.NewMem(nil)
	if _, err := bks.Replace(ctx, string(p.ID), books.Set{Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
	if err := bks.SwitchToTree(ctx, string(p.ID), nil, nil, nil, nil, []books.PageAlias{{Folder: "help", Path: "start", Label: "help/start.md", Page: "p1"}}); err != nil {
		t.Fatal(err)
	}
	env.Cutover = &UnitCutover{Units: units, Owners: member, PageAlias: bks.PageAliasByLabel, Applied: func() { kicked++ }}
	res, err = ApplyConfigTree(ctx, st, nil, tr, env, dirOpts(), nil, "local")
	if err != nil || !res.Applied {
		t.Fatalf("apply = %+v, %v", res, err)
	}
	if len(res.Cutovers) != 1 || res.Cutovers[0].Units != 4 || res.Cutovers[0].Tracker != "its tracker" {
		t.Errorf("cutovers %+v", res.Cutovers)
	}
	if p, _ = st.GetProject("donuts"); p.Work.KeyPrefix != "DON" || namesTracker(p) {
		t.Errorf("after: %+v, %+v", p.Work, p.Requisitioner)
	}
	if kicked != 1 {
		t.Errorf("the Requisitioners were kicked %d times, want 1", kicked)
	}
	for _, want := range []struct {
		u      UnitState
		status UnitStatus
		lane   UnitLane
	}{{open, UnitTodo, LaneAutonomous}, {done, UnitDone, ""}, {canceled, UnitCanceled, ""}, {blocker, UnitTodo, ""}} {
		got, _ := units.Unit(want.u.ID)
		if !got.Own() || got.Status != want.status || got.Lane != want.lane || got.Project != p.ID || got.Imported == nil || got.Imported.Key != want.u.Key() {
			t.Errorf("unit %s: own %v, %+v", want.u.Key(), got.Own(), got)
		}
	}
	// The member owns it, the page the books had is one of its pages, and
	// the rest stay labels.
	if got, _ := units.Unit(open.ID); got.Owner != "user:ann" || !slices.Equal(got.Pages, []string{"p1"}) || !slices.Equal(got.Labels, []string{"bug", "owner:bob", "page:help/gone.md"}) {
		t.Errorf("unit DON-1: owner %q, pages %q, labels %q", got.Owner, got.Pages, got.Labels)
	}
	if got := CountProjectUnits(units, p.ID); got.Tracked != 0 || got.Own != 4 {
		t.Errorf("counts after = %+v", got)
	}
	// Re-planned, the tree is unchanged.
	if again := planEnv(t, st, cutoverFiles(donJam), env); len(again.Refusals) > 0 || opOf(again, ConfigKindProject, "donuts").Action != ConfigUnchanged {
		t.Errorf("re-plan: %+v, refusals %v", opOf(again, ConfigKindProject, "donuts"), again.Refusals)
	}
}

// The console's writes are held to the same rules, by the units store.
func TestCheckWorkWrite(t *testing.T) {
	st := cutoverStore(t)
	p, _ := st.GetProject("donuts")
	units := NewMemUnitStore(nil, nil)
	if _, err := units.CreateRef(context.Background(), p.ID, &UnitRef{Connection: string(p.Requisitioner.Connection), Key: "DON-1", Issue: "uuid-1"}, false); err != nil {
		t.Fatal(err)
	}
	// Its block removed with no prefix, as before; then a prefix alone.
	if err := SetRequisitioner(st, "donuts", nil, allCreds.CredExists, units); err != nil {
		t.Fatalf("removing the block = %v", err)
	}
	p, _ = st.GetProject("donuts")
	now := p
	now.Work = ProjectWork{KeyPrefix: "DON"}
	if err := CheckWorkWrite(p, now, units); err == nil || !strings.Contains(err.Error(), "still has 1 units a tracker backs, so setting work.key-prefix cuts it over to Jam's units; commit it to the config repo") {
		t.Fatalf("a prefix with tracked units = %v", err)
	}
	if err := CheckWorkWrite(p, now, nil); err != nil {
		t.Fatalf("a prefix with no units = %v", err)
	}
	// A cut-over project: its prefix stays, and no tracker comes back.
	cut := now
	cut.Requisitioner = &ProjectRequisitioner{Role: "jam-go", MaxConcurrent: 1}
	ownUnits := NewMemUnitStore(nil, nil)
	ownUnits.KeyPrefixes(func(ident.ID) (string, bool) { return "DON", true })
	if _, err := ownUnits.Create(context.Background(), p.ID, UnitFields{Title: "mine"}, "user:ann"); err != nil {
		t.Fatal(err)
	}
	// A cutover that converted every unit, then failed at the write, has no
	// tracked unit left: the refusal says so.
	if err := CheckWorkWrite(p, now, ownUnits); err == nil || !strings.Contains(err.Error(), "project donuts has 1 units a cutover converted before its apply failed, so setting work.key-prefix ends that cutover; commit it to the config repo") {
		t.Errorf("a prefix after a failed cutover = %v", err)
	}
	noPrefix := cut
	noPrefix.Work = ProjectWork{}
	if err := CheckWorkWrite(cut, noPrefix, ownUnits); err == nil || !strings.Contains(err.Error(), "keeps its key prefix") {
		t.Errorf("dropping the prefix = %v", err)
	}
	back := noPrefix
	back.Requisitioner = &ProjectRequisitioner{Role: "jam-go", MaxConcurrent: 1, Connection: "con_x", Linear: &LinearBlock{Team: "DON"}}
	if err := CheckWorkWrite(noPrefix, back, ownUnits); err == nil || !strings.Contains(err.Error(), "a cutover is final") {
		t.Errorf("a tracker after the prefix went = %v", err)
	}
}

// readyAfter is a CutoverReady that fails once the runner has run: the
// steps' reads met a rate limit.
type readyAfter struct{ r *fakeCutovers }

func (a readyAfter) ready(ident.ID) error {
	if len(a.r.calls) > 0 {
		return errors.New("a rate limit is in force")
	}
	return nil
}

// A rate limit the steps meet doesn't refuse the write after them: the
// re-plan doesn't check readiness.
func TestApplyCutoverRateLimitedDuringTheSteps(t *testing.T) {
	st := cutoverStore(t)
	runner := &fakeCutovers{st: st}
	env := allCreds
	env.Cutover, env.CutoverReady = runner, readyAfter{runner}.ready
	res, err := ApplyConfigTree(context.Background(), st, nil, treeOf(t, cutoverFiles(donJam)), env, dirOpts(), nil, "local")
	if err != nil || !res.Applied {
		t.Fatalf("apply = %+v, %v", res, err)
	}
	if p, _ := st.GetProject("donuts"); namesTracker(p) {
		t.Fatalf("still on its tracker: %+v", p.Requisitioner)
	}
}
