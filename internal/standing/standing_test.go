package standing

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/allocator"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// fakeWorld is the roster, the registry and the supervisor: Raise adds a Live
// instance (unless the actor id is set to fail), Teardown removes it.
type fakeWorld struct {
	roles     map[string][]jam.Role // project → roles
	insts     map[string]jam.Instance
	raised    []jam.RaiseSpec
	torn      []string
	purged    []string        // successful PurgeState ids, in order
	forgot    []string        // ForgetRecord ids, in order
	state     map[string]bool // actor ids with persisted state (a standing raise creates it)
	failPurge map[string]bool // PurgeState of these ids fails
	failTear  map[string]bool // Teardown of these ids fails
	failRaise map[string]bool
	tag       string   // the image tag Raise records (the "current" image)
	dropped   []string // DropUpgrade ids, in order
	// pins maps "project/role/name" to the manager its session is pinned to.
	pins map[string]string
	// sessions is the standing-session map, keyed "project/role/name".
	sessions map[string]string
	// renamed maps a renamed project's name to the name its id was made from.
	renamed map[string]string
	// managerDown makes every PurgeState error as fleet.Router does with an
	// unrelated manager down, after purging the state it can reach.
	managerDown bool
}

// LookupName gives every project a fake id: "prj-<name>" (the name it had
// before any rename); a renamed-away name has none.
func (w *fakeWorld) LookupName(k ident.Kind, name string) (ident.ID, bool) {
	if k != ident.Project {
		return "", false
	}
	if orig, ok := w.renamed[name]; ok {
		return ident.ID("prj-" + orig), true
	}
	for _, orig := range w.renamed {
		if orig == name {
			return "", false
		}
	}
	return ident.ID("prj-" + name), true
}

// Resolve is LookupName's inverse.
func (w *fakeWorld) Resolve(id ident.ID) (jam.Entry, bool) {
	orig, ok := strings.CutPrefix(string(id), "prj-")
	if !ok {
		return jam.Entry{}, false
	}
	name := orig
	for n, o := range w.renamed {
		if o == orig {
			name = n
		}
	}
	if got, ok := w.LookupName(ident.Project, name); !ok || got != id {
		return jam.Entry{}, false
	}
	return jam.Entry{ID: id, Kind: ident.Project, Name: name, Status: jam.StatusLive}, true
}

// rename renames project from to to, keeping its id and roles.
func (w *fakeWorld) rename(from, to string) {
	orig := from
	if o, ok := w.renamed[from]; ok {
		orig = o
		delete(w.renamed, from)
	}
	w.renamed[to] = orig
	w.roles[to] = w.roles[from]
	delete(w.roles, from)
}

func sessKey(project ident.ID, role, name string) string {
	return strings.TrimPrefix(string(project), "prj-") + "/" + role + "/" + name
}

func (w *fakeWorld) StandingSessionID(project ident.ID, role, name string) (string, bool) {
	id, ok := w.sessions[sessKey(project, role, name)]
	return id, ok
}

func (w *fakeWorld) PutStandingSession(project ident.ID, role, name, id string) error {
	w.sessions[sessKey(project, role, name)] = id
	return nil
}

func (w *fakeWorld) RemoveStandingSession(project ident.ID, role, name string) error {
	delete(w.sessions, sessKey(project, role, name))
	return nil
}

func (w *fakeWorld) ListStandingSessions() []jam.StandingSessionRef {
	var out []jam.StandingSessionRef
	for k, id := range w.sessions {
		p, rest, _ := strings.Cut(k, "/")
		role, name, _ := strings.Cut(rest, "/")
		out = append(out, jam.StandingSessionRef{ProjectID: ident.ID("prj-" + p), Role: role, Name: name, SessionID: id, Manager: w.pins[k]})
	}
	return out
}

func newWorld() *fakeWorld {
	return &fakeWorld{roles: map[string][]jam.Role{}, insts: map[string]jam.Instance{}, failRaise: map[string]bool{},
		state: map[string]bool{}, failPurge: map[string]bool{}, failTear: map[string]bool{}, sessions: map[string]string{}, renamed: map[string]string{}}
}

