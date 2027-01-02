package adminui_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/adminui"
	"github.com/aethons-tools/cove/internal/secretstore"
)

const dispatchPath = "/app/admin/api/projects/donuts/requisitioner"

// dispatchSeed is a config with project donuts (roles jam-go and worker),
// project other (role worker), and connections linear-don (linear),
// gh-donuts (github) and gl-donuts (gitlab).
func dispatchSeed(t *testing.T) jam.Store {
	t.Helper()
	seed := newStore(t)
	mustCreateProject(t, seed, "donuts")
	mustCreateProject(t, seed, "other")
	for _, r := range []struct{ project, name string }{{"donuts", "jam-go"}, {"donuts", "worker"}, {"other", "worker"}} {
		if err := seed.PutRole(r.project, jam.Role{Name: r.name}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []jam.Connection{
		{Kind: "linear", Name: "linear-don", CredName: "linear-tok"},
		{Kind: "github", Name: "gh-donuts", CredName: "gh-tok"},
		{Kind: "gitlab", Name: "gl-donuts", CredName: "gl-tok"},
	} {
		if _, err := seed.CreateConnection(c); err != nil {
			t.Fatal(err)
		}
	}
	return seed
}

// dispatchSeedKeyed is dispatchSeed with donuts keying its units DON-<n>,
// as a project with a requisitioner block must.
func dispatchSeedKeyed(t *testing.T) jam.Store {
	t.Helper()
	seed := dispatchSeed(t)
	if err := seed.SetProjectWork("donuts", jam.ProjectWork{KeyPrefix: "DON"}); err != nil {
		t.Fatal(err)
	}
	return seed
}

func liveConnection(st jam.Store, name string) (jam.Connection, bool) {
	for _, c := range st.ListConnections() {
		if c.Name == name && c.Status == jam.StatusLive {
			return c, true
		}
	}
	return jam.Connection{}, false
}

func ptr[T any](v T) *T { return &v }

func TestDispatchAPIWithoutBlock(t *testing.T) {
	h := editOn(t, editSetup{seed: dispatchSeed(t)}).H
	var d adminui.ProjectDispatch
	if rec := apiDo(t, h, "GET", dispatchPath, nil, &d); rec.Code != 200 {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	if d.Project != "donuts" || d.Config != nil || d.Status != nil || d.JamWide != nil || d.Tickets == nil || len(d.Tickets) != 0 {
		t.Errorf("no block = %+v", d)
	}
	if got := connNames(d.Connections); got != "gh-donuts:github,gl-donuts:gitlab" {
		t.Errorf("connections = %s, want the pull-requests connections", got)
	}
	if strings.Join(d.Roles, ",") != "jam-go,worker" {
		t.Errorf("roles = %v", d.Roles)
	}
	wantErr(t, apiDo(t, h, "GET", "/app/admin/api/projects/gone/requisitioner", nil, nil), 404, "not_found")
}

func connNames(cs []adminui.DispatchConnection) string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Name+":"+c.Kind)
	}
	return strings.Join(out, ",")
}

