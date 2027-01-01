package userui

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/sessionevents"
)

// fakePresence is a Presence with fixed statuses and a hand-fired signal.
type fakePresence struct {
	st    map[string]sessionevents.Status
	inits map[string]int
	subs  map[string]int
	ch    chan struct{}
}

func (f *fakePresence) Status(a string) (sessionevents.Status, bool) { s, ok := f.st[a]; return s, ok }
func (f *fakePresence) Subscribe() (<-chan struct{}, func())         { return f.ch, func() {} }
func (f *fakePresence) Inits(a string) int                           { return f.inits[a] }
func (f *fakePresence) Subagents(a string) int                       { return f.subs[a] }

// presenceFixture adds sessions to eng, one per interesting state.
func presenceFixture() (*env, jam.Participant, *fakePresence) {
	e, p := fixture()
	insts := []jam.Instance{
		{ActorID: "busy", Name: "builder", Project: "proj", Phase: jam.PhaseLive, Activity: jam.ActivityRunning},
		{ActorID: "idle", Project: "proj", Phase: jam.PhaseLive, Activity: jam.ActivityRunning},
		{ActorID: "waiting", Project: "proj", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting},
		{ActorID: "asking", Project: "proj", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, EscalationAsked: true},
		{ActorID: "stuck", Project: "proj", Phase: jam.PhaseLive, Activity: jam.ActivityBlocked},
		{ActorID: "paused", Project: "proj", Phase: jam.PhaseIdled},
		{ActorID: "pausedasker", Project: "proj", Phase: jam.PhaseIdled, Activity: jam.ActivityWaiting, EscalationAsked: true},
		{ActorID: "gone", Project: "proj", Phase: jam.PhaseGone},
		{ActorID: "fresh", Project: "proj", Phase: jam.PhaseLive, Activity: jam.ActivityRunning},
		{ActorID: "background", Project: "proj", Phase: jam.PhaseLive, Activity: jam.ActivityHolding},
	}
	for _, inst := range insts {
		if err := e.st.PutInstance(inst); err != nil {
			panic(err)
		}
	}
	// "unknown" has no Instance at all (deregistered): not shown.
	for _, a := range []string{"busy", "idle", "waiting", "asking", "stuck", "paused", "pausedasker", "gone", "unknown", "fresh", "background"} {
		if err := e.st.JoinChannel(engID, ident.ID(a), 1); err != nil {
			panic(err)
		}
	}
	pr := &fakePresence{ch: make(chan struct{}, 1), st: map[string]sessionevents.Status{
		"busy":       {State: sessionevents.StatusRunning, Tool: "Bash"},
		"idle":       {State: sessionevents.StatusIdle},
		"waiting":    {State: sessionevents.StatusRunning, Tool: "Read"}, // Activity wins
		"background": {State: sessionevents.StatusIdle},                  // turn over; Activity wins
	}}
	return e, p, pr
}

// presenceJSON is eng's presence strip as the API serves it.
func presenceJSON(t *testing.T, h http.Handler, p jam.Participant) []SessionRow {
	t.Helper()
	var r PresenceResponse
	if rec := apiGet(t, h, &p, "/app/user/api/conversations/"+engID+"/presence"); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &r) != nil {
		t.Fatalf("presence = %d %s", rec.Code, rec.Body)
	}
	return r.Sessions
}

func TestPresenceRows(t *testing.T) {
	e, p, pr := presenceFixture()
	rows := presenceJSON(t, Handler(e.Deps, nil, WithPresence(pr)), p)
	for _, want := range []SessionRow{
		{"builder", "is running", "Bash", "busy"},
		{"idle", "is idle", "", "dim"},
		// A turn that ended is idle; only a session that asked needs you.
		{"waiting", "is idle", "", "dim"},
		{"asking", "needs you", "", "wait"},
		{"stuck", "is blocked", "", "wait"},
		// Paused while it waits, it still needs you (escalation keeps paging it).
		{"pausedasker", "needs you", "", "wait"},
		{"background", "is working in the background", "", "busy"},
		{"paused", "is paused", "", "dim"},
		// Live, but no event seen yet (e.g. just after a Jam restart).
		{"fresh", "is working", "", "busy"},
	} {
		if !slices.Contains(rows, want) {
			t.Errorf("presence lacks %+v in %+v", want, rows)
		}
	}
	for _, row := range rows {
		if row.Label == "gone" || row.Label == "unknown" {
			t.Errorf("presence shows %q", row.Label)
		}
	}
}

func TestPresenceWithoutTrackerFallsBackToPhase(t *testing.T) {
	e, p, _ := presenceFixture()
	rows := presenceJSON(t, Handler(e.Deps, nil), p)
	for _, want := range []SessionRow{{"builder", "is working", "", "busy"}, {"asking", "needs you", "", "wait"}} {
		if !slices.Contains(rows, want) {
			t.Errorf("without a tracker, live sessions read as working: lacks %+v in %+v", want, rows)
		}
	}
}

func TestEventsStreamsPresenceSignal(t *testing.T) {
	e, p, pr := presenceFixture()
	srv := eventsServer(t, Handler(e.Deps, nil, WithPresence(pr)), p)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/app/user/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("events with only a presence source = %d, want 200", resp.StatusCode)
	}
	sc := bufio.NewScanner(resp.Body)
	pr.ch <- struct{}{}
	readUntil(t, sc, "event: presence")
	pr.ch <- struct{}{}
	readUntil(t, sc, "event: presence") // throttled, not dropped
}

