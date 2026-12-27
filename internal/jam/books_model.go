package jam

// books_model.go: which model a project's books are on (marks or the block
// model), and the request reads and moves that follow it. Only the block
// model has requests: a project still on marks is read-only until it
// converts, and has no request or spec.

import (
	"context"
	"errors"
	"net/http"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// treeIDBatch is how many node ids newTreeIDs takes from the project's counter at a time.
const treeIDBatch = 64

// ModelNone is BooksModel's answer for a project with no books in Jam: no book set, or no tree store.
const ModelNone = "none"

// BooksModel is project's books model: books.ModelTree, books.ModelMarks (a project that hasn't converted), or
// ModelNone when trees is nil or the project has no book set.
func BooksModel(ctx context.Context, trees books.TreeReader, project string) (string, error) {
	if trees == nil {
		return ModelNone, nil
	}
	m, err := trees.Model(ctx, project)
	if errors.Is(err, books.ErrNotFound) {
		return ModelNone, nil
	}
	if err != nil {
		return "", err
	}
	return m, nil
}

// errNotTree is the 409 for a route or field that needs a project on the block model.
var errNotTree = refuseRequest(http.StatusConflict, "%s", errNotTreeText)

// NoBooksText is the refusal for a write to a project with no books in Jam (ModelNone).
const NoBooksText = "this project has no books in Jam yet: an operator starts them with jam books put-book"

// errNoBooks is the 409 for a request write to project p, which has no books in Jam.
func errNoBooks(p Project) error {
	return refuseRequest(http.StatusConflict, "project %s has no books in Jam yet: an operator starts them with jam books put-book", p.Name)
}

// errModelWrite is the refusal for a write to p's requests when its model isn't the block model: errNoBooks for a
// project with no books, else errNotTree.
func errModelWrite(p Project, model string) error {
	if model == ModelNone {
		return errNoBooks(p)
	}
	return errNotTree
}

// ModelRequests reads and moves a project's requests from the block model's store. A project not on it has none
// (books.ErrNotFound).
type ModelRequests struct {
	Trees books.TreeStore
}

func (m ModelRequests) onTree(ctx context.Context, project string) (bool, error) {
	model, err := BooksModel(ctx, m.Trees, project)
	return model == books.ModelTree, err
}

// Request implements RequestReader.
func (m ModelRequests) Request(ctx context.Context, project, id string) (books.Request, error) {
	if t, err := m.onTree(ctx, project); err != nil {
		return books.Request{}, err
	} else if !t {
		return books.Request{}, books.ErrNotFound
	}
	tr, err := m.Trees.TreeRequest(ctx, project, id)
	if err != nil {
		return books.Request{}, err
	}
	return TreeRequestAsRequest(tr), nil
}

// Spec implements RequestReader.
func (m ModelRequests) Spec(ctx context.Context, project, unit string) (books.Request, error) {
	if t, err := m.onTree(ctx, project); err != nil {
		return books.Request{}, err
	} else if !t {
		return books.Request{}, books.ErrNotFound
	}
	tr, err := m.Trees.TreeSpec(ctx, project, unit)
	if err != nil {
		return books.Request{}, err
	}
	return TreeRequestAsRequest(tr), nil
}

// SetRequestState implements RequestMover.
func (m ModelRequests) SetRequestState(ctx context.Context, project, id string, s books.State) (books.Request, error) {
	if t, err := m.onTree(ctx, project); err != nil {
		return books.Request{}, err
	} else if !t {
		return books.Request{}, books.ErrNotFound
	}
	tr, err := m.Trees.SetTreeRequestState(ctx, project, id, s)
	if err != nil {
		return books.Request{}, err
	}
	return TreeRequestAsRequest(tr), nil
}

// TreeRequestAsRequest is tr as the marks-shaped readers take it: ID, Unit, State, Version, Author, Check, Findings, and a Config that
// anchors.WriteMarkRequest makes from tr's Title, Changelog and After, so readers that parse Config (userui's requestEntry, the work
// page's and status card's spec title) see tr's title; Files empty.
func TreeRequestAsRequest(tr books.TreeRequest) books.Request {
	r := books.Request{ID: tr.ID, Unit: tr.Unit, State: tr.State, Version: tr.Version, Author: tr.Author, Check: tr.Check, Findings: tr.Findings}
	cfg, err := anchors.WriteMarkRequest(&anchors.MarkRequest{ID: tr.ID, Title: tr.Title, Changelog: tr.Changelog, Standing: tr.Standing, After: tr.After})
	if err == nil {
		r.Config = []byte(cfg)
	}
	return r
}

// treeIDs allocates node ids from project's counter in batches of treeIDBatch; call it under the project's books lock.
type treeIDs struct {
	ctx     context.Context
	store   books.TreeStore
	project string
	next    []string
	err     error
}

func newTreeIDs(ctx context.Context, s books.TreeStore, project string) *treeIDs {
	return &treeIDs{ctx: ctx, store: s, project: project}
}

var _ tree.IDs = (*treeIDs)(nil)

// Next is the next id, "" once an error is set.
func (t *treeIDs) Next() string {
	if t.err != nil {
		return ""
	}
	if len(t.next) == 0 {
		ids, err := t.store.NextIDs(t.ctx, t.project, treeIDBatch)
		if err != nil {
			t.err = err
			return ""
		}
		t.next = ids
	}
	id := t.next[0]
	t.next = t.next[1:]
	return id
}

// Err is the store's error, if an id wasn't allocated.
func (t *treeIDs) Err() error { return t.err }

// model is p's books model, a store error as storeFailed.
func (s *BookRequests) model(ctx context.Context, p Project) (string, error) {
	m, err := BooksModel(ctx, s.Trees, string(p.ID))
	if err != nil {
		return "", s.storeFailed(err, p.Name, "books")
	}
	return m, nil
}

// specs reads and moves requests from the store p's model names.
func (s *BookRequests) specs() ModelRequests { return ModelRequests{Trees: s.Trees} }
