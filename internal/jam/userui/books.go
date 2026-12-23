package userui

import (
	"bytes"
	"errors"
	"mime"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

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
	v := BooksView{Project: proj.Name, Books: []BookEntry{}, Requests: []BookRequestEntry{}}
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
	// changes is the pages each request has an anchor in, by its id.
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
			found, _ := anchors.FindAnchors(string(f.Data))
			for _, a := range found {
				p := b.Folder + "/" + f.Path
				if !slices.Contains(changes[a.Req], p) {
					changes[a.Req] = append(changes[a.Req], p)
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
			e.Pages = append(e.Pages, BookPageEntry{Path: f.Path, Label: books.PageLabel(b.Label, f.Path, text), Title: books.PageTitle(anchors.Strip(text))})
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
	if parsed, _ := anchors.ParseRequest(rq.ID, string(rq.Config)); parsed != nil {
		e.Title = parsed.Title
	}
	return e
}

func bookCheck(s *status.Request) *BookCheck {
	if s == nil {
		return nil
	}
	c := &BookCheck{Ready: s.Ready, Conflicts: nonNil(s.Conflicts), Stale: []BookStale{}, BlockedBy: nonNil(s.BlockedBy),
		Unanchored: nonNil(s.Unanchored), NotAfter: nonNil(s.NotAfter), DeadLinks: nonNil(s.DeadLinks), Errors: s.Errors}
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
	asIs := anchors.Strip(text)
	v := BookPage{Book: folder, Path: p, Label: books.PageLabel(bs[i].Label, p, text), Title: books.PageTitle(asIs),
		Text: text, AsIs: asIs, Revisions: []BookRevision{}, Requests: []BookRequestEntry{}}
	for _, rv := range revs {
		v.Revisions = append(v.Revisions, BookRevision{N: rv.N, Commit: rv.Commit, At: rv.At})
	}
	found, _ := anchors.FindAnchors(text)
	in := map[string]bool{}
	for _, a := range found {
		in[a.Req] = true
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
	p := r.PathValue("path")
	f, err := h.d.Books.File(r.Context(), string(proj.ID), r.PathValue("book"), p)
	if err != nil {
		h.booksFailed(w, proj.Name, "file", err)
		return
	}
	ext := strings.ToLower(path.Ext(p))
	ct, ok := rasterTypes[ext]
	if !ok {
		if ct = mime.TypeByExtension(ext); ct == "" {
			ct = "application/octet-stream"
		}
	}
	hd := w.Header()
	jam.SafeFileHeaders(hd, ct, path.Base(p))
	hd.Set("Cache-Control", "private, no-cache")
	hd.Set("ETag", `"`+books.Hash(f.Data)+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(f.Data))
}

// apiBookRequest is GET api/projects/{project}/books/requests/{id}: a
// request, with its lifecycle state, version, Check state, and findings.
func (h *handler) apiBookRequest(w http.ResponseWriter, r *http.Request) {
	proj, ok := h.booksProject(w, r)
	if !ok {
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
	var rq books.Request
	var err error
	switch move {
	case "edit":
		rq, err = br.Edit(ctx, proj, writer, id, edit.Version, engineOps(edit.Ops))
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

// engineOps is ops as the editing engine takes them.
func engineOps(ops []BookEditOp) []anchors.Op {
	out := make([]anchors.Op, len(ops))
	for i, op := range ops {
		out[i] = anchors.Op{Op: op.Op, Page: op.Page, Path: op.Path, Find: op.Find, Before: op.Before, Text: op.Text, Slot: op.Slot,
			Data: op.Data, Title: op.Title, Changelog: op.Changelog, After: op.After}
		if op.In != nil {
			out[i].In = &anchors.SlotRef{Request: op.In.Request, Slot: op.In.Slot}
		}
	}
	return out
}

// bookMoved answers a write: the request, or its refusal.
func (h *handler) bookMoved(w http.ResponseWriter, r *http.Request, proj jam.Project, rq books.Request, err error) {
	if err == nil {
		h.writeJSON(w, r, http.StatusOK, bookRequest(rq, h.moves(r, proj, rq)))
		return
	}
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
		out = append(out, BookFinding{Level: f.Level, Code: f.Code, File: f.File, Line: f.Line, Message: f.Message})
	}
	return out
}
