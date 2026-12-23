package jam

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
)

// BooksExport serves GET /squawks/books/export: the files book_export
// writes into a checkout of one of the project's repositories, for the books
// with a generated copy in it (metafore/books/architecture/usage/jam/books-copy.md,
// "The export"). It reads the store; it writes nothing.
//
//	GET /squawks/books/export?repo=owner/name[&request=ID]
//
// request is a request's id, or a work item whose spec to export (its
// tracker key or wrk_ id). With request, it answers the files the request changes, the request
// applied to the store's text now, each with the revision applying it
// makes, and the pages it removes. Without, it answers each copy whole, each
// file at its latest revision.
type BooksExport struct {
	store Store
	books books.Store
	log   *slog.Logger

	// Units finds the unit an item names, for its spec; nil: request is a
	// request's id.
	Units UnitStore
}

// NewBooksExport returns the export route's handler.
func NewBooksExport(store Store, bs books.Store, log *slog.Logger) *BooksExport {
	if log == nil {
		log = slog.Default()
	}
	return &BooksExport{store: store, books: bs, log: log}
}

// BookExport is GET /squawks/books/export's answer: each copy in the repo
// that the export changes.
type BookExport struct {
	Repo    string           `json:"repo"`
	Request string           `json:"request,omitempty"` // "": a whole export
	Copies  []BookExportCopy `json:"copies"`
}

// BookExportCopy is one book's copy: where it is in the repo, its
// manifest's header, the files to write, and the files to delete, by their
// paths in the book. A whole export's Files are the copy's every file; a
// request's are only those it changes.
type BookExportCopy struct {
	Book    string           `json:"book"` // the book's folder under metafore/books/
	Path    string           `json:"path"` // the copy's folder in the repo
	Header  string           `json:"header"`
	Files   []BookExportFile `json:"files"`
	Removed []string         `json:"removed,omitempty"`
}

// BookExportFile is one file to write, with its manifest line's hash and
// revision (books.ManifestLine; its request is the export's).
type BookExportFile struct {
	Path     string `json:"path"`
	Data     []byte `json:"data"`
	Hash     string `json:"hash"`
	Revision int64  `json:"revision"`
}

// booksExportRefusal is a refused export's answer, with the request's
// findings when it isn't ready.
type booksExportRefusal struct {
	Error    string          `json:"error"`
	Findings []books.Finding `json:"findings,omitempty"`
}

