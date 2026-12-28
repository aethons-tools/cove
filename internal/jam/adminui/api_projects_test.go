package adminui_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/adminui"
	"github.com/aethons-tools/cove/internal/jam/gitsource/gittest"
)

// fakeLog is a SquawkReader holding fixed entries.
type fakeLog []adminui.Logged

func (l fakeLog) Squawks(legacy bool) []adminui.Logged {
	if legacy {
		return nil
	}
	return l
}

func TestProjectsAPI(t *testing.T) {
	e := editOn(t, editSetup{})
	h := e.H
	var c adminui.Created
	if rec := apiDo(t, h, "POST", "/app/admin/api/projects", map[string]string{"name": "acme"}, &c); rec.Code != 201 || c.Path != "config/projects/acme" {
		t.Fatalf("create = %d %+v %s", rec.Code, c, rec.Body)
	}
	var list adminui.ProjectsResponse
	apiDo(t, h, "GET", "/app/admin/api/projects", nil, &list)
	if len(list.Projects) != 1 || list.Projects[0].Name != "acme" {
		t.Fatalf("list = %+v", list)
	}
	var d adminui.ProjectDetail
	if rec := apiDo(t, h, "GET", "/app/admin/api/projects/acme", nil, &d); rec.Code != 200 || d.Name != "acme" || !d.Renamable || d.Context.Scope != "project" {
		t.Fatalf("get = %d %+v", rec.Code, d)
	}
	if d.Members == nil || d.Rooms == nil || d.Escalation == nil || d.Squawks == nil || d.ChatServices == nil {
		t.Errorf("nil lists: %+v", d)
	}
	if rec := apiDo(t, h, "POST", "/app/admin/api/projects/acme/rename", map[string]string{"name": "acme2"}, &c); rec.Code != 200 || c.Path != "config/projects/acme2" {
		t.Fatalf("rename = %d %+v %s", rec.Code, c, rec.Body)
	}
	wantErr(t, apiDo(t, h, "GET", "/app/admin/api/projects/acme", nil, nil), 404, "not_found")
	e.Edit(func(st jam.Store) {
		if err := st.PutRole("acme2", jam.Role{Name: "coder"}); err != nil {
			t.Fatal(err)
		}
	})
	apiDo(t, h, "GET", "/app/admin/api/projects/acme2", nil, &d)
	if d.InUseBy == "" || d.Roles != 1 {
		t.Errorf("in use = %+v", d)
	}
	wantErr(t, apiDo(t, h, "DELETE", "/app/admin/api/projects/acme2", nil, nil), 409, "conflict")
	e.Edit(func(st jam.Store) {
		if err := st.RemoveRole("acme2", "coder"); err != nil {
			t.Fatal(err)
		}
	})
	if rec := apiDo(t, h, "DELETE", "/app/admin/api/projects/acme2", nil, nil); rec.Code != 204 {
		t.Errorf("delete = %d %s", rec.Code, rec.Body)
	}
	if _, ok := e.Store().GetProject("acme2"); ok {
		t.Error("acme2 still on the branch")
	}
	e.Edit(func(st jam.Store) {
		if _, ok := st.GetProject("default"); !ok {
			mustCreateProject(t, st, "default")
		}
	})
	d = adminui.ProjectDetail{}
	apiDo(t, h, "GET", "/app/admin/api/projects/default", nil, &d)
	if d.Name != "default" || d.Renamable {
		t.Error("default is renamable")
	}
}

