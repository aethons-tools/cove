package jam

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
)

// The editing tools' routes
// (metafore/books/architecture/usage/jam/books-lifecycle.md, "Editing a
// request"): a session of a books.writers role writes its project's
// requests. Each answers the request as request_read does, or a refusal.
//
//	POST /squawks/books/requests                  request_create {unit, title, changelog}
//	POST /squawks/books/requests/{id}/edit        request_edit {version, ops}
//	POST /squawks/books/requests/{id}/propose     request_propose
//	POST /squawks/books/requests/{id}/remove      request_remove
//
// The spec tools' routes (metafore/books/architecture/usage/jam/specs.md,
// "The spec tools") name a work item, by its tracker key or wrk_ id, and
// answer its spec as request_read does:
//
//	GET  /squawks/books/specs/{item}              spec_read
//	POST /squawks/books/specs/{item}/edit         spec_edit {version, ops}
//	POST /squawks/books/specs/{item}/propose      spec_propose
//	POST /squawks/books/specs/{item}/remove       spec_remove

// MaxBookEditBytes caps an edit's body: its ops, an add-file's bytes in
// base64 among them (anchors.MaxFileSize each).
const MaxBookEditBytes = 32 << 20

// BookRequestWrites serves the editing tools' routes through Requests.
type BookRequestWrites struct {
	Requests *BookRequests
}

// BookRequestCreate is request_create's body.
type BookRequestCreate struct {
	Unit      string `json:"unit"`
	Title     string `json:"title"`
	Changelog string `json:"changelog"`
}

// BookRequestEdit is request_edit's body.
type BookRequestEdit struct {
	Version int          `json:"version"`
	Ops     []anchors.Op `json:"ops"`
}

// BookRequestRefusal is a refused change's answer: why, and, for a 409 on
// the version, the request's version now, or, for a refusal because of
// Check, the request's findings.
type BookRequestRefusal struct {
	Error    string          `json:"error"`
	Version  int             `json:"version,omitempty"`
	Findings []books.Finding `json:"findings,omitempty"`
}

// Serve serves /squawks/books{rest} for inst's session in project p, and
// reports whether rest is one of the editing tools' routes; the caller
// routes any other on.
func (b *BookRequestWrites) Serve(w http.ResponseWriter, r *http.Request, inst Instance, p Project, rest string) bool {
	if tail, ok := strings.CutPrefix(rest, "/specs/"); ok {
		return b.serveSpec(w, r, inst, p, tail)
	}
	tail, ok := strings.CutPrefix(rest, "/requests")
	if !ok {
		return false
	}
	var id, verb string
	if tail != "" {
		var cut bool
		id, verb, cut = strings.Cut(strings.TrimPrefix(tail, "/"), "/")
		if !strings.HasPrefix(tail, "/") || !cut || !slices.Contains([]string{"edit", "propose", "remove"}, verb) {
			return false
		}
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return true
	}
	if b == nil || b.Requests == nil {
		http.Error(w, "books aren't kept on this jam", http.StatusServiceUnavailable)
		return true
	}
	ctx, writer := r.Context(), SessionWriter(inst)
	var rq books.Request
	var err error
	switch verb {
	case "":
		var in BookRequestCreate
		if !decodeBookBody(w, r, &in) {
			return true
		}
		rq, err = b.Requests.Create(ctx, p, writer, in.Unit, in.Title, in.Changelog)
	case "edit":
		var in BookRequestEdit
		if !decodeBookBody(w, r, &in) {
			return true
		}
		rq, err = b.Requests.Edit(ctx, p, writer, id, in.Version, in.Ops)
	case "propose":
		rq, err = b.Requests.Propose(ctx, p, writer, id)
	case "remove":
		rq, err = b.Requests.Remove(ctx, p, writer, id)
	}
	if err != nil {
		WriteBookRequestError(w, err)
		return true
	}
	writeJSON(w, http.StatusOK, BookRequestReadOf(rq))
	return true
}

// serveSpec serves /squawks/books/specs/{tail} for inst's session in
// project p, and reports whether tail is one of the spec tools' routes.
func (b *BookRequestWrites) serveSpec(w http.ResponseWriter, r *http.Request, inst Instance, p Project, tail string) bool {
	item, verb, _ := strings.Cut(tail, "/")
	if item == "" || !slices.Contains([]string{"", "edit", "propose", "remove"}, verb) {
		return false
	}
	method := http.MethodPost
	if verb == "" {
		method = http.MethodGet
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return true
	}
	if b == nil || b.Requests == nil {
		http.Error(w, "books aren't kept on this jam", http.StatusServiceUnavailable)
		return true
	}
	ctx, writer := r.Context(), SessionWriter(inst)
	var rq books.Request
	var err error
	switch verb {
	case "":
		var model string
		if model, err = b.Requests.model(ctx, p); err == nil && model == books.ModelTree {
			var out TreeRequestRead
			if out, err = b.Requests.TreeSpecRead(ctx, p, item); err == nil {
				writeJSON(w, http.StatusOK, out)
				return true
			}
		} else if err == nil {
			rq, err = b.Requests.Spec(ctx, p, item)
		}
	case "edit":
		var in BookRequestEdit
		if !decodeBookBody(w, r, &in) {
			return true
		}
		rq, err = b.Requests.SpecEdit(ctx, p, writer, item, in.Version, in.Ops)
	case "propose":
		rq, err = b.Requests.SpecPropose(ctx, p, writer, item)
	case "remove":
		rq, err = b.Requests.SpecRemove(ctx, p, writer, item)
	}
	if err != nil {
		WriteBookRequestError(w, err)
		return true
	}
	writeJSON(w, http.StatusOK, BookRequestReadOf(rq))
	return true
}

// decodeBookBody decodes a write's JSON body into v, or answers 400 (413
// over MaxBookEditBytes) and reports false.
func decodeBookBody(w http.ResponseWriter, r *http.Request, v any) bool {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBookEditBytes)).Decode(v)
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		writeJSON(w, http.StatusRequestEntityTooLarge, BookRequestRefusal{Error: "the edit is over 32 MiB"})
		return false
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, BookRequestRefusal{Error: "invalid body: " + err.Error()})
		return false
	}
	return true
}

// WriteBookRequestError answers a BookRequests error as a
// BookRequestRefusal with its status (500 for any other error).
func WriteBookRequestError(w http.ResponseWriter, err error) {
	be, ok := errors.AsType[*BookRequestError](err)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, BookRequestRefusal{Error: "the books store failed"})
		return
	}
	writeJSON(w, be.Status, BookRequestRefusal{Error: be.Msg, Version: be.Version, Findings: be.Findings})
}

// BookRequestReadOf is rq as request_read answers it.
func BookRequestReadOf(rq books.Request) BookRequestRead {
	out := BookRequestRead{ID: rq.ID, RequestYML: string(rq.Config), Files: []string{}, Lifecycle: rq.State, Version: rq.Version,
		State: rq.Check, Findings: rq.Findings}
	if out.Findings == nil {
		out.Findings = []books.Finding{}
	}
	for _, f := range rq.Files {
		out.Files = append(out.Files, f.Path)
	}
	slices.Sort(out.Files)
	return out
}