// Handle serves GET /squawks/books/export for inst's session.
func (b *BooksExport) Handle(w http.ResponseWriter, r *http.Request, inst Instance) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	refuse := func(code int, findings []books.Finding, format string, args ...any) {
		writeJSON(w, code, booksExportRefusal{Error: fmt.Sprintf(format, args...), Findings: findings})
	}
	p, ok := b.store.GetProject(orDefaultProject(inst.Project))
	if !ok || p.Status == StatusRemoved {
		refuse(http.StatusForbidden, nil, "no project %q", inst.Project)
		return
	}
	if !slices.Contains(p.Books.Writers, inst.Role) {
		refuse(http.StatusForbidden, nil, "role %s may not export project %s's books: its books.writers doesn't list it", inst.Role, p.Name)
		return
	}
	q := r.URL.Query()
	repo, id := strings.TrimSpace(q.Get("repo")), strings.TrimSpace(q.Get("request"))
	if repo == "" {
		refuse(http.StatusBadRequest, nil, "repo is required: the checkout's repository, owner/name")
		return
	}
	copies := map[string]BookCopy{} // by book folder
	for folder, c := range p.Books.Copies {
		if strings.EqualFold(c.Repo, repo) {
			copies[folder] = c
		}
	}
	if len(copies) == 0 {
		refuse(http.StatusNotFound, nil, "no book of project %s has a copy in %s (its books.copies)", p.Name, repo)
		return
	}
	ctx, project := r.Context(), string(p.ID)
	out := BookExport{Repo: repo, Request: id, Copies: []BookExportCopy{}}
	var err error
	if id != "" {
		var ids []string
		if ids, err = SpecIDs(ctx, b.Units, b.books, p.ID, []string{id}); err == nil {
			id = ids[0]
			out.Request = id
		}
	}
	switch {
	case err != nil:
	case id == "":
		out.Copies, err = b.whole(ctx, project, p.Name, copies)
	default:
		out.Copies, err = b.request(ctx, project, p.Name, id, copies)
	}
	if err != nil {
		var x *exportRefusal
		switch {
		case errors.As(err, &x):
			refuse(x.code, x.findings, "%s", x.msg)
		default:
			b.log.Error("books export: reading the store failed", "project", p.Name, "request", id, "error", err.Error())
			refuse(http.StatusInternalServerError, nil, "reading the books failed")
		}
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// exportRefusal is an export refused with code.
type exportRefusal struct {
	code     int
	msg      string
	findings []books.Finding
}

func (e *exportRefusal) Error() string { return e.msg }

func refused(code int, findings []books.Finding, format string, args ...any) error {
	return &exportRefusal{code: code, msg: fmt.Sprintf(format, args...), findings: findings}
}

// whole answers each copy as the store has it: each file's as-is text or
// bytes at its latest revision, and book.yml, which has no revisions, at 1.
func (b *BooksExport) whole(ctx context.Context, project, name string, copies map[string]BookCopy) ([]BookExportCopy, error) {
	all, err := b.books.Books(ctx, project)
	if err != nil && !errors.Is(err, books.ErrNotFound) {
		return nil, err
	}
	byFolder := map[string]books.Book{}
	for _, bk := range all {
		byFolder[bk.Folder] = bk
	}
	var out []BookExportCopy
	for _, folder := range slices.Sorted(maps.Keys(copies)) {
		bk, ok := byFolder[folder]
		if !ok {
			return nil, refused(http.StatusConflict, nil, "book %s has a copy in %s, but the project has no book %s", folder, copies[folder].Repo, folder)
		}
		files, err := b.books.Files(ctx, project, folder)
		if err != nil {
			return nil, err
		}
		c := BookExportCopy{Book: folder, Path: copies[folder].Path, Header: books.ManifestHeader(name, folder), Files: []BookExportFile{}}
		c.Files = append(c.Files, exportFile(books.BookConfigFile, bk.Config, 1))
		for _, f := range files {
			n, err := b.latest(ctx, project, folder, f.Path)
			if err != nil {
				return nil, err
			}
			c.Files = append(c.Files, exportFile(f.Path, books.RevisionData(anchors.StripMarksPage, f.Path, f.Data), max(n, 1)))
		}
		slices.SortFunc(c.Files, func(x, y BookExportFile) int { return strings.Compare(x.Path, y.Path) })
		out = append(out, c)
	}
	return out, nil
}

// request answers the files request id changes in copies, applied to the
// store's text now: those whose as-is text or bytes it changes, each at the
// revision applying it makes, and the pages it removes.
func (b *BooksExport) request(ctx context.Context, project, name, id string, copies map[string]BookCopy) ([]BookExportCopy, error) {
	rq, err := b.books.Request(ctx, project, id)
	if errors.Is(err, books.ErrNotFound) {
		return nil, refused(http.StatusNotFound, nil, "unknown request %s", id)
	}
	if err != nil {
		return nil, err
	}
	if rq.State != books.Approved && rq.State != books.Building {
		return nil, refused(http.StatusConflict, nil, "request %s is %s: only an approved or building request is exported", id, rq.State)
	}
	findings, err := b.books.Findings(ctx, project)
	if err != nil {
		return nil, err
	}
	findings = books.FindingsOf(findings, id)
	switch {
	case rq.Check == nil:
		return nil, refused(http.StatusConflict, findings, "request %s has no Check state: Check hasn't given it ready", id)
	case !rq.Check.Ready:
		return nil, refused(http.StatusConflict, findings, "request %s isn't ready", id)
	}
	tree, err := (&BookReader{Store: b.books, Log: b.log}).tree(ctx, project)
	if err != nil {
		return nil, err
	}
	res, err := anchors.ApplyMarks(tree, id)
	if err != nil {
		// Check gave it ready, but the text now says otherwise.
		return nil, refused(http.StatusConflict, findings, "%v", err)
	}
	byCopy := map[string]*BookExportCopy{}
	copyOf := func(folder string) *BookExportCopy {
		c := byCopy[folder]
		if c == nil {
			c = &BookExportCopy{Book: folder, Path: copies[folder].Path, Header: books.ManifestHeader(name, folder), Files: []BookExportFile{}}
			byCopy[folder] = c
		}
		return c
	}
	for _, p := range slices.Sorted(maps.Keys(res.Written)) {
		folder, path, ok := books.SplitPath(p)
		if _, has := copies[folder]; !ok || !has {
			continue
		}
		data := books.RevisionData(anchors.StripMarksPage, path, []byte(res.Written[p]))
		n := int64(0)
		f, err := b.books.File(ctx, project, folder, path)
		switch {
		case err == nil:
			if bytes.Equal(books.RevisionData(anchors.StripMarksPage, path, f.Data), data) {
				continue // its as-is text doesn't change: no revision
			}
			if n, err = b.latest(ctx, project, folder, path); err != nil {
				return nil, err
			}
		case !errors.Is(err, books.ErrNotFound):
			return nil, err
		}
		c := copyOf(folder)
		c.Files = append(c.Files, exportFile(path, data, n+1))
	}
	for _, p := range res.Deleted {
		if _, replaced := res.Written[p]; replaced {
			continue // removed and added again: Apply's new file wins
		}
		folder, path, ok := books.SplitPath(p)
		if _, has := copies[folder]; ok && has {
			c := copyOf(folder)
			c.Removed = append(c.Removed, path)
		}
	}
	out := []BookExportCopy{}
	for _, folder := range slices.Sorted(maps.Keys(byCopy)) {
		c := byCopy[folder]
		slices.Sort(c.Removed)
		out = append(out, *c)
	}
	return out, nil
}

// latest is a file's latest revision's number, 0 when it has none.
func (b *BooksExport) latest(ctx context.Context, project, folder, path string) (int64, error) {
	revs, err := b.books.Revisions(ctx, project, folder, path)
	if errors.Is(err, books.ErrNotFound) || err == nil && len(revs) == 0 {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return int64(revs[len(revs)-1].N), nil
}

func exportFile(path string, data []byte, revision int64) BookExportFile {
	return BookExportFile{Path: path, Data: data, Hash: books.FileHash(data), Revision: revision}
}