func TestProjectSectionsAPI(t *testing.T) {
	seed := newStore(t)
	mustCreateProject(t, seed, "acme")
	if _, err := seed.CreateConnection(jam.Connection{Kind: "discord", Name: "disc", CredName: "tok"}); err != nil {
		t.Fatal(err)
	}
	h := editOn(t, editSetup{seed: seed}).H
	var d adminui.ProjectDetail
	apiDo(t, h, "POST", "/app/admin/api/projects/acme/chat-service", map[string]string{"service": "disc"}, &d)
	if d.ChatService != "disc" {
		t.Errorf("chat service = %q", d.ChatService)
	}
	apiDo(t, h, "POST", "/app/admin/api/projects/acme/context", map[string]string{"yaml": "core: hi\n"}, &d)
	if d.Context.Core != "hi" || d.Context.Empty {
		t.Errorf("context = %+v", d.Context)
	}
	apiDo(t, h, "DELETE", "/app/admin/api/projects/acme/context", nil, &d)
	if !d.Context.Empty {
		t.Errorf("cleared context = %+v", d.Context)
	}
	apiDo(t, h, "POST", "/app/admin/api/projects/acme/rooms", map[string]string{"name": "eng", "connection": "disc", "ref": "123"}, &d)
	if len(d.Rooms) != 1 || d.Rooms[0].Name != "eng" || d.Rooms[0].Ref != "123" {
		t.Fatalf("rooms = %+v", d.Rooms)
	}
	rec := apiDo(t, h, "POST", "/app/admin/api/projects/acme/escalation", map[string]string{"category": "x", "tiers": "user:a@soon"}, nil)
	wantErr(t, rec, 400, "bad_request")
	// A chain naming an unknown user would leave the branch unable to load:
	// the save is refused and nothing is committed.
	rec = apiDo(t, h, "POST", "/app/admin/api/projects/acme/escalation", map[string]string{"category": "", "tiers": "user:ghost,channel:eng@15m"}, nil)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "the branch would no longer load") {
		t.Fatalf("unknown-user chain = %d %s", rec.Code, rec.Body)
	}
	apiDo(t, h, "POST", "/app/admin/api/projects/acme/escalation", map[string]string{"category": "", "tiers": "channel:eng@15m"}, &d)
	if len(d.DefaultChain.Tiers) != 1 || len(d.Escalation) != 1 {
		t.Fatalf("chain = %+v", d.DefaultChain)
	}
	tg := d.DefaultChain.Tiers[0].Targets // a room is no tier target: flagged unknown
	if len(tg) != 1 || !tg[0].Unknown || d.DefaultChain.Tiers[0].Timeout != "15m" {
		t.Errorf("targets = %+v", d.DefaultChain.Tiers[0])
	}
	if rec := apiDo(t, h, "DELETE", "/app/admin/api/projects/acme/escalation?category=", nil, &d); rec.Code != 200 {
		t.Errorf("clear = %d %s", rec.Code, rec.Body)
	}
	if len(d.Escalation) != 0 {
		t.Errorf("after clear = %+v", d.Escalation)
	}
	apiDo(t, h, "DELETE", "/app/admin/api/projects/acme/rooms/eng", nil, &d)
	if len(d.Rooms) != 0 {
		t.Errorf("after room removal = %+v", d.Rooms)
	}
}

func TestProjectMembersAPI(t *testing.T) {
	seed := newStore(t)
	mustCreateProject(t, seed, "acme")
	if _, err := seed.CreateUser(jam.User{Name: "alice"}); err != nil {
		t.Fatal(err)
	}
	e := editOn(t, editSetup{seed: seed})
	h := e.H
	alice, _ := e.Store().LookupName(ident.User, "alice") // the branch's id
	var d adminui.ProjectDetail
	apiDo(t, h, "POST", "/app/admin/api/projects/acme/members", map[string]any{"user": "alice", "delivery": "discord:chan-1", "add": true}, &d)
	if len(d.Members) != 1 || d.Members[0].UserID != string(alice) || d.Members[0].DeliverySpec != "discord:chan-1" {
		t.Fatalf("members = %+v", d.Members)
	}
	apiDo(t, h, "POST", "/app/admin/api/projects/acme/members", map[string]any{"user": "alice", "delivery": "", "add": true}, &d)
	if d.Members[0].DeliverySpec != "discord:chan-1" {
		t.Errorf("re-add lost delivery: %+v", d.Members[0])
	}
	apiDo(t, h, "POST", "/app/admin/api/projects/acme/members", map[string]any{"user": string(alice), "delivery": ""}, &d)
	if d.Members[0].DeliverySpec != "" {
		t.Errorf("edit kept delivery: %+v", d.Members[0])
	}
	rec := apiDo(t, h, "POST", "/app/admin/api/projects/acme/members", map[string]any{"user": "alice", "delivery": "discord:user:42"}, nil)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "is an account") {
		t.Errorf("discord user id = %d %s", rec.Code, rec.Body)
	}
	// The refusal changed nothing, so the workspace (and its ids) is kept.
	if again, _ := e.Store().LookupName(ident.User, "alice"); again != alice {
		t.Errorf("alice's id moved after a refused write: %s → %s", alice, again)
	}
	apiDo(t, h, "DELETE", "/app/admin/api/projects/acme/members/"+string(alice), nil, &d)
	if len(d.Members) != 0 {
		t.Errorf("after remove = %+v", d.Members)
	}
}

