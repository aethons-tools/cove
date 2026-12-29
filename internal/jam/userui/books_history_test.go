package userui

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/jam"
)

// historyIDs is the ids of a page's history, in order.
func historyIDs(v BookPageHistory) []string {
	var out []string
	for _, s := range v.Specs {
		out = append(out, s.ID)
	}
	return out
}

// A page's history is the applied specs with an edit on it, newest first,
// and one applied before Jam kept the time last.
func TestBookPageHistoryOrder(t *testing.T) {
	at := func(min int) time.Time { return time.Date(2026, 12, 1, 10, min, 0, 0, time.UTC) }
	_, p, h, start := treeEnvWith(t, func(start tree.Page) []books.TreeRequest {
		on := []tree.Edit{{Op: tree.OpFront, Page: start.ID, Field: "summary"}}
		elsewhere := []tree.Edit{{Op: tree.OpFront, Page: "p9zz", Field: "summary"}}
		rq := func(id string, s books.State, applied time.Time, edits []tree.Edit) books.TreeRequest {
			return books.TreeRequest{ID: id, Unit: id, Title: "Spec " + id, Base: 1, State: s, Version: 1, Applied: applied, Edits: edits}
		}
		return []books.TreeRequest{
			rq("COV-1", books.Applied, at(1), on),
			rq("COV-2", books.Applied, at(3), on),
			rq("COV-3", books.Applied, at(2), on),
			rq("COV-4", books.Applied, time.Time{}, on),
			rq("COV-5", books.Applied, at(4), elsewhere),
			rq("COV-6", books.Draft, time.Time{}, on),
			rq("COV-7", books.Removed, time.Time{}, on),
		}
	})
	v := decodeAs[BookPageHistory](t, booksGet(h, p, "proj/books/pages/"+start.ID+"/history"))
	if got, want := historyIDs(v), []string{"COV-2", "COV-3", "COV-1", "COV-4"}; !slices.Equal(got, want) {
		t.Fatalf("history = %v; want %v", got, want)
	}
	if s := v.Specs[0]; s.Title != "Spec COV-2" || s.Applied == nil || !s.Applied.Equal(at(3)) {
		t.Errorf("newest = %+v; want COV-2's title and time", s)
	}
	if s := v.Specs[3]; s.Applied != nil {
		t.Errorf("COV-4 applied = %v; want null", s.Applied)
	}
}

// A page no applied spec touched has an empty history, never null; a page
// the project doesn't have is 404.
func TestBookPageHistoryEmpty(t *testing.T) {
	_, p, h, start := treeEnvWith(t, func(tree.Page) []books.TreeRequest { return nil })
	rec := booksGet(h, p, "proj/books/pages/"+start.ID+"/history")
	if rec.Code != http.StatusOK || rec.Body.String() != "{\"specs\":[]}\n" {
		t.Errorf("history = %d %s; want an empty list", rec.Code, rec.Body)
	}
	for _, path := range []string{"pages/p9zz/history", "pages/" + start.ID + "/history/x", "pages/" + start.ID + "/past", "help/" + start.ID + "/history"} {
		if rec := booksGet(h, p, "proj/books/"+path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d %s; want 404", path, rec.Code, rec.Body)
		}
	}
	if rec := booksGet(h, p, "proj/books/requests/COV-9/approve"); rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "POST" {
		t.Errorf("GET of a request move = %d %v; want 405, Allow: POST", rec.Code, rec.Header())
	}
}

// A page only an open spec adds has an empty history, not 404; one only an
// applied or removed spec added, and no tree has, is still 404.
func TestBookPageHistoryOfAddedPage(t *testing.T) {
	_, p, h, _ := treeEnvWith(t, func(tree.Page) []books.TreeRequest {
		add := func(id string, s books.State, page string) books.TreeRequest {
			return books.TreeRequest{ID: id, Unit: id, Title: "Spec " + id, Base: 1, State: s, Version: 1,
				Edits: []tree.Edit{{Op: tree.OpAddPage, Page: page, Book: "help"}}}
		}
		return []books.TreeRequest{add("COV-1", books.Draft, "p8zz"), add("COV-2", books.Removed, "p7zz")}
	})
	rec := booksGet(h, p, "proj/books/pages/p8zz/history")
	if rec.Code != http.StatusOK || rec.Body.String() != "{\"specs\":[]}\n" {
		t.Errorf("history of a page an open spec adds = %d %s; want an empty list", rec.Code, rec.Body)
	}
	if rec := booksGet(h, p, "proj/books/pages/p7zz/history"); rec.Code != http.StatusNotFound {
		t.Errorf("history of a page a removed spec added = %d %s; want 404", rec.Code, rec.Body)
	}
}

// Only the project's members read a page's history.
func TestBookPageHistoryNonMember(t *testing.T) {
	_, p, h, start := treeBooksEnv(t)
	p.Projects = []string{"other"}
	if rec := booksGet(h, p, "proj/books/pages/"+start.ID+"/history"); rec.Code != http.StatusNotFound {
		t.Errorf("non-member = %d %s; want 404", rec.Code, rec.Body)
	}
}

func TestPageHistoryTies(t *testing.T) {
	at := time.Unix(100, 0).UTC()
	edits := []tree.Edit{{Op: tree.OpText, Page: "p1"}}
	got := jam.PageHistory([]books.TreeRequest{
		{ID: "COV-9", State: books.Applied, Applied: at, Edits: edits},
		{ID: "COV-10", State: books.Applied, Applied: at, Edits: edits},
		{ID: "AET-11", State: books.Applied, Applied: at, Edits: edits},
	}, "p1")
	var ids []string
	for _, q := range got {
		ids = append(ids, q.ID)
	}
	if want := []string{"COV-10", "COV-9", "AET-11"}; !slices.Equal(ids, want) {
		t.Errorf("PageHistory = %v; want %v on a tie", ids, want)
	}
}
