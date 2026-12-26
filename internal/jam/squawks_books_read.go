package jam

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// The reading tools' routes (metafore/books/architecture/usage/jam/books.md,
// "The reading tools"): a session reads its project's books, requests, and
// map from Jam's store. Every route is a GET; nothing here writes.
//
//	GET /squawks/books/pages[?book=]                 book_pages
//	GET /squawks/books/pages/{path}[?requests=]      book_read (requests: request ids or items)
//	GET /squawks/books/requests/{id}                 request_read
//	GET /squawks/books/map                           map_read
//
// map_edit's POST /squawks/books/map is BooksMap's.

// BookReader serves the reading tools' routes from a books.Store.
type BookReader struct {
	Store books.Store
	Trees books.TreeStore // the block model's store; nil: every project is on marks
	Units UnitStore       // finds the unit an item names, for book_read's specs; nil: each is a request's id
	Log   *slog.Logger
}

// BookPagesView is GET /squawks/books/pages: each book and its pages.
type BookPagesView struct {
	Books []BookPagesBook `json:"books"`
}

// BookPagesBook is one book and its pages (not its nav.md files, images,
// or attachments).
type BookPagesBook struct {
	Name   string        `json:"name"`
	Folder string        `json:"folder"`
	Label  string        `json:"label"`
	Pages  []BookPageRef `json:"pages"`
}

// BookPageRef is one page: its path under metafore/books/ (what book_read
// takes), its label, and its title.
type BookPageRef struct {
	ID    string `json:"id,omitempty"` // the page's id, on the block model
	Path  string `json:"path"`
	Label string `json:"label"`
	Title string `json:"title"`
}

// BookPageText is GET /squawks/books/pages/{path}: the page's as-is text,
// or, with requests, its text with them applied, the requests applied in
// the order applied, and those left out and why (anchors.Left).
type BookPageText struct {
	Page    string         `json:"page"`
	Text    string         `json:"text"`
	Applied []string       `json:"applied,omitempty"`
	Left    []anchors.Left `json:"left,omitempty"`
}

// BookRequestRead is GET /squawks/books/requests/{id}: its request.yml, its
// new files' paths under metafore/books/, its lifecycle state and version,
// its Check state (null when Jam hasn't checked it, or when its request.yml
// doesn't parse), and the Check findings about it, as Jam stored them on
// the set's last change.
type BookRequestRead struct {
	ID         string          `json:"id"`
	RequestYML string          `json:"request_yml"`
	Files      []string        `json:"files"`
	Lifecycle  books.State     `json:"lifecycle"`
	Version    int             `json:"version"`
	State      *status.Request `json:"state"`
	Findings   []books.Finding `json:"findings"`
}

// ServeRead serves /squawks/books{rest} for project's session, and reports
// whether rest is one of the reading routes; the caller routes any other
// (such as the import's) on.
func (b *BookReader) ServeRead(w http.ResponseWriter, r *http.Request, project, rest string) bool {
	page, isPage := strings.CutPrefix(rest, "/pages/")
	id, isRequest := strings.CutPrefix(rest, "/requests/")
	isRequest = isRequest && !strings.Contains(id, "/") // …/{id}/edit and the like are the editing tools'
	if rest != "/pages" && rest != "/map" && !isPage && !isRequest {
		return false
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return true
	}
	if b == nil || b.Store == nil {
		http.Error(w, "books aren't kept on this jam", http.StatusServiceUnavailable)
		return true
	}
	ctx := r.Context()
	if rest != "/map" {
		model, err := BooksModel(ctx, b.Trees, project)
		if err != nil {
			b.failed(w, err, "no books")
			return true
		}
		if model == books.ModelTree {
			b.serveTree(ctx, w, r, project, rest)
			return true
		}
	}
	switch {
	case rest == "/pages":
		b.pages(ctx, w, project, r.URL.Query().Get("book"))
	case isPage:
		if r.URL.Query().Get("ids") != "" {
			http.Error(w, errNotTreeText, http.StatusConflict)
			return true
		}
		b.page(ctx, w, project, page, r.URL.Query().Get("requests"))
	case isRequest:
		b.request(ctx, w, project, id)
	default:
		b.readMap(ctx, w, project)
	}
	return true
}

// failed answers a store error: 404 with notFound for books.ErrNotFound,
// else 500.
func (b *BookReader) failed(w http.ResponseWriter, err error, notFound string) {
	if errors.Is(err, books.ErrNotFound) {
		http.Error(w, notFound, http.StatusNotFound)
		return
	}
	b.Log.Error("books: reading the store failed", "error", err.Error())
	http.Error(w, "reading the books failed", http.StatusInternalServerError)
}