func TestDispatchAPISetEditTurnOff(t *testing.T) {
	e := editOn(t, editSetup{seed: dispatchSeedKeyed(t)})
	h := e.H
	var d adminui.ProjectDispatch
	// Set up: the two required fields.
	rec := apiDo(t, h, "PUT", dispatchPath, adminui.DispatchSave{Role: ptr("jam-go"), MaxConcurrent: ptr(3)}, &d)
	if rec.Code != 200 || d.Config == nil {
		t.Fatalf("set up = %d %s", rec.Code, rec.Body)
	}
	want := adminui.DispatchConfig{Role: "jam-go", MaxConcurrent: 3, DefaultPoll: "30s"}
	if *d.Config != want {
		t.Errorf("set up config = %+v\nwant %+v", *d.Config, want)
	}
	if p, _ := e.Store().GetProject("donuts"); p.Requisitioner == nil || p.Requisitioner.Role != "jam-go" || p.Requisitioner.NamesTracker() {
		t.Fatalf("branch block = %+v, want it committed, with no tracker", p.Requisitioner)
	}

	// Every optional field set, then a PUT of one field keeps the rest.
	apiDo(t, h, "PUT", dispatchPath, adminui.DispatchSave{PollInterval: ptr("1m"), PullRequests: ptr("gl-donuts"), GitLabURL: ptr("https://gl.example.com")}, &d)
	rec = apiDo(t, h, "PUT", dispatchPath, adminui.DispatchSave{MaxConcurrent: ptr(5)}, &d)
	if rec.Code != 200 {
		t.Fatalf("partial = %d %s", rec.Code, rec.Body)
	}
	want.MaxConcurrent, want.PollInterval, want.PullRequests, want.GitLabURL = 5, "1m", "gl-donuts", "https://gl.example.com"
	if *d.Config != want {
		t.Errorf("after a partial PUT = %+v\nwant %+v", *d.Config, want)
	}
	// Sent empty, an optional field clears.
	apiDo(t, h, "PUT", dispatchPath, adminui.DispatchSave{PollInterval: ptr(""), PullRequests: ptr("gh-donuts"), GitLabURL: ptr("")}, &d)
	if c := d.Config; c.PollInterval != "" || c.PullRequests != "gh-donuts" || c.GitLabURL != "" || c.Role != "jam-go" {
		t.Errorf("cleared = %+v", *c)
	}

	// Turn off.
	if rec := apiDo(t, h, "DELETE", dispatchPath, nil, &d); rec.Code != 200 || d.Config != nil {
		t.Fatalf("turn off = %d %s", rec.Code, rec.Body)
	}
	if p, _ := e.Store().GetProject("donuts"); p.Requisitioner != nil {
		t.Errorf("branch block after turn off = %+v", p.Requisitioner)
	}
}

func TestDispatchAPIRefusals(t *testing.T) {
	seed := dispatchSeedKeyed(t)
	e := editOn(t, editSetup{seed: seed})
	h := e.H
	ok := adminui.DispatchSave{Role: ptr("jam-go"), MaxConcurrent: ptr(2), PullRequests: ptr("gh-donuts")}
	for _, tc := range []struct {
		name  string
		edit  func(s *adminui.DispatchSave)
		field string
	}{
		{"no role", func(s *adminui.DispatchSave) { s.Role = nil }, "requisitioner.role"},
		{"another project's role", func(s *adminui.DispatchSave) { s.Role = ptr("ghost") }, "requisitioner.role"},
		{"max 0", func(s *adminui.DispatchSave) { s.MaxConcurrent = ptr(0) }, "requisitioner.max-concurrent"},
		{"bad poll", func(s *adminui.DispatchSave) { s.PollInterval = ptr("soon") }, "requisitioner.poll-interval"},
		{"unknown pull requests", func(s *adminui.DispatchSave) { s.PullRequests = ptr("ghost") }, "requisitioner.pull-requests"},
		{"linear pull requests", func(s *adminui.DispatchSave) { s.PullRequests = ptr("linear-don") }, "requisitioner.pull-requests"},
		{"gitlab-url on github", func(s *adminui.DispatchSave) { s.GitLabURL = ptr("https://gl.example.com") }, "requisitioner.gitlab-url"},
		{"bad gitlab-url", func(s *adminui.DispatchSave) { s.PullRequests, s.GitLabURL = ptr("gl-donuts"), ptr("gl.example.com") }, "requisitioner.gitlab-url"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := ok
			tc.edit(&s)
			rec := apiDo(t, h, "PUT", dispatchPath, s, nil)
			wantErr(t, rec, 400, "bad_request")
			if !strings.Contains(rec.Body.String(), tc.field) {
				t.Errorf("refusal %s does not name %s", rec.Body, tc.field)
			}
			if p, _ := e.Store().GetProject("donuts"); p.Requisitioner != nil {
				t.Errorf("refused write stored %+v", p.Requisitioner)
			}
		})
	}
	// A connection whose credential no secret store has doesn't plan, so
	// the branch is refused.
	h = editOn(t, editSetup{seed: seed, cred: func(n string) bool { return n != "gh-tok" }}).H
	rec := apiDo(t, h, "PUT", dispatchPath, ok, nil)
	wantErr(t, rec, 409, "conflict")
	if !strings.Contains(rec.Body.String(), "credential gh-tok: no secret store has it") {
		t.Errorf("cred in no store = %s", rec.Body)
	}
}

