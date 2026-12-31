package jam

// books_tree_requests.go: the tree lifecycle on BookRequests: create, edit,
// propose and remove a request on a project on the block model, and the
// spec forms of each (books-lifecycle.md, "Editing a request"; specs.md,
// "The spec tools"). An edit recomputes the request's whole edit list
// against the as-is pages now and its open after-chain, and refuses to drop
// an edit that no longer applies without being told to (decision 3).

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/ident"
)

// TreeEditBody is a tree edit: ops (conveniences), edits (direct, by node id), and pages (whole goal pages, the app's).
type TreeEditBody struct {
	Ops   []TreeOp    `json:"ops,omitempty"`
	Edits []tree.Edit `json:"edits,omitempty"`
	Pages []tree.Page `json:"pages,omitempty"`
}

// treeEdited is what an edit made of a request: its fields and edit list.
type treeEdited struct {
	Title, Changelog string
	After            []string
	Edits            []tree.Edit
}

// treeRead is rq as request_read answers it, over a fresh snapshot.
func (s *BookRequests) treeRead(ctx context.Context, p Project, rq books.TreeRequest) TreeRequestRead {
	var snap TreeSnap
	err := s.Trees.ViewTree(ctx, string(p.ID), func(r books.TreeReader) (err error) {
		snap, err = ReadTree(ctx, r, string(p.ID))
		return err
	})
	if err != nil {
		s.log().Error("books requests: reading the trees failed", "project", p.Name, "request", rq.ID, "error", err.Error())
		snap = TreeSnap{}
	}
	return TreeRequestReadOf(snap, rq)
}

// treeRequest reads request id, a 404 when the project has none.
func (s *BookRequests) treeRequest(ctx context.Context, p Project, id string) (books.TreeRequest, error) {
	rq, err := s.Trees.TreeRequest(ctx, string(p.ID), id)
	if err != nil {
		return books.TreeRequest{}, s.storeFailed(err, p.Name, "request "+id)
	}
	return rq, nil
}

// readTreeSnap is one read of p's trees.
func (s *BookRequests) readTreeSnap(ctx context.Context, p Project) (TreeSnap, error) {
	var snap TreeSnap
	err := s.Trees.ViewTree(ctx, string(p.ID), func(r books.TreeReader) (err error) {
		snap, err = ReadTree(ctx, r, string(p.ID))
		return err
	})
	if err != nil {
		return TreeSnap{}, s.storeFailed(err, p.Name, "books")
	}
	return snap, nil
}

// changedTree is changed for a tree request.
func (s *BookRequests) changedTree(ctx context.Context, p Project, w BookWriter, id, move string) (books.TreeRequest, error) {
	if move != "" {
		s.post(p, id, w.ID, w.Name+" "+move+".")
	}
	return s.treeRequest(ctx, p, id)
}

// TreeCreate makes a new request in draft on parent unit unit, with the
// unit's key as its id: request_create on the block model.
func (s *BookRequests) TreeCreate(ctx context.Context, p Project, w BookWriter, unit, title, changelog string) (books.TreeRequest, error) {
	if err := mayWrite(p, w); err != nil {
		return books.TreeRequest{}, err
	}
	title, changelog = strings.TrimSpace(title), strings.TrimSpace(changelog)
	if title == "" || changelog == "" {
		return books.TreeRequest{}, refuseRequest(http.StatusBadRequest, "a request needs a title and a changelog")
	}
	u, ok := s.unit(p, strings.TrimSpace(unit))
	if !ok {
		return books.TreeRequest{}, refuseRequest(http.StatusNotFound, "unit %q isn't one of project %s's", unit, p.Name)
	}
	id := RequestID(u)
	err := s.locked(ctx, p, func() error {
		rev, err := s.Trees.AsIsRevision(ctx, string(p.ID))
		if err != nil {
			return s.storeFailed(err, p.Name, "books")
		}
		_, err = s.Trees.CreateTreeRequest(ctx, string(p.ID), books.TreeRequest{ID: id, Unit: string(u.ID), Title: title, Changelog: changelog, Base: rev, Author: w.Name})
		switch {
		case errors.Is(err, books.ErrExists):
			return refuseRequest(http.StatusConflict, "unit %s has a request, %s", unit, id)
		case err != nil:
			return s.storeFailed(err, p.Name, "request "+id)
		}
		return nil
	})
	if err != nil {
		return books.TreeRequest{}, err
	}
	return s.changedTree(ctx, p, w, id, fmt.Sprintf("created request %s, %q, as a draft", id, title))
}

