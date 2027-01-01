package jam

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/signal"
)

var t0 = time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC) // a Monday

func TestParseScheduleOneShot(t *testing.T) {
	next, err := ParseSchedule("2026-10-05T14:30:00Z", time.UTC, t0)
	if err != nil || !next.Equal(time.Date(2026, 10, 5, 14, 30, 0, 0, time.UTC)) {
		t.Fatalf("next=%v err=%v", next, err)
	}
	for _, bad := range []string{"2026-10-05T11:00:00Z", "2028-01-01T00:00:00Z"} { // past; > 366d
		if _, err := ParseSchedule(bad, time.UTC, t0); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestParseScheduleCronInZone(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	next, err := ParseSchedule("0 9 * * *", ny, t0) // 12:00Z = 08:00 EDT
	if err != nil || !next.Equal(time.Date(2026, 10, 5, 13, 0, 0, 0, time.UTC)) {
		t.Fatalf("next=%v err=%v; want 09:00 New York = 13:00Z", next, err)
	}
	if _, err := ParseSchedule("@daily", time.UTC, t0); err != nil {
		t.Fatalf("@daily: %v", err)
	}
}

func TestParseScheduleRejects(t *testing.T) {
	for _, bad := range []string{"", "soon", "@every 10s", "* * * * * *", "61 * * * *"} {
		if _, err := ParseSchedule(bad, time.UTC, t0); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, err := ParseSchedule("@every 5m", time.UTC, t0); err != nil {
		t.Errorf("@every 5m: %v", err)
	}
}

func TestNextAfterNoCatchUp(t *testing.T) {
	a := Alarm{Name: "h", Schedule: "0 * * * *"}
	if got := NextAfter(a, time.UTC, t0.Add(5*time.Hour+time.Minute)); !got.Equal(t0.Add(6 * time.Hour)) {
		t.Fatalf("next = %v, want the first match after now", got)
	}
	if got := NextAfter(Alarm{Schedule: "2026-10-05T14:30:00Z"}, time.UTC, t0); !got.IsZero() {
		t.Fatalf("one-shot next = %v, want zero", got)
	}
}

func TestValidateAlarmName(t *testing.T) {
	for _, ok := range []string{"pr-watch", "nightly_1", "a"} {
		if err := ValidateAlarmName(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "PR", "-x", "a b", "a/b", string(make([]byte, 65))} {
		if err := ValidateAlarmName(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestGateVerdict(t *testing.T) {
	for _, c := range []struct {
		o    GateOutcome
		want string
	}{
		{GateOutcome{Exit: 0}, GatePass}, {GateOutcome{Exit: 1}, GateNotYet}, {GateOutcome{Exit: 128}, GateNotYet},
		{GateOutcome{Exit: 126}, GateFailed}, {GateOutcome{Exit: 127}, GateFailed}, {GateOutcome{Exit: 137}, GateFailed},
		{GateOutcome{Exit: -1, TimedOut: true}, GateFailed}, {GateOutcome{NoResult: true}, GateFailed},
	} {
		if got := c.o.Verdict(); got != c.want {
			t.Errorf("%+v → %s, want %s", c.o, got, c.want)
		}
	}
	if d := gateFailure(GateOutcome{Exit: 137}); !strings.Contains(d, "signal 9") {
		t.Errorf("signal cause = %q", d)
	}
}

// unitAlarmKit raises w1 in project default, whose Requisitioner tracks
// Linear team COV on lin-acme and reads pull requests with pr (none when
// prKind is ""); it has unit COV-812, and project other has COV-900. It
// returns the /alarms handler and w1's token.
func unitAlarmKit(t *testing.T, prKind string) (sup *Supervisor, store Store, now *time.Time, h *AlarmHandler, tok string, own, other UnitState) {
	t.Helper()
	sup, store, now = supTestKit(t, &fakeLauncher{liveness: LivenessAlive})
	*now = t0
	if err := store.PutRole("default", Role{Name: "te", Scope: Scope{Destinations: []string{"anthropic"}}}); err != nil {
		t.Fatal(err)
	}
	_, tok, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "te"})
	if err != nil {
		t.Fatal(err)
	}
	lin, err := store.CreateConnection(Connection{Kind: "linear", Name: "lin-acme"})
	if err != nil {
		t.Fatal(err)
	}
	req := &ProjectRequisitioner{Role: "te", Connection: lin.ID, Linear: &LinearBlock{Team: "COV"}}
	if prKind != "" {
		pr, err := store.CreateConnection(Connection{Kind: prKind, Name: "pr-acme"})
		if err != nil {
			t.Fatal(err)
		}
		req.PullRequests = pr.ID
	}
	if err := store.SetProjectRequisitioner("default", req); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateProject("other"); err != nil {
		t.Fatal(err)
	}
	units := NewMemUnitStore(nil, nil)
	unit := func(project, key string) UnitState {
		p, _ := store.GetProject(project)
		u, err := units.CreateRef(context.Background(), p.ID, &UnitRef{Connection: string(lin.ID), Key: key}, false)
		if err != nil {
			t.Fatal(err)
		}
		// Cut over, it is Jam's own: found by its key in its project.
		if u, err = units.Append(context.Background(), u.ID, jamEv(CutoverOf(u, LabelPrefixes{}, nil, nil, ""))); err != nil {
			t.Fatal(err)
		}
		return u
	}
	own, other = unit("default", "COV-812"), unit("other", "COV-900")
	sup.SetUnits(units)
	return sup, store, now, NewAlarmHandler(store, sup, testLogger()), tok, own, other
}

func putOn(h *AlarmHandler, tok string, on ...string) *httptest.ResponseRecorder {
	b, _ := json.Marshal(map[string]any{"schedule": "@hourly", "gate": "./gate.sh", "on": on})
	return doTurnEnd(h, "PUT", "/alarms/pr", tok, string(b))
}

// A unit entry names a live unit of the session's own project, by its
// issue's key or its id; anything else is a 400.
func TestAlarmsOnUnit(t *testing.T) {
	_, store, _, h, tok, own, other := unitAlarmKit(t, "")
	for _, on := range []string{"unit:COV-812 ci.changed,pr.reviewed", "unit:cov-812", "unit:" + string(own.ID)} {
		if rec := putOn(h, tok, on); rec.Code != 200 {
			t.Errorf("%s → %d %s", on, rec.Code, rec.Body)
		}
	}
	for _, on := range []string{
		// No such unit, another project's (by key and by id), no such id,
		// and entries that don't parse.
		"unit:COV-813",
		"unit:COV-900",
		"unit:" + string(other.ID),
		"unit:" + string(ident.New(ident.WorkUnit)),
		"unit:COV",
		"unit:COV-812 ci.changed.x",
	} {
		if rec := putOn(h, tok, on); rec.Code != 400 {
			t.Errorf("%s → %d, want 400", on, rec.Code)
		}
	}
	if inst, _ := store.GetInstance("w1"); len(inst.Alarms) != 1 || inst.Alarms[0].On[0] != "unit:"+string(own.ID) {
		t.Fatalf("alarms = %+v; want only the last good set", inst.Alarms)
	}
}

// With no units store, an alarm may name no unit.
func TestAlarmsOnUnitWithoutUnits(t *testing.T) {
	sup, _, _, h, tok, _, _ := unitAlarmKit(t, "")
	sup.units = nil
	if rec := putOn(h, tok, "unit:COV-812"); rec.Code != 400 {
		t.Fatalf("→ %d, want 400", rec.Code)
	}
}

// A unit's signal brings its alarm due, by its kind, and the wake names the
// unit by its key and the kind.
func TestSignalUnit(t *testing.T) {
	sup, store, now, h, tok, own, other := unitAlarmKit(t, "")
	if rec := putOn(h, tok, "unit:COV-812 ci.changed"); rec.Code != 200 {
		t.Fatalf("PUT %d %s", rec.Code, rec.Body)
	}
	_ = sup.Report(context.Background(), "w1", ActivityWaiting)
	sig := func(u UnitState, key, kind string) signal.Signal {
		return signal.Signal{V: signal.Version, ID: "s1", Source: signal.SourceUnit, Unit: &signal.Unit{Unit: string(u.ID), Key: key, Kind: kind, Seq: 3}}
	}
	for _, s := range []signal.Signal{sig(own, "COV-812", "pr.reviewed"), sig(other, "COV-900", "ci.changed")} {
		if due, _ := sup.SignalAlarms("w1", s, *now); due {
			t.Fatalf("%+v brought the alarm due", s.Unit)
		}
	}
	if due, _ := sup.SignalAlarms("w1", sig(own, "COV-812", "ci.changed"), *now); !due {
		t.Fatal("the unit's ci.changed didn't bring the alarm due")
	}
	if a := mustAlarm(t, store, "pr"); a.LastSignal != "unit:COV-812 ci.changed" {
		t.Fatalf("last signal = %q", a.LastSignal)
	}
}

// renamedUnit is a unit of the default project whose issue was renamed from
// COV-820 to COV-821 before it cut over: COV-820 is its alias.
func renamedUnit(t *testing.T, sup *Supervisor, store Store) UnitState {
	t.Helper()
	units := sup.units.(*MemUnitStore)
	p, _ := store.GetProject("default")
	u, err := units.CreateRef(context.Background(), p.ID, &UnitRef{Connection: "conn", Key: "COV-820"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := units.Append(context.Background(), u.ID, NewUnitEvent("conn", time.Now(), IssueObservedData{Updated: time.Now(), Key: ptrTo("COV-821")})); err != nil {
		t.Fatal(err)
	}
	if u, err = units.Append(context.Background(), u.ID, jamEv(UnitCutoverData{Key: "COV-821", Status: UnitTodo})); err != nil {
		t.Fatal(err)
	}
	if got, ok := ownUnitByKey(units, p.ID, "COV-820"); !ok || got.ID != u.ID {
		t.Fatalf("COV-820 = %s, %v; want the renamed unit", got.ID, ok)
	}
	return u
}

// An alarm set on a unit's key is stored by the unit's id, so it fires on
// the unit's signals, which carry its current key, after a rename.
func TestSignalUnitRenamed(t *testing.T) {
	sup, store, now, h, tok, _, _ := unitAlarmKit(t, "")
	u := renamedUnit(t, sup, store)
	if rec := putOn(h, tok, "unit:COV-820 ci.changed"); rec.Code != 200 {
		t.Fatalf("PUT %d %s", rec.Code, rec.Body)
	}
	if a := mustAlarm(t, store, "pr"); a.On[0] != "unit:"+string(u.ID)+" ci.changed" {
		t.Fatalf("on = %q, want the unit's id", a.On)
	}
	_ = sup.Report(context.Background(), "w1", ActivityWaiting)
	sig := signal.Signal{V: signal.Version, ID: "s1", Source: signal.SourceUnit, Unit: &signal.Unit{Unit: string(u.ID), Key: "COV-821", Kind: "ci.changed", Seq: 4}}
	if due, _ := sup.SignalAlarms("w1", sig, *now); !due {
		t.Fatal("the renamed unit's ci.changed didn't bring the alarm due")
	}
}

// countingUnits counts Unit lookups.
type countingUnits struct {
	alarmUnits
	n int
}

func (c *countingUnits) Unit(id ident.ID) (UnitState, bool) {
	c.n++
	return c.alarmUnits.Unit(id)
}

// A unit signal looks its unit up only for a session with a unit entry it
// matches: every signal reaches every session with an on list.
func TestSignalUnitLookupOnlyOnMatch(t *testing.T) {
	sup, _, now, h, tok, own, other := unitAlarmKit(t, "")
	if rec := putOn(h, tok, "unit:COV-812 ci.changed"); rec.Code != 200 {
		t.Fatalf("PUT %d %s", rec.Code, rec.Body)
	}
	_ = sup.Report(context.Background(), "w1", ActivityWaiting)
	units := &countingUnits{alarmUnits: sup.units}
	sup.units = units
	sig := func(u UnitState, key, kind string) signal.Signal {
		return signal.Signal{V: signal.Version, ID: "s1", Source: signal.SourceUnit, Unit: &signal.Unit{Unit: string(u.ID), Key: key, Kind: kind, Seq: 3}}
	}
	for _, s := range []signal.Signal{sig(own, "COV-812", "pr.reviewed"), sig(other, "COV-900", "ci.changed")} {
		if _, err := sup.SignalAlarms("w1", s, *now); err != nil {
			t.Fatal(err)
		}
	}
	if units.n != 0 {
		t.Fatalf("%d unit lookups for signals no entry matches", units.n)
	}
	if due, _ := sup.SignalAlarms("w1", sig(own, "COV-812", "ci.changed"), *now); !due || units.n != 1 {
		t.Fatalf("due = %v after %d lookups; want due after 1", due, units.n)
	}
}

// An alarm stored with a unit entry's key, before Jam stored them by id, is
// resolved to the unit's id when the supervisor gets its units; other
// entries, and a key no unit has, stay as written.
func TestResolveAlarmUnitsOnLoad(t *testing.T) {
	sup, store, _, _, _, own, _ := unitAlarmKit(t, "")
	u := renamedUnit(t, sup, store)
	inst, _ := store.GetInstance("w1")
	inst.Alarms = []Alarm{{Name: "pr", Schedule: "@hourly", On: []string{"unit:COV-820 ci.changed", "unit:COV-812", "unit:COV-999", "studio:w1"}}}
	if err := store.PutInstance(inst); err != nil {
		t.Fatal(err)
	}
	sup.SetUnits(sup.units.(*MemUnitStore))
	want := []string{"unit:" + string(u.ID) + " ci.changed", "unit:" + string(own.ID), "unit:COV-999", "studio:w1"}
	if a := mustAlarm(t, store, "pr"); !slices.Equal(a.On, want) {
		t.Fatalf("on = %q, want %q", a.On, want)
	}
}

// A gitlab !<iid> entry may name a merge request on any project of a gitlab
// pull-requests connection; without one, it is a 400.
func TestAlarmsOnGitLabMR(t *testing.T) {
	for _, c := range []struct {
		prKind string
		want   int
	}{{"gitlab", 200}, {"github", 400}, {"", 400}} {
		_, _, _, h, tok, _, _ := unitAlarmKit(t, c.prKind)
		if rec := putOn(h, tok, "gitlab:acme/ops/app!7 merge_request,pipeline"); rec.Code != c.want {
			t.Errorf("pull-requests %q: → %d %s, want %d", c.prKind, rec.Code, rec.Body, c.want)
		}
		if rec := putOn(h, tok, "gitlab:acme/ops/app#7"); rec.Code != 400 { // an issue is the tracker's only
			t.Errorf("pull-requests %q: #<iid> → %d, want 400", c.prKind, rec.Code)
		}
	}
}

// A merge request's events and its pipelines bring a !<iid> alarm due; a
// branch pipeline doesn't.
func TestSignalGitLabMR(t *testing.T) {
	sup, store, now, h, tok, _, _ := unitAlarmKit(t, "gitlab")
	if rec := putOn(h, tok, "gitlab:acme/ops/app!7"); rec.Code != 200 {
		t.Fatalf("PUT %d %s", rec.Code, rec.Body)
	}
	_ = sup.Report(context.Background(), "w1", ActivityWaiting)
	pipeline := func(mr string) signal.Signal {
		return signal.Signal{V: signal.Version, ID: "s1", Source: signal.SourceGitLab, Connection: "pr-acme",
			GitLab: &signal.GitLab{Project: "acme/ops/app", MR: mr, Event: "pipeline", SHA: "abc", Ref: "feat", Status: "failed"}}
	}
	for _, mr := range []string{"", "acme/ops/app!8"} {
		if due, _ := sup.SignalAlarms("w1", pipeline(mr), *now); due {
			t.Fatalf("a pipeline for %q brought the alarm due", mr)
		}
	}
	if due, _ := sup.SignalAlarms("w1", pipeline("acme/ops/app!7"), *now); !due {
		t.Fatal("the merge request's pipeline didn't bring the alarm due")
	}
	if a := mustAlarm(t, store, "pr"); a.LastSignal != "gitlab:acme/ops/app!7 pipeline failed" {
		t.Fatalf("last signal = %q", a.LastSignal)
	}
}
