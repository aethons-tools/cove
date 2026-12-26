package userui

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// The books API: a project's books, pages, files, and requests, as the Jam
// app's Books view reads them
// (metafore/books/architecture/usage/jam/books.md#the-books-api).

func (h *handler) booksRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /app/user/api/projects/{project}/books", h.apiBooks)
	mux.HandleFunc("GET /app/user/api/projects/{project}/books/pages/{pageID}", h.apiBookTreePage)
	mux.HandleFunc("GET /app/user/api/projects/{project}/books/{book}/pages/{path...}", h.apiBookPage)
	mux.HandleFunc("GET /app/user/api/projects/{project}/books/{book}/files/{path...}", h.bookFile)
	mux.HandleFunc("GET /app/user/api/projects/{project}/books/requests/{id}", h.apiBookRequest)
	mux.HandleFunc("POST /app/user/api/projects/{project}/books/requests", h.apiBookRequestCreate)
	mux.HandleFunc("POST /app/user/api/projects/{project}/books/requests/{id}/{move}", h.apiBookRequestMove)
}

// booksProject is the route's project, when the viewer is a member of it and
// books are on; otherwise it answers 404 (403 without a participant) and
// reports false.
func (h *handler) booksProject(w http.ResponseWriter, r *http.Request) (jam.Project, bool) {
	p, ok := jam.ParticipantFrom(r)
	if !ok {
		writeAPIError(w, http.StatusForbidden, "forbidden", "sign in as a project member")
		return jam.Project{}, false
	}
	name := r.PathValue("project")
	proj, ok := h.d.Store.GetProject(name)
	if !ok || !slices.Contains(p.Projects, name) || h.d.Books == nil {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such project")
		return jam.Project{}, false
	}
	return proj, true
}

// booksFailed answers 404 for what the project doesn't have, and 500 for a
// store that failed.
func (h *handler) booksFailed(w http.ResponseWriter, project, what string, err error) {
	if errors.Is(err, books.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such "+what)
		return
	}
	h.lg.Error("books API: store failed", "project", project, "err", err)
	writeAPIError(w, http.StatusInternalServerError, "internal", "books unavailable")
}

// apiBooks is GET api/projects/{project}/books: BooksView.
func (h *handler) apiBooks(w http.ResponseWriter, r *http.Request) {
	proj, ok := h.booksProject(w, r)
	if !ok {
		return
	}
	ctx, id := r.Context(), string(proj.ID)
	if isTree, ok := h.isTree(w, ctx, proj); !ok {
		return
	} else if isTree {
		h.apiTreeBooks(w, r, proj)
		return
	}
	v := BooksView{Model: books.ModelMarks, Project: proj.Name, Books: []BookEntry{}, Requests: []BookRequestEntry{}}
	commit, err := h.d.Books.Commit(ctx, id)
	if err != nil && !errors.Is(err, books.ErrNotFound) {
		h.booksFailed(w, proj.Name, "books", err)
		return
	}
	v.Commit = commit
	bs, err := h.d.Books.Books(ctx, id)
	if err != nil {
		h.booksFailed(w, proj.Name, "books", err)
		return
	}
	// changes is the pages each request has a mark in, by its id.
	changes := map[string][]string{}
	for _, b := range bs {
		files, err := h.d.Books.Pages(ctx, id, b.Folder)
		if errors.Is(err, books.ErrNotFound) { // a re-import removed it since Books
			continue
		}
		if err != nil {
			h.booksFailed(w, proj.Name, "books", err)
			return
		}
		v.Books = append(v.Books, bookEntry(b, files))
		for _, f := range files {
			if !books.IsPage(f.Path) {
				continue
			}
			found, _ := anchors.FindMarks(string(f.Data))
			for _, m := range found {
				p := b.Folder + "/" + f.Path
				if !slices.Contains(changes[m.Req], p) {
					changes[m.Req] = append(changes[m.Req], p)
				}
			}
		}
	}
	reqs, err := h.d.Books.Requests(ctx, id)
	if err != nil {
		h.booksFailed(w, proj.Name, "books", err)
		return
	}
	for _, rq := range reqs {
		e := requestEntry(rq)
		e.Pages = changes[rq.ID]
		if e.Pages == nil {
			e.Pages = []string{}
		}
		v.Requests = append(v.Requests, e)
	}
	h.writeJSON(w, r, http.StatusOK, v)
}

