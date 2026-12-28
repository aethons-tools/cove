package jam

// books_tree.go: one consistent read of a project on the block model, and
// the base, goal and change list of each open request over it (books-edits.md,
// "Requests as edit lists"; books-lifecycle.md, "Editing a request").

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// TreeSnap is one read of a tree project (books.TreeStore.ViewTree): its
// books, as-is pages, revision, and open requests. It holds no files: their
// bytes are read only where they're served (books.TreeReader.TreeFiles).
type TreeSnap struct {
	Books    []books.TreeBook
	AsIs     tree.Pages
	Revision int
	Requests map[string]books.TreeRequest // open ones, by id
}

// ReadTree reads project's books, as-is pages and open requests from r.
// Pass the reader ViewTree hands its callback so the parts agree.
func ReadTree(ctx context.Context, r books.TreeReader, project string) (TreeSnap, error) {
	s := TreeSnap{AsIs: tree.Pages{}, Requests: map[string]books.TreeRequest{}}
	var err error
	if s.Books, err = r.TreeBooks(ctx, project); err != nil {
		return TreeSnap{}, err
	}
	if s.Revision, err = r.AsIsRevision(ctx, project); err != nil {
		return TreeSnap{}, err
	}
	pages, err := r.TreePagesAt(ctx, project, s.Revision)
	if err != nil {
		return TreeSnap{}, err
	}
	for i := range pages {
		s.AsIs[pages[i].ID] = &pages[i]
	}
	reqs, err := r.TreeRequests(ctx, project)
	if err != nil {
		return TreeSnap{}, err
	}
	for _, q := range reqs {
		if q.State.Open() {
			s.Requests[q.ID] = q
		}
	}
	return s, nil
}

// splitNav is edits as phase 2 takes them, and the nav edits apart.
func splitNav(edits []tree.Edit) (nodes, nav []tree.Edit) {
	for _, e := range edits {
		if e.Op == tree.OpNav {
			nav = append(nav, e)
		} else {
			nodes = append(nodes, e)
		}
	}
	return nodes, nav
}

// Order is ids with their open after-chains, each request after its afters
// and each once. Ids that aren't open requests (applied, removed, unknown)
// are skipped, and a cycle is cut where it closes.
func (s TreeSnap) Order(ids []string) []string {
	var out []string
	seen := map[string]bool{}
	var visit func(id string)
	visit = func(id string) {
		q, ok := s.Requests[id]
		if !ok || seen[id] {
			return
		}
		seen[id] = true
		for _, a := range q.After {
			visit(a)
		}
		out = append(out, id)
	}
	for _, id := range ids {
		visit(id)
	}
	return out
}

