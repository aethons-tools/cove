package jam

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/ident"
)

// getSpec serves GET /squawks/books/specs/{item} for the ticket session.
func (f *reqFixture) getSpec(item string) *httptest.ResponseRecorder {
	f.t.Helper()
	rest := "/specs/" + item
	rec := httptest.NewRecorder()
	if !f.w.Serve(rec, httptest.NewRequest(http.MethodGet, "/squawks/books"+rest, nil), f.ticket, f.project, rest) {
		f.t.Fatalf("Serve didn't take %s", rest)
	}
	return rec
}

// The spec tools name an item: the first spec_edit makes its draft spec,
// on its unit, and the others find the spec by the item's key or wrk_ id.
func TestSpecTools(t *testing.T) {
	f := newTreeFixture(t)
	ctx, pid := context.Background(), string(f.project.ID)
	if rec := f.getSpec("ACME-7"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no spec") {
		t.Errorf("spec_read with no spec = %d %s; want 404", rec.Code, rec.Body)
	}
	f.refused(f.ticket, "/specs/ACME-7/edit", `{"version":1,"ops":[{"op":"fields","title":"x"}]}`, http.StatusConflict)
	// A refused op makes no draft.
	r := f.refused(f.ticket, "/specs/ACME-7/edit", `{"version":0,"ops":[{"op":"fields","title":"Seven"},{"op":"change","page":"p1","find":"Nowhere","text":"x"}]}`, http.StatusUnprocessableEntity)
	if !strings.Contains(r.Error, "op 2 (change)") {
		t.Errorf("refusal = %q; want it to name op 2", r.Error)
	}
	if _, err := f.books.TreeRequest(ctx, pid, "ACME-7"); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("a refused first edit made a request: %v", err)
	}
	// ACME-7 has no title, so the first edit needs a fields op's.
	f.refused(f.ticket, "/specs/ACME-7/edit", `{"version":0,"ops":[{"op":"change","page":"p1","find":"Hello.","text":"Hi."}]}`, http.StatusBadRequest)

	got := f.ok(f.ticket, "/specs/ACME-7/edit", `{"version":0,"ops":[{"op":"fields","title":"Seven"},{"op":"change","page":"p1","find":"Hello.","text":"Hi."}]}`)
	if got.ID != "ACME-7" || got.Lifecycle != books.Draft || got.Version != 2 || got.Changelog != "Seven" {
		t.Fatalf("first spec_edit = %+v; want ACME-7, a draft at version 2, its changelog its title", got)
	}
	if rq := f.treeRequest("ACME-7"); rq.Unit != string(f.unit.ID) || rq.Author != "session:"+sessionLabel(f.ticket) {
		t.Errorf("ACME-7 = unit %q, author %q; want ACME-7's unit, the ticket session", rq.Unit, rq.Author)
	}
	if !f.posted("made spec ACME-7 of ACME-7") {
		t.Errorf("work log = %+v; want the spec made", f.log())
	}
	f.refused(f.ticket, "/specs/ACME-7/edit", `{"version":0,"ops":[{"op":"fields","title":"Again"}]}`, http.StatusConflict)

	// By the unit's id, the same spec.
	rec := f.getSpec(string(f.unit.ID))
	var read TreeRequestRead
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &read) != nil || read.ID != "ACME-7" || read.Version != 2 {
		t.Fatalf("spec_read by wrk_ id = %d %s; want ACME-7 at version 2", rec.Code, rec.Body)
	}
	got = f.ok(f.ticket, "/specs/"+string(f.unit.ID)+"/edit", `{"version":2,"ops":[{"op":"fields","changelog":"Says hi"}]}`)
	if got.Version != 3 {
		t.Errorf("spec_edit by wrk_ id = %+v; want version 3", got)
	}
	if got := f.ok(f.ticket, "/specs/acme-7/propose", ``); got.Lifecycle != books.Proposed {
		t.Errorf("spec_propose = %+v; want proposed", got)
	}
	// A writer removes only their own draft.
	f.refused(f.ticket, "/specs/ACME-7/remove", ``, http.StatusForbidden)

	f.refused(f.ticket, "/specs/ACME-99/edit", `{"version":0,"ops":[{"op":"fields","title":"x"}]}`, http.StatusNotFound)
	if rec := f.getSpec("ACME-99"); rec.Code != http.StatusNotFound {
		t.Errorf("spec_read of an unknown item = %d; want 404", rec.Code)
	}
	if rec := f.do(f.ticket, "/specs/ACME-7", ``); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST spec_read = %d; want 405", rec.Code)
	}
	if f.w.Serve(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/squawks/books/specs/ACME-7/apply", nil), f.ticket, f.project, "/specs/ACME-7/apply") {
		t.Error("Serve took /specs/ACME-7/apply")
	}
}

