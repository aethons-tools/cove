package jam

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam/links"
	"github.com/aethons-tools/cove/internal/tracker"
)

// cutOverFixture is an sqFixture whose project acme is cut over: it has no
// tracker, and its units are Jam's own, keyed ACME-<n>
// (work-unit-stream.md#identity). The ticket session works on the native
// unit ACME-1, named by its key alone (no UnitID), so it is found by it.
type cutOverFixture struct {
	*sqFixture
	units *MemUnitStore
	unit  UnitState
}

func newCutOverFixture(t *testing.T, addressing ...string) *cutOverFixture {
	t.Helper()
	f := &cutOverFixture{sqFixture: newSqFixture(t, addressing...)}
	f.ic.tracker = func(ident.ID) (ident.ID, bool) { return "", false }
	f.units = NewMemUnitStore(nil, nil)
	f.units.KeepLogs(f.store, testLogger())
	f.units.KeyPrefixes(func(p ident.ID) (string, bool) { return "ACME", p == f.project.ID })
	var err error
	f.unit, err = f.units.Create(context.Background(), f.project.ID, UnitFields{Title: "native"}, "user:alice")
	if err != nil {
		t.Fatal(err)
	}
	if f.unit.Key() != "ACME-1" {
		t.Fatalf("fixture: the unit's key is %q", f.unit.Key())
	}
	f.ic.SetUnits(f.units)
	f.ticket.Unit = "ACME-1"
	if err := f.store.PutInstance(f.ticket); err != nil {
		t.Fatal(err)
	}
	return f
}

// setUp sets the ticket session up and returns its unit's work log.
func (f *cutOverFixture) setUp() Channel {
	f.t.Helper()
	if err := f.ic.SetUp(f.ticket); err != nil {
		f.t.Fatal(err)
	}
	u, _ := f.units.Unit(f.unit.ID)
	ch, ok := f.store.GetChannel(u.Log)
	if !ok {
		f.t.Fatal("SetUp recorded no work log on the unit")
	}
	return ch
}

// A native unit's work log is keyed jam/<id>, labelled by the unit's key,
// and bound to no issue; the session finds it through its key.
func TestCutOverNativeUnitLog(t *testing.T) {
	f := newCutOverFixture(t)
	log := f.setUp()
	if log.Key != "jam/"+string(f.unit.ID) || log.Label != "ACME-1" || log.ProjectID != f.project.ID || len(log.Bindings) != 0 {
		t.Fatalf("log = %+v", log)
	}
	if log.Worker != ident.ID(f.ticket.ActorID) {
		t.Fatalf("worker = %s, want the ticket session", log.Worker)
	}
	if ch, ok := f.ic.TicketChannelOf(f.ticket); !ok || ch.ID != log.ID {
		t.Fatalf("TicketChannelOf = %+v %v", ch, ok)
	}
}