func TestProjectAPIGone(t *testing.T) {
	h := editOn(t, editSetup{}).H
	for _, c := range []struct{ method, path string }{
		{"POST", "/app/admin/api/projects/gone/chat-service"}, {"POST", "/app/admin/api/projects/gone/members"},
		{"DELETE", "/app/admin/api/projects/gone/rooms/x"}, {"POST", "/app/admin/api/projects/gone/escalation"},
	} {
		var body any
		if c.method == "POST" {
			body = map[string]string{}
		}
		wantErr(t, apiDo(t, h, c.method, c.path, body, nil), 404, "not_found")
	}
}

func TestProjectIntercomLog(t *testing.T) {
	store := newStore(t)
	mustCreateProject(t, store, "acme")
	log := fakeLog{{At: time.Unix(100, 0), From: "alice", FromID: "usr_1", Channel: "eng", ChannelID: "chn_1", Project: "acme", Body: "**hi**", ContentType: "text/markdown"}}
	h := adminui.Handler(store, testLogger(), nil, nil, anyCred, log)
	var d adminui.ProjectDetail
	apiDo(t, h, "GET", "/app/admin/api/projects/acme?section=intercom", nil, &d)
	if !d.LogConfigured || len(d.Squawks) != 1 || !strings.Contains(d.Squawks[0].Body, "<strong>hi</strong>") || d.Squawks[0].From != "alice" {
		t.Errorf("log = %v %+v", d.LogConfigured, d.Squawks)
	}
	apiDo(t, h, "GET", "/app/admin/api/projects/acme", nil, &d)
	if len(d.Squawks) != 0 {
		t.Errorf("squawks without the section = %+v", d.Squawks)
	}
}