// A recovery held on its manager (an upgrade's, which won't move it) says
// where, why, and that an operator's Restart moves it.
func TestHeldRecoveryRow(t *testing.T) {
	held := jam.Instance{ActorID: "held", Phase: jam.PhaseRecovering, Manager: "m1",
		Recovery: &jam.Recovery{InPlace: true, Held: "m1 is not in role dev's placement"}}
	rows := sessionRows([]string{"held"}, []jam.Instance{held}, nil, kitPrep{}, byID)
	want := SessionRow{"held", "is held on m1 (m1 is not in role dev's placement); an operator's Restart moves it and drops its state", "", "wait"}
	if len(rows) != 1 || rows[0] != want {
		t.Fatalf("rows = %+v; want [%+v]", rows, want)
	}
}

// byID labels a session by its full id.
func byID(i jam.Instance) string { return i.ActorID }

// imagesFunc is an ImageResolver.
type imagesFunc func(project, role, manager string) (jam.CurrentImage, error)

func (f imagesFunc) CurrentImage(project, role, manager string) (jam.CurrentImage, error) {
	return f(project, role, manager)
}

// A raising or recovering session reads "is preparing its kit image —
// <step>" while a manager (its own, when it has one) builds exactly the kit
// its raise builds: the role's current kit, else the recorded one.
func TestPreparingKitRows(t *testing.T) {
	web2 := jam.KitRef{ID: "web", Version: 2, Digest: "d2"}
	web3 := jam.KitRef{ID: "web", Version: 3, Digest: "d3"}
	var asked []string
	kits := func(kit jam.KitRef, manager string) (jam.ManagerActivity, bool) {
		asked = append(asked, kit.String()+"/"+kit.Digest+" on "+manager)
		if kit != web3 || (manager != "" && manager != "m1") {
			return jam.ManagerActivity{}, false
		}
		return jam.ManagerActivity{Kind: jam.ActivityPrepareKit, Kit: web3, Step: "building", Detail: "step 7/12"}, true
	}
	images := imagesFunc(func(_, role, _ string) (jam.CurrentImage, error) {
		switch role {
		case "web":
			return jam.CurrentImage{Kit: web3, HasKit: true}, nil
		case "plain":
			return jam.CurrentImage{}, nil // raises no kit: the recorded one stands
		}
		return jam.CurrentImage{}, errors.New("role gone")
	})
	kp := kitPrep{kits: kits, images: images}
	// Recorded web2, but the re-raise builds the role's web3.
	rec := jam.Instance{ActorID: "rec", Role: "web", Phase: jam.PhaseRecovering, Kit: web2, Manager: "m1"}
	elsewhere := jam.Instance{ActorID: "far", Role: "web", Phase: jam.PhaseRecovering, Kit: web2, Manager: "m2"}
	raising := jam.Instance{ActorID: "new", Role: "web", Phase: jam.PhaseRaising}
	fallback := jam.Instance{ActorID: "gone", Role: "gone", Phase: jam.PhaseRecovering, Kit: web3}
	stale := jam.Instance{ActorID: "stale", Role: "gone", Phase: jam.PhaseRecovering, Kit: web2}
	live := jam.Instance{ActorID: "live", Role: "web", Phase: jam.PhaseLive, Kit: web3}
	nokit := jam.Instance{ActorID: "nokit", Role: "plain", Phase: jam.PhaseRaising}
	insts := []jam.Instance{rec, elsewhere, raising, fallback, stale, live, nokit}
	ids := []string{"rec", "far", "new", "gone", "stale", "live", "nokit"}
	rows := sessionRows(ids, insts, nil, kp, byID)
	busy := "is preparing its kit image — building step 7/12"
	want := []SessionRow{
		{"rec", busy, "", "busy"},
		{"far", "is recovering", "", "busy"}, // m1's build is not m2's
		{"new", busy, "", "busy"},
		{"gone", busy, "", "busy"},
		{"stale", "is recovering", "", "busy"},
		{"live", "is working", "", "busy"},
		{"nokit", "is starting", "", "busy"},
	}
	if !slices.Equal(rows, want) {
		t.Fatalf("rows = %+v\nwant %+v", rows, want)
	}
	if !slices.Equal(asked, []string{"web@v3/d3 on m1", "web@v3/d3 on m2", "web@v3/d3 on ", "web@v3/d3 on ", "web@v2/d2 on "}) {
		t.Fatalf("lookups = %q", asked)
	}
	// No resolver: the recorded kit. No step yet. No lookup at all.
	if rows := sessionRows([]string{"rec"}, []jam.Instance{rec}, nil, kitPrep{kits: kits}, byID); rows[0].Text != "is recovering" {
		t.Fatalf("no resolver: %+v", rows)
	}
	bare := func(jam.KitRef, string) (jam.ManagerActivity, bool) {
		return jam.ManagerActivity{Kind: jam.ActivityPrepareKit}, true
	}
	if rows := sessionRows([]string{"rec"}, []jam.Instance{rec}, nil, kitPrep{kits: bare}, byID); rows[0].Text != "is preparing its kit image" {
		t.Fatalf("no step: %+v", rows)
	}
	if rows := sessionRows([]string{"rec"}, []jam.Instance{rec}, nil, kitPrep{}, byID); rows[0].Text != "is recovering" {
		t.Fatalf("no lookup: %+v", rows)
	}
}
