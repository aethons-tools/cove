package userui

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"maps"
	"mime"
	"net/http"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/jam"
)

// The books API over a project on the block model: trees, edits and their
// change lists (books-lifecycle.md, "The books API").

// booksModel is proj's books model (jam.BooksModel), answering 500 itself
// when the store fails.
func (h *handler) booksModel(w http.ResponseWriter, ctx context.Context, proj jam.Project) (string, bool) {
	model, err := jam.BooksModel(ctx, h.d.Trees, string(proj.ID))
	if err != nil {
		h.booksFailed(w, proj.Name, "books", err)
		return "", false
	}
	return model, true
}

// notTreeRead answers a read route over a project not on the block model:
// 404 (no such what) for a project with no books in Jam, else notTreeConflict.
func notTreeRead(w http.ResponseWriter, model, what string) {
	if model == jam.ModelNone {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such "+what)
		return
	}
	notTreeConflict(w)
}

// notTreeWrite answers a request write to a project not on the block model:
// 409 with the jam books put-book guidance for a project with no books in
// Jam, else notTreeConflict.
func notTreeWrite(w http.ResponseWriter, model string) {
	if model == jam.ModelNone {
		writeAPIError(w, http.StatusConflict, "conflict", jam.NoBooksText)
		return
	}
	notTreeConflict(w)
}

// notTreeConflict answers a route that needs the block model on a project still on marks.
func notTreeConflict(w http.ResponseWriter) {
	writeAPIError(w, http.StatusConflict, "conflict", "this project's books aren't on the block model yet")
}

// readTree is one consistent read of proj's trees.
func (h *handler) readTree(ctx context.Context, proj jam.Project) (jam.TreeSnap, error) {
	var snap jam.TreeSnap
	err := h.d.Trees.ViewTree(ctx, string(proj.ID), func(r books.TreeReader) error {
		var err error
		snap, err = jam.ReadTree(ctx, r, string(proj.ID))
		return err
	})
	return snap, err
}

// apiTreeBooks is GET …/books on a project on the block model.
func (h *handler) apiTreeBooks(w http.ResponseWriter, r *http.Request, proj jam.Project) {
	snap, err := h.readTree(r.Context(), proj)
	if err != nil {
		h.booksFailed(w, proj.Name, "books", err)
		return
	}
	v := TreeBooksView{Model: books.ModelTree, Project: proj.Name, Books: []TreeBook{}, Pages: []TreePageEntry{}, Requests: []TreeRequestEntry{}}
	for _, b := range snap.Books {
		v.Books = append(v.Books, TreeBook{Folder: b.Folder, Name: b.Name, Title: b.Title, Nav: treeNav(b.Nav),
			Public: b.Public})
	}
	for _, p := range snap.AsIs {
		v.Pages = append(v.Pages, TreePageEntry{ID: p.ID, Book: p.Book, Title: p.Title})
	}
	sort.Slice(v.Pages, func(i, j int) bool {
		a, b := v.Pages[i], v.Pages[j]
		return a.Book < b.Book || a.Book == b.Book && a.ID < b.ID
	})
	for _, id := range snap.AllOpen() {
		v.Requests = append(v.Requests, treeRequestEntry(snap, id))
	}
	h.writeJSON(w, r, http.StatusOK, v)
}

// treeNav is nav as the app reads it; never nil.
func treeNav(nav []books.NavEntry) []TreeNavEntry {
	out := make([]TreeNavEntry, 0, len(nav))
	for _, n := range nav {
		e := TreeNavEntry{ID: n.ID, Page: n.Page, URL: n.URL, Title: n.Title}
		if len(n.Children) > 0 {
			e.Children = treeNav(n.Children)
		}
		out = append(out, e)
	}
	return out
}

// treeRequestEntry is open request id of snap as a list row.
func treeRequestEntry(snap jam.TreeSnap, id string) TreeRequestEntry {
	q := snap.Requests[id]
	return TreeRequestEntry{ID: id, Title: q.Title, Lifecycle: string(q.State), State: bookCheck(q.Check), Changes: nonNil(snap.Changes(id)),
		Added: addedPages(snap, q)}
}