func TestProjectAcceptSessionsFromAPI(t *testing.T) {
	seed := newStore(t)
	for _, p := range []string{"acme", "executive", "ops"} {
		mustCreateProject(t, seed, p)
	}
	e := editOn(t, editSetup{seed: seed})
	h := e.H
	const path = "/app/admin/api/projects/acme/accept-sessions-from"
	var d adminui.ProjectDetail
	apiDo(t, h, "GET", "/app/admin/api/projects/acme", nil, &d)
	if d.AcceptSessionsFrom == nil || len(d.AcceptSessionsFrom) != 0 || strings.Join(d.OtherProjects, ",") != "executive,ops" {
		t.Fatalf("before = %q, options %q", d.AcceptSessionsFrom, d.OtherProjects)
	}
	if rec := apiDo(t, h, "PUT", path+"?section=intercom", adminui.AcceptSessionsFromSave{Projects: []string{"executive", "*"}}, &d); rec.Code != 200 {
		t.Fatalf("put = %d %s", rec.Code, rec.Body)
	}
	if strings.Join(d.AcceptSessionsFrom, ",") != "executive,*" {
		t.Errorf("after put = %q", d.AcceptSessionsFrom)
	}
	exec, _ := e.Store().GetProject("executive")
	if p, _ := e.Store().GetProject("acme"); strings.Join(p.AcceptSessionsFrom, ",") != string(exec.ID)+",*" {
		t.Errorf("committed = %q, want executive by id", p.AcceptSessionsFrom)
	}
	// A name that isn't a project of this Jam is refused and nothing changes.
	rec := apiDo(t, h, "PUT", path, adminui.AcceptSessionsFromSave{Projects: []string{"ghost"}}, nil)
	wantErr(t, rec, 400, "bad_request")
	if !strings.Contains(rec.Body.String(), "ghost\\\" is not a project of this Jam") {
		t.Errorf("unknown project = %s", rec.Body)
	}
	if p, _ := e.Store().GetProject("acme"); strings.Join(p.AcceptSessionsFrom, ",") != string(exec.ID)+",*" {
		t.Errorf("after refusal = %q", p.AcceptSessionsFrom)
	}
	// The project itself, and a project listed by name and id, are refused.
	for _, bad := range [][]string{{"acme"}, {"executive", string(exec.ID)}} {
		wantErr(t, apiDo(t, h, "PUT", path, adminui.AcceptSessionsFromSave{Projects: bad}, nil), 400, "bad_request")
	}
	// Jam refuses removing a project the repo's acme lists.
	apiDo(t, h, "PUT", path, adminui.AcceptSessionsFromSave{Projects: []string{"ops"}}, &d)
	ops, _ := e.Store().GetProject("ops")
	if err := e.Store().RemoveProject("ops"); !errors.Is(err, jam.ErrProjectInUse) {
		t.Fatalf("remove listed = %v, want ErrProjectInUse", err)
	}
	// A removed project's entry (one stored before that rule), shown by id,
	// doesn't block other edits, but can't be added again.
	if err := e.Store().SetAcceptSessionsFrom("acme", nil); err != nil {
		t.Fatal(err)
	}
	if err := e.Store().RemoveProject("ops"); err != nil {
		t.Fatal(err)
	}
	if err := e.Store().SetAcceptSessionsFrom("acme", []string{string(ops.ID)}); err != nil {
		t.Fatal(err)
	}
	apiDo(t, h, "GET", "/app/admin/api/projects/acme", nil, &d)
	if strings.Join(d.AcceptSessionsFrom, ",") != string(ops.ID) || strings.Join(d.OtherProjects, ",") != "executive" {
		t.Fatalf("stale = %q, options %q", d.AcceptSessionsFrom, d.OtherProjects)
	}
	if rec := apiDo(t, h, "PUT", path, adminui.AcceptSessionsFromSave{Projects: []string{string(ops.ID), "executive"}}, &d); rec.Code != 200 {
		t.Fatalf("save beside a stale entry = %d %s", rec.Code, rec.Body)
	}
	if strings.Join(d.AcceptSessionsFrom, ",") != string(ops.ID)+",executive" {
		t.Errorf("after save = %q", d.AcceptSessionsFrom)
	}
	apiDo(t, h, "PUT", path, adminui.AcceptSessionsFromSave{Projects: []string{"executive"}}, &d)
	wantErr(t, apiDo(t, h, "PUT", path, adminui.AcceptSessionsFromSave{Projects: []string{string(ops.ID)}}, nil), 400, "bad_request")
	apiDo(t, h, "PUT", path, adminui.AcceptSessionsFromSave{Projects: []string{}}, &d)
	if len(d.AcceptSessionsFrom) != 0 {
		t.Errorf("cleared = %q", d.AcceptSessionsFrom)
	}
	wantErr(t, apiDo(t, h, "PUT", "/app/admin/api/projects/gone/accept-sessions-from", adminui.AcceptSessionsFromSave{}, nil), 404, "not_found")
}