func (w *fakeWorld) ListProjects() []string {
	var out []string
	for p := range w.roles {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

func (w *fakeWorld) ListRoles(project string) []jam.Role { return w.roles[project] }

func (w *fakeWorld) ListInstances() []jam.Instance {
	var out []jam.Instance
	for _, i := range w.insts {
		out = append(out, i)
	}
	return out
}

func (w *fakeWorld) Raise(_ context.Context, spec jam.RaiseSpec) (jam.Instance, string, string, error) {
	w.raised = append(w.raised, spec)
	if w.failRaise[spec.ActorID] {
		return jam.Instance{}, "", "", errors.New("launch failed")
	}
	// The real supervisor stores the project's id (1b-2a).
	pid, _ := w.LookupName(ident.Project, spec.Project)
	inst := jam.Instance{ActorID: spec.ActorID, Project: string(pid), Role: spec.Role, Name: spec.Name, Owner: spec.Owner, SessionKind: spec.SessionKind, Phase: jam.PhaseLive, ImageTag: w.tag}
	w.insts[spec.ActorID] = inst
	if spec.SessionKind == jam.SessionKindStanding {
		w.state[spec.ActorID] = true
	}
	return inst, "tok", "secret", nil
}

func (w *fakeWorld) Teardown(_ context.Context, id string) error {
	if w.failTear[id] {
		return errors.New("teardown failed")
	}
	w.torn = append(w.torn, id)
	delete(w.insts, id)
	return nil
}

// PurgeState refuses state still in use by a live cove, like docker.
func (w *fakeWorld) PurgeState(_ context.Context, id string) error {
	// A container holds the volumes while its instance runs; a recovering
	// one's studio is gone, so nothing holds them.
	if inst, live := w.insts[id]; live && inst.Phase != jam.PhaseRecovering || w.failPurge[id] {
		return errors.New("volume in use")
	}
	delete(w.state, id)
	w.purged = append(w.purged, id)
	if w.managerDown {
		return fmt.Errorf("%w: other", jam.ErrManagerUnavailable)
	}
	return nil
}

func (w *fakeWorld) ForgetRecord(id string) { w.forgot = append(w.forgot, id) }

func (w *fakeWorld) DropUpgrade(id string) { w.dropped = append(w.dropped, id) }

func (w *fakeWorld) StateOwners(context.Context) ([]string, error) {
	var out []string
	for id := range w.state {
		out = append(out, id)
	}
	slices.Sort(out)
	return out, nil
}

// declare sets project/role's standing declarations, each mapped (as the
// registry migration seeds existing declarations) to its pre-registry id
// unless already mapped. declareNew leaves the map alone.
func (w *fakeWorld) declare(project, role string, ss ...jam.StandingSession) {
	for _, s := range ss {
		k := project + "/" + role + "/" + s.Name
		if _, ok := w.sessions[k]; !ok {
			w.sessions[k] = jam.StandingActorID(project, role, s.Name)
		}
	}
	w.declareNew(project, role, ss...)
}

func (w *fakeWorld) declareNew(project, role string, ss ...jam.StandingSession) {
	rs := w.roles[project]
	for i := range rs {
		if rs[i].Name == role {
			rs[i].Allocation.Standing = ss
			return
		}
	}
	w.roles[project] = append(rs, jam.Role{Name: role, Allocation: jam.RoleAllocation{Standing: ss}})
}

type fakeGranter struct {
	deny     bool
	err      error
	grants   []allocator.Request
	releases []string
}

func (g *fakeGranter) Grant(_ context.Context, req allocator.Request) (bool, error) {
	g.grants = append(g.grants, req)
	return !g.deny && g.err == nil, g.err
}

func (g *fakeGranter) RecordRelease(_ context.Context, project, role, id string) error {
	g.releases = append(g.releases, id)
	return nil
}

func kit() (*Reconciler, *fakeWorld, *fakeGranter, func(time.Duration)) {
	w, g := newWorld(), &fakeGranter{}
	r := New(w, w, g, w, 0, nil)
	now := time.Unix(1_000_000, 0)
	r.now = func() time.Time { return now }
	return r, w, g, func(d time.Duration) { now = now.Add(d) }
}

var bot = jam.StandingSession{Name: "alice-bot", Prompt: "review every PR"}

const botID = "standing-acme-reviewer-alice-bot"

// A declared name with no cove is granted (standing, by name) and raised with
// the preamble, under its per-name actor id.
func TestTick_RaisesDeclaredName(t *testing.T) {
	r, w, g, _ := kit()
	w.declare("acme", "reviewer", bot)
	r.Tick(context.Background())

	want := allocator.Request{Project: "acme", Role: "reviewer", ReservationID: botID, Kind: allocator.SessionStanding, Name: "alice-bot"}
	if len(g.grants) != 1 || g.grants[0] != want {
		t.Fatalf("grants = %+v, want [%+v]", g.grants, want)
	}
	if len(w.raised) != 1 {
		t.Fatalf("raised = %+v, want one", w.raised)
	}
	spec := w.raised[0]
	if spec.ActorID != botID || spec.Project != "acme" || spec.Role != "reviewer" || spec.Name != "alice-bot" || spec.SessionKind != jam.SessionKindStanding || spec.Owner != "" {
		t.Fatalf("spec = %+v", spec)
	}
	// The declared prompt is delivered as-is; the standing preamble is now the
	// Boilerplate layer of the session context (sessionctx).
	wantPrompt := "review every PR"
	if spec.Prompt != wantPrompt {
		t.Fatalf("prompt =\n%s\nwant\n%s", spec.Prompt, wantPrompt)
	}
}

// A live cove is left alone: no grant, no raise.
func TestTick_LiveLeftAlone(t *testing.T) {
	r, w, g, _ := kit()
	w.declare("acme", "reviewer", bot)
	r.Tick(context.Background())
	r.Tick(context.Background())
	if len(g.grants) != 1 || len(w.raised) != 1 || len(w.torn) != 0 {
		t.Fatalf("second tick acted on a live cove: grants=%d raised=%d torn=%v", len(g.grants), len(w.raised), w.torn)
	}
}

// A cove that died (its instance is gone) is raised again under the same id.
func TestTick_DeadRaisedAgainSameID(t *testing.T) {
	r, w, g, _ := kit()
	w.declare("acme", "reviewer", bot)
	r.Tick(context.Background())
	delete(w.insts, botID) // the Supervisor reaped it (teardown released its reservation)
	r.Tick(context.Background())
	if len(w.raised) != 2 || w.raised[1].ActorID != botID || len(g.grants) != 2 {
		t.Fatalf("want a second raise under %s; raised=%+v grants=%d", botID, w.raised, len(g.grants))
	}
	if len(w.purged) != 0 || !w.state[botID] || len(w.forgot) != 0 {
		t.Fatalf("a restart must keep the session's state and record; purged %v, forgot %v", w.purged, w.forgot)
	}
}

// Reset tears the cove down, purges its state and ends the session, keeping
// the declaration; the next tick starts a new session (a new id, so a new
// inbox and fresh volumes).
func TestReset_PurgesAndReRaises(t *testing.T) {
	r, w, _, _ := kit()
	ctx := context.Background()
	w.declare("acme", "reviewer", bot)
	r.Tick(ctx)
	if err := r.ResetStanding(ctx, "acme", "reviewer", "alice-bot"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(w.torn, []string{botID}) || !slices.Equal(w.purged, []string{botID}) {
		t.Fatalf("torn=%v purged=%v; want both [%s]", w.torn, w.purged, botID)
	}
	if !slices.Equal(w.forgot, []string{botID}) {
		t.Fatalf("forgot = %v; a reset starts from an empty record", w.forgot)
	}
	r.Tick(ctx)
	if len(w.raised) != 2 || w.raised[1].ActorID == botID || !strings.HasPrefix(w.raised[1].ActorID, "ses_") {
		t.Fatalf("want a new session raised after reset; raised=%+v", w.raised)
	}
	if id, _ := w.StandingSessionID("prj-acme", "reviewer", "alice-bot"); id != w.raised[1].ActorID {
		t.Fatalf("map = %q, want the new session %q", id, w.raised[1].ActorID)
	}
	// The new session then survives restarts like any other.
	delete(w.insts, w.raised[1].ActorID)
	r.Tick(ctx)
	if len(w.raised) != 3 || w.raised[2].ActorID != w.raised[1].ActorID {
		t.Fatalf("a restart must keep the session; raised=%+v", w.raised)
	}
}

// A declaration made after the map was seeded starts with a minted session id;
// dismissing it drops its entry and sweeps its state.
func TestNewDeclarationMintsSession(t *testing.T) {
	r, w, _, _ := kit()
	ctx := context.Background()
	w.declareNew("acme", "reviewer", bot)
	r.Tick(ctx)
	if len(w.raised) != 1 || !strings.HasPrefix(w.raised[0].ActorID, "ses_") {
		t.Fatalf("raised = %+v", w.raised)
	}
	id := w.raised[0].ActorID
	w.declareNew("acme", "reviewer") // dismissed
	r.Tick(ctx)                      // tears down
	r.Tick(ctx)                      // sweeps
	if _, ok := w.StandingSessionID("prj-acme", "reviewer", "alice-bot"); ok {
		t.Fatal("a dismissed declaration's entry must go")
	}
	if w.state[id] {
		t.Fatalf("the dismissed session's state must be swept; purged %v", w.purged)
	}
	// Declaring the same name again starts a new session, never the old one.
	w.declareNew("acme", "reviewer", bot)
	r.Tick(ctx)
	if last := w.raised[len(w.raised)-1].ActorID; last == id {
		t.Fatal("a re-declared name must not resume the dismissed session")
	}
}

// A reset clears the name's raise backoff: a reset name is raised on the next
// tick even mid-backoff.
func TestReset_ClearsBackoff(t *testing.T) {
	r, w, _, _ := kit()
	ctx := context.Background()
	w.declare("acme", "reviewer", bot)
	w.failRaise[botID] = true
	r.Tick(ctx) // fails → backing off
	w.failRaise[botID] = false
	if err := r.ResetStanding(ctx, "acme", "reviewer", "alice-bot"); err != nil {
		t.Fatal(err)
	}
	r.Tick(ctx)
	id, _ := w.StandingSessionID("prj-acme", "reviewer", "alice-bot")
	if _, ok := w.insts[id]; !ok || id == botID {
		t.Fatal("reset must start a new session, raised at once; not raised")
	}
}

// A reset whose purge fails stays pending: the name is not raised (it would
// re-attach the old state), and each tick retries until the purge succeeds;
// then the name is raised in that same tick.
func TestReset_PendingRetriedNotRaised(t *testing.T) {
	r, w, _, _ := kit()
	ctx := context.Background()
	w.declare("acme", "reviewer", bot)
	r.Tick(ctx)
	w.failPurge[botID] = true
	if err := r.ResetStanding(ctx, "acme", "reviewer", "alice-bot"); err == nil {
		t.Fatal("want a pending error")
	}
	r.Tick(ctx)
	r.Tick(ctx)
	if len(w.raised) != 1 {
		t.Fatalf("a pending reset must not be raised; raised=%+v", w.raised)
	}
	w.failPurge[botID] = false
	r.Tick(ctx)
	if !slices.Equal(w.purged, []string{botID}) || len(w.raised) != 2 {
		t.Fatalf("purged=%v raised=%d; want the retry to purge then raise", w.purged, len(w.raised))
	}
}

// The sweep purges the state of a name no longer declared even when it has no
// cove (dismissed while down), and keeps retrying a purge that failed.
func TestSweep_PurgesUndeclaredState(t *testing.T) {
	r, w, _, _ := kit()
	ctx := context.Background()
	w.declare("acme", "reviewer", bot)
	w.state["standing-old-gone-x"] = true // dismissed while down
	w.state[botID] = true
	w.failPurge["standing-old-gone-x"] = true
	r.Tick(ctx)
	if len(w.purged) != 0 {
		t.Fatalf("purged %v; a failed purge and a declared name's state must stay", w.purged)
	}
	w.failPurge["standing-old-gone-x"] = false
	r.Tick(ctx)
	if !slices.Equal(w.purged, []string{"standing-old-gone-x"}) || !w.state[botID] {
		t.Fatalf("purged=%v state=%v", w.purged, w.state)
	}
}

// A purge that reaches the state's owner but errors because an unrelated
// manager is down still forgets the record once no available manager lists
// the id: the next pass no longer sees it, so it would leak (COV-1316).
func TestSweep_ForgetsRecordWithUnrelatedManagerDown(t *testing.T) {
	r, w, _, _ := kit()
	ctx := context.Background()
	w.state["ses_gone"] = true
	w.state["ses_stuck"] = true
	w.failPurge["ses_stuck"] = true
	w.managerDown = true
	r.Tick(ctx)
	if !slices.Equal(w.purged, []string{"ses_gone"}) || !slices.Equal(w.forgot, []string{"ses_gone"}) {
		t.Fatalf("purged=%v forgot=%v; want ses_gone's state purged and record forgotten, ses_stuck's kept", w.purged, w.forgot)
	}
}

// Every session keeps state now (uniform sessions): the sweep never purges
// the state of a session that still has an instance — a live or recovering
// ticket session — only once it is gone.
func TestSweep_SkipsLiveSessionsState(t *testing.T) {
	r, w, _, _ := kit()
	ctx := context.Background()
	w.state["ses_worker"] = true
	w.insts["ses_worker"] = jam.Instance{ActorID: "ses_worker", Project: "acme", Role: "worker", Unit: "AET-1", Phase: jam.PhaseRecovering}
	r.Tick(ctx)
	if len(w.purged) != 0 {
		t.Fatalf("purged %v; a session with an instance keeps its state", w.purged)
	}
	delete(w.insts, "ses_worker")
	r.Tick(ctx)
	if !slices.Equal(w.purged, []string{"ses_worker"}) {
		t.Fatalf("purged = %v; want the gone session's state", w.purged)
	}
}

// A raise in flight has its identity enrolled and its volumes created before
// its instance is recorded: the sweep spares state whose session has an
// identity.
func TestSweep_SkipsStateOfARaiseInFlight(t *testing.T) {
	r, w, _, _ := kit()
	actors := &fakeActors{ids: map[string]bool{"ses_new": true}}
	r.SetActors(actors)
	w.state["ses_new"] = true
	r.Tick(context.Background())
	if len(w.purged) != 0 {
		t.Fatalf("purged %v; a session being raised keeps its state", w.purged)
	}
}

// State in use by a cove that failed to tear down is skipped, then purged
// once the teardown succeeds.
func TestSweep_SkipsInUseState(t *testing.T) {
	r, w, _, _ := kit()
	ctx := context.Background()
	w.declare("acme", "reviewer", bot)
	r.Tick(ctx)
	w.declare("acme", "reviewer")
	w.failTear[botID] = true
	r.Tick(ctx)
	if len(w.purged) != 0 {
		t.Fatalf("in-use state purged: %v", w.purged)
	}
	w.failTear[botID] = false
	r.Tick(ctx)
	if !slices.Equal(w.purged, []string{botID}) {
		t.Fatalf("purged = %v", w.purged)
	}
}

// A raise failure releases the grant and backs off: no retry before the
// backoff, a retry after it, doubling each failure, capped at 30m, and reset
// once the name has a live cove.
func TestTick_RaiseFailureReleasesAndBacksOff(t *testing.T) {
	r, w, g, advance := kit()
	w.declare("acme", "reviewer", bot)
	w.failRaise[botID] = true
	ctx := context.Background()

	r.Tick(ctx)
	if len(w.raised) != 1 || !slices.Equal(g.releases, []string{botID}) {
		t.Fatalf("first failure: raised=%d releases=%v; want 1 raise and its release", len(w.raised), g.releases)
	}

	// Expected delay after the k-th failure: 30s, 1m, 2m, …, capped at 30m.
	delays := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 30 * time.Minute, 30 * time.Minute}
	for k, d := range delays {
		raises := len(w.raised)
		advance(d - time.Second)
		r.Tick(ctx)
		if len(w.raised) != raises {
			t.Fatalf("failure %d: retried %v in, before the %v backoff", k+1, d-time.Second, d)
		}
		advance(time.Second)
		r.Tick(ctx)
		if len(w.raised) != raises+1 {
			t.Fatalf("failure %d: not retried after the %v backoff", k+1, d)
		}
	}
	if len(g.releases) != len(w.raised) {
		t.Fatalf("every failed raise must release its grant: raises=%d releases=%d", len(w.raised), len(g.releases))
	}

	// Recovery resets the backoff: once live, a later death is retried at once.
	w.failRaise[botID] = false
	advance(30 * time.Minute)
	r.Tick(ctx)
	if _, ok := w.insts[botID]; !ok {
		t.Fatal("not raised after the capped backoff")
	}
	r.Tick(ctx) // sees it live
	delete(w.insts, botID)
	raises := len(w.raised)
	r.Tick(ctx)
	if len(w.raised) != raises+1 {
		t.Fatal("backoff not reset after the name had a live cove")
	}
}

// Each failed raise counts in the session's start streak, which a raise
// ends; a backed-off pass (no raise attempted) doesn't count.
func TestTick_RecordsStartFailures(t *testing.T) {
	r, w, _, advance := kit()
	starts := jam.NewFailStreaks()
	r.SetStartFailures(starts)
	w.declare("acme", "reviewer", bot)
	w.failRaise[botID] = true
	ctx := context.Background()
	r.Tick(ctx)
	r.Tick(ctx) // backing off: no attempt
	if n := starts.Count(botID); n != 1 {
		t.Fatalf("after one failed raise: streak %d, want 1", n)
	}
	advance(30 * time.Second)
	r.Tick(ctx)
	if n := starts.Count(botID); n != 2 {
		t.Fatalf("after two failed raises: streak %d, want 2", n)
	}
	w.failRaise[botID] = false
	advance(time.Minute)
	r.Tick(ctx)
	if n := starts.Count(botID); n != 0 {
		t.Fatalf("after a raise: streak %d, want 0", n)
	}

	// A pass that finds the session live ends a streak, as does the
	// teardown of a dismissed session.
	starts.Fail(botID)
	r.Tick(ctx)
	if n := starts.Count(botID); n != 0 {
		t.Fatalf("after a pass that found it live: streak %d, want 0", n)
	}
	starts.Fail(botID)
	w.declare("acme", "reviewer")
	r.Tick(ctx)
	if _, ok := w.insts[botID]; ok {
		t.Fatal("dismissed session not torn down")
	}
	if n := starts.Count(botID); n != 0 {
		t.Fatalf("after the dismissed session's teardown: streak %d, want 0", n)
	}
}

// Backoff is per name: one failing name doesn't delay another.
func TestTick_BackoffPerName(t *testing.T) {
	r, w, _, _ := kit()
	other := jam.StandingSession{Name: "bob-bot", Prompt: "triage"}
	w.declare("acme", "reviewer", bot)
	w.failRaise[botID] = true
	r.Tick(context.Background())
	w.declare("acme", "reviewer", bot, other)
	r.Tick(context.Background())
	if _, ok := w.insts["standing-acme-reviewer-bob-bot"]; !ok {
		t.Fatalf("bob-bot not raised while alice-bot backs off; raised=%+v", w.raised)
	}
}

// A removed name's cove is torn down, as is one whose role is gone.
func TestTick_DismissedTornDown(t *testing.T) {
	r, w, _, _ := kit()
	other := jam.StandingSession{Name: "bob-bot", Prompt: "triage"}
	w.declare("acme", "reviewer", bot, other)
	w.declare("acme", "triager", jam.StandingSession{Name: "t", Prompt: "p"})
	r.Tick(context.Background())
	if len(w.insts) != 3 {
		t.Fatalf("want 3 coves, got %d", len(w.insts))
	}

	w.declare("acme", "reviewer", other) // alice-bot removed
	w.roles["acme"] = slices.DeleteFunc(w.roles["acme"], func(ro jam.Role) bool { return ro.Name == "triager" })
	r.Tick(context.Background())
	slices.Sort(w.torn)
	if want := []string{botID, "standing-acme-triager-t"}; !slices.Equal(w.torn, want) {
		t.Fatalf("torn = %v, want %v", w.torn, want)
	}
	// Dismissal (a name removed, a role gone) deletes the session's state in
	// the same pass, once its cove is gone.
	slices.Sort(w.purged)
	if !slices.Equal(w.purged, w.torn) {
		t.Fatalf("purged = %v, want every dismissed session %v", w.purged, w.torn)
	}
	// Its record goes too: a re-declared name starts from an empty one.
	if slices.Sort(w.forgot); !slices.Equal(slices.Compact(w.forgot), w.torn) {
		t.Fatalf("forgot = %v, want every dismissed session %v", w.forgot, w.torn)
	}
	if _, ok := w.insts["standing-acme-reviewer-bob-bot"]; !ok {
		t.Fatal("a still-declared name was torn down")
	}
}

// A denied (or failed) grant raises nothing and doesn't back off.
func TestTick_DeniedGrantDoesNotRaise(t *testing.T) {
	for name, g := range map[string]*fakeGranter{"denied": {deny: true}, "error": {err: errors.New("db down")}} {
		w := newWorld()
		r := New(w, w, g, w, 0, nil)
		w.declare("acme", "reviewer", bot)
		r.Tick(context.Background())
		r.Tick(context.Background())
		if len(w.raised) != 0 || len(g.releases) != 0 {
			t.Fatalf("%s: raised=%+v releases=%v; want nothing", name, w.raised, g.releases)
		}
		if len(g.grants) != 2 {
			t.Fatalf("%s: grants=%d; want a retry every tick (no backoff)", name, len(g.grants))
		}
	}
}

// Ephemeral and personal coves are never touched, and a standing id held by
// something else is not raised over.
func TestTick_IgnoresOtherKinds(t *testing.T) {
	r, w, g, _ := kit()
	w.insts["cove-1"] = jam.Instance{ActorID: "cove-1", Project: "acme", Role: "reviewer", Unit: "AET-1", Phase: jam.PhaseLive}
	w.insts["personal-alice-1"] = jam.Instance{ActorID: "personal-alice-1", Project: "acme", Role: "reviewer", Owner: "alice", SessionKind: jam.SessionKindPersonal, Phase: jam.PhaseLive}
	w.insts[botID] = jam.Instance{ActorID: botID, Project: "acme", Role: "reviewer", SessionKind: jam.SessionKindPersonal, Phase: jam.PhaseLive}
	w.declare("acme", "reviewer", bot)
	r.Tick(context.Background())
	if len(w.torn) != 0 || len(w.raised) != 0 || len(g.grants) != 0 {
		t.Fatalf("touched other kinds: torn=%v raised=%+v grants=%+v", w.torn, w.raised, g.grants)
	}
}

// signalWorld signals each raise, so a test can wait on Run's goroutine.
type signalWorld struct {
	*fakeWorld
	raisedCh chan struct{}
}

func (s signalWorld) Raise(ctx context.Context, spec jam.RaiseSpec) (jam.Instance, string, string, error) {
	inst, tok, sec, err := s.fakeWorld.Raise(ctx, spec)
	s.raisedCh <- struct{}{}
	return inst, tok, sec, err
}

// Run ticks at once and stops when its context is cancelled.
func TestRun_TicksAndStops(t *testing.T) {
	w, g := newWorld(), &fakeGranter{}
	w.declare("acme", "reviewer", bot)
	sw := signalWorld{fakeWorld: w, raisedCh: make(chan struct{}, 1)}
	r := New(w, w, g, sw, time.Hour, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	select {
	case <-sw.raisedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not tick")
	}
	cancel()
	<-done
	if len(w.raised) != 1 || w.raised[0].SessionKind != jam.SessionKindStanding {
		t.Fatalf("raised = %+v", w.raised)
	}
}

// fakeActors is the actor store: a leftover actor makes the real Raise fail
// with "already exists", so the fake world refuses to raise over one.
type fakeActors struct {
	ids     map[string]bool
	removed []string
}

func (a *fakeActors) ListActors() []jam.Actor {
	var out []jam.Actor
	for id := range a.ids {
		out = append(out, jam.Actor{ID: id})
	}
	return out
}

func (a *fakeActors) RemoveActor(id string) error {
	a.removed = append(a.removed, id)
	delete(a.ids, id)
	return nil
}

// A crash between enrolling a standing cove's identity and recording its
// instance leaves an actor with the standing id and no cove. Standing ids are
// Jam-owned and the name has no live cove, so the reconciler removes the
// leftover actor and raises — instead of failing "already exists" and backing
// off forever.
func TestTick_RemovesLeftoverActorBeforeRaising(t *testing.T) {
	r, w, g, _ := kit()
	actors := &fakeActors{ids: map[string]bool{botID: true, "someone-else": true}}
	r.SetActors(actors)
	w.declare("acme", "reviewer", bot)
	r.Tick(context.Background())

	if !slices.Equal(actors.removed, []string{botID}) {
		t.Fatalf("removed = %v, want only the leftover %s", actors.removed, botID)
	}
	if len(w.raised) != 1 || w.raised[0].ActorID != botID || len(g.releases) != 0 {
		t.Fatalf("expected one successful raise after cleanup: raised=%+v releases=%v", w.raised, g.releases)
	}
}

// A live cove's actor is never removed.
func TestTick_LiveCoveActorKept(t *testing.T) {
	r, w, _, _ := kit()
	actors := &fakeActors{ids: map[string]bool{}}
	r.SetActors(actors)
	w.declare("acme", "reviewer", bot)
	r.Tick(context.Background())
	actors.ids[botID] = true // the raise enrolled it
	r.Tick(context.Background())
	if len(actors.removed) != 0 {
		t.Fatalf("removed a live cove's actor: %v", actors.removed)
	}
}

// setActivity sets the live standing cove's activity.
func (w *fakeWorld) setActivity(id string, a jam.Activity) {
	inst := w.insts[id]
	inst.Activity = a
	w.insts[id] = inst
}

// The supervisor owns upgrades (jam.Supervisor.QueueUpgrade); the reconciler
// resolves the declaration a session is (StandingUpgradeTarget) and raises it
// again after the upgrade's teardown (RaiseUpgraded).

// A declared session resolves to its declaration and pin; an undeclared one,
// a dismissed one and one being reset are refused (the supervisor drops its
// upgrade).
func TestStandingUpgradeTarget(t *testing.T) {
	r, w, _, _ := kit()
	ctx := context.Background()
	w.declare("acme", "reviewer", bot)
	r.Tick(ctx)
	w.pins = map[string]string{"acme/reviewer/alice-bot": "m1"}
	if got, err := r.StandingUpgradeTarget(botID); err != nil || got != (jam.StandingUpgradeTarget{Project: "acme", Role: "reviewer", Name: "alice-bot", Manager: "m1"}) {
		t.Fatalf("target = %+v, %v", got, err)
	}
	if _, err := r.StandingUpgradeTarget("nobody"); !errors.Is(err, jam.ErrStandingNotDeclared) {
		t.Fatalf("unknown session = %v", err)
	}
	w.failPurge[botID] = true
	_ = r.ResetStanding(ctx, "acme", "reviewer", "alice-bot") // pending
	if _, err := r.StandingUpgradeTarget(botID); !errors.Is(err, jam.ErrStandingResetPending) {
		t.Fatalf("during a pending reset = %v", err)
	}

	r, w, _, _ = kit()
	w.declare("acme", "reviewer", bot)
	r.Tick(ctx)
	w.declareNew("acme", "reviewer") // dismissed; its entry stays while its studio lives
	if _, err := r.StandingUpgradeTarget(botID); !errors.Is(err, jam.ErrStandingNotDeclared) {
		t.Fatalf("dismissed = %v", err)
	}
}

// A rename while an upgrade waits keeps it: the session resolves to the
// declaration under its project's new name.
func TestStandingUpgradeTargetSurvivesProjectRename(t *testing.T) {
	r, w, _, _ := kit()
	w.declare("acme", "reviewer", bot)
	r.Tick(context.Background())
	w.rename("acme", "acme2")
	if got, err := r.StandingUpgradeTarget(botID); err != nil || got.Project != "acme2" || got.Name != "alice-bot" {
		t.Fatalf("after the rename: %+v, %v", got, err)
	}
	w.tag = "img:new"
	if err := w.Teardown(context.Background(), botID); err != nil { // the upgrade's teardown
		t.Fatal(err)
	}
	if err := r.RaiseUpgraded(context.Background(), botID); err != nil {
		t.Fatal(err)
	}
	if last := w.raised[len(w.raised)-1]; len(w.raised) != 2 || last.Project != "acme2" || last.ActorID != botID {
		t.Fatalf("re-raised %+v, want %s under acme2", last, botID)
	}
}

// After the upgrade's teardown the session is raised at once on the current
// image, keeping its state and despite its backoff; a studio already back
// (a pass raised it) is kept.
func TestRaiseUpgraded(t *testing.T) {
	r, w, g, _ := kit()
	ctx := context.Background()
	w.declare("acme", "reviewer", bot)
	w.tag = "img:old"
	w.failRaise[botID] = true
	r.Tick(ctx) // fails → backing off
	w.failRaise[botID] = false
	w.tag = "img:new"
	if err := r.RaiseUpgraded(ctx, botID); err != nil {
		t.Fatal(err)
	}
	if w.insts[botID].ImageTag != "img:new" || len(w.purged) != 0 || len(w.forgot) != 0 || len(g.grants) != 2 {
		t.Fatalf("tag=%q purged=%v forgot=%v grants=%d; want raised on img:new, state kept", w.insts[botID].ImageTag, w.purged, w.forgot, len(g.grants))
	}
	if _, ok := r.backoff[botID]; ok {
		t.Fatal("RaiseUpgraded must clear the backoff")
	}
	if err := r.RaiseUpgraded(ctx, botID); err != nil || len(w.raised) != 2 {
		t.Fatalf("a live studio must be kept: %v, raised %d", err, len(w.raised))
	}
	if err := r.RaiseUpgraded(ctx, "nobody"); !errors.Is(err, jam.ErrStandingNotDeclared) {
		t.Fatalf("unknown session = %v", err)
	}
}

// A re-raise that fails backs the name off as usual (ensure's backoff), with
// its grant released and its state kept; a later pass raises it.
func TestRaiseUpgraded_FailureBacksOff(t *testing.T) {
	r, w, g, advance := kit()
	ctx := context.Background()
	w.declare("acme", "reviewer", bot)
	r.Tick(ctx)
	if err := w.Teardown(ctx, botID); err != nil { // the upgrade's teardown
		t.Fatal(err)
	}
	w.failRaise[botID] = true
	w.tag = "img:new"
	if err := r.RaiseUpgraded(ctx, botID); err == nil {
		t.Fatal("want the raise's failure")
	}
	if _, ok := r.backoff[botID]; !ok || len(g.releases) == 0 || len(w.purged) != 0 {
		t.Fatalf("want backoff + released grant + kept state; backoff=%v releases=%v purged=%v", r.backoff, g.releases, w.purged)
	}
	w.failRaise[botID] = false
	advance(BackoffInitial)
	r.Tick(ctx)
	if w.insts[botID].ImageTag != "img:new" {
		t.Fatal("a later pass must raise it on the current image")
	}
}

// A reset drops the session's pending upgrade: the reset raises it fresh on
// the current image anyway.
func TestResetDropsUpgrade(t *testing.T) {
	r, w, _, _ := kit()
	ctx := context.Background()
	w.declare("acme", "reviewer", bot)
	r.Tick(ctx)
	if err := r.ResetStanding(ctx, "acme", "reviewer", "alice-bot"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(w.dropped, []string{botID}) {
		t.Fatalf("dropped = %v, want %s", w.dropped, botID)
	}
}

// Dismissing a name whose teardown fails keeps its entry while its studio
// lives, so re-declaring the name adopts that studio instead of raising a
// second one beside it.
func TestRedeclareWhileDismissedStudioLives(t *testing.T) {
	r, w, _, _ := kit()
	ctx := context.Background()
	w.declare("acme", "reviewer", bot)
	r.Tick(ctx)
	w.failTear[botID] = true
	w.declareNew("acme", "reviewer") // dismissed; its teardown fails
	r.Tick(ctx)
	w.declareNew("acme", "reviewer", bot) // re-declared before the teardown succeeded
	r.Tick(ctx)
	if len(w.raised) != 1 {
		t.Fatalf("raised = %+v; the live studio must be adopted, not doubled", w.raised)
	}
}

// A reset still pending across a rename still ends the session.
func TestReset_PendingSurvivesProjectRename(t *testing.T) {
	r, w, _, _ := kit()
	ctx := context.Background()
	w.declare("acme", "reviewer", bot)
	r.Tick(ctx)
	w.failPurge[botID] = true
	if err := r.ResetStanding(ctx, "acme", "reviewer", "alice-bot"); err == nil {
		t.Fatal("want the reset pending")
	}
	w.rename("acme", "acme2")
	delete(w.failPurge, botID)
	r.Tick(ctx)
	if id, ok := w.StandingSessionID("prj-acme", "reviewer", "alice-bot"); !ok || id == botID {
		t.Fatalf("map = %q, %v; want a new session after the reset", id, ok)
	}
	if last := w.raised[len(w.raised)-1]; last.ActorID == botID || last.Project != "acme2" {
		t.Fatalf("raised %+v; want a new session under acme2", last)
	}
}