// TreeEdit applies body to request id, written against version: all of it,
// or none (request_edit on the block model, and the app's Save). An edit to
// an approved request returns it to proposed; a building request takes only
// drop ops.
func (s *BookRequests) TreeEdit(ctx context.Context, p Project, w BookWriter, id string, version int, body TreeEditBody) (books.TreeRequest, error) {
	if err := mayWrite(p, w); err != nil {
		return books.TreeRequest{}, err
	}
	move := ""
	err := s.locked(ctx, p, func() error {
		var err error
		move, err = s.treeEdit(ctx, p, id, version, body)
		return err
	})
	if err != nil {
		return books.TreeRequest{}, err
	}
	return s.editedTree(ctx, p, w, id, move)
}

// editedTree is changedTree after an edit: an edit that settles a building
// request whose unit is done lands it at once (decision 4).
func (s *BookRequests) editedTree(ctx context.Context, p Project, w BookWriter, id, move string) (books.TreeRequest, error) {
	rq, err := s.changedTree(ctx, p, w, id, move)
	if err != nil || rq.State != books.Building {
		return rq, err
	}
	s.landDoneUnit(ctx, p, rq)
	return s.treeRequest(ctx, p, id)
}

// treeEdit is TreeEdit's change, under the project's lock: it answers the
// move to say in the request's conversation ("" for none).
func (s *BookRequests) treeEdit(ctx context.Context, p Project, id string, version int, body TreeEditBody) (string, error) {
	project := string(p.ID)
	for range maxEditTries {
		snap, err := s.readTreeSnap(ctx, p)
		if err != nil {
			return "", err
		}
		rq, ok := snap.Requests[id]
		if !ok {
			if rq, err = s.treeRequest(ctx, p, id); err != nil {
				return "", err
			}
			return "", refuseRequest(http.StatusConflict, "request %s is %s: it takes no edit", id, rq.State)
		}
		if rq.Version != version {
			return "", &BookRequestError{Status: http.StatusConflict, Version: rq.Version,
				Msg: fmt.Sprintf("request %s is at version %d, not %d: read it again and redo the edit", id, rq.Version, version)}
		}
		ids := newTreeIDs(ctx, s.Trees, project)
		ed, err := s.treeEditWork(snap, rq, body, ids)
		if err == nil {
			err = ids.Err()
		}
		if err != nil {
			return "", s.treeRefused(err, p)
		}
		state := rq.State
		if state == books.Approved {
			state = books.Proposed
		}
		_, err = s.Trees.UpdateTreeRequest(ctx, project, id, version, func(e *books.TreeRequest) error {
			e.Title, e.Changelog, e.After, e.Edits, e.Base, e.State = ed.Title, ed.Changelog, ed.After, ed.Edits, snap.Revision, state
			return nil
		})
		switch {
		case errors.Is(err, books.ErrVersion):
			continue
		case err != nil:
			return "", s.storeFailed(err, p.Name, "request "+id)
		}
		if err := s.rebaseAfterEdit(ctx, p, snap, id); err != nil {
			// The edit is stored: check the books again before refusing,
			// as locked won't, so its stored Check isn't left out of date.
			s.recheck(ctx, p)
			return "", err
		}
		if state != rq.State {
			return fmt.Sprintf("edited request %s, so it's %s again: an approver approves it again", id, state), nil
		}
		return "", nil
	}
	return "", refuseRequest(http.StatusConflict, "the books kept changing while request %s's edit ran: try it again", id)
}

// treeRefused is err from an edit's work as a refusal: a *BookRequestError as it is, any other a store failure.
func (s *BookRequests) treeRefused(err error, p Project) error {
	return s.storeFailed(err, p.Name, "books")
}