// The Dispatch write asks the Config env's CredLookup: a credential a store
// failed to answer for is refused naming that store, not saying no store
// has it, and without the store's error text.
func TestDispatchAPICredStoreFailed(t *testing.T) {
	store := dispatchSeedKeyed(t)
	env := jam.ConfigEnv{CredLookup: func(ctx context.Context, n string) (bool, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("lookup has no deadline")
		}
		if n == "gh-tok" {
			return false, &secretstore.StoreError{Store: "managed", Credential: n, Err: errors.New("503 UNAVAILABLE: hunter2")}
		}
		return true, nil
	}}
	h := adminui.RegisterAppForTest(store, testLogger(), nil, nil, func(n string) bool { return n != "gh-tok" }, nil, adminui.WithConfigEnv(env))
	rec := apiDo(t, h, "PUT", dispatchPath, adminui.DispatchSave{Role: ptr("jam-go"), MaxConcurrent: ptr(2), PullRequests: ptr("gh-donuts")}, nil)
	wantErr(t, rec, 400, "bad_request")
	body := rec.Body.String()
	if !strings.Contains(body, "credential gh-tok: secret store managed failed to answer (see the serve log)") {
		t.Errorf("refusal = %s", body)
	}
	for _, bad := range []string{"no secret store has it", "hunter2", "UNAVAILABLE"} {
		if strings.Contains(body, bad) {
			t.Errorf("refusal %s has %q", body, bad)
		}
	}
	if p, _ := store.GetProject("donuts"); p.Requisitioner != nil {
		t.Errorf("refused write stored %+v", p.Requisitioner)
	}
}

func TestDispatchAPIOffBranch(t *testing.T) {
	// Following a repo, the live console refuses: open a branch.
	e := editOn(t, editSetup{seed: dispatchSeedKeyed(t)})
	live := e.H.(modHandler).h
	save := adminui.DispatchSave{Role: ptr("jam-go"), MaxConcurrent: ptr(3)}
	wantErr(t, apiDo(t, live, "PUT", dispatchPath, save, nil), 409, "conflict")
	wantErr(t, apiDo(t, live, "DELETE", dispatchPath, nil, nil), 409, "conflict")
	// With no config repo the config is read-only.
	h, store := adminHandler(t)
	mustCreateProject(t, store, "donuts")
	rec := apiDo(t, h, "PUT", dispatchPath, save, nil)
	wantNoRepo(t, rec.Code, rec.Body.Bytes())
	if rec := apiDo(t, h, "GET", dispatchPath, nil, nil); rec.Code != 200 {
		t.Errorf("GET off a branch = %d %s", rec.Code, rec.Body)
	}
}

