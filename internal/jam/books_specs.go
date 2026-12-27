package jam

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/ident"
)

// The spec tools' moves (metafore/books/architecture/usage/jam/specs.md,
// "The spec tools"): each names a work item, by its tracker key or its wrk_
// id, and makes the move of the request that is the item's spec.

// itemUnit is project p's unit that item names, a 404 when it names none.
func (s *BookRequests) itemUnit(p Project, item string) (UnitState, error) {
	u, ok := s.unit(p, item)
	if !ok {
		return UnitState{}, refuseRequest(http.StatusNotFound, "item %q isn't one of project %s's", item, p.Name)
	}
	return u, nil
}

// spec is u's spec (UnitSpec); ok is false when u has none.
func (s *BookRequests) spec(ctx context.Context, p Project, u UnitState) (books.Request, bool, error) {
	rq, ok, err := UnitSpec(ctx, s.Books, u)
	if err != nil {
		return books.Request{}, false, s.storeFailed(err, p.Name, "spec of "+u.Key())
	}
	return rq, ok, nil
}

// Spec is item's spec: spec_read. It is a 404 when item names no unit of
// p's, or the unit has no spec.
func (s *BookRequests) Spec(ctx context.Context, p Project, item string) (books.Request, error) {
	u, err := s.itemUnit(p, item)
	if err != nil {
		return books.Request{}, err
	}
	rq, ok, err := s.spec(ctx, p, u)
	if err != nil {
		return books.Request{}, err
	}
	if !ok {
		return books.Request{}, refuseRequest(http.StatusNotFound, "item %s has no spec: its first spec_edit makes one", u.Key())
	}
	return rq, nil
}

// SpecID is the id of the request that is item's spec, for a reading tool
// that takes items: a unit of p's, by its tracker key or wrk_ id, with a
// spec. ok is false when item names no such unit.
func (s *BookRequests) SpecID(ctx context.Context, p Project, item string) (string, bool, error) {
	u, ok := s.unit(p, item)
	if !ok {
		return "", false, nil
	}
	rq, ok, err := UnitSpec(ctx, s.Books, u)
	return rq.ID, ok, err
}

// specUnit is the unit request id is the spec of: the one it is on, or,
// for a request Jam hasn't placed on a unit, the one whose key is its id.
func (s *BookRequests) specUnit(ctx context.Context, p Project, id string) (UnitState, bool) {
	if rq, err := s.Books.Request(ctx, string(p.ID), id); err == nil && rq.Unit != "" && s.Units != nil {
		return s.Units.Unit(ident.ID(rq.Unit))
	}
	return s.unit(p, id)
}

// SpecEdit applies ops to item's spec, written against version: spec_edit.
// On an item with no spec, the first edit makes a draft one, written against
// version 0, titled by a fields op's title, or else the item's title, with a
// fields op's changelog, or else its title; the ops are tried before the
// draft is made, so a refused edit makes none.
func (s *BookRequests) SpecEdit(ctx context.Context, p Project, w BookWriter, item string, version int, ops []anchors.Op) (books.Request, error) {
	if err := mayWrite(p, w); err != nil {
		return books.Request{}, err
	}
	if len(ops) == 0 {
		return books.Request{}, refuseRequest(http.StatusBadRequest, "an edit needs ops")
	}
	u, err := s.itemUnit(p, item)
	if err != nil {
		return books.Request{}, err
	}
	var id, move string
	err = s.locked(ctx, p, func() error {
		rq, ok, err := s.spec(ctx, p, u)
		if err != nil {
			return err
		}
		if ok {
			id = rq.ID
			move, err = s.edit(ctx, p, id, version, ops)
			return err
		}
		if version != 0 {
			return &BookRequestError{Status: http.StatusConflict,
				Msg: fmt.Sprintf("item %s has no spec: its first edit is written against version 0", u.Key())}
		}
		id = RequestID(u)
		if err := s.createSpec(ctx, p, w, u, id, ops); err != nil {
			return err
		}
		move, err = s.edit(ctx, p, id, 1, ops)
		if err == nil {
			move = fmt.Sprintf("made spec %s of %s, as a draft", id, u.Key())
		}
		return err
	})
	if err != nil {
		return books.Request{}, err
	}
	return s.changed(ctx, p, w, id, move)
}

// createSpec makes request id, a draft, as u's spec, under the project's
// lock, once ops apply to it.
func (s *BookRequests) createSpec(ctx context.Context, p Project, w BookWriter, u UnitState, id string, ops []anchors.Op) error {
	title, changelog := strings.TrimSpace(u.Title), ""
	for _, op := range ops {
		if op.Op != "fields" {
			continue
		}
		if op.Title != nil {
			title = strings.TrimSpace(*op.Title)
		}
		if op.Changelog != nil {
			changelog = strings.TrimSpace(*op.Changelog)
		}
	}
	if changelog == "" {
		changelog = title
	}
	if title == "" {
		return refuseRequest(http.StatusBadRequest, "item %s has no title: the first edit of its spec needs a fields op with a title and a changelog", u.Key())
	}
	draft := &anchors.MarkRequest{ID: id, Title: title, Changelog: changelog, Files: map[string]string{}}
	config, err := anchors.WriteMarkRequest(draft)
	if err != nil {
		return refuseRequest(http.StatusUnprocessableEntity, "%v", err)
	}
	tree, _, err := s.tree(ctx, string(p.ID))
	if err != nil {
		return s.storeFailed(err, p.Name, "books")
	}
	if tree.Requests[id] != nil || tree.Broken[id] {
		return refuseRequest(http.StatusConflict, "request %s is another unit's spec", id)
	}
	tree.Requests[id] = draft
	if _, err := anchors.ApplyOps(tree, id, ops); err != nil {
		return editRefused(err)
	}
	_, err = s.Books.CreateRequest(ctx, string(p.ID), books.Request{ID: id, Unit: string(u.ID), Config: []byte(config), Author: w.Name})
	switch {
	case errors.Is(err, books.ErrExists):
		return refuseRequest(http.StatusConflict, "item %s can't have a spec: request %s was another's", u.Key(), id)
	case errors.Is(err, books.ErrNotFound):
		return refuseRequest(http.StatusConflict, "project %s has no books in Jam yet: an operator starts them with jam books put-book", p.Name)
	case err != nil:
		return s.storeFailed(err, p.Name, "request "+id)
	}
	return nil
}

// SpecPropose moves item's draft spec to proposed: spec_propose.
func (s *BookRequests) SpecPropose(ctx context.Context, p Project, w BookWriter, item string) (books.Request, error) {
	rq, err := s.Spec(ctx, p, item)
	if err != nil {
		return books.Request{}, err
	}
	return s.Propose(ctx, p, w, rq.ID)
}

// SpecRemove removes item's spec: spec_remove.
func (s *BookRequests) SpecRemove(ctx context.Context, p Project, w BookWriter, item string) (books.Request, error) {
	rq, err := s.Spec(ctx, p, item)
	if err != nil {
		return books.Request{}, err
	}
	return s.Remove(ctx, p, w, rq.ID)
}