// work:, ticket: and worker: targets find a cut-over project's unit by its
// key or its id (UnitByKey), as addressing allows; its own needs none.
func TestCutOverTargets(t *testing.T) {
	f := newCutOverFixture(t, "ticket:ACME-*", "user:*")
	log := f.setUp()
	for _, addr := range []string{"", "work:ACME-1", "ticket:ACME-1", "work:" + string(f.unit.ID)} {
		if pl := f.mustPlan(f.ticket, addr); pl.Channel.ID != log.ID {
			t.Errorf("the session's %q = %s, want its log", addr, pl.Channel.ID)
		}
	}
	for _, addr := range []string{"work:ACME-1", "ticket:ACME-1"} {
		if pl := f.mustPlan(f.personal, addr); pl.Channel.ID != log.ID {
			t.Errorf("another session's %q = %s, want the unit's log", addr, pl.Channel.ID)
		}
	}
	if pl := f.mustPlan(f.personal, "worker:ACME-1"); pl.Channel.Kind != SourceDM || !slices.Contains(pl.Audience, ident.ID(f.ticket.ActorID)) {
		t.Errorf("worker:ACME-1 = %+v, want the dm with the worker", pl)
	}
	if pl, err := f.ic.PlanWorkerDM(f.alice.ID, "ACME-1"); err != nil || !slices.Contains(pl.Audience, ident.ID(f.ticket.ActorID)) {
		t.Errorf("alice's worker:ACME-1 = %+v, %v", pl, err)
	}
	if got := f.ic.ReplyTo(f.personal, log.ID); got != "work:ACME-1" {
		t.Errorf("ReplyTo = %q, want work:ACME-1", got)
	}

	// Its id is a form of its own: ticket:ACME-* doesn't allow it (403).
	if _, err := f.plan(f.personal, "work:"+string(f.unit.ID)); !errors.Is(err, ErrSendDenied) {
		t.Errorf("another session's work:<id> = %v, want denied", err)
	}
	// No such unit: 404 once the form is allowed.
	if _, err := f.plan(f.personal, "work:ACME-9"); !errors.Is(err, ErrSendUnresolved) {
		t.Errorf("work:ACME-9 = %v, want unresolved", err)
	}
	if _, err := f.ic.PlanWorkerDM(f.alice.ID, "ACME-9"); !errors.Is(err, ErrSendUnresolved) {
		t.Errorf("alice's worker:ACME-9 = %v, want unresolved", err)
	}
	// A unit with no log yet has no worker.
	if _, err := f.units.Create(context.Background(), f.project.ID, UnitFields{Title: "second"}, "user:alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.plan(f.personal, "work:ACME-2"); !errors.Is(err, ErrSendUnresolved) {
		t.Errorf("work:ACME-2 with no log = %v, want unresolved", err)
	}
	if _, err := f.plan(f.personal, "worker:ACME-2"); !errors.Is(err, ErrNoWorker) {
		t.Errorf("worker:ACME-2 with no log = %v, want no-worker", err)
	}
}

// Another project's unit, and a key the addressing doesn't allow, are
// refused as before: 404 and 403.
func TestCutOverTargetsRefused(t *testing.T) {
	f := newCutOverFixture(t, "user:*")
	f.setUp()
	if _, err := f.plan(f.personal, "work:ACME-1"); !errors.Is(err, ErrSendDenied) {
		t.Errorf("work:ACME-1 without ticket: addressing = %v, want denied", err)
	}
	if _, err := f.plan(f.personal, "worker:ACME-1"); !errors.Is(err, ErrSendDenied) {
		t.Errorf("worker:ACME-1 without ticket: addressing = %v, want denied", err)
	}

	g := newCutOverFixture(t, "ticket:*")
	if err := g.store.CreateProject("ops"); err != nil {
		t.Fatal(err)
	}
	ops, _ := g.store.GetProject("ops")
	g.units.KeyPrefixes(func(p ident.ID) (string, bool) { return "OPS", p == ops.ID })
	other, err := g.units.Create(context.Background(), ops.ID, UnitFields{Title: "theirs"}, "user:alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.plan(g.personal, "work:"+other.Key()); !errors.Is(err, ErrSendUnresolved) {
		t.Errorf("another project's unit = %v, want unresolved", err)
	}
}