// bookEntry is a book with its nav, in book.yml's order, and its pages.
func bookEntry(b books.Book, files []books.File) BookEntry {
	e := BookEntry{Folder: b.Folder, Name: b.Name, Title: books.BookTitle(b), Label: b.Label, Nav: []BookNav{}, Pages: []BookPageEntry{}}
	byPath := make(map[string]books.File, len(files))
	for _, f := range files {
		byPath[f.Path] = f
		if isBookPage(f.Path) {
			text := string(f.Data)
			e.Pages = append(e.Pages, BookPageEntry{Path: f.Path, Label: books.PageLabel(b.Label, f.Path, text), Title: books.PageTitle(anchors.StripMarks(text))})
		}
	}
	for _, p := range books.NavFiles(b) {
		if f, ok := byPath[p]; ok {
			e.Nav = append(e.Nav, BookNav{Path: p, Text: string(f.Data)})
		}
	}
	return e
}

// isBookPage reports whether a book's file is a page: Markdown, and not a
// nav.md.
func isBookPage(p string) bool { return books.IsPage(p) && !books.IsNav(p) }

// requestEntry is a request's id, title, and state.
func requestEntry(rq books.Request) BookRequestEntry {
	e := BookRequestEntry{ID: rq.ID, State: bookCheck(rq.Check)}
	if parsed, _ := anchors.ParseMarkRequest(rq.ID, string(rq.Config)); parsed != nil {
		e.Title = parsed.Title
	}
	return e
}

func bookCheck(s *status.Request) *BookCheck {
	if s == nil {
		return nil
	}
	c := &BookCheck{Ready: s.Ready, Conflicts: nonNil(s.Conflicts), Stale: []BookStale{}, BlockedBy: nonNil(s.BlockedBy),
		NotAfter: nonNil(s.NotAfter), DeadLinks: nonNil(s.DeadLinks), Errors: s.Errors}
	for _, st := range s.Stale {
		c.Stale = append(c.Stale, BookStale(st))
	}
	return c
}

// apiBookPage is GET api/projects/{project}/books/{book}/pages/{path}: a page,
// by its path in the book (.md optional).
func (h *handler) apiBookPage(w http.ResponseWriter, r *http.Request) {
	proj, ok := h.booksProject(w, r)
	if !ok {
		return
	}
	ctx, id, folder := r.Context(), string(proj.ID), r.PathValue("book")
	if isTree, ok := h.isTree(w, ctx, proj); !ok {
		return
	} else if isTree {
		onTreeConflict(w, "use GET …/books/pages/{pageID}")
		return
	}
	p := r.PathValue("path")
	if !strings.HasSuffix(p, ".md") {
		p += ".md"
	}
	if !isBookPage(p) {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such page")
		return
	}
	bs, err := h.d.Books.Books(ctx, id)
	if err != nil {
		h.booksFailed(w, proj.Name, "page", err)
		return
	}
	i := slices.IndexFunc(bs, func(b books.Book) bool { return b.Folder == folder })
	if i < 0 {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such book")
		return
	}
	f, err := h.d.Books.File(ctx, id, folder, p)
	if err != nil {
		h.booksFailed(w, proj.Name, "page", err)
		return
	}
	revs, err := h.d.Books.Revisions(ctx, id, folder, p)
	if err != nil {
		h.booksFailed(w, proj.Name, "page", err)
		return
	}
	reqs, err := h.d.Books.Requests(ctx, id)
	if err != nil {
		h.booksFailed(w, proj.Name, "page", err)
		return
	}
	text := string(f.Data)
	asIs := anchors.StripMarks(text)
	v := BookPage{Book: folder, Path: p, Label: books.PageLabel(bs[i].Label, p, text), Title: books.PageTitle(asIs),
		Text: text, AsIs: asIs, Revisions: []BookRevision{}, Requests: []BookRequestEntry{}}
	for _, rv := range revs {
		v.Revisions = append(v.Revisions, BookRevision{N: rv.N, Commit: rv.Commit, At: rv.At})
	}
	found, _ := anchors.FindMarks(text)
	in := map[string]bool{}
	for _, m := range found {
		in[m.Req] = true
	}
	for _, rq := range reqs {
		if in[rq.ID] {
			v.Requests = append(v.Requests, requestEntry(rq))
		}
	}
	h.writeJSON(w, r, http.StatusOK, v)
}

