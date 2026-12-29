package userui

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// The books API: a project's books, pages, files, and requests, as the Jam
// app's Books view reads them (the architecture book's books.md,
// "The books API"). Only a project on the block model has them: a project
// still on marks answers notTreeConflict, and one with no books in Jam has
// none (an empty list, or 404).

func (h *handler) booksRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /app/user/api/projects/{project}/books", h.apiBooks)
	mux.HandleFunc("GET /app/user/api/projects/{project}/books/pages/{pageID}", h.apiBookTreePage)
	// …/books/pages/{pageID}/history, as a pattern ServeMux takes beside
	// files and aliases: books/pages/{pageID}/history would conflict with
	// them on the path books/pages/files/history, which no page id makes.
	mux.HandleFunc("GET /app/user/api/projects/{project}/books/{pages}/{pageID}/{history...}", h.apiBookPageHistory)
	mux.HandleFunc("GET /app/user/api/projects/{project}/books/{book}/files/{path...}", h.bookFile)
	mux.HandleFunc("GET /app/user/api/projects/{project}/books/{book}/aliases/{path...}", h.apiBookAlias)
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

// apiBooks is GET api/projects/{project}/books: TreeBooksView.
func (h *handler) apiBooks(w http.ResponseWriter, r *http.Request) {
	proj, ok := h.booksProject(w, r)
	if !ok {
		return
	}
	model, ok := h.booksModel(w, r.Context(), proj)
	switch {
	case !ok:
	case model == books.ModelTree:
		h.apiTreeBooks(w, r, proj)
	case model == jam.ModelNone:
		// No books in Jam: the app says so, and names jam books put-book.
		h.writeJSON(w, r, http.StatusOK, TreeBooksView{Model: books.ModelTree, Project: proj.Name, Books: []TreeBook{}, Pages: []TreePageEntry{},
			Requests: []TreeRequestEntry{}})
	default:
		notTreeConflict(w)
	}
}

// apiBookPageHistory is GET api/projects/{project}/books/pages/{pageID}/history:
// the applied specs whose changes touched the page (jam.PageHistory). A page
// only an open spec adds is in no base tree yet: its history is empty.
func (h *handler) apiBookPageHistory(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("pages") != "pages" || r.PathValue("history") != "history" {
		// The pattern also catches GETs of the POST-only requests/{id}/{move}: still 405 there.
		if r.PathValue("pages") == "requests" && !strings.Contains(r.PathValue("history"), "/") {
			w.Header().Set("Allow", http.MethodPost)
			writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST only")
			return
		}
		writeAPIError(w, http.StatusNotFound, "not_found", "no such API route")
		return
	}
	proj, ok := h.booksProject(w, r)
	if !ok {
		return
	}
	model, ok := h.booksModel(w, r.Context(), proj)
	switch {
	case !ok:
		return
	case model != books.ModelTree:
		notTreeRead(w, model, "page")
		return
	}
	page := r.PathValue("pageID")
	var reqs []books.TreeRequest
	err := h.d.Trees.ViewTree(r.Context(), string(proj.ID), func(t books.TreeReader) error {
		var err error
		if reqs, err = t.TreeRequests(r.Context(), string(proj.ID)); err != nil {
			return err
		}
		if _, err := t.TreePage(r.Context(), string(proj.ID), page); err != nil && !(errors.Is(err, books.ErrNotFound) && addedByOpen(reqs, page)) {
			return err
		}
		return nil
	})
	if err != nil {
		h.booksFailed(w, proj.Name, "page", err)
		return
	}
	v := BookPageHistory{Specs: []BookPageHistorySpec{}}
	for _, q := range jam.PageHistory(reqs, page) {
		s := BookPageHistorySpec{ID: q.ID, Title: q.Title}
		if !q.Applied.IsZero() {
			s.Applied = &q.Applied
		}
		v.Specs = append(v.Specs, s)
	}
	h.writeJSON(w, r, http.StatusOK, v)
}

// addedByOpen says whether an open request adds the page.
func addedByOpen(reqs []books.TreeRequest, page string) bool {
	return slices.ContainsFunc(reqs, func(q books.TreeRequest) bool {
		return q.State.Open() && slices.ContainsFunc(q.Edits, func(e tree.Edit) bool { return e.Op == tree.OpAddPage && e.Page == page })
	})
}

// requestTitle is rq's title, read from its request.yml ("" when it doesn't parse).
func requestTitle(rq books.Request) string {
	if parsed, _ := anchors.ParseMarkRequest(rq.ID, string(rq.Config)); parsed != nil {
		return parsed.Title
	}
	return ""
}

// bookCheck is s as the app reads a request's Check state; nil for none.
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
	model, ok := h.booksModel(w, r.Context(), proj)
	switch {
	case !ok:
	case model == books.ModelTree:
		h.treeBookFile(w, r, proj)
	default:
		notTreeRead(w, model, "file")
	}
}

// apiBookRequest is GET api/projects/{project}/books/requests/{id}: a
// request, with its lifecycle state, version, Check state, and findings.
func (h *handler) apiBookRequest(w http.ResponseWriter, r *http.Request) {
	proj, ok := h.booksProject(w, r)
	if !ok {
		return
	}
	model, ok := h.booksModel(w, r.Context(), proj)
	switch {
	case !ok:
	case model == books.ModelTree:
		h.apiTreeBookRequest(w, r, proj)
	default:
		notTreeRead(w, model, "request")
	}
}

// The books API's write routes (books-lifecycle.md, "Editing a request"):
// a member writes a request, and an approver approves, applies, and
// removes one. Each answers the request as GET …/requests/{id} does, or a
// BookRequestRefusal. A project not on the block model answers
// notTreeWrite.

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
	model, ok := h.booksModel(w, r.Context(), proj)
	if !ok {
		return
	}
	if model != books.ModelTree {
		notTreeWrite(w, model)
		return
	}
	rq, err := h.d.BookRequests.TreeCreate(r.Context(), proj, writer, req.Unit, req.Title, req.Changelog)
	h.treeMoved(w, r, proj, rq, err)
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
	model, ok := h.booksModel(w, r.Context(), proj)
	if !ok {
		return
	}
	if model != books.ModelTree {
		notTreeWrite(w, model)
		return
	}
	h.treeMove(w, r, proj, writer, move, r.PathValue("id"), edit, approve)
}

// treeOps is ops as the block model's editing takes them.
func treeOps(ops []BookEditOp) []jam.TreeOp {
	out := make([]jam.TreeOp, len(ops))
	for i, op := range ops {
		out[i] = jam.TreeOp{Op: op.Op, Page: op.Page, Book: op.Book, Path: op.Path, Field: op.Field, Find: op.Find, Before: op.Before, In: op.In, Node: op.Node,
			Text: op.Text, Data: op.Data, Title: op.Title, Changelog: op.Changelog, After: op.After}
	}
	return out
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
		out = append(out, BookFinding{Level: f.Level, Code: f.Code, File: f.File, Line: f.Line, Page: f.Page, Node: f.Node, Book: f.Book, Message: f.Message})
	}
	return out
}