// A unit cut over from its tracker keeps its log, keyed by its issue, and
// its issue's key: a GitHub key reaches it in any spelling.
func TestCutOverImportedUnitTarget(t *testing.T) {
	f := newCutOverFixture(t, "ticket:*")
	gh, err := f.store.CreateConnection(Connection{Kind: "github", Name: "gh"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := f.units.CreateRef(context.Background(), f.project.ID, &UnitRef{Connection: string(gh.ID), Key: "acme/board#12", Issue: "I_12"}, false)
	if err != nil {
		t.Fatal(err)
	}
	log, err := f.store.CreateChannel(Channel{ProjectID: f.project.ID, Kind: SourceWork, Key: string(gh.ID) + "/acme/board#12", Label: "acme/board#12"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.units.SetUnitLog(context.Background(), u.ID, log.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.units.Append(context.Background(), u.ID, NewUnitEvent(UnitSourceJam, time.Now(), UnitCutoverData{Key: "acme/board#12", Status: UnitTodo})); err != nil {
		t.Fatal(err)
	}
	for _, addr := range []string{"work:acme/board#12", "work:Acme/Board#012"} {
		if pl := f.mustPlan(f.personal, addr); pl.Channel.ID != log.ID {
			t.Errorf("%q = %s, want the unit's log", addr, pl.Channel.ID)
		}
	}
	if got := f.ic.ReplyTo(f.personal, log.ID); got != "work:acme/board#12" {
		t.Errorf("ReplyTo = %q", got)
	}
}

// A cut-over unit is still reached by a key its issue held before its
// cutover: the key is its alias.
func TestCutOverUnitByAlias(t *testing.T) {
	f := newCutOverFixture(t, "ticket:*")
	gh, err := f.store.CreateConnection(Connection{Kind: "github", Name: "gh"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := f.units.CreateRef(context.Background(), f.project.ID, &UnitRef{Connection: string(gh.ID), Key: "acme/old#7", Issue: "I_7"}, false)
	if err != nil {
		t.Fatal(err)
	}
	log, err := f.store.CreateChannel(Channel{ProjectID: f.project.ID, Kind: SourceWork, Key: string(gh.ID) + "/acme/old#7", Label: "acme/old#7"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.units.SetUnitLog(context.Background(), u.ID, log.ID); err != nil {
		t.Fatal(err)
	}
	// The issue moves repositories, then its project cuts over.
	if _, err := f.units.Append(context.Background(), u.ID, NewUnitEvent(string(gh.ID), time.Now(), IssueObservedData{Updated: time.Now(), Key: ptrTo("acme/board#12")})); err != nil {
		t.Fatal(err)
	}
	if _, err := f.units.Append(context.Background(), u.ID, NewUnitEvent(UnitSourceJam, time.Now(), UnitCutoverData{Key: "acme/board#12", Status: UnitTodo})); err != nil {
		t.Fatal(err)
	}
	if got, ok := f.units.UnitByKey("acme/old#7"); !ok || got.ID != u.ID {
		t.Fatalf("UnitByKey(acme/old#7) = %s, %v; want the cut-over unit", got.ID, ok)
	}
	if pl := f.mustPlan(f.personal, "work:acme/old#7"); pl.Channel.ID != log.ID {
		t.Errorf("work:acme/old#7 = %s, want the unit's log", pl.Channel.ID)
	}
}

// A tracker project's units aren't Jam's own: the key lookup finds none of
// them, so its lookups stay the tracker's.
func TestOwnUnitByKeySkipsTrackerUnits(t *testing.T) {
	f := newLogsFixture(t)
	if _, ok := ownUnitByKey(f.units, f.project.ID, "ACME-7"); ok {
		t.Fatal("a tracker-backed unit was found as Jam's own")
	}
	if _, ok := ownUnitByKey(f.units, f.project.ID, string(f.unit.ID)); ok {
		t.Fatal("a tracker-backed unit was found as Jam's own by its id")
	}
}

// The session reads its own native unit's log by work:<key>, and its own
// targets list it by its key.
func TestCutOverOwnWorkLogAndTargets(t *testing.T) {
	f := newCutOverFixture(t)
	log := f.setUp()
	if _, err := f.ic.Post(Planned{Channel: log}, intercom.Squawk{From: f.alice.ID, Body: "hello"}); err != nil {
		t.Fatal(err)
	}
	for _, ch := range []string{"work:ACME-1", "work:" + string(f.unit.ID)} {
		if got := bodiesOf(f.read(f.ticket, "channel="+ch+"&anchor=start").Squawks); len(got) != 1 || got[0] != "hello" {
			t.Errorf("read %s = %v", ch, got)
		}
	}
	rec := f.do(http.MethodGet, "/squawks?channel=work:ACME-2", f.ticket, "")
	if rec.Code == http.StatusOK {
		t.Errorf("read of another key = %d, want refused", rec.Code)
	}
	rec = f.do(http.MethodGet, "/squawks/targets", f.ticket, "")
	if rec.Code != http.StatusOK || !containsTarget(rec.Body.String(), "work:ACME-1") {
		t.Errorf("targets = %d %s", rec.Code, rec.Body)
	}
}

func containsTarget(body, target string) bool {
	var r struct {
		Targets []targetOut `json:"targets"`
	}
	if json.Unmarshal([]byte(body), &r) != nil {
		return false
	}
	return slices.ContainsFunc(r.Targets, func(t targetOut) bool { return t.Target == target })
}

// An alarm's unit: entry names a cut-over project's unit by its key.
func TestAlarmsOnNativeUnit(t *testing.T) {
	sup, store, _, h, tok, _, _ := unitAlarmKit(t, "")
	if err := store.SetProjectRequisitioner("default", &ProjectRequisitioner{Role: "te"}); err != nil { // cut over: no tracker
		t.Fatal(err)
	}
	p, _ := store.GetProject("default")
	units := NewMemUnitStore(nil, nil)
	units.KeyPrefixes(func(id ident.ID) (string, bool) { return "JAM", id == p.ID })
	u, err := units.Create(context.Background(), p.ID, UnitFields{Title: "native"}, "user:alice")
	if err != nil {
		t.Fatal(err)
	}
	sup.SetUnits(units)
	for _, on := range []string{"unit:" + u.Key(), "unit:" + u.Key() + " ci.changed", "unit:" + string(u.ID)} {
		if rec := putOn(h, tok, on); rec.Code != 200 {
			t.Errorf("%s → %d %s", on, rec.Code, rec.Body)
		}
	}
	for _, on := range []string{"unit:JAM-9", "unit:COV-812"} {
		if rec := putOn(h, tok, on); rec.Code != 400 {
			t.Errorf("%s → %d, want 400", on, rec.Code)
		}
	}
}

// A cut-over project's link map checks a ticket against Jam's units, and
// links it to the unit's page; a tracker project's map has no units.
func TestLinkMapCutOver(t *testing.T) {
	f := newCutOverFixture(t)
	m := f.ic.LinkMap(f.ticket)
	if m.Tracker != nil || m.Unit == nil {
		t.Fatalf("map %+v, want units and no tracker", m)
	}
	if _, ok := m.Kinds()[links.KindTicket]; !ok {
		t.Fatalf("kinds %v, want tickets", m.Kinds())
	}
	for key, want := range map[string]string{"ACME-1": "/app/user/w/ACME-1", string(f.unit.ID): "/app/user/w/ACME-1", "ACME-9": ""} {
		if got, _ := m.Unit(key); got != want {
			t.Errorf("unit %s = %q, want %q", key, got, want)
		}
	}

	g := newLinksFixture(t)
	g.ic.SetUnits(NewMemUnitStore(nil, nil))
	if m := g.ic.LinkMap(g.ticket); m.Unit != nil || m.Tracker == nil {
		t.Fatalf("a tracker project's map %+v", m)
	}
	// A tracker project whose connection isn't live has no tracker, and
	// still no units: it isn't cut over.
	must(t, g.store.SetProjectRequisitioner("acme", &ProjectRequisitioner{Role: "impl", MaxConcurrent: 1, Connection: "con_gone", Linear: &tracker.Linear{Team: "ACME"}}))
	if m := g.ic.LinkMap(g.ticket); m.Unit != nil || m.Tracker != nil {
		t.Fatalf("a tracker project's map with no live connection %+v", m)
	}
}
