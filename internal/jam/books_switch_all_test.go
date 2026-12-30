package jam

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/signal/signaltest"
)

// addMarksProject gives the fixture's store and books a second project with
// one page and one open request.
func (f *switchFixture) addMarksProject(t *testing.T, name, reqConfig string) Project {
	t.Helper()
	if err := f.sw.Store.CreateProject(name); err != nil {
		t.Fatal(err)
	}
	p, _ := f.sw.Store.GetProject(name)
	ctx := context.Background()
	set := books.Set{Commit: c1, Books: []books.BookFiles{{
		Book:  books.Book{Name: "help", Folder: "help", Config: []byte("name: help\ntitle: Help\n")},
		Files: []books.File{{Path: "start.md", Data: []byte(reqStart)}},
	}}}
	if _, err := f.books.Replace(ctx, string(p.ID), set); err != nil {
		t.Fatal(err)
	}
	if err := f.books.SeedRequest(string(p.ID), books.Request{ID: "BET-1", Unit: "BET-7", Author: "user:ada", Config: []byte(reqConfig)}); err != nil {
		t.Fatal(err)
	}
	return p
}

func (f *switchFixture) modelOf(t *testing.T, p Project) string {
	t.Helper()
	m, err := f.books.Model(context.Background(), string(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSwitchRemainingSwitchesEveryMarksProject(t *testing.T) {
	f := newSwitchFixture(t, switchReq) // acme: marks, one page, one open request
	ctx := context.Background()
	beta := f.addMarksProject(t, "beta", switchReq)
	if _, err := f.sw.Switch(ctx, "beta", true); err != nil { // beta is on trees already
		t.Fatal(err)
	}
	signaltest.Recv(t, f.sigs)
	betaBefore, _ := f.books.TreeRequest(ctx, string(beta.ID), "BET-1")
	if err := f.sw.Store.CreateProject("gamma"); err != nil { // no book set
		t.Fatal(err)
	}
	gamma, _ := f.sw.Store.GetProject("gamma")

	if err := f.sw.SwitchRemaining(ctx); err != nil {
		t.Fatal(err)
	}
	if m := f.model(t); m != books.ModelTree {
		t.Fatalf("acme model = %q; want tree", m)
	}
	r, err := f.books.TreeRequest(ctx, string(f.project.ID), "COV-1")
	if err != nil {
		t.Fatal(err)
	}
	spec, err := f.books.TreeSpec(ctx, string(f.project.ID), "ACME-7")
	if err != nil {
		t.Fatal(err)
	}
	if r.ID != "COV-1" || spec.ID != "COV-1" || spec.Unit != "ACME-7" || spec.State != r.State {
		t.Errorf("request = %+v, spec = %+v", r, spec)
	}
	betaAfter, _ := f.books.TreeRequest(ctx, string(beta.ID), "BET-1")
	if betaAfter.Version != betaBefore.Version || len(betaAfter.Edits) != len(betaBefore.Edits) {
		t.Errorf("beta changed: %+v -> %+v", betaBefore, betaAfter)
	}
	if _, err := f.books.Model(ctx, string(gamma.ID)); err == nil {
		t.Errorf("gamma has a book set")
	}
	sig := signaltest.Recv(t, f.sigs)
	if sig.Books == nil || sig.Books.Project != string(f.project.ID) {
		t.Errorf("signal = %+v; want acme's", sig)
	}
	if n := f.signals(); n != 0 {
		t.Errorf("%d more signals; want one", n)
	}
}

func TestSwitchRemainingKeepsGoingPastAFailure(t *testing.T) {
	f := newSwitchFixture(t, "- not\n- a mapping\n") // acme fails its conversion
	beta := f.addMarksProject(t, "beta", switchReq)
	var logs bytes.Buffer
	f.sw.Log = testLoggerTo(&logs)

	if err := f.sw.SwitchRemaining(context.Background()); err != nil {
		t.Fatalf("SwitchRemaining = %v; want nil", err)
	}
	if m := f.model(t); m != books.ModelMarks {
		t.Errorf("acme model = %q; want marks", m)
	}
	if m := f.modelOf(t, beta); m != books.ModelTree {
		t.Errorf("beta model = %q; want tree", m)
	}
	out := logs.String()
	if !strings.Contains(out, "level=ERROR") || !strings.Contains(out, "acme") || !strings.Contains(out, "bad-request") {
		t.Errorf("log lacks an error naming acme and bad-request:\n%s", out)
	}
	// A tree route on the failed project answers the 409.
	ts := booksAdminServer(t, f.sw, &BookSettings{Trees: f.books, Locks: f.locks})
	resp := adminPutText(t, ts.URL+"/admin/books/acme/books/help", `{"public":true}`)
	if resp.code != 409 || !strings.Contains(resp.body, errNotTreeText) {
		t.Errorf("tree route on acme: %d %q; want 409 %q", resp.code, resp.body, errNotTreeText)
	}
}

func TestSwitchRemainingIsIdempotent(t *testing.T) {
	f := newSwitchFixture(t, switchReq)
	ctx := context.Background()
	if err := f.sw.SwitchRemaining(ctx); err != nil {
		t.Fatal(err)
	}
	signaltest.Recv(t, f.sigs)
	before, _ := f.books.TreeRequest(ctx, string(f.project.ID), "COV-1")
	if err := f.sw.SwitchRemaining(ctx); err != nil {
		t.Fatal(err)
	}
	after, _ := f.books.TreeRequest(ctx, string(f.project.ID), "COV-1")
	if after.Version != before.Version || len(after.Edits) != len(before.Edits) {
		t.Errorf("request changed: %+v -> %+v", before, after)
	}
	if n := f.signals(); n != 0 {
		t.Errorf("%d signals on the second run; want none", n)
	}
}

// failingTrees is a TreeStore whose Model fails for the projects in model,
// and whose SwitchToTree fails for those in switches.
type failingTrees struct {
	books.TreeStore
	model, switches map[string]bool
}

var errFailingTrees = errors.New("the tree store is down")

func (f failingTrees) Model(ctx context.Context, project string) (string, error) {
	if f.model[project] {
		return "", errFailingTrees
	}
	return f.TreeStore.Model(ctx, project)
}

func (f failingTrees) SwitchToTree(ctx context.Context, project string, bs []books.TreeBook, pages []tree.Page, files []books.File, requests []books.TreeRequest, aliases []books.PageAlias) error {
	if f.switches[project] {
		return errFailingTrees
	}
	return f.TreeStore.SwitchToTree(ctx, project, bs, pages, files, requests, aliases)
}

// A model that can't be read, and a switch that fails for another reason,
// are each logged; the project stays on marks and the loop goes on.
func TestSwitchRemainingLogsOtherErrors(t *testing.T) {
	f := newSwitchFixture(t, switchReq)             // acme: its model can't be read
	beta := f.addMarksProject(t, "beta", switchReq) // beta: its switch fails
	gamma := f.addMarksProject(t, "gamma", switchReq)
	f.sw.Trees = failingTrees{TreeStore: f.books, model: map[string]bool{string(f.project.ID): true}, switches: map[string]bool{string(beta.ID): true}}
	var logs bytes.Buffer
	f.sw.Log = testLoggerTo(&logs)

	if err := f.sw.SwitchRemaining(context.Background()); err != nil {
		t.Fatalf("SwitchRemaining = %v; want nil", err)
	}
	if m := f.model(t); m != books.ModelMarks {
		t.Errorf("acme model = %q; want marks", m)
	}
	if m := f.modelOf(t, beta); m != books.ModelMarks {
		t.Errorf("beta model = %q; want marks", m)
	}
	if m := f.modelOf(t, gamma); m != books.ModelTree {
		t.Errorf("gamma model = %q; want tree", m)
	}
	var acme, betaLine string
	for l := range strings.Lines(logs.String()) {
		switch {
		case strings.Contains(l, "project=acme"):
			acme = l
		case strings.Contains(l, "project=beta"):
			betaLine = l
		}
	}
	if !strings.Contains(acme, "level=ERROR") || !strings.Contains(acme, "reading the model failed") || !strings.Contains(acme, errFailingTrees.Error()) {
		t.Errorf("acme's log line = %q; want the model read error", acme)
	}
	if !strings.Contains(betaLine, "level=ERROR") || !strings.Contains(betaLine, "stays on marks") || !strings.Contains(betaLine, errFailingTrees.Error()) {
		t.Errorf("beta's log line = %q; want the switch error", betaLine)
	}
}

type textResponse struct {
	code int
	body string
}

func adminPutText(t *testing.T, url, body string) textResponse {
	t.Helper()
	req, err := http.NewRequest("PUT", url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return textResponse{resp.StatusCode, string(data)}
}

func TestSwitchRemainingGivesNavIDs(t *testing.T) {
	f := newTreeFixture(t) // on trees, its nav's entry with no id
	sw := &BooksSwitch{Store: f.store, Books: f.books, Trees: f.books, Locks: &BooksLocks{}}
	if err := sw.SwitchRemaining(context.Background()); err != nil {
		t.Fatal(err)
	}
	nav := f.treeBook().Nav
	if len(nav) != 1 || nav[0].ID == "" {
		t.Fatalf("nav = %+v; want its entry given an id", nav)
	}
	if err := sw.SwitchRemaining(context.Background()); err != nil {
		t.Fatal(err)
	}
	if again := f.treeBook().Nav; again[0].ID != nav[0].ID {
		t.Errorf("a second start changed the id: %+v, was %+v", again, nav)
	}
}

// cancellingTrees is a TreeStore that cancels the run's context, then fails
// with its error, in Model for the projects in model, in SwitchToTree for
// those in switches, in ViewTree for those in view and in TreeBooks for
// those in trees: a signal arriving mid-loop. For the projects in
// afterModel, Model answers and then cancels, so the next step (the books
// lock) sees the context ended.
type cancellingTrees struct {
	books.TreeStore
	cancel                                   context.CancelFunc
	model, afterModel, switches, view, trees map[string]bool
}

func (c cancellingTrees) Model(ctx context.Context, project string) (string, error) {
	if c.model[project] {
		c.cancel()
		return "", ctx.Err()
	}
	m, err := c.TreeStore.Model(ctx, project)
	if c.afterModel[project] {
		c.cancel()
	}
	return m, err
}

func (c cancellingTrees) TreeBooks(ctx context.Context, project string) ([]books.TreeBook, error) {
	if c.trees[project] {
		c.cancel()
		return nil, ctx.Err()
	}
	return c.TreeStore.TreeBooks(ctx, project)
}

func (c cancellingTrees) SwitchToTree(ctx context.Context, project string, bs []books.TreeBook, pages []tree.Page, files []books.File, requests []books.TreeRequest, aliases []books.PageAlias) error {
	if c.switches[project] {
		c.cancel()
		return ctx.Err()
	}
	return c.TreeStore.SwitchToTree(ctx, project, bs, pages, files, requests, aliases)
}

func (c cancellingTrees) ViewTree(ctx context.Context, project string, read func(books.TreeReader) error) error {
	if c.view[project] {
		c.cancel()
		return ctx.Err()
	}
	return c.TreeStore.ViewTree(ctx, project, read)
}

// A cancelled run logs no project as failed: it only returns ctx's error.
// In "map" the signal comes as a marks project's switch turns its map's
// globs into ids; in "tree" as a project already on trees has its map's
// globs turned into ids; in "lock" as that project waits for its books
// lock, and in "navs" as its books are read to give nav entries ids.
func TestSwitchRemainingLogsNoFailureWhenCancelled(t *testing.T) {
	for _, where := range []string{"model", "switch", "map", "tree", "lock", "navs"} {
		t.Run(where, func(t *testing.T) {
			f := newSwitchFixture(t, switchReq)
			id := string(f.project.ID)
			if where == "tree" || where == "lock" || where == "navs" {
				if _, err := f.sw.Switch(context.Background(), "acme", true); err != nil {
					t.Fatal(err)
				}
			}
			if where == "map" || where == "tree" {
				yml := "title: T\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 1], pages: ['*', '*/*']}\n"
				if _, err := f.books.SetMap(context.Background(), id, []byte(yml), 0); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c := cancellingTrees{TreeStore: f.books, cancel: cancel}
			switch where {
			case "model":
				c.model = map[string]bool{id: true}
			case "switch":
				c.switches = map[string]bool{id: true}
			case "lock":
				c.afterModel = map[string]bool{id: true}
			case "navs":
				c.trees = map[string]bool{id: true}
			default:
				c.view = map[string]bool{id: true}
			}
			f.sw.Trees = c
			var logs bytes.Buffer
			f.sw.Log = testLoggerTo(&logs)

			if err := f.sw.SwitchRemaining(ctx); !errors.Is(err, context.Canceled) {
				t.Fatalf("SwitchRemaining = %v; want context.Canceled", err)
			}
			if out := logs.String(); strings.Contains(out, "level=ERROR") {
				t.Errorf("log has an error:\n%s", out)
			}
		})
	}
}
