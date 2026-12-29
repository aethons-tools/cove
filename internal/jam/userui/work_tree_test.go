package userui

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
)

// The Work tab's tree, GET api/work, and its saved grouping and sorting
// (the architecture book's member tabs page, The work tree).

func workTreeAs(t *testing.T, c *convEnv, p jam.Participant, query string) WorkTree {
	t.Helper()
	rec := httptest.NewRecorder()
	Handler(c.Deps, nil).ServeHTTP(rec, asPrincipal(httptest.NewRequest("GET", "/app/user/api/work"+query, nil), p, false))
	return decodeAs[WorkTree](t, rec)
}

// treeKeys is tree's rows' keys, in order.
func treeKeys(tree WorkTree) []string {
	keys := []string{}
	for _, r := range tree.Units {
		keys = append(keys, r.Key)
	}
	return keys
}

// treeRow is tree's row of key.
func treeRow(t *testing.T, tree WorkTree, key string) WorkTreeRow {
	t.Helper()
	for _, r := range tree.Units {
		if r.Key == key {
			return r
		}
	}
	t.Fatalf("no row %s in %q", key, treeKeys(tree))
	return WorkTreeRow{}
}

// The tree has a row for each open unit the viewer may read, with its
// fields, its spec's state, and its current worker.
func TestWorkTreeRows(t *testing.T) {
	c, cov1, cov2 := unitsEnv(t)
	proj, _ := c.st.GetProject("proj")
	st := books.NewMem(anchors.StripMarks)
	switchTree(t, st, string(proj.ID), books.TreeRequest{ID: "COV-1", Title: "Say more", Changelog: "More", State: books.Proposed, Version: 1})
	c.Deps.Books, c.Deps.Trees = st, st
	tree := workTreeAs(t, c, c.p, "")
	if got := treeKeys(tree); !reflect.DeepEqual(got, []string{"COV-1", "COV-2"}) {
		t.Fatalf("rows = %q, want COV-1 and COV-2", got)
	}
	want := WorkTreeRow{Key: "COV-1", Project: "proj", Title: "Fix the flaky login test", Status: "in-review", Changed: cov1.Updated,
		Spec:   &WorkTreeSpec{State: "proposed"},
		Worker: &WorkWorker{ID: c.spider.ActorID, ShortID: c.short(t, c.spider.ActorID), Label: "spider", State: CardThinking}}
	if got := treeRow(t, tree, "COV-1"); !reflect.DeepEqual(got, want) {
		t.Errorf("COV-1 = %+v\nwant %+v", got, want)
	}
	want = WorkTreeRow{Key: "COV-2", Project: "proj", Status: "backlog", Changed: cov2.Updated}
	if got := treeRow(t, tree, "COV-2"); !reflect.DeepEqual(got, want) {
		t.Errorf("COV-2 = %+v\nwant %+v", got, want)
	}
}

// A row has its unit's parent, lane, and priority.
func TestWorkTreeParentLanePriority(t *testing.T) {
	c, cov1, _ := unitsEnv(t)
	if err := c.st.SetProjectWork("proj", jam.ProjectWork{KeyPrefix: "PRJ"}); err != nil {
		t.Fatal(err)
	}
	units := c.Deps.Units.(*jam.MemUnitStore)
	units.KeyPrefixes(jam.ProjectKeyPrefixes(c.st))
	proj, _ := c.st.GetProject("proj")
	child, err := units.Create(t.Context(), proj.ID, jam.UnitFields{Title: "Child", Parent: cov1.ID, Priority: 2, Lane: jam.LaneAttended}, "user:alice")
	if err != nil {
		t.Fatal(err)
	}
	got := treeRow(t, workTreeAs(t, c, c.p, ""), child.Key())
	if got.Parent == nil || *got.Parent != (WorkRef{Key: "COV-1", Title: "Fix the flaky login test", Status: "in-review"}) {
		t.Errorf("%s's parent = %+v, want COV-1 with its title and status", child.Key(), got.Parent)
	}
	if got.Lane != "attended" || got.Priority != 2 {
		t.Errorf("%s's lane, priority = %q, %d; want attended, 2", child.Key(), got.Lane, got.Priority)
	}
}

// A unit with a request on it and another with its key has the spec
// jam.UnitSpec finds: the one on it.
func TestWorkTreeSpecOnUnit(t *testing.T) {
	c, cov1, _ := unitsEnv(t)
	proj, _ := c.st.GetProject("proj")
	st := books.NewMem(anchors.StripMarks)
	switchTree(t, st, string(proj.ID),
		books.TreeRequest{ID: "COV-1", Title: "By key", Changelog: "Key", State: books.Draft, Version: 1},
		books.TreeRequest{ID: "R-1", Title: "On it", Changelog: "On it", State: books.Approved, Version: 1, Unit: string(cov1.ID)})
	c.Deps.Books, c.Deps.Trees = st, st
	cov1, _ = c.Deps.Units.Unit(cov1.ID)
	rq, ok, err := jam.UnitSpec(t.Context(), jam.ModelRequests{Trees: st}, cov1)
	if err != nil || !ok {
		t.Fatalf("UnitSpec: %v, %v", ok, err)
	}
	got := treeRow(t, workTreeAs(t, c, c.p, ""), "COV-1")
	if got.Spec == nil || got.Spec.State != string(rq.State) {
		t.Errorf("COV-1's spec = %+v, want %s's state %s", got.Spec, rq.ID, rq.State)
	}
	if rq.ID != "R-1" {
		t.Errorf("UnitSpec = %s, want R-1 (the test's premise)", rq.ID)
	}
}