// pages lists each book's pages, or, with book (a folder or a name), one
// book's.
func (b *BookReader) pages(ctx context.Context, w http.ResponseWriter, project, book string) {
	out := BookPagesView{Books: []BookPagesBook{}}
	err := b.Store.View(ctx, project, func(r books.Reader) error {
		all, err := r.Books(ctx, project)
		if err != nil {
			return err
		}
		for _, bk := range all {
			if book != "" && book != bk.Folder && book != bk.Name {
				continue
			}
			files, err := r.Pages(ctx, project, bk.Folder)
			if err != nil {
				return err
			}
			out.Books = append(out.Books, bookPages(bk, files))
		}
		return nil
	})
	if err != nil {
		b.failed(w, err, "no books")
		return
	}
	if book != "" && len(out.Books) == 0 {
		http.Error(w, "unknown book "+book, http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// bookPages is bk's pages, of its files.
func bookPages(bk books.Book, files []books.File) BookPagesBook {
	ob := BookPagesBook{Name: bk.Name, Folder: bk.Folder, Label: bk.Label, Pages: []BookPageRef{}}
	isPage := books.BookPages(bk)
	for _, f := range files {
		if !isPage(f.Path) {
			continue
		}
		text := anchors.StripMarks(string(f.Data))
		ob.Pages = append(ob.Pages, BookPageRef{
			Path:  bk.Folder + "/" + f.Path,
			Label: books.PageLabel(bk.Label, f.Path, text),
			Title: books.PageTitle(text),
		})
	}
	return ob
}

// page answers a page's as-is text, or, with requests (ids or items whose
// specs to apply, comma-separated, or all), its text with them applied, as
// anchors.OverlayMarks applies them.
func (b *BookReader) page(ctx context.Context, w http.ResponseWriter, project, page, requests string) {
	folder, p, ok := strings.Cut(page, "/")
	if !ok || folder == "" || !books.IsPage(p) {
		http.Error(w, "unknown page "+page+": give its path under metafore/books/, such as help/start.md", http.StatusNotFound)
		return
	}
	if requests == "" {
		f, err := b.Store.File(ctx, project, folder, p)
		if err != nil {
			b.failed(w, err, "unknown page "+page)
			return
		}
		writeJSON(w, http.StatusOK, BookPageText{Page: page, Text: anchors.StripMarks(string(f.Data))})
		return
	}
	tree, err := b.tree(ctx, project)
	if err != nil {
		b.failed(w, err, "no books")
		return
	}
	var o *anchors.Overlaid
	if requests == "all" {
		o = anchors.OverlayAllMarks(tree)
	} else {
		ids, err := SpecIDs(ctx, b.Units, b.Store, ident.ID(project), strings.Split(requests, ","))
		if err != nil {
			b.failed(w, err, "no books")
			return
		}
		for _, id := range ids {
			if tree.Requests[id] == nil && !tree.Broken[id] {
				http.Error(w, "unknown request "+id, http.StatusNotFound)
				return
			}
		}
		o = anchors.OverlayMarks(tree, ids)
	}
	text, ok := o.Pages[page]
	if !ok {
		if _, there := tree.Pages[page]; there {
			http.Error(w, "page "+page+" is removed by the requests applied ("+strings.Join(o.Applied, ", ")+")", http.StatusNotFound)
		} else {
			http.Error(w, "unknown page "+page, http.StatusNotFound)
		}
		return
	}
	writeJSON(w, http.StatusOK, BookPageText{Page: page, Text: text, Applied: o.Applied, Left: o.Left})
}

// tree is the project's books and open requests as anchors.Books
// holds them: every file of every book by its path under metafore/books/ (a
// Markdown file is a page; another file is there by its path only, as the
// overlay reads no file's bytes but a page's), and each open request read
// from its request.yml (Broken when it can't be). An applied or removed
// request is history.
func (b *BookReader) tree(ctx context.Context, project string) (anchors.Books, error) {
	var t anchors.Books
	err := b.Store.View(ctx, project, func(r books.Reader) error {
		var err error
		t, _, err = treeIn(ctx, r, project)
		return err
	})
	return t, err
}

// treeIn is tree, read from r, and every request (open or not)
// as r lists them.
func treeIn(ctx context.Context, r books.Reader, project string) (anchors.Books, []books.Request, error) {
	t := anchors.Books{Pages: map[string]string{}, Files: map[string]string{}, Requests: map[string]*anchors.MarkRequest{}, Broken: map[string]bool{}}
	all, err := r.Books(ctx, project)
	if err != nil {
		return t, nil, err
	}
	for _, bk := range all {
		files, err := r.Pages(ctx, project, bk.Folder)
		if err != nil {
			return t, nil, err
		}
		for _, f := range files {
			if books.IsPage(f.Path) {
				t.Pages[bk.Folder+"/"+f.Path] = string(f.Data)
			} else {
				t.Files[bk.Folder+"/"+f.Path] = string(f.Data)
			}
		}
	}
	reqs, err := r.Requests(ctx, project)
	if err != nil {
		return t, nil, err
	}
	for _, rq := range reqs {
		if !rq.State.Open() {
			continue
		}
		parsed, _ := anchors.ParseMarkRequest(rq.ID, string(rq.Config))
		if parsed == nil {
			t.Broken[rq.ID] = true
			continue
		}
		for _, f := range rq.Files {
			parsed.Files[f.Path] = string(f.Data)
		}
		t.Requests[rq.ID] = parsed
	}
	return t, reqs, nil
}

func (b *BookReader) request(ctx context.Context, w http.ResponseWriter, project, id string) {
	rq, err := b.Store.Request(ctx, project, id)
	if err != nil {
		b.failed(w, err, "unknown request "+id)
		return
	}
	writeJSON(w, http.StatusOK, BookRequestReadOf(rq))
}

// readMap answers the map, its YAML as written, and its version. With no
// map, its 404 names the version map_edit writes one against.
func (b *BookReader) readMap(ctx context.Context, w http.ResponseWriter, project string) {
	var m books.Map
	v, verr := 0, books.ErrNotFound // the version with no map, when verr is nil
	err := b.Store.View(ctx, project, func(r books.Reader) error {
		var err error
		if m, err = r.Map(ctx, project); errors.Is(err, books.ErrNotFound) {
			v, verr = r.MapVersion(ctx, project)
		}
		return err
	})
	if errors.Is(err, books.ErrNotFound) && verr == nil {
		http.Error(w, fmt.Sprintf("the project has no map; map_edit writes one against version %d", v), http.StatusNotFound)
		return
	}
	if err != nil {
		b.failed(w, err, "the project has no map")
		return
	}
	writeJSON(w, http.StatusOK, BookMapRead{Map: m.Map, YAML: string(m.YAML), Version: m.Version})
}