func TestProjectAcceptSessionsFromOffBranch(t *testing.T) {
	seed := newStore(t)
	mustCreateProject(t, seed, "acme")
	mustCreateProject(t, seed, "executive")
	save := adminui.AcceptSessionsFromSave{Projects: []string{"executive"}}
	const path = "/app/admin/api/projects/acme/accept-sessions-from"
	// Following a repo, the live console refuses: open a branch.
	live := editOn(t, editSetup{seed: seed}).H.(modHandler).h
	wantErr(t, apiDo(t, live, "PUT", path, save, nil), 409, "conflict")
	// With no config repo the config is read-only.
	h, store := adminHandler(t)
	mustCreateProject(t, store, "acme")
	mustCreateProject(t, store, "executive")
	rec := apiDo(t, h, "PUT", path, save, nil)
	wantNoRepo(t, rec.Code, rec.Body.Bytes())
	if p, _ := store.GetProject("acme"); len(p.AcceptSessionsFrom) != 0 {
		t.Errorf("written off a branch: %q", p.AcceptSessionsFrom)
	}
}

func TestProjectBooksAPI(t *testing.T) {
	seed := newStore(t)
	mustCreateProject(t, seed, "acme")
	mustCreateProject(t, seed, "web")
	for _, r := range []struct{ project, name string }{{"acme", "editor"}, {"acme", "reviewer"}, {"web", "writer"}} {
		if err := seed.PutRole(r.project, jam.Role{Name: r.name}); err != nil {
			t.Fatal(err)
		}
	}
	p, _ := seed.GetProject("acme")
	gh, err := seed.CreateConnection(jam.Connection{Kind: "github", Name: "gh", CredName: "gh-pat"})
	if err != nil {
		t.Fatal(err)
	}
	p.Repos = []jam.ProjectRepo{{Repo: "aethons-tools/cove", Connection: gh.ID}}
	if err := seed.ApplyConfig(jam.ConfigWrite{Projects: []jam.Project{p}}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"you", "alice"} {
		u, err := seed.CreateUser(jam.User{Name: n})
		if err != nil {
			t.Fatal(err)
		}
		if n == "you" {
			if err := seed.PutMembership(jam.Membership{ProjectID: p.ID, UserID: u.ID}); err != nil {
				t.Fatal(err)
			}
		}
	}
	e := editOn(t, editSetup{seed: seed})
	h := e.H
	const path = "/app/admin/api/projects/acme/books"
	var d adminui.ProjectDetail
	apiDo(t, h, "GET", "/app/admin/api/projects/acme", nil, &d)
	if d.Writers == nil || d.Approvers == nil || d.Reviewer != "" ||
		strings.Join(d.RoleNames, ",") != "editor,reviewer" {
		t.Fatalf("before = %+v", d)
	}
	full := adminui.ProjectBooksSave{Writers: []string{"editor"}, Reviewer: "reviewer", Approvers: []string{"you"}}
	if rec := apiDo(t, h, "PUT", path, full, &d); rec.Code != 200 {
		t.Fatalf("put = %d %s", rec.Code, rec.Body)
	}
	got := adminui.ProjectBooksSave{Writers: d.Writers, Reviewer: d.Reviewer, Approvers: d.Approvers}
	if !reflect.DeepEqual(got, full) {
		t.Errorf("after = %+v, want %+v", got, full)
	}
	stored, _ := e.Store().GetProject("acme")
	if you, _ := e.Store().LookupName(ident.User, "you"); !slices.Equal(stored.Books.Approvers, []ident.ID{you}) || stored.Books.Reviewer != "reviewer" {
		t.Errorf("stored = %+v", stored.Books)
	}
	// Each refusal is at its field, and changes nothing.
	for _, tc := range []struct {
		edit  func(*adminui.ProjectBooksSave)
		field string
	}{
		{func(s *adminui.ProjectBooksSave) { s.Writers = []string{"writer"} }, "writers"}, // another project's role
		{func(s *adminui.ProjectBooksSave) { s.Writers = []string{"editor", "editor"} }, "writers"},
		{func(s *adminui.ProjectBooksSave) { s.Writers = []string{"ghost"} }, "writers"},
		{func(s *adminui.ProjectBooksSave) { s.Reviewer = "ghost" }, "reviewer"},
		{func(s *adminui.ProjectBooksSave) { s.Approvers = []string{"alice"} }, "approvers"}, // not a member
		{func(s *adminui.ProjectBooksSave) { s.Approvers = []string{"nobody"} }, "approvers"},
	} {
		bad := full
		tc.edit(&bad)
		rec := apiDo(t, h, "PUT", path, bad, nil)
		var ae adminui.APIError
		if rec.Code != 400 || json.Unmarshal(rec.Body.Bytes(), &ae) != nil || len(ae.Errors) != 1 || ae.Errors[0].Field != tc.field {
			t.Errorf("%s: got %d %s", tc.field, rec.Code, rec.Body)
		}
	}
	// A refusal names a user by name, and an unknown approver comes with
	// the other fields' problems.
	for _, tc := range []struct {
		edit func(*adminui.ProjectBooksSave)
		want []adminui.FieldError
	}{
		{
			edit: func(s *adminui.ProjectBooksSave) { s.Approvers = []string{"you", "you"} },
			want: []adminui.FieldError{{Field: "approvers", Message: "lists you twice"}},
		},
		{
			edit: func(s *adminui.ProjectBooksSave) {
				s.Approvers, s.Writers = []string{"nobody", "alice"}, []string{"ghost"}
			},
			want: []adminui.FieldError{
				{Field: "approvers", Message: "nobody is not a user"},
				{Field: "writers", Message: "ghost is not a role of project acme"},
				{Field: "approvers", Message: "alice is not a member of project acme"},
			},
		},
		{ // a syntax problem comes with the roles' and members'
			edit: func(s *adminui.ProjectBooksSave) {
				s.Approvers, s.Writers = []string{"alice"}, []string{"", "ghost"}
			},
			want: []adminui.FieldError{
				{Field: "writers", Message: "entry 1 is empty"},
				{Field: "writers", Message: "ghost is not a role of project acme"},
				{Field: "approvers", Message: "alice is not a member of project acme"},
			},
		},
	} {
		bad := full
		tc.edit(&bad)
		rec := apiDo(t, h, "PUT", path, bad, nil)
		var ae adminui.APIError
		if rec.Code != 400 || json.Unmarshal(rec.Body.Bytes(), &ae) != nil || !reflect.DeepEqual(ae.Errors, tc.want) {
			t.Errorf("got %d %s; want %+v", rec.Code, rec.Body, tc.want)
		}
	}
	if after, _ := e.Store().GetProject("acme"); !reflect.DeepEqual(after.Books, stored.Books) {
		t.Errorf("after refusals = %+v", after.Books)
	}
	var cleared adminui.ProjectDetail // fresh: decoding into d would merge its lists
	apiDo(t, h, "PUT", path, adminui.ProjectBooksSave{}, &cleared)
	if len(cleared.Writers) != 0 || len(cleared.Approvers) != 0 || cleared.Reviewer != "" {
		t.Errorf("cleared = %+v", cleared)
	}
	wantErr(t, apiDo(t, h, "PUT", "/app/admin/api/projects/gone/books", adminui.ProjectBooksSave{}, nil), 404, "not_found")
}