// rasterTypes are the types a book's image is served inline as, by its
// extension; jam.SafeFileHeaders serves any other type as a download.
var rasterTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp"}

// bookFile is GET api/projects/{project}/books/{book}/files/{path}: a book's
// image or attachment, served as attachments are (attachments.md#safety), so
// a file in a book never runs as Jam's page.
func (h *handler) bookFile(w http.ResponseWriter, r *http.Request) {
	proj, ok := h.booksProject(w, r)
	if !ok {
		return
	}
	if isTree, ok := h.isTree(w, r.Context(), proj); !ok {
		return
	} else if isTree {
		h.treeBookFile(w, r, proj)
		return
	}
	p := r.PathValue("path")
	f, err := h.d.Books.File(r.Context(), string(proj.ID), r.PathValue("book"), p)
	if err != nil {
		h.booksFailed(w, proj.Name, "file", err)
		return
	}
	h.serveBookFile(w, r, p, f.Data)
}

// apiBookRequest is GET api/projects/{project}/books/requests/{id}: a
// request, with its lifecycle state, version, Check state, and findings.
func (h *handler) apiBookRequest(w http.ResponseWriter, r *http.Request) {
	proj, ok := h.booksProject(w, r)
	if !ok {
		return
	}
	if isTree, ok := h.isTree(w, r.Context(), proj); !ok {
		return
	} else if isTree {
		h.apiTreeBookRequest(w, r, proj)
		return
	}
	rq, err := h.d.Books.Request(r.Context(), string(proj.ID), r.PathValue("id"))
	if err != nil {
		h.booksFailed(w, proj.Name, "request", err)
		return
	}
	h.writeJSON(w, r, http.StatusOK, bookRequest(rq, h.moves(r, proj, rq)))
}

// moves is the moves the viewer may make on rq: none when writing requests
// is off on this Jam.
func (h *handler) moves(r *http.Request, proj jam.Project, rq books.Request) []string {
	p, _ := jam.ParticipantFrom(r)
	if h.d.BookRequests == nil {
		return []string{}
	}
	return jam.RequestMoves(proj, jam.PersonWriter(p.UserID, p.Name), rq)
}

// bookRequest is rq as the books API answers it, with the viewer's moves.
func bookRequest(rq books.Request, moves []string) BookRequest {
	e := requestEntry(rq)
	v := BookRequest{ID: rq.ID, Title: e.Title, Config: string(rq.Config), Files: []BookRequestFile{}, Lifecycle: string(rq.State),
		Version: rq.Version, State: e.State, Findings: bookFindings(rq.Findings), Moves: moves}
	for _, f := range rq.Files {
		bf := BookRequestFile{Path: f.Path}
		if books.IsPage(f.Path) {
			bf.Text = string(f.Data)
		}
		v.Files = append(v.Files, bf)
	}
	return v
}

// The books API's write routes (books-lifecycle.md, "Editing a request"):
// a member writes a request, and an approver approves, applies, and
// removes one. Each answers the request as GET …/requests/{id} does, or a
// BookRequestRefusal.

// bookWriter is the viewer as a writer of proj's requests, when books are
// on and they are a member; otherwise it answers and reports false.
func (h *handler) bookWriter(w http.ResponseWriter, r *http.Request) (jam.Project, jam.BookWriter, bool) {
	proj, ok := h.booksProject(w, r)
	if !ok {
		return jam.Project{}, jam.BookWriter{}, false
	}
	if h.d.BookRequests == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "unavailable", "writing requests is off on this Jam")
		return jam.Project{}, jam.BookWriter{}, false
	}
	p, _ := jam.ParticipantFrom(r)
	return proj, jam.PersonWriter(p.UserID, p.Name), true
}

// apiBookRequestCreate is POST api/projects/{project}/books/requests: New
// request.
func (h *handler) apiBookRequestCreate(w http.ResponseWriter, r *http.Request) {
	var req BookRequestCreate
	if !decodeJSON(w, r, &req) {
		return
	}
	proj, writer, ok := h.bookWriter(w, r)
	if !ok {
		return
	}
	tr, ok := h.isTree(w, r.Context(), proj)
	if !ok {
		return
	}
	if tr {
		rq, err := h.d.BookRequests.TreeCreate(r.Context(), proj, writer, req.Unit, req.Title, req.Changelog)
		h.treeMoved(w, r, proj, rq, err)
		return
	}
	rq, err := h.d.BookRequests.Create(r.Context(), proj, writer, req.Unit, req.Title, req.Changelog)
	h.bookMoved(w, r, proj, rq, err)
}

