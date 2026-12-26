package jam

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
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
	if _, err := f.books.CreateRequest(ctx, string(p.ID), books.Request{ID: "BET-1", Unit: "BET-7", Author: "user:ada", Config: []byte(reqConfig)}); err != nil {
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