func TestProjectWorkAPI(t *testing.T) {
	seed := newStore(t)
	mustCreateProject(t, seed, "acme")
	mustCreateProject(t, seed, "web")
	units := jam.NewMemUnitStore(nil, nil)
	if _, err := units.CreateRef(context.Background(), "prj_acme", &jam.UnitRef{Connection: "linear", Key: "COV-41", Issue: "uuid-41"}, false); err != nil {
		t.Fatal(err)
	}
	unitKeys := func(prefix string) []string { // web's units have keys WEB-<n>
		if prefix == "WEB" {
			return []string{"web"}
		}
		return nil
	}
	e := editOn(t, editSetup{seed: seed, unitKeys: unitKeys, opts: []adminui.Option{adminui.WithUnits(units)}})
	h := e.H
	const path = "/app/admin/api/projects/acme/work"
	var d adminui.ProjectDetail
	apiDo(t, h, "GET", "/app/admin/api/projects/acme", nil, &d)
	if d.KeyPrefix != "" || d.NextKey != "" {
		t.Fatalf("before = %q, %q", d.KeyPrefix, d.NextKey)
	}
	if rec := apiDo(t, h, "PUT", path, adminui.ProjectWorkSave{KeyPrefix: "COV"}, &d); rec.Code != 200 {
		t.Fatalf("put = %d %s", rec.Code, rec.Body)
	}
	if d.KeyPrefix != "COV" || d.NextKey != "COV-42" {
		t.Errorf("after = %q, %q; want COV, COV-42 (after the unit COV-41)", d.KeyPrefix, d.NextKey)
	}
	if p, _ := e.Store().GetProject("acme"); p.Work.KeyPrefix != "COV" {
		t.Errorf("stored = %+v", p.Work)
	}
	// Each refusal is at keyPrefix, and changes nothing.
	for _, bad := range []string{"cov", "1COV", "ABCDEFGHIJK", "WEB"} {
		rec := apiDo(t, h, "PUT", path, adminui.ProjectWorkSave{KeyPrefix: bad}, nil)
		var ae adminui.APIError
		if rec.Code != 400 || json.Unmarshal(rec.Body.Bytes(), &ae) != nil || len(ae.Errors) != 1 || ae.Errors[0].Field != "keyPrefix" {
			t.Errorf("%s: got %d %s", bad, rec.Code, rec.Body)
		}
	}
	rec := apiDo(t, h, "PUT", "/app/admin/api/projects/web/work", adminui.ProjectWorkSave{KeyPrefix: "COV"}, nil)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "project acme has key prefix COV") {
		t.Errorf("another project's prefix: got %d %s", rec.Code, rec.Body)
	}
	if p, _ := e.Store().GetProject("acme"); p.Work.KeyPrefix != "COV" {
		t.Errorf("after refusals = %+v", p.Work)
	}
	var cleared adminui.ProjectDetail
	apiDo(t, h, "PUT", path, adminui.ProjectWorkSave{}, &cleared)
	if cleared.KeyPrefix != "" || cleared.NextKey != "" {
		t.Errorf("cleared = %+v", cleared)
	}
	wantErr(t, apiDo(t, h, "PUT", "/app/admin/api/projects/gone/work", adminui.ProjectWorkSave{}, nil), 404, "not_found")
	// Off a branch the config is read-only.
	live, store := adminHandler(t)
	mustCreateProject(t, store, "acme")
	rec = apiDo(t, live, "PUT", path, adminui.ProjectWorkSave{KeyPrefix: "COV"}, nil)
	wantNoRepo(t, rec.Code, rec.Body.Bytes())
}

