package jam

// books_tree_check.go: Check over a project on the block model, and its
// nav edits (books-edits.md, "Check"; books-map.md, "The findings").

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// checkTree runs Check over p's trees, the open requests and the map, stores
// it, and sends a books signal (the signal goes even when Check failed: the
// change it follows is stored).
func (s *BookRequests) checkTree(ctx context.Context, p Project) error {
	err := checkTreeIn(ctx, s.Trees, s.Books, string(p.ID))
	s.signalBooks(p)
	return err
}

// checkTreeIn is Check over project's trees: tree.Check over the open
// requests' node edits, navProblems over their nav edits, and the map's
// findings over the as-is pages, stored with SetTreeCheck. marks is where
// the map is (it stays on the book set's row on both models). The caller
// holds the project's books lock.
func checkTreeIn(ctx context.Context, ts books.TreeStore, marks books.Reader, project string) error {
	var snap TreeSnap
	err := ts.ViewTree(ctx, project, func(r books.TreeReader) error {
		var err error
		snap, err = ReadTree(ctx, r, project)
		return err
	})
	if err != nil {
		return err
	}
	order := snap.AllOpen()
	problems, states := tree.Check(snap.AsIs, snap.Edits(order))

	goals := map[string]tree.Pages{}
	for _, id := range order {
		_, goals[id], _ = snap.Goal(id)
	}
	conflicts := navConflicts(snap, order)
	nav := navProblems(snap, order, goals)
	for _, pr := range nav {
		st := states[pr.Request]
		switch {
		case pr.Code == "stale":
			st.Stale = append(st.Stale, pr)
		case pr.Level == "error":
			st.Errors++
		}
		states[pr.Request] = st
	}
	for id, others := range conflicts {
		st := states[id]
		for _, o := range others {
			if !slices.Contains(st.Conflicts, o) {
				st.Conflicts = append(st.Conflicts, o)
			}
		}
		sort.Strings(st.Conflicts)
		states[id] = st
	}
	problems = append(problems, nav...)
	sort.SliceStable(problems, func(i, j int) bool {
		a, b := problems[i], problems[j]
		switch {
		case a.Request != b.Request:
			return a.Request < b.Request
		case a.Page != b.Page:
			return a.Page < b.Page
		case a.Node != b.Node:
			return a.Node < b.Node
		}
		return a.Code < b.Code
	})

	out := map[string]status.Request{}
	for id, st := range states {
		st.Ready = st.Errors == 0 && len(st.Conflicts) == 0 && len(st.Stale) == 0 &&
			len(st.BlockedBy) == 0 && len(st.NotAfter) == 0 && len(st.DeadLinks) == 0
		out[id] = books.StatusFromState(st)
	}
	findings := books.FindingsFromProblems(problems)

	var yml []byte
	var m *status.Map
	switch got, err := marks.Map(ctx, project); {
	case errors.Is(err, books.ErrNotFound):
	case err != nil:
		return err
	default:
		yml = got.YAML
		m = &got.Map
	}
	findings = append(findings, books.MapFindings(yml, m, snap.Navs(), snap.MapPages())...)
	return ts.SetTreeCheck(ctx, project, findings, out)
}

// Navs is each of s's books' nav, in the books' order.
func (s TreeSnap) Navs() [][]tree.NavEntry {
	out := make([][]tree.NavEntry, len(s.Books))
	for i, b := range s.Books {
		out[i] = b.Nav
	}
	return out
}

// MapPages is s's as-is pages, by id, as the map's findings take them.
func (s TreeSnap) MapPages() []books.MapPage {
	var out []books.MapPage
	for _, id := range slices.Sorted(mapKeys(s.AsIs)) {
		if pg := s.AsIs[id]; pg != nil {
			out = append(out, books.MapPage{ID: id, Title: pg.Title})
		}
	}
	return out
}

func mapKeys[V any](m map[string]V) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// navConflicts maps each request to the open requests that change the nav
// of a book it does too, neither written after the other (decision 7).
func navConflicts(s TreeSnap, order []string) map[string][]string {
	books := map[string]map[string]bool{} // request -> books its nav edits are on
	for _, id := range order {
		_, navEdits := splitNav(s.Requests[id].Edits)
		for _, e := range navEdits {
			if books[id] == nil {
				books[id] = map[string]bool{}
			}
			books[id][e.Book] = true
		}
	}
	out := map[string][]string{}
	for _, id := range order {
		for _, q := range order {
			if q == id || slices.Contains(s.chain(id), q) || slices.Contains(s.chain(q), id) {
				continue
			}
			for b := range books[id] {
				if books[q][b] {
					out[id] = append(out[id], q)
					break
				}
			}
		}
	}
	return out
}

// navProblems is Check for the open requests' nav edits (decision 7), which
// tree.Check never sees: two requests changing a book's nav with neither
// after the other conflict; an edit whose Base isn't the hash of its base nav
// is stale; a nav naming a page that isn't in the book in the request's goal
// (goals, by request id) is a bad-edit.
func navProblems(s TreeSnap, order []string, goals map[string]tree.Pages) []tree.Problem {
	var out []tree.Problem
	conflicts := navConflicts(s, order)
	for _, id := range order {
		_, navEdits := splitNav(s.Requests[id].Edits)
		for _, e := range navEdits {
			title := s.bookTitle(e.Book)
			if want := books.NavHash(s.BaseNav(id, e.Book)); e.Base != want {
				out = append(out, tree.Problem{Level: "decision", Code: "stale", Request: id, Book: e.Book, Message: "the nav of " + title + " has changed"})
			}
			for _, pid := range navPages(e.Nav) {
				if pg := goals[id][pid]; pg == nil || pg.Book != e.Book {
					out = append(out, tree.Problem{Level: "error", Code: "bad-edit", Request: id,
						Message: fmt.Sprintf("the nav of %s names %s, which is not a page of the book", title, pid)})
				}
			}
			for _, q := range conflicts[id] {
				if _, other := splitNav(s.Requests[q].Edits); slices.ContainsFunc(other, func(o tree.Edit) bool { return o.Book == e.Book }) {
					out = append(out, tree.Problem{Level: "decision", Code: "conflict", Request: id,
						Message: fmt.Sprintf("%s is in conflict with %s: both change the nav of %s", id, q, title)})
				}
			}
		}
	}
	return out
}

// navPages is the page ids nav names, children too.
func navPages(nav []books.NavEntry) []string {
	var out []string
	for _, n := range nav {
		if n.Page != "" {
			out = append(out, n.Page)
		}
		out = append(out, navPages(n.Children)...)
	}
	return out
}

// bookTitle is book's title, else its folder.
func (s TreeSnap) bookTitle(folder string) string {
	for _, b := range s.Books {
		if b.Folder == folder && b.Title != "" {
			return b.Title
		}
	}
	return folder
}