// The spec tools take a unit of Jam's own by its key, as item_read does,
// and act on the same spec as its wrk_ id.
func TestSpecToolsTakeAJamKey(t *testing.T) {
	f := newTreeFixture(t)
	f.units.KeyPrefixes(func(p ident.ID) (string, bool) { return "ACME", p == f.project.ID })
	u, err := f.units.Create(context.Background(), f.project.ID, UnitFields{Title: "Native"}, "")
	if err != nil {
		t.Fatal(err)
	}
	key, id := u.UnitKey, RequestID(u)
	got := f.ok(f.ticket, "/specs/"+key+"/edit", `{"version":0,"ops":[{"op":"change","page":"p1","find":"Hello.","text":"Hi."}]}`)
	if got.ID != id || got.Title != "Native" {
		t.Fatalf("first spec_edit by %s = %+v; want spec %s, titled Native", key, got, id)
	}
	if rq := f.treeRequest(id); rq.Unit != string(u.ID) {
		t.Errorf("%s = unit %q; want %s", key, rq.Unit, u.ID)
	}
	for _, item := range []string{key, strings.ToLower(key), string(u.ID)} {
		rec := f.getSpec(item)
		var read TreeRequestRead
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &read) != nil || read.ID != id || read.Version != got.Version {
			t.Errorf("spec_read %s = %d %s; want %s at version %d", item, rec.Code, rec.Body, id, got.Version)
		}
	}
	if got := f.ok(f.ticket, "/specs/"+key+"/propose", ``); got.ID != id || got.Lifecycle != books.Proposed {
		t.Errorf("spec_propose by %s = %+v; want %s proposed", key, got, id)
	}
}

// spec_remove removes the item's draft spec.
func TestSpecRemove(t *testing.T) {
	f := newTreeFixture(t)
	f.ok(f.ticket, "/specs/ACME-7/edit", `{"version":0,"ops":[{"op":"fields","title":"Seven","changelog":"Says hi"},{"op":"change","page":"p1","find":"Hello.","text":"Hi."}]}`)
	if got := f.ok(f.ticket, "/specs/ACME-7/remove", ``); got.Lifecycle != books.Removed {
		t.Errorf("spec_remove = %+v; want removed", got)
	}
	if strings.Contains(f.treeText(treeStartID), "Hi.") {
		t.Errorf("start.md = %q; want the books as they were", f.treeText(treeStartID))
	}
}

// The item's title titles the first edit's draft when no fields op does.
func TestSpecEditTakesTheItemsTitle(t *testing.T) {
	f := newTreeFixture(t)
	title := "Say hi"
	if _, err := f.units.Append(context.Background(), f.unit.ID, NewUnitEvent("linear", time.Now(), IssueObservedData{Updated: time.Now(), Title: &title})); err != nil {
		t.Fatal(err)
	}
	got := f.ok(f.ticket, "/specs/ACME-7/edit", `{"version":0,"ops":[{"op":"change","page":"p1","find":"Hello.","text":"Hi."}]}`)
	if got.Title != "Say hi" || got.Changelog != "Say hi" {
		t.Errorf("spec = %+v; want the item's title as its title and changelog", got)
	}
}

// book_read takes items: each names its spec.
func TestBookReadTakesItems(t *testing.T) {
	f := newTreeFixture(t)
	f.ok(f.ticket, "/specs/ACME-7/edit", `{"version":0,"ops":[{"op":"fields","title":"Seven","changelog":"Says hi"},{"op":"change","page":"p1","find":"Hello.","text":"Hi."}]}`)
	reader := &BookReader{Store: f.books, Trees: f.books, Units: f.units}
	for _, item := range []string{"ACME-7", string(f.unit.ID)} {
		rec := httptest.NewRecorder()
		rest := "/pages/" + treeStartID
		reader.ServeRead(rec, httptest.NewRequest(http.MethodGet, "/squawks/books"+rest+"?requests="+item, nil), string(f.project.ID), rest)
		var got TreePageText
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || !strings.Contains(got.Text, ":mf-ins[Hi]{req=ACME-7}") || len(got.Applied) != 1 || got.Applied[0] != "ACME-7" {
			t.Errorf("book_read with %s = %d %s; want ACME-7's spec applied", item, rec.Code, rec.Body)
		}
	}
}