// rebaseAfterEdit rebases the open requests written after request edited
// onto its new edits (decision 6), reading the books as they are now.
func (s *BookRequests) rebaseAfterEdit(ctx context.Context, p Project, old TreeSnap, edited string) error {
	now, err := s.readTreeSnap(ctx, p)
	if err != nil {
		return err
	}
	if err := s.rebaseAfter(ctx, string(p.ID), old, now, edited); err != nil {
		return s.storeFailed(err, p.Name, "books")
	}
	return nil
}

// rebaseAfter rebases each open request in now that has edited in its
// after-chain from old's base to now's, and stores the result with now's
// revision as its base (decision 6). The requests go in order, each rebased
// request replacing its old edits before the next is rebased, so a later
// request reads its after-chain already rebased; old is never changed.
func (s *BookRequests) rebaseAfter(ctx context.Context, project string, old, now TreeSnap, edited string) error {
	next := now
	next.Requests = maps.Clone(now.Requests)
	for _, id := range now.AllOpen() {
		if !slices.Contains(now.chain(id), edited) {
			continue
		}
		q := next.Requests[id]
		nodes, nav := splitNav(q.Edits)
		var files []tree.Edit
		nodes = slices.DeleteFunc(slices.Clone(nodes), func(e tree.Edit) bool {
			if e.Op == tree.OpAddFile {
				files = append(files, e)
				return true
			}
			return false
		})
		oldBase, _ := old.Base(id)
		newBase, _ := next.Base(id)
		rebased, _ := tree.Rebase(nodes, oldBase, newBase)
		edits := slices.Concat(rebased, files, nav)
		if _, err := s.Trees.UpdateTreeRequest(ctx, project, id, q.Version, func(e *books.TreeRequest) error {
			e.Edits, e.Base = edits, now.Revision
			return nil
		}); err != nil {
			return err
		}
		q.Edits, q.Base = edits, now.Revision
		next.Requests[id] = q
	}
	return nil
}

// treeEditWork is the edit of rq by body over snap, which holds rq: the
// request's new fields and edit list, or a refusal (a *BookRequestError).
func (s *BookRequests) treeEditWork(snap TreeSnap, rq books.TreeRequest, body TreeEditBody, ids tree.IDs) (treeEdited, error) {
	id := rq.ID
	if rq.State == books.Building {
		if len(body.Edits) > 0 || len(body.Pages) > 0 || slices.ContainsFunc(body.Ops, func(o TreeOp) bool { return o.Op != "drop" }) {
			return treeEdited{}, refuseRequest(http.StatusConflict, "request %s is building: it takes only drop", id)
		}
	}
	if len(body.Ops) == 0 && len(body.Edits) == 0 && len(body.Pages) == 0 {
		return treeEdited{}, refuseRequest(http.StatusBadRequest, "an edit needs ops, edits or pages")
	}

	// A new after changes what the request is written against.
	after := rq.After
	for _, op := range body.Ops {
		if op.Op == "fields" && op.After != nil {
			after = slices.Clone(*op.After)
		}
	}
	snap.Requests = maps.Clone(snap.Requests)
	cur := rq
	cur.After = after
	snap.Requests[id] = cur

	base, _ := snap.Base(id)
	nodes, nav := splitNav(rq.Edits)
	var files []tree.Edit
	nodes = slices.DeleteFunc(slices.Clone(nodes), func(e tree.Edit) bool {
		if e.Op == tree.OpAddFile {
			files = append(files, e)
			return true
		}
		return false
	})
	w := &treeWork{Base: base, Edits: nodes, Files: files, Nav: nav, Title: rq.Title, Changelog: rq.Changelog, After: after, Settled: map[string]bool{}}

	// Drops come first: what they take out is what the rest is checked against.
	var rest []TreeOp
	for i, op := range body.Ops {
		if op.Op != "drop" {
			rest = append(rest, op)
			continue
		}
		if err := treeDropOp(w, op); err != nil {
			return treeEdited{}, opRefusal("op", i+1, op.Op, err)
		}
	}
	var problems []tree.Problem
	w.Goal, problems = tree.Apply(w.Base, w.Edits)

	if err := applyPagesBody(w, body.Pages, ids); err != nil {
		return treeEdited{}, err
	}
	if err := applyTreeOps(snap, w, rest, ids); err != nil {
		return treeEdited{}, err
	}
	if err := applyDirectEdits(snap, w, body.Edits, ids); err != nil {
		return treeEdited{}, err
	}

	// A building request takes only drops, so this refuses one that leaves
	// a stale edit unsettled rather than losing it (decisions 3 and 4).
	if err := s.staleRefusal(snap, w, id, problems); err != nil {
		return treeEdited{}, err
	}
	edits := slices.Concat(tree.Diff(w.Base, w.Goal), w.Files, w.Nav)
	return treeEdited{Title: w.Title, Changelog: w.Changelog, After: w.After, Edits: edits}, nil
}