// The Work page shows the tracker a project's block still names, with its
// units, and Cut over sets the key prefix and drops the tracker in one
// commit; a refusal names its field and changes nothing.
func TestProjectWorkCutoverAPI(t *testing.T) {
	unitKeys := func(prefix string) []string { // other's units have keys OTH-<n>
		if prefix == "OTH" {
			return []string{"other"}
		}
		return nil
	}
	units := jam.NewMemUnitStore(nil, nil)
	e := editOn(t, editSetup{seed: dispatchSeed(t), unitKeys: unitKeys, opts: []adminui.Option{adminui.WithUnits(units)}})
	h := e.H
	var d adminui.ProjectDetail
	if rec := apiDo(t, h, "GET", "/app/admin/api/projects/donuts", nil, &d); rec.Code != 200 || d.Tracker != nil {
		t.Fatalf("no block: %d tracker %+v", rec.Code, d.Tracker)
	}
	if rec := apiDo(t, h, "POST", "/app/admin/api/projects/donuts/work/cutover", adminui.ProjectWorkSave{KeyPrefix: "DON"}, nil); rec.Code != 409 {
		t.Errorf("cutover with no tracker = %d %s; want 409", rec.Code, rec.Body)
	}
	apiDo(t, h, "PUT", dispatchPath, adminui.DispatchSave{Connection: ptr("gh-donuts"), Repo: ptr("acme/donuts"), Role: ptr("jam-go"), MaxConcurrent: ptr(3)}, nil)
	// The units are the live Jam's, keyed by the live project's id: the
	// branch's scratch store gives donuts an id of its own.
	mustCreateProject(t, e.Live, "donuts")
	donuts, _ := e.Live.GetProject("donuts")
	if b, _ := e.Store().GetProject("donuts"); b.ID == donuts.ID {
		t.Fatalf("the branch's project has the live id %s; the test needs them apart", b.ID)
	}
	gh, _ := liveConnection(e.Store(), "gh-donuts")
	for i, done := range []bool{false, false, true} {
		u, err := units.CreateRef(t.Context(), donuts.ID, &jam.UnitRef{Connection: string(gh.ID), Key: fmt.Sprintf("acme/donuts#%d", i+1), Issue: fmt.Sprint(i + 1)}, false)
		if err != nil {
			t.Fatal(err)
		}
		if done {
			if _, err := units.Append(t.Context(), u.ID, jam.NewUnitEvent(string(gh.ID), time.Now(), jam.IssueObservedData{Updated: time.Now(), Status: ptr(jam.UnitDone)})); err != nil {
				t.Fatal(err)
			}
		}
	}
	apiDo(t, h, "GET", "/app/admin/api/projects/donuts", nil, &d)
	if want := (adminui.WorkTracker{Name: "github acme/donuts", Units: 3, Open: 2}); d.Tracker == nil || *d.Tracker != want {
		t.Fatalf("tracker = %+v; want %+v", d.Tracker, want)
	}

	// Each refusal names keyPrefix, and changes nothing.
	const path = "/app/admin/api/projects/donuts/work/cutover"
	for _, bad := range []string{"", "don", "OTH"} {
		rec := apiDo(t, h, "POST", path, adminui.ProjectWorkSave{KeyPrefix: bad}, nil)
		var ae adminui.APIError
		if rec.Code != 400 || json.Unmarshal(rec.Body.Bytes(), &ae) != nil || len(ae.Errors) != 1 || ae.Errors[0].Field != "keyPrefix" {
			t.Errorf("%q: got %d %s", bad, rec.Code, rec.Body)
		}
	}
	if p, _ := e.Store().GetProject("donuts"); p.Work.KeyPrefix != "" || p.Requisitioner == nil || !p.Requisitioner.NamesTracker() {
		t.Fatalf("after refusals = %+v, %+v", p.Work, p.Requisitioner)
	}

	head := gittest.Head(t, e.url, editBranch)
	if rec := apiDo(t, h, "POST", path, adminui.ProjectWorkSave{KeyPrefix: " DON "}, &d); rec.Code != 200 {
		t.Fatalf("cutover = %d %s", rec.Code, rec.Body)
	}
	if d.KeyPrefix != "DON" || d.Tracker != nil {
		t.Errorf("after = %q, tracker %+v", d.KeyPrefix, d.Tracker)
	}
	p, _ := e.Store().GetProject("donuts")
	r := p.Requisitioner
	if p.Work.KeyPrefix != "DON" || r == nil || r.NamesTracker() || r.Connection != "" || r.Role != "jam-go" || r.MaxConcurrent != 3 {
		t.Fatalf("stored = %+v, %+v", p.Work, r)
	}
	if r.PullRequests != gh.ID {
		t.Errorf("pull-requests = %q; want the GitHub tracker's connection %q, so the PR watcher carries on", r.PullRequests, gh.ID)
	}
	if n := strings.TrimSpace(gittest.Git(t, e.url, "rev-list", "--count", head+".."+gittest.Head(t, e.url, editBranch))); n != "1" {
		t.Errorf("cutover made %s commits; want 1", n)
	}
}
