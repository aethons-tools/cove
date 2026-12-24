package jam

// books_tree_read.go: the reading routes on a project on the block model:
// book_pages, book_read, request_read and spec_read (books-lifecycle.md,
// "Editing a request"; books-tree.md, "The Markdown form").

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// TreePageText is GET /squawks/books/pages/{ref} on a tree project: the page
// as Markdown, with the requests marked when asked.
type TreePageText struct {
	Page    string   `json:"page"` // "<folder>/<path>"
	ID      string   `json:"id"`
	Label   string   `json:"label"`
	Title   string   `json:"title"`
	Text    string   `json:"text"`
	Applied []string `json:"applied,omitempty"` // the requests marked, in order
}

// TreeRequestRead is GET /squawks/books/requests/{id} and
// GET /squawks/books/specs/{item} on a tree project, and what every write
// route answers there.
type TreeRequestRead struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	Changelog string          `json:"changelog"`
	After     []string        `json:"after"`
	Lifecycle books.State     `json:"lifecycle"`
	Version   int             `json:"version"`
	Base      int             `json:"base"`
	State     *status.Request `json:"state"`
	Findings  []books.Finding `json:"findings"`
	Changes   []tree.Change   `json:"changes"`
	Pages     []string        `json:"pages"` // "<folder>/<path>" of each page it changes, for book_read
	Edits     []tree.Edit     `json:"edits"` // add-file Data left out
}

// TreeRequestReadOf is rq as request_read answers it, read against s.
func TreeRequestReadOf(s TreeSnap, rq books.TreeRequest) TreeRequestRead {
	out := TreeRequestRead{
		ID: rq.ID, Title: rq.Title, Changelog: rq.Changelog, After: rq.After, Lifecycle: rq.State,
		Version: rq.Version, Base: rq.Base, State: rq.Check, Findings: rq.Findings,
		Changes: s.Changes(rq.ID), Pages: []string{}, Edits: []tree.Edit{},
	}
	if out.After == nil {
		out.After = []string{}
	}
	if out.Findings == nil {
		out.Findings = []books.Finding{}
	}
	if out.Changes == nil {
		out.Changes = []tree.Change{}
	}
	base, goal, _ := s.Goal(rq.ID)
	for _, c := range out.Changes {
		if c.Page == "" {
			continue
		}
		for _, pages := range []tree.Pages{goal, base, s.AsIs} {
			if p := pages[c.Page]; p != nil {
				if path := s.PagePath(p); !slices.Contains(out.Pages, path) {
					out.Pages = append(out.Pages, path)
				}
				break
			}
		}
	}
	for _, e := range rq.Edits {
		e.Data = ""
		out.Edits = append(out.Edits, e)
	}
	return out
}

// treeLinks is the standard links of a page from, over the as-is pages.
func treeLinks(s TreeSnap, from *tree.Page) func(pageID, nodeID string) (string, bool) {
	return tree.RelativeLinks(from, s.AsIs)
}

// readTreeRequest reads request id and the snapshot it is read against.
func readTreeRequest(ctx context.Context, trees books.TreeStore, project, id string) (TreeRequestRead, error) {
	var out TreeRequestRead
	err := trees.ViewTree(ctx, project, func(r books.TreeReader) error {
		s, err := ReadTree(ctx, r, project)
		if err != nil {
			return err
		}
		rq, ok := s.Requests[id]
		if !ok {
			if rq, err = r.TreeRequest(ctx, project, id); err != nil {
				return err
			}
		}
		out = TreeRequestReadOf(s, rq)
		return nil
	})
	return out, err
}

// TreeSpecRead is item's spec on a tree project: spec_read. It is a 404
// when item names no unit of p's, or the unit has no spec.
func (s *BookRequests) TreeSpecRead(ctx context.Context, p Project, item string) (TreeRequestRead, error) {
	u, err := s.itemUnit(p, item)
	if err != nil {
		return TreeRequestRead{}, err
	}
	rq, ok, err := UnitSpec(ctx, s.specs(), u)
	if err != nil {
		return TreeRequestRead{}, s.storeFailed(err, p.Name, "spec of "+u.Key())
	}
	if !ok {
		return TreeRequestRead{}, refuseRequest(http.StatusNotFound, "item %s has no spec: its first spec_edit makes one", u.Key())
	}
	out, err := readTreeRequest(ctx, s.Trees, string(p.ID), rq.ID)
	if err != nil {
		return TreeRequestRead{}, s.storeFailed(err, p.Name, "spec of "+u.Key())
	}
	return out, nil
}