// staleRefusal is the 409 for an edit that would lose the request's stale
// edits: problems that no page resent in the call settles, and nav edits
// whose base nav has changed (decision 3).
func (s *BookRequests) staleRefusal(snap TreeSnap, w *treeWork, id string, problems []tree.Problem) error {
	var parts []string
	var findings []books.Finding
	for _, pr := range problems {
		if w.Settled[pr.Page] {
			continue
		}
		where := pr.Page
		if p := w.Base[pr.Page]; p != nil {
			where = PageName(p)
		}
		part := where
		if pr.Node != "" {
			part += ": node " + pr.Node
		}
		parts = append(parts, part)
		findings = append(findings, books.Finding{Level: pr.Level, Code: pr.Code, Request: id, Page: pr.Page, Node: pr.Node, Book: pr.Book, Message: pr.Message})
	}
	for _, e := range w.Nav {
		if e.Base != books.NavHash(snap.BaseNav(id, e.Book)) {
			parts = append(parts, "the nav of "+e.Book)
			findings = append(findings, books.Finding{Level: "decision", Code: "stale", Request: id, Book: e.Book,
				Message: "the nav of " + snap.bookTitle(e.Book) + " has changed"})
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return &BookRequestError{Status: http.StatusConflict, Findings: findings,
		Msg: fmt.Sprintf("request %s has stale edits: %s — drop them ({op: drop, node} / {op: drop, book}) or resend the page (or the nav)", id, strings.Join(parts, "; "))}
}

// applyPagesBody puts the pages the app sent in w.Goal, each in place of the
// page of its id, with their ids settled (an id naming no block gets a fresh
// one) and marks them settled (decision 3).
func applyPagesBody(w *treeWork, pages []tree.Page, ids tree.IDs) error {
	if len(pages) == 0 {
		return nil
	}
	w.ready()
	goal := maps.Clone(w.Goal)
	sent := map[string]bool{}
	for i := range pages {
		pg := pages[i]
		old := goal[pg.ID]
		if old == nil {
			return unprocessable("page %s: no such page in the request", pg.ID)
		}
		if pg.Doc == nil {
			return unprocessable("page %s has no doc", pg.ID)
		}
		// A page keeps its book: its place is its book's nav.
		pg.Book = old.Book
		if pg.Title == "" {
			pg.Title = old.Title
		}
		goal[pg.ID] = &pg
		sent[pg.ID] = true
	}
	// Ids settle before the pages validate: the editor's duplicate ids (a
	// split paragraph) are settled here, not refused.
	if err := settleIDs(w.Base, goal, sent, false, ids); err != nil {
		return err
	}
	for _, pid := range slices.Sorted(maps.Keys(sent)) {
		pg := goal[pid]
		if probs := tree.Validate(pg.Doc); len(probs) > 0 {
			return unprocessable("%s isn't valid: %s", PageName(pg), problemList(probs))
		}
	}
	w.Goal = goal
	w.touched = true
	for id := range sent {
		w.Settled[id] = true
	}
	return nil
}

// TreePropose moves a draft to proposed, and asks the project's reviewer for
// a review in the request's conversation.
func (s *BookRequests) TreePropose(ctx context.Context, p Project, w BookWriter, id string) (books.TreeRequest, error) {
	if err := mayWrite(p, w); err != nil {
		return books.TreeRequest{}, err
	}
	err := s.locked(ctx, p, func() error {
		rq, err := s.treeRequest(ctx, p, id)
		if err != nil {
			return err
		}
		if rq.State != books.Draft {
			return refuseRequest(http.StatusConflict, "request %s is %s: only a %s request moves to %s", id, rq.State, books.Draft, books.Proposed)
		}
		if _, err := s.Trees.SetTreeRequestState(ctx, string(p.ID), id, books.Proposed); err != nil {
			return s.storeFailed(err, p.Name, "request "+id)
		}
		return nil
	})
	if err != nil {
		return books.TreeRequest{}, err
	}
	rq, err := s.changedTree(ctx, p, w, id, fmt.Sprintf("proposed request %s: it's ready for review and approval", id))
	if err == nil {
		s.askReviewWith(p, w, id, fmt.Sprintf("Please review request %s: read it with `request_read(%s)` (its `changes`) and its pages with `book_read(<page>, specs: [%s], ids: true)`, and post your notes here for the approver.", id, id, id))
	}
	return rq, err
}

// TreeRemove drops an open request: an approver removes any, its author, a
// writer, only their own draft. It is refused (409) while another open
// request is written after it.
func (s *BookRequests) TreeRemove(ctx context.Context, p Project, w BookWriter, id string) (books.TreeRequest, error) {
	if err := mayWrite(p, w); err != nil {
		return books.TreeRequest{}, err
	}
	err := s.locked(ctx, p, func() error {
		rq, err := s.treeRequest(ctx, p, id)
		if err != nil {
			return err
		}
		if !rq.State.Open() {
			return refuseRequest(http.StatusConflict, "request %s is %s already", id, rq.State)
		}
		if mayApprove(p, w, "remove") != nil {
			if rq.Author != w.Name || rq.State != books.Draft {
				return refuseRequest(http.StatusForbidden, "only project %s's approvers may remove request %s: you may remove only a draft you created", p.Name, id)
			}
		}
		snap, err := s.readTreeSnap(ctx, p)
		if err != nil {
			return err
		}
		for _, other := range snap.AllOpen() {
			if other != id && slices.Contains(snap.Requests[other].After, id) {
				return refuseRequest(http.StatusConflict, "request %s is written after %s: take it out of its after, or remove it, first", other, id)
			}
		}
		if _, err := s.Trees.SetTreeRequestState(ctx, string(p.ID), id, books.Removed); err != nil {
			return s.storeFailed(err, p.Name, "request "+id)
		}
		return nil
	})
	if err != nil {
		return books.TreeRequest{}, err
	}
	rq, err := s.changedTree(ctx, p, w, id, fmt.Sprintf("removed request %s: the books stay as they were", id))
	if err == nil && rq.Author != w.Name {
		s.tellAuthor(p, w, rq, fmt.Sprintf("Request %s was removed by %s: its edits are gone.", id, w.Name))
	}
	return rq, err
}

// TreeSpec is item's spec on a project on the block model, a 404 when item
// names no unit of p's, or the unit has no spec.
func (s *BookRequests) TreeSpec(ctx context.Context, p Project, item string) (books.TreeRequest, error) {
	u, err := s.itemUnit(p, item)
	if err != nil {
		return books.TreeRequest{}, err
	}
	rq, ok, err := s.treeSpecOf(ctx, p, u)
	if err != nil {
		return books.TreeRequest{}, err
	}
	if !ok {
		return books.TreeRequest{}, refuseRequest(http.StatusNotFound, "item %s has no spec: its first spec_edit makes one", u.Key())
	}
	return rq, nil
}

// treeSpecOf is u's spec (UnitSpec); ok is false when u has none.
func (s *BookRequests) treeSpecOf(ctx context.Context, p Project, u UnitState) (books.TreeRequest, bool, error) {
	r, ok, err := UnitSpec(ctx, s.specs(), u)
	if err != nil {
		return books.TreeRequest{}, false, s.storeFailed(err, p.Name, "spec of "+u.Key())
	}
	if !ok {
		return books.TreeRequest{}, false, nil
	}
	rq, err := s.treeRequest(ctx, p, r.ID)
	if err != nil {
		return books.TreeRequest{}, false, err
	}
	return rq, true, nil
}

// TreeSpecEdit applies body to item's spec, written against version:
// spec_edit on the block model. On an item with no spec, the first edit
// makes a draft one, written against version 0, titled by a fields op's
// title, or else the item's title, with a fields op's changelog, or else its
// title; the edit is worked out before the draft is made, so a refused edit
// makes none.
func (s *BookRequests) TreeSpecEdit(ctx context.Context, p Project, w BookWriter, item string, version int, body TreeEditBody) (books.TreeRequest, error) {
	if err := mayWrite(p, w); err != nil {
		return books.TreeRequest{}, err
	}
	u, err := s.itemUnit(p, item)
	if err != nil {
		return books.TreeRequest{}, err
	}
	var id, move string
	err = s.locked(ctx, p, func() error {
		rq, ok, err := s.treeSpecOf(ctx, p, u)
		if err != nil {
			return err
		}
		if ok {
			id = rq.ID
			move, err = s.treeEdit(ctx, p, id, version, body)
			return err
		}
		if version != 0 {
			return &BookRequestError{Status: http.StatusConflict,
				Msg: fmt.Sprintf("item %s has no spec: its first edit is written against version 0", u.Key())}
		}
		id = RequestID(u)
		if err := s.treeCreateSpec(ctx, p, w, u, id, body); err != nil {
			return err
		}
		move = fmt.Sprintf("made spec %s of %s, as a draft", id, u.Key())
		return nil
	})
	if err != nil {
		return books.TreeRequest{}, err
	}
	return s.editedTree(ctx, p, w, id, move)
}

// treeCreateSpec makes request id, a draft, as u's spec and applies body to it
// (version 2), under the project's lock, once body applies to an empty one.
func (s *BookRequests) treeCreateSpec(ctx context.Context, p Project, w BookWriter, u UnitState, id string, body TreeEditBody) error {
	title, changelog := strings.TrimSpace(u.Title), ""
	for _, op := range body.Ops {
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
	project := string(p.ID)
	snap, err := s.readTreeSnap(ctx, p)
	if err != nil {
		return err
	}
	if _, taken := snap.Requests[id]; taken {
		return refuseRequest(http.StatusConflict, "request %s is another unit's spec", id)
	}
	draft := books.TreeRequest{ID: id, Unit: string(u.ID), Title: title, Changelog: changelog, State: books.Draft, Version: 1, Base: snap.Revision, Author: w.Name}
	ids := newTreeIDs(ctx, s.Trees, project)
	ed, err := s.treeEditWork(snap, draft, body, ids)
	if err == nil {
		err = ids.Err()
	}
	if err != nil {
		return s.treeRefused(err, p)
	}
	if _, err := s.Trees.CreateTreeRequest(ctx, project, draft); err != nil {
		if errors.Is(err, books.ErrExists) {
			return refuseRequest(http.StatusConflict, "item %s can't have a spec: request %s was another's", u.Key(), id)
		}
		return s.storeFailed(err, p.Name, "request "+id)
	}
	if _, err := s.Trees.UpdateTreeRequest(ctx, project, id, 1, func(e *books.TreeRequest) error {
		e.Title, e.Changelog, e.After, e.Edits, e.Base = ed.Title, ed.Changelog, ed.After, ed.Edits, snap.Revision
		return nil
	}); err != nil {
		return s.storeFailed(err, p.Name, "request "+id)
	}
	return nil
}

// TreeSpecPropose moves item's draft spec to proposed: spec_propose.
func (s *BookRequests) TreeSpecPropose(ctx context.Context, p Project, w BookWriter, item string) (books.TreeRequest, error) {
	if err := mayWrite(p, w); err != nil {
		return books.TreeRequest{}, err
	}
	rq, err := s.TreeSpec(ctx, p, item)
	if err != nil {
		return books.TreeRequest{}, err
	}
	return s.TreePropose(ctx, p, w, rq.ID)
}

// TreeSpecRemove removes item's spec: spec_remove.
func (s *BookRequests) TreeSpecRemove(ctx context.Context, p Project, w BookWriter, item string) (books.TreeRequest, error) {
	if err := mayWrite(p, w); err != nil {
		return books.TreeRequest{}, err
	}
	rq, err := s.TreeSpec(ctx, p, item)
	if err != nil {
		return books.TreeRequest{}, err
	}
	return s.TreeRemove(ctx, p, w, rq.ID)
}

// TreeApprove moves a proposed request to approved, for an approver, unless
// Jam hasn't checked it or Check has an error or a dead link in it
// (books-lifecycle.md, "Approving a request"). version is required (400 without it) and must be current (409).
// The item, or a unit under it, that started while the request was proposed
// moves it to building now: approving sends no unit signal.
func (s *BookRequests) TreeApprove(ctx context.Context, p Project, w BookWriter, id string, version int) (books.TreeRequest, error) {
	if err := mayApprove(p, w, "approve"); err != nil {
		return books.TreeRequest{}, err
	}
	if version < 1 {
		return books.TreeRequest{}, &BookRequestError{Status: http.StatusBadRequest,
			Msg: fmt.Sprintf("approving request %s needs the version you read", id)}
	}
	err := s.locked(ctx, p, func() error {
		rq, err := s.treeRequest(ctx, p, id)
		if err != nil {
			return err
		}
		if rq.Version != version {
			return &BookRequestError{Status: http.StatusConflict, Version: rq.Version,
				Msg: fmt.Sprintf("request %s is at version %d, not %d: read it again before approving it", id, rq.Version, version)}
		}
		if rq.State != books.Proposed {
			return refuseRequest(http.StatusConflict, "request %s is %s: only a %s request moves to %s", id, rq.State, books.Proposed, books.Approved)
		}
		if rq.Check == nil {
			return refuseRequest(http.StatusConflict, "Jam hasn't checked request %s yet: approve it once Check has run", id)
		}
		errs := slices.DeleteFunc(slices.Clone(rq.Findings), func(f books.Finding) bool { return f.Level != "error" })
		if len(errs) > 0 || rq.Check.Errors > 0 {
			return &BookRequestError{Status: http.StatusConflict, Findings: errs,
				Msg: fmt.Sprintf("request %s has Check errors: fix them before approving it", id)}
		}
		if len(rq.Check.DeadLinks) > 0 {
			dead := slices.DeleteFunc(slices.Clone(rq.Findings), func(f books.Finding) bool { return f.Code != "dead-link" })
			return &BookRequestError{Status: http.StatusConflict, Findings: dead,
				Msg: fmt.Sprintf("request %s has dead links: fix them before approving it: %s", id, strings.Join(rq.Check.DeadLinks, "; "))}
		}
		if _, err := s.Trees.SetTreeRequestState(ctx, string(p.ID), id, books.Approved); err != nil {
			return s.storeFailed(err, p.Name, "request "+id)
		}
		// The builds take no lock: this holds the project's.
		if item, ok := s.treeUnit(rq); ok {
			builds := &RequestBuilds{Units: s.Units, Books: s.specs(), Log: s.Log}
			if err := builds.StartedUnder(ctx, item); err != nil {
				s.log().Warn("books: moving an approved request to building failed", "project", p.ID, "request", id, "err", err.Error())
			}
		}
		return nil
	})
	if err != nil {
		return books.TreeRequest{}, err
	}
	rq, err := s.changedTree(ctx, p, w, id, fmt.Sprintf("approved request %s", id))
	if err != nil {
		return rq, err
	}
	s.tellAuthor(p, w, rq, fmt.Sprintf("Request %s is approved at version %d: plan its build.", id, rq.Version))
	// A spec whose unit is already done lands at once (decision 5).
	s.landDoneUnit(ctx, p, rq)
	return s.treeRequest(ctx, p, id)
}

// TreeRequestMoves is RequestMoves for a request on the block model: apply
// is offered only on an approved request whose Check is ready.
func TreeRequestMoves(p Project, w BookWriter, rq books.TreeRequest) []string {
	moves := RequestMoves(p, w, TreeRequestAsRequest(rq))
	if rq.Check == nil || !rq.Check.Ready {
		moves = slices.DeleteFunc(moves, func(m string) bool { return m == "apply" })
	}
	return moves
}

// treeUnit is the unit rq is the spec of, when Units finds it.
func (s *BookRequests) treeUnit(rq books.TreeRequest) (UnitState, bool) {
	if rq.Unit == "" || s.Units == nil {
		return UnitState{}, false
	}
	return s.Units.Unit(ident.ID(rq.Unit))
}
