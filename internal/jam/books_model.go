package jam

// books_model.go: which model a project's books are on (marks or the block
// model), and the request reads and moves that follow it.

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

// BooksModel is project's books model: books.ModelMarks when trees is nil or the project has no book set.
func BooksModel(ctx context.Context, trees books.TreeReader, project string) (string, error) {
	if trees == nil {
		return books.ModelMarks, nil
	}
	m, err := trees.Model(ctx, project)
	if errors.Is(err, books.ErrNotFound) {
		return books.ModelMarks, nil
	}
	if err != nil {
		return "", err
	}
	return m, nil
}

// errNotTree is the 409 for a route or field that needs a project on the block model.
var errNotTree = refuseRequest(http.StatusConflict, "%s", errNotTreeText)

// onTree is the 409 for a marks-only route on a project on the block model.
func onTree(use string) *BookRequestError {
	return refuseRequest(http.StatusConflict, "this project's books are on the block model: %s", use)
}

// ModelRequests reads and moves a project's requests from the store its model names.
type ModelRequests struct {
	Marks RequestMover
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
	} else if t {
		tr, err := m.Trees.TreeRequest(ctx, project, id)
		if err != nil {
			return books.Request{}, err
		}
		return TreeRequestAsRequest(tr), nil
	}
	return m.Marks.Request(ctx, project, id)
}

// Spec implements RequestReader.
func (m ModelRequests) Spec(ctx context.Context, project, unit string) (books.Request, error) {
	if t, err := m.onTree(ctx, project); err != nil {
		return books.Request{}, err
	} else if t {
		tr, err := m.Trees.TreeSpec(ctx, project, unit)
		if err != nil {
			return books.Request{}, err
		}
		return TreeRequestAsRequest(tr), nil
	}
	return m.Marks.Spec(ctx, project, unit)
}

// SetRequestState implements RequestMover.
func (m ModelRequests) SetRequestState(ctx context.Context, project, id string, s books.State) (books.Request, error) {
	if t, err := m.onTree(ctx, project); err != nil {
		return books.Request{}, err
	} else if t {
		tr, err := m.Trees.SetTreeRequestState(ctx, project, id, s)
		if err != nil {
			return books.Request{}, err
		}
		return TreeRequestAsRequest(tr), nil
	}
	return m.Marks.SetRequestState(ctx, project, id, s)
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
func (s *BookRequests) specs() ModelRequests { return ModelRequests{Marks: s.Books, Trees: s.Trees} }