// serveTree serves the reading routes over a tree project: /pages,
// /pages/{ref} and /requests/{id}.
func (b *BookReader) serveTree(ctx context.Context, w http.ResponseWriter, r *http.Request, project, rest string) {
	if b.Trees == nil {
		http.Error(w, "books aren't kept on this jam", http.StatusServiceUnavailable)
		return
	}
	q := r.URL.Query()
	var err error
	switch {
	case rest == "/pages":
		err = b.treePages(ctx, w, project, q.Get("book"))
	case strings.HasPrefix(rest, "/pages/"):
		err = b.treePage(ctx, w, project, strings.TrimPrefix(rest, "/pages/"), q.Get("requests"), q.Get("ids") != "")
	default:
		id := strings.TrimPrefix(rest, "/requests/")
		var out TreeRequestRead
		if out, err = readTreeRequest(ctx, b.Trees, project, id); err == nil {
			writeJSON(w, http.StatusOK, out)
		} else if errors.Is(err, books.ErrNotFound) {
			http.Error(w, "unknown request "+id, http.StatusNotFound)
			err = nil
		}
	}
	if err != nil {
		b.failed(w, err, "no books")
	}
}

// treePages lists each book's pages, or, with book (a folder or a name), one book's.
func (b *BookReader) treePages(ctx context.Context, w http.ResponseWriter, project, book string) error {
	out := BookPagesView{Books: []BookPagesBook{}}
	err := b.Trees.ViewTree(ctx, project, func(r books.TreeReader) error {
		s, err := ReadTree(ctx, r, project)
		if err != nil {
			return err
		}
		for _, bk := range s.Books {
			if book != "" && book != bk.Folder && book != bk.Name {
				continue
			}
			ob := BookPagesBook{Name: bk.Name, Folder: bk.Folder, Label: bk.Label, Pages: []BookPageRef{}}
			for _, p := range s.AsIs {
				if p.Book == bk.Folder {
					ob.Pages = append(ob.Pages, BookPageRef{Path: s.PagePath(p), ID: p.ID, Label: p.Label, Title: p.Title})
				}
			}
			slices.SortFunc(ob.Pages, func(x, y BookPageRef) int { return strings.Compare(x.Path, y.Path) })
			out.Books = append(out.Books, ob)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if book != "" && len(out.Books) == 0 {
		http.Error(w, "unknown book "+book, http.StatusNotFound)
		return nil
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// treePage answers a page (by "<folder>/<path>.md" or page id) as Markdown:
// as is, or with requests (ids or items, comma-separated, or all) marked.
func (b *BookReader) treePage(ctx context.Context, w http.ResponseWriter, project, ref, requests string, ids bool) error {
	var s TreeSnap
	err := b.Trees.ViewTree(ctx, project, func(r books.TreeReader) (err error) {
		s, err = ReadTree(ctx, r, project)
		return err
	})
	if err != nil {
		return err
	}
	pages := s.AsIs
	var applied []string
	var ov *tree.Overlay
	if requests != "" {
		var want []string
		if requests == "all" {
			want = s.AllOpen()
		} else {
			items := strings.Split(requests, ",")
			if want, err = SpecIDs(ctx, b.Units, ModelRequests{Marks: b.Store, Trees: b.Trees}, ident.ID(project), items); err != nil {
				return err
			}
			for _, id := range want {
				if _, ok := s.Requests[id]; !ok {
					http.Error(w, "unknown request "+id, http.StatusNotFound)
					return nil
				}
			}
		}
		applied = s.Order(want)
		ov = tree.MarkPages(s.AsIs, s.Edits(applied))
		pages = ov.Pages
	}
	ref = strings.TrimSpace(ref)
	p, ok := s.FindPage(pages, ref)
	if !ok {
		http.Error(w, "unknown page "+ref+": give its path under metafore/books/, such as help/start.md, or its page id", http.StatusNotFound)
		return nil
	}
	links := treeLinks(s, p)
	if ov != nil {
		links = tree.RelativeLinks(p, ov.Pages)
	}
	text := tree.ToMarkdown(p, tree.MarkdownOptions{IDs: ids, Links: links, Marks: ov})
	writeJSON(w, http.StatusOK, TreePageText{Page: s.PagePath(p), ID: p.ID, Label: p.Label, Title: p.Title, Text: text, Applied: applied})
	return nil
}