// apiBookRequestMove is POST api/projects/{project}/books/requests/{id}/{move}:
// edit (a BookRequestEdit), propose, approve (a BookRequestApprove), apply,
// or remove.
func (h *handler) apiBookRequestMove(w http.ResponseWriter, r *http.Request) {
	move := r.PathValue("move")
	var edit BookRequestEdit
	var approve BookRequestApprove
	switch move {
	case "edit":
		if !decodeJSONMax(w, r, &edit, jam.MaxBookEditBytes) {
			return
		}
	case "approve":
		if !decodeJSON(w, r, &approve) {
			return
		}
	case "propose", "apply", "remove":
		var none struct{}
		if !decodeJSON(w, r, &none) {
			return
		}
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such move")
		return
	}
	proj, writer, ok := h.bookWriter(w, r)
	if !ok {
		return
	}
	ctx, id, br := r.Context(), r.PathValue("id"), h.d.BookRequests
	tr, ok := h.isTree(w, ctx, proj)
	if !ok {
		return
	}
	if tr {
		h.treeMove(w, r, proj, writer, move, id, edit, approve)
		return
	}
	var rq books.Request
	var err error
	switch move {
	case "edit":
		var ops []anchors.Op
		if ops, err = marksOps(edit); err == nil {
			rq, err = br.Edit(ctx, proj, writer, id, edit.Version, ops)
		}
	case "propose":
		rq, err = br.Propose(ctx, proj, writer, id)
	case "approve":
		rq, err = br.Approve(ctx, proj, writer, id, approve.Version)
	case "apply":
		rq, err = br.Apply(ctx, proj, writer, id)
	case "remove":
		rq, err = br.Remove(ctx, proj, writer, id)
	}
	h.bookMoved(w, r, proj, rq, err)
}

// marksOps is edit's ops as the editing engine takes them; a field only the
// block model has (edits, pages, node) is a 409 on a project that isn't on it.
func marksOps(edit BookRequestEdit) ([]anchors.Op, error) {
	return jam.BookRequestEdit{Version: edit.Version, Ops: treeOps(edit.Ops), Edits: edit.Edits, Pages: edit.Pages}.MarksOps()
}

// treeOps is ops as the block model's editing takes them.
func treeOps(ops []BookEditOp) []jam.TreeOp {
	out := make([]jam.TreeOp, len(ops))
	for i, op := range ops {
		out[i] = jam.TreeOp{Op: op.Op, Page: op.Page, Path: op.Path, Field: op.Field, Find: op.Find, Before: op.Before, In: op.In, Node: op.Node,
			Text: op.Text, Data: op.Data, Title: op.Title, Changelog: op.Changelog, After: op.After}
	}
	return out
}

// bookMoved answers a write: the request, or its refusal.
func (h *handler) bookMoved(w http.ResponseWriter, r *http.Request, proj jam.Project, rq books.Request, err error) {
	if err == nil {
		h.writeJSON(w, r, http.StatusOK, bookRequest(rq, h.moves(r, proj, rq)))
		return
	}
	h.bookRefused(w, r, err)
}

// bookRefused answers a refused write: its refusal, or a 500 for a failure.
func (h *handler) bookRefused(w http.ResponseWriter, r *http.Request, err error) {
	be, ok := errors.AsType[*jam.BookRequestError](err)
	if !ok {
		h.lg.Error("books API: a request write failed", "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal", "books unavailable")
		return
	}
	out := BookRequestRefusal{Error: be.Msg, Code: refusalCode(be.Status), Version: be.Version, Findings: bookFindings(be.Findings)}
	h.writeJSON(w, r, be.Status, out)
}

// refusalCode is an APIError code for status.
func refusalCode(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "bad_request"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusConflict:
		return "conflict"
	case http.StatusUnprocessableEntity:
		return "refused"
	case http.StatusServiceUnavailable:
		return "unavailable"
	}
	return "internal"
}

func bookFindings(fs []books.Finding) []BookFinding {
	out := []BookFinding{}
	for _, f := range fs {
		out = append(out, BookFinding{Level: f.Level, Code: f.Code, File: f.File, Line: f.Line, Page: f.Page, Node: f.Node, Message: f.Message})
	}
	return out
}