// AllOpen is Order of every open request id, sorted.
func (s TreeSnap) AllOpen() []string {
	ids := make([]string, 0, len(s.Requests))
	for id := range s.Requests {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return s.Order(ids)
}

// Edits is Order(ids) as RequestEdits, each with its request's After and its
// nav edits taken out (phase 2 doesn't know op nav).
func (s TreeSnap) Edits(ids []string) []tree.RequestEdits {
	var out []tree.RequestEdits
	for _, id := range s.Order(ids) {
		q := s.Requests[id]
		nodes, _ := splitNav(q.Edits)
		out = append(out, tree.RequestEdits{ID: id, After: q.After, Edits: nodes})
	}
	return out
}

// chain is the open requests id is written after, in order, without id.
func (s TreeSnap) chain(id string) []string {
	var after []string
	if q, ok := s.Requests[id]; ok {
		after = q.After
	}
	return slices.DeleteFunc(s.Order(after), func(x string) bool { return x == id })
}

// Base is AsIs with id's after-chain applied, nav edits taken out, and the
// problems of the edits that didn't apply.
func (s TreeSnap) Base(id string) (tree.Pages, []tree.Problem) {
	pages, probs := s.AsIs, []tree.Problem(nil)
	for _, r := range s.Edits(s.chain(id)) {
		var p []tree.Problem
		pages, p = tree.Apply(pages, r.Edits)
		for _, pr := range p {
			pr.Request = r.ID
			probs = append(probs, pr)
		}
	}
	if pages == nil {
		pages = tree.Pages{}
	}
	return pages, probs
}

// Goal is Base(id) and that with id's own edits applied (nav edits taken out);
// problems are the base's, then the goal's.
func (s TreeSnap) Goal(id string) (base, goal tree.Pages, problems []tree.Problem) {
	base, problems = s.Base(id)
	q, ok := s.Requests[id]
	if !ok {
		return base, base, problems
	}
	nodes, _ := splitNav(q.Edits)
	goal, probs := tree.Apply(base, nodes)
	for _, p := range probs {
		p.Request = id
		problems = append(problems, p)
	}
	return base, goal, problems
}

// BaseNav is book's stored nav, replaced by the last nav edit on it in id's after-chain.
func (s TreeSnap) BaseNav(id, book string) []books.NavEntry {
	return s.navAfter(s.chain(id), book)
}

// navAfter is book's stored nav, replaced by the last nav edit on it among
// the open requests in after (and theirs), in order.
func (s TreeSnap) navAfter(after []string, book string) []books.NavEntry {
	var nav []books.NavEntry
	for _, b := range s.Books {
		if b.Folder == book {
			nav = b.Nav
		}
	}
	for _, rid := range s.Order(after) {
		_, navEdits := splitNav(s.Requests[rid].Edits)
		for _, e := range navEdits {
			if e.Book == book {
				nav = e.Nav
			}
		}
	}
	return nav
}

// Changes is id's change list: tree.Changes over its base and node edits,
// then one nav line per nav edit. It is nil for an unknown id.
func (s TreeSnap) Changes(id string) []tree.Change {
	q, ok := s.Requests[id]
	if !ok {
		return nil
	}
	base, goal, _ := s.Goal(id)
	nodes, navEdits := splitNav(q.Edits)
	out := tree.Changes(base, nodes)
	for _, e := range navEdits {
		out = append(out, s.navChange(id, e, base, goal))
	}
	return out
}

// navChange is the change line of one nav edit.
func (s TreeSnap) navChange(id string, e tree.Edit, base, goal tree.Pages) tree.Change {
	title := e.Book
	for _, b := range s.Books {
		if b.Folder == e.Book && b.Title != "" {
			title = b.Title
		}
	}
	line := "changed the nav of " + title
	was, now := navKeys(s.BaseNav(id, e.Book), base), navKeys(e.Nav, goal)
	var added, removed []string
	for _, k := range now {
		if !slices.ContainsFunc(was, func(w navKey) bool { return w.key == k.key }) {
			added = append(added, k.title)
		}
	}
	for _, k := range was {
		if !slices.ContainsFunc(now, func(n navKey) bool { return n.key == k.key }) {
			removed = append(removed, k.title)
		}
	}
	sep := ": "
	if len(added) > 0 {
		line += sep + "added " + strings.Join(added, ", ")
		sep = "; "
	}
	if len(removed) > 0 {
		line += sep + "removed " + strings.Join(removed, ", ")
	}
	return tree.Change{Kind: "nav", Line: line}
}

// navKey is one nav entry, identified by its page id or URL.
type navKey struct{ key, title string }

// navKeys flattens nav, with each entry's title (else its page's title, else its id or URL).
func navKeys(nav []books.NavEntry, pages tree.Pages) []navKey {
	var out []navKey
	for _, n := range nav {
		k := navKey{key: "page:" + n.Page, title: n.Title}
		if n.Page == "" {
			k.key = "url:" + n.URL
		}
		if k.title == "" {
			switch {
			case pages[n.Page] != nil && pages[n.Page].Title != "":
				k.title = pages[n.Page].Title
			case n.Page != "":
				k.title = n.Page
			default:
				k.title = n.URL
			}
		}
		out = append(out, k)
		out = append(out, navKeys(n.Children, pages)...)
	}
	return out
}

// FindPage finds a page by its id ("p…"), its only key.
func (s TreeSnap) FindPage(pages tree.Pages, id string) (*tree.Page, bool) {
	p, ok := pages[id]
	return p, ok && p != nil
}

// PageName is how a message names a page: its id, then its title in
// quotes when it has one, such as p1w7 "Books in Jam".
func PageName(p *tree.Page) string {
	if p.Title == "" {
		return p.ID
	}
	return fmt.Sprintf("%s %q", p.ID, p.Title)
}

// BookPageRoute is a page's route in the Jam app's Books view, as the app's
// booksPath builds it: the page's id, which finds it, then its title as a
// slug, for people to read (the architecture book's books-view.md).
func BookPageRoute(project, folder, id, title string) string {
	r := "/app/user/p/" + url.PathEscape(project) + "/books/" + url.PathEscape(folder) + "/" + url.PathEscape(id)
	if s := PageSlug(title); s != "" {
		r += "/" + s
	}
	return r
}

// PageSlug is a page title as its route's slug, as the app's pageSlug makes
// it: A-Z lowercased, each run of other than a-z and 0-9 one "-", none at the
// ends. Only ASCII is lowercased, so the two agree on every title.
func PageSlug(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range title {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
			continue
		}
		dash = true
	}
	return b.String()
}

// UnitPage is a book page a unit names (work-unit-stream.md#the-state):
// its id, and its book's folder and its title when a page has the id.
type UnitPage struct {
	ID     string
	Folder string // "" when no page has the id
	Title  string // "" when no page has the id, or it has no title
}

// Named reports whether a page has p's id.
func (p UnitPage) Named() bool { return p.Folder != "" }

// UnitPages reads the pages ids name in project's books (by its id), in
// ids' order, on one snapshot. An id that names no page stays, unnamed, as
// does every id of a project with no books on the block model.
func UnitPages(ctx context.Context, trees books.TreeStore, project string, ids []string) ([]UnitPage, error) {
	out := make([]UnitPage, len(ids))
	for i, id := range ids {
		out[i].ID = id
	}
	if trees == nil || len(ids) == 0 {
		return out, nil
	}
	err := trees.ViewTree(ctx, project, func(r books.TreeReader) error {
		for i, id := range ids {
			pg, err := r.TreePage(ctx, project, id)
			switch {
			case errors.Is(err, books.ErrNotFound):
				continue
			case err != nil:
				return err
			}
			out[i].Folder, out[i].Title = pg.Book, pg.Title
		}
		return nil
	})
	if errors.Is(err, books.ErrNotFound) || errors.Is(err, books.ErrModel) {
		err = nil
	}
	return out, err
}

// BookPages reads the pages units name from a block-model books store
// (UnitPages).
type BookPages struct{ Trees books.TreeStore }

// UnitPages is UnitPages over b's store.
func (b BookPages) UnitPages(ctx context.Context, project string, ids []string) ([]UnitPage, error) {
	return UnitPages(ctx, b.Trees, project, ids)
}