// addedPages is the pages q's add-page edits add, titled from the added doc.
func addedPages(snap jam.TreeSnap, q books.TreeRequest) []TreePageEntry {
	out := []TreePageEntry{}
	var goal tree.Pages
	for _, e := range q.Edits {
		if e.Op != tree.OpAddPage {
			continue
		}
		if goal == nil {
			_, goal, _ = snap.Goal(q.ID)
		}
		title := ""
		if pg := goal[e.Page]; pg != nil {
			title = pg.Title
		}
		out = append(out, TreePageEntry{ID: e.Page, Book: e.Book, Title: title})
	}
	return out
}

// goalOf is the marked pages of version v: "goal" marks every open request, a
// request id marks it and its after-chain. ok is false for an unknown id.
func goalOf(snap jam.TreeSnap, v string) (tree.Pages, bool) {
	ids := snap.AllOpen()
	if v != "goal" {
		if _, ok := snap.Requests[v]; !ok {
			return nil, false
		}
		ids = snap.Order([]string{v})
	}
	return tree.MarkPages(snap.AsIs, snap.Edits(ids)).Pages, true
}

// apiBookTreePage is GET …/books/pages/{pageID}?v=next|goal|<request id>,
// with after=<id>,… the request read as written after those ids.
func (h *handler) apiBookTreePage(w http.ResponseWriter, r *http.Request) {
	proj, ok := h.booksProject(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	model, ok := h.booksModel(w, ctx, proj)
	if !ok {
		return
	}
	if model != books.ModelTree {
		notTreeRead(w, model, "page")
		return
	}
	snap, err := h.readTree(ctx, proj)
	if err != nil {
		h.booksFailed(w, proj.Name, "page", err)
		return
	}
	id, v := r.PathValue("pageID"), r.URL.Query().Get("v")
	if v == "" {
		v = "next"
	}
	if q, isReq := snap.Requests[v]; isReq && r.URL.Query().Has("after") {
		// The request as if written after these instead: what an edit that
		// writes that after works on (the Books view's editor, when Jam
		// refused writing the after alone).
		q.After = strings.FieldsFunc(r.URL.Query().Get("after"), func(c rune) bool { return c == ',' })
		snap.Requests = maps.Clone(snap.Requests)
		snap.Requests[v] = q
	}
	var marked tree.Pages
	if v != "next" {
		if marked, ok = goalOf(snap, v); !ok {
			writeAPIError(w, http.StatusNotFound, "not_found", "no such version")
			return
		}
	}
	out := TreeBookPage{Requests: []TreeRequestEntry{}}
	switch asIs := snap.AsIs[id]; {
	case asIs != nil:
		out.Page = *asIs
	case marked[id] != nil:
		out.Page = *marked[id]
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such page")
		return
	}
	if marked != nil && marked[id] != nil {
		out.Overlay = marked[id]
	}
	if _, isReq := snap.Requests[v]; isReq && v != "goal" && v != "next" {
		base, goal, _ := snap.Goal(v)
		out.Goal, out.Base = goal[id], base[id]
	}
	for _, rid := range snap.AllOpen() {
		if slices.ContainsFunc(snap.Changes(rid), func(c tree.Change) bool { return c.Page == id }) {
			out.Requests = append(out.Requests, treeRequestEntry(snap, rid))
		}
	}
	h.writeJSON(w, r, http.StatusOK, out)
}

// treeBookRequest is request id of proj as the books API answers it on the
// block model, with the viewer's moves.
func (h *handler) treeBookRequest(ctx context.Context, proj jam.Project, id string, moves func(books.TreeRequest) []string) (TreeBookRequest, error) {
	var snap jam.TreeSnap
	var q books.TreeRequest
	err := h.d.Trees.ViewTree(ctx, string(proj.ID), func(r books.TreeReader) error {
		var err error
		if q, err = r.TreeRequest(ctx, string(proj.ID), id); err != nil {
			return err
		}
		snap, err = jam.ReadTree(ctx, r, string(proj.ID))
		return err
	})
	if err != nil {
		return TreeBookRequest{}, err
	}
	return treeBookRequestOf(snap, q, moves(q)), nil
}

// treeBookRequestOf is q as TreeBookRequest, its changes read over snap
// (an open request; a closed one has none).
func treeBookRequestOf(snap jam.TreeSnap, q books.TreeRequest, moves []string) TreeBookRequest {
	v := TreeBookRequest{ID: q.ID, Unit: q.Unit, Title: q.Title, Changelog: q.Changelog, After: nonNil(q.After), Lifecycle: string(q.State),
		Version: q.Version, Base: q.Base, State: bookCheck(q.Check), Findings: bookFindings(q.Findings), Moves: nonNil(moves),
		Changes: nonNil(snap.Changes(q.ID)), Edits: []tree.Edit{}}
	for _, e := range q.Edits {
		if e.Op == tree.OpAddFile {
			e.Data = ""
		}
		v.Edits = append(v.Edits, e)
	}
	return v
}

// apiTreeBookRequest is GET …/books/requests/{id} on a project on the block model.
func (h *handler) apiTreeBookRequest(w http.ResponseWriter, r *http.Request, proj jam.Project) {
	p, _ := jam.ParticipantFrom(r)
	v, err := h.treeBookRequest(r.Context(), proj, r.PathValue("id"), func(q books.TreeRequest) []string {
		if h.d.BookRequests == nil {
			return nil
		}
		return jam.TreeRequestMoves(proj, jam.PersonWriter(p.UserID, p.Name), q)
	})
	if err != nil {
		h.booksFailed(w, proj.Name, "request", err)
		return
	}
	h.writeJSON(w, r, http.StatusOK, v)
}

// treeMove is POST …/books/requests/{id}/{move} on a project on the block
// model (books-lifecycle.md, "Editing a request"): the same moves as marks,
// made through the tree request methods.
func (h *handler) treeMove(w http.ResponseWriter, r *http.Request, proj jam.Project, writer jam.BookWriter, move, id string, edit BookRequestEdit, approve BookRequestApprove) {
	ctx, br := r.Context(), h.d.BookRequests
	var rq books.TreeRequest
	var err error
	switch move {
	case "edit":
		rq, err = br.TreeEdit(ctx, proj, writer, id, edit.Version,
			jam.TreeEditBody{Ops: treeOps(edit.Ops), Edits: edit.Edits, Pages: edit.Pages})
	case "propose":
		rq, err = br.TreePropose(ctx, proj, writer, id)
	case "approve":
		rq, err = br.TreeApprove(ctx, proj, writer, id, approve.Version)
	case "apply":
		rq, err = br.TreeApply(ctx, proj, writer, id)
	case "remove":
		rq, err = br.TreeRemove(ctx, proj, writer, id)
	}
	h.treeMoved(w, r, proj, rq, err)
}

// treeMoved answers a write on the block model: the request as GET answers
// it, or its refusal.
func (h *handler) treeMoved(w http.ResponseWriter, r *http.Request, proj jam.Project, rq books.TreeRequest, err error) {
	if err != nil {
		h.bookRefused(w, r, err)
		return
	}
	p, _ := jam.ParticipantFrom(r)
	v, err := h.treeBookRequest(r.Context(), proj, rq.ID, func(q books.TreeRequest) []string {
		return jam.TreeRequestMoves(proj, jam.PersonWriter(p.UserID, p.Name), q)
	})
	if err != nil {
		h.booksFailed(w, proj.Name, "request", err)
		return
	}
	h.writeJSON(w, r, http.StatusOK, v)
}

// treeBookFile is GET …/books/{book}/files/{path} on a project on the block
// model: the stored file, or with ?v=<request id> that request's add-file. It
// reads only the book's own files, in one view with its books and requests.
func (h *handler) treeBookFile(w http.ResponseWriter, r *http.Request, proj jam.Project) {
	ctx, project := r.Context(), string(proj.ID)
	folder, p, v := r.PathValue("book"), r.PathValue("path"), r.URL.Query().Get("v")
	var (
		bs    []books.TreeBook
		q     books.TreeRequest
		files []books.File
		noVer bool
	)
	err := h.d.Trees.ViewTree(ctx, project, func(rd books.TreeReader) error {
		var err error
		if bs, err = rd.TreeBooks(ctx, project); err != nil {
			return err
		}
		if !slices.ContainsFunc(bs, func(b books.TreeBook) bool { return b.Folder == folder }) {
			return nil
		}
		if v != "" {
			q, err = rd.TreeRequest(ctx, project, v)
			switch {
			case errors.Is(err, books.ErrNotFound):
				noVer = true
				return nil
			case err != nil:
				return err
			}
			noVer = !q.State.Open() // only open requests are versions
			if noVer {
				return nil
			}
		}
		files, err = rd.TreeFiles(ctx, project, folder)
		return err
	})
	if err != nil {
		h.booksFailed(w, proj.Name, "file", err)
		return
	}
	if !slices.ContainsFunc(bs, func(b books.TreeBook) bool { return b.Folder == folder }) {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such book")
		return
	}
	if noVer {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such version")
		return
	}
	var data []byte
	found := false
	for _, e := range q.Edits {
		if e.Op != tree.OpAddFile || e.Path != folder+"/"+p {
			continue
		}
		if b, err := base64.StdEncoding.DecodeString(e.Data); err == nil {
			data, found = b, true
		}
	}
	if !found {
		i := slices.IndexFunc(files, func(f books.File) bool { return f.Path == p })
		if i < 0 {
			writeAPIError(w, http.StatusNotFound, "not_found", "no such file")
			return
		}
		data = files[i].Data
	}
	h.serveBookFile(w, r, p, data)
}

// serveBookFile serves a book's file as an attachment is served
// (attachments.md#safety).
func (h *handler) serveBookFile(w http.ResponseWriter, r *http.Request, p string, data []byte) {
	ct := fileType(p)
	hd := w.Header()
	jam.SafeFileHeaders(hd, ct, path.Base(p))
	hd.Set("Cache-Control", "private, no-cache")
	hd.Set("ETag", `"`+books.Hash(data)+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

// fileType is the content type a book's file is served as.
func fileType(p string) string {
	ext := strings.ToLower(path.Ext(p))
	if ct, ok := rasterTypes[ext]; ok {
		return ct
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

// apiBookAlias is GET …/books/{book}/aliases/{path}: TreeBookAlias, the page
// that had path (with or without ".md") in the book, which the Books view
// replaces an old path route with; 404 when no page had it, or the page is
// gone.
func (h *handler) apiBookAlias(w http.ResponseWriter, r *http.Request) {
	proj, ok := h.booksProject(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	model, ok := h.booksModel(w, ctx, proj)
	if !ok {
		return
	}
	if model != books.ModelTree {
		notTreeRead(w, model, "page")
		return
	}
	folder := r.PathValue("book")
	path := strings.TrimSuffix(strings.Trim(r.PathValue("path"), "/"), ".md")
	id, err := h.d.Trees.PageAlias(ctx, string(proj.ID), folder, path)
	if err != nil {
		h.booksFailed(w, proj.Name, "page", err)
		return
	}
	pg, err := h.d.Trees.TreePage(ctx, string(proj.ID), id)
	if err != nil {
		h.booksFailed(w, proj.Name, "page", err)
		return
	}
	h.writeJSON(w, r, http.StatusOK, TreeBookAlias{Page: pg.ID, Route: jam.BookPageRoute(proj.Name, pg.Book, pg.ID, pg.Title)})
}