func TestDispatchAPIStatus(t *testing.T) {
	seed := dispatchSeed(t)
	since := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	status := func(_ context.Context, project string) (jam.RequisitionerStatus, bool) {
		p, _ := seed.GetProject("donuts")
		switch project {
		case string(p.ID):
			return jam.RequisitionerStatus{
				Config: jam.ProjectRequisitioner{Role: "jam-go"},
				Status: jam.RequisitionerRun{PollInterval: 10 * time.Minute, LastPoll: since, LastResult: "ok", Webhooks: jam.WebhooksHealthy, Running: 2, Cap: 3},
				Tickets: []jam.RequisitionerTicket{{Ticket: "DON-14", Title: "Glaze picker", Agent: "ses_1", Since: since},
					{Ticket: "DON-17", Title: "Box sizes", Agent: "ses_2", Since: since}},
			}, true
		case "other": // a project serve knows by name only
			return jam.RequisitionerStatus{Status: jam.RequisitionerRun{Running: 3}}, true
		}
		return jam.RequisitionerStatus{}, false
	}
	donuts, _ := seed.GetProject("donuts")
	lin, _ := liveConnection(seed, "linear-don")
	units := jam.NewMemUnitStore(nil, nil)
	u, err := units.CreateRef(t.Context(), donuts.ID, &jam.UnitRef{Connection: string(lin.ID), Key: "DON-14", URL: "https://linear.app/donuts/issue/DON-14"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := units.Append(t.Context(), u.ID, jam.NewUnitEvent(jam.UnitSourceJam, since, jam.WorkerStartedData{Session: "ses_1"})); err != nil {
		t.Fatal(err)
	}
	// Another project's unit worked by ses_2 lends DON-17 no URL.
	other, _ := seed.GetProject("other")
	o, err := units.CreateRef(t.Context(), other.ID, &jam.UnitRef{Connection: string(lin.ID), Key: "OTH-3", URL: "https://linear.app/other/issue/OTH-3"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := units.Append(t.Context(), o.ID, jam.NewUnitEvent(jam.UnitSourceJam, since, jam.WorkerStartedData{Session: "ses_2"})); err != nil {
		t.Fatal(err)
	}
	h := adminui.Handler(seed, testLogger(), nil, nil, anyCred, nil, adminui.WithRequisitioners(status, 8), adminui.WithUnits(units))
	var d adminui.ProjectDispatch
	apiDo(t, h, "GET", dispatchPath, nil, &d)
	want := adminui.DispatchStatus{PollInterval: "10m", LastPoll: "2026-11-30T09:00:00Z", LastResult: "ok", Webhooks: "healthy", Running: 2, Cap: 3}
	if d.Status == nil || *d.Status != want {
		t.Fatalf("status = %+v, want %+v", d.Status, want)
	}
	if len(d.Tickets) != 2 || d.Tickets[0].URL != "https://linear.app/donuts/issue/DON-14" || d.Tickets[0].Role != "jam-go" || d.Tickets[1].URL != "" {
		t.Errorf("tickets = %+v", d.Tickets)
	}
	if d.JamWide == nil || *d.JamWide != (adminui.DispatchJamWide{MaxConcurrent: 8, Running: 5}) {
		t.Errorf("jam-wide = %+v", d.JamWide)
	}
}

// The Jam-wide count comes from the Allocator when the status carries it
// (the ledger's outstanding ticket sessions), not the projects' sum.
func TestDispatchAPIJamWideFromAllocator(t *testing.T) {
	seed := dispatchSeed(t)
	p, _ := seed.GetProject("donuts")
	status := func(_ context.Context, project string) (jam.RequisitionerStatus, bool) {
		if project != string(p.ID) {
			return jam.RequisitionerStatus{}, false
		}
		return jam.RequisitionerStatus{Status: jam.RequisitionerRun{Running: 1, Cap: 3,
			JamWide: &jam.RequisitionerJamWide{Running: 6, Cap: 8}}}, true
	}
	h := adminui.Handler(seed, testLogger(), nil, nil, anyCred, nil, adminui.WithRequisitioners(status, 8))
	var d adminui.ProjectDispatch
	apiDo(t, h, "GET", dispatchPath, nil, &d)
	if d.JamWide == nil || *d.JamWide != (adminui.DispatchJamWide{MaxConcurrent: 8, Running: 6}) {
		t.Errorf("jam-wide = %+v, want 6 of 8", d.JamWide)
	}
}