// A unit the viewer may not read is left out: one whose log they may not
// see, and every unit for one who isn't a member.
func TestWorkTreeAccess(t *testing.T) {
	c, _, _ := unitsEnv(t)
	ctx := t.Context()
	proj, _ := c.st.GetProject("proj")
	units := c.Deps.Units.(*jam.MemUnitStore)
	hidden, err := units.CreateRef(ctx, proj.ID, &jam.UnitRef{Connection: "linear", Key: "COV-3"}, false)
	if err != nil {
		t.Fatal(err)
	}
	log, err := c.st.CreateChannel(jam.Channel{ID: ident.New(ident.Channel), ProjectID: proj.ID, Kind: jam.SourceWork, Key: "linear/COV-3", Label: "COV-3"})
	if err != nil {
		t.Fatal(err)
	}
	if err := units.SetUnitLog(ctx, hidden.ID, log.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.st.ArchiveChannel(log.ID); err != nil {
		t.Fatal(err)
	}
	if rec := workAs(c, c.p, false, "COV-3"); rec.Code != http.StatusNotFound {
		t.Fatalf("alice reads COV-3: status %d, want 404", rec.Code)
	}
	if got := treeKeys(workTreeAs(t, c, c.p, "")); !reflect.DeepEqual(got, []string{"COV-1", "COV-2"}) {
		t.Errorf("alice's rows = %q, want COV-1 and COV-2", got)
	}
	carol := jam.Participant{UserID: ident.New(ident.User), Name: "carol", Projects: []string{"proj"}}
	if got := treeKeys(workTreeAs(t, c, carol, "")); len(got) != 0 {
		t.Errorf("carol's rows = %q, want none", got)
	}
}

// closed=1 adds the units done and canceled.
func TestWorkTreeClosed(t *testing.T) {
	c, _, _ := unitsEnv(t)
	ctx := t.Context()
	proj, _ := c.st.GetProject("proj")
	units := c.Deps.Units
	for key, status := range map[string]jam.UnitStatus{"COV-3": jam.UnitDone, "COV-4": jam.UnitCanceled} {
		u, err := units.CreateRef(ctx, proj.ID, &jam.UnitRef{Connection: "linear", Key: key}, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := units.Append(ctx, u.ID, jam.UnitEvent{Kind: jam.KindIssueObserved, Source: "linear", At: time.Now(), Data: jam.IssueObservedData{Updated: time.Now(), Status: &status}}); err != nil {
			t.Fatal(err)
		}
	}
	if got := treeKeys(workTreeAs(t, c, c.p, "")); !reflect.DeepEqual(got, []string{"COV-1", "COV-2"}) {
		t.Errorf("open rows = %q, want COV-1 and COV-2", got)
	}
	if got := treeKeys(workTreeAs(t, c, c.p, "?closed=1")); !reflect.DeepEqual(got, []string{"COV-1", "COV-2", "COV-3", "COV-4"}) {
		t.Errorf("rows with closed = %q, want COV-1 to COV-4", got)
	}
}

// project, repeated, limits the tree to those of the viewer's projects.
func TestWorkTreeProject(t *testing.T) {
	c, _, _ := unitsEnv(t)
	if err := c.st.CreateProject("other"); err != nil {
		t.Fatal(err)
	}
	other, _ := c.st.GetProject("other")
	if err := c.st.AddMember(other.ID, c.p.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Deps.Units.CreateRef(t.Context(), other.ID, &jam.UnitRef{Connection: "linear", Key: "OTH-1"}, false); err != nil {
		t.Fatal(err)
	}
	both := c.p
	both.Projects = []string{"proj", "other"}
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"", []string{"OTH-1", "COV-1", "COV-2"}},
		{"?project=other", []string{"OTH-1"}},
		{"?project=proj", []string{"COV-1", "COV-2"}},
		{"?project=proj&project=other", []string{"OTH-1", "COV-1", "COV-2"}},
		{"?project=nope", []string{}},
	} {
		if got := treeKeys(workTreeAs(t, c, both, tc.query)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q: rows = %q, want %q", tc.query, got, tc.want)
		}
	}
	// Not among the viewer's projects: none of its units.
	if got := treeKeys(workTreeAs(t, c, c.p, "?project=other")); len(got) != 0 {
		t.Errorf("alice without other: rows = %q, want none", got)
	}
}

// A row's unread is the viewer's unread in its work log, and needsYou is
// set by an open ask they may answer there.
func TestWorkTreeUnreadAndNeedsYou(t *testing.T) {
	c, _, _ := unitsEnv(t)
	if row := treeRow(t, workTreeAs(t, c, c.p, ""), "COV-1"); row.Unread != 0 || row.NeedsYou {
		t.Fatalf("COV-1 at first: unread %d, needsYou %v; want 0, false", row.Unread, row.NeedsYou)
	}
	if err := c.st.JoinChannel(c.work.ID, c.p.UserID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Intercom.PostTrusted(c.work, intercom.Squawk{From: ident.ID(c.spider.ActorID), Body: "progress"}); err != nil {
		t.Fatal(err)
	}
	if row := treeRow(t, workTreeAs(t, c, c.p, ""), "COV-1"); row.Unread != 1 || row.NeedsYou {
		t.Fatalf("COV-1 after a message: unread %d, needsYou %v; want 1, false", row.Unread, row.NeedsYou)
	}
	if _, err := c.Intercom.PostTrusted(c.work, intercom.Squawk{From: ident.ID(c.spider.ActorID), Body: "asked", ContentType: intercom.ContentPlain,
		Parts: []intercom.Part{intercom.AskPart(intercom.AskEvent{Event: intercom.AskEventAsk, Question: "Merge?", Options: yesNoOpts})}}); err != nil {
		t.Fatal(err)
	}
	if row := treeRow(t, workTreeAs(t, c, c.p, ""), "COV-1"); row.Unread != 2 || !row.NeedsYou {
		t.Errorf("COV-1 after an ask: unread %d, needsYou %v; want 2, true", row.Unread, row.NeedsYou)
	}
	if row := treeRow(t, workTreeAs(t, c, c.p, ""), "COV-2"); row.Unread != 0 || row.NeedsYou {
		t.Errorf("COV-2, with no log: unread %d, needsYou %v; want 0, false", row.Unread, row.NeedsYou)
	}
}

// needsYou is set, with no ask, while an agent in the work log is blocked.
func TestWorkTreeNeedsYouBlocked(t *testing.T) {
	c, _, _ := unitsEnv(t)
	spider := c.spider
	spider.Phase, spider.Activity = jam.PhaseLive, jam.ActivityBlocked
	if err := c.st.PutInstance(spider); err != nil {
		t.Fatal(err)
	}
	if row := treeRow(t, workTreeAs(t, c, c.p, ""), "COV-1"); row.Unread != 0 || !row.NeedsYou {
		t.Errorf("COV-1 with its worker blocked: unread %d, needsYou %v; want 0, true", row.Unread, row.NeedsYou)
	}
}

func workTreePrefsAs(t *testing.T, c *convEnv, p jam.Participant, method, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, "/app/user/api/prefs/work-tree", nil)
	} else {
		r = httptest.NewRequest(method, "/app/user/api/prefs/work-tree", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	Handler(c.Deps, nil).ServeHTTP(rec, asPrincipal(r, p, false))
	return rec
}

// The tree's grouping and sorting are saved per user: state and priority
// until they save others; a value the tree doesn't know is refused.
func TestWorkTreePrefs(t *testing.T) {
	c := newConvEnv(t)
	get := func(p jam.Participant) WorkTreePrefs {
		t.Helper()
		return decodeAs[WorkTreePrefs](t, workTreePrefsAs(t, c, p, "GET", ""))
	}
	if got := get(c.p); got != (WorkTreePrefs{Group: "state", Sort: "priority"}) {
		t.Errorf("defaults = %+v, want state and priority", got)
	}
	if rec := workTreePrefsAs(t, c, c.p, "PUT", `{"group":"project","sort":"changed"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("PUT: status %d: %s", rec.Code, rec.Body)
	}
	if got := get(c.p); got != (WorkTreePrefs{Group: "project", Sort: "changed"}) {
		t.Errorf("after PUT = %+v, want project and changed", got)
	}
	bob := jam.Participant{UserID: c.bob, Name: "bob", Projects: []string{"proj"}}
	if got := get(bob); got != (WorkTreePrefs{Group: "state", Sort: "priority"}) {
		t.Errorf("bob's = %+v, want the defaults", got)
	}
	for _, body := range []string{`{"group":"owner","sort":"key"}`, `{"group":"none","sort":"title"}`, `{}`} {
		if rec := workTreePrefsAs(t, c, c.p, "PUT", body); rec.Code != http.StatusBadRequest {
			t.Errorf("PUT %s: status %d, want 400", body, rec.Code)
		}
	}
	if got := get(c.p); got != (WorkTreePrefs{Group: "project", Sort: "changed"}) {
		t.Errorf("after refused PUTs = %+v, want project and changed", got)
	}
}
