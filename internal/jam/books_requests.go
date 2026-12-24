package jam

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/signal"
)

// BookRequests makes a project's requests' lifecycle moves
// (metafore/books/architecture/usage/jam/books-lifecycle.md): create, edit,
// propose, approve, apply, and remove, for the editing tools' routes
// (squawks_books_requests.go) and the Jam app's (userui). Each change runs
// the editing engine (books/anchors), stores the result, runs Check, and
// sends a books signal; each move posts to the request's conversation, its
// parent unit's work log.
type BookRequests struct {
	Store Store
	Books books.Store
	Trees books.TreeStore // the block model's store; nil: every project is on marks
	Units UnitStore       // finds a request's parent unit; nil: none is found, so create is refused
	Talk  BookTalk        // the conversation; nil: nothing is posted
	Bus   signal.Bus      // nil: no books signal
	// Publish publishes a public book's export after a landing that changed it (books_export_public.go); nil: nothing is published.
	Publish *ManualPublisher
	Repos   RepoFiles // reads the copies' manifests on the default branch (books_apply_merge.go); nil: no request applies on a merge
	// Health is the connections' signals' health, and Backstop
	// runtime.dispatch.backstop-interval: the merge sweep runs every
	// Backstop while the copies' connections' signals are healthy. Health
	// nil or Backstop 0: every mergeRetry.
	Health   *signal.Health
	Backstop time.Duration
	// Locks is the projects' books locks, shared with the import, map_edit,
	// and the request builds; nil: the requests' own.
	Locks *BooksLocks
	Log   *slog.Logger

	mu        sync.Mutex
	done      map[ident.ID]bool      // the units WatchUnits has seen done
	merges    map[string]*mergeCheck // the merged PRs checked for requests to apply, by mergeKey
	follows   map[string]*copyFollow // each copy's manifest followed on the default branch, by copyKey
	branches  map[string]string      // each repo's default branch, by repoKey
	waiting   bool                   // a building unit's merge was left unsettled (sweepMerges, checkMerge)
	following sync.Mutex             // held while a copy's manifest is followed (followCopy): the sweep, a merge, and a push take turns
	started   time.Time              // when WatchUnits started
}

// lock holds project's books lock until the func it returns is called:
// each change reads the books, runs the engine on them, writes the result,
// and runs Check with no other write of the project's in between, so what
// it read is what it writes over, and a move checks the state it moves
// from. It is a 503 when ctx ends while it waits.
func (s *BookRequests) lock(ctx context.Context, project ident.ID) (func(), error) {
	s.mu.Lock()
	if s.Locks == nil {
		s.Locks = &BooksLocks{}
	}
	locks := s.Locks
	s.mu.Unlock()
	unlock, err := locks.Lock(ctx, string(project))
	if err != nil {
		return nil, refuseRequest(http.StatusServiceUnavailable, "stopped %v", err)
	}
	return unlock, nil
}

// locked runs f under project p's books lock (lock) and, when f stored a
// change (answers nil), Check after it (recheck), before it lets go.
func (s *BookRequests) locked(ctx context.Context, p Project, f func() error) error {
	unlock, err := s.lock(ctx, p.ID)
	if err != nil {
		return err
	}
	defer unlock()
	if err := f(); err != nil {
		return err
	}
	s.recheck(ctx, p)
	return nil
}

// BookWriter is who makes a change: a person, a member of the project, or
// a session.
type BookWriter struct {
	ID   ident.ID // the person's user id, or the session's actor id
	Name string   // as books.Request.Author has it: "user:<name>" or "session:<label>"
	Role string   // a session's role; "" for a person
}

// PersonWriter is user u, named name, writing.
func PersonWriter(u ident.ID, name string) BookWriter {
	return BookWriter{ID: u, Name: "user:" + name}
}

// SessionWriter is session inst writing.
func SessionWriter(inst Instance) BookWriter {
	return BookWriter{ID: ident.ID(inst.ActorID), Name: "session:" + sessionLabel(inst), Role: inst.Role}
}

func (w BookWriter) session() bool { return w.Role != "" }

// BookRequestError is a refused change: its HTTP status (400, 403, 404,
// 409, 422, 503), why, and, for a 409 on the version, the request's
// version now, or, for a refusal because of Check, the request's findings.
type BookRequestError struct {
	Status   int
	Msg      string
	Version  int
	Findings []books.Finding

	copied bool // refused because a book it changes has a generated copy
}

func (e *BookRequestError) Error() string { return e.Msg }

func refuseRequest(status int, format string, args ...any) *BookRequestError {
	return &BookRequestError{Status: status, Msg: fmt.Sprintf(format, args...)}
}

// maxEditTries bounds the edits retried because a page or another request
// they write changed between reading the books and storing the edit.
const maxEditTries = 3

func (s *BookRequests) log() *slog.Logger {
	if s.Log == nil {
		return slog.Default()
	}
	return s.Log
}

// storeFailed is err from the store as a refusal: ErrNotFound a 404 for
// what, ErrState a 409, and any other a logged 500.
func (s *BookRequests) storeFailed(err error, project, what string) error {
	var be *BookRequestError
	switch {
	case errors.As(err, &be):
		return be
	case errors.Is(err, books.ErrNotFound):
		return refuseRequest(http.StatusNotFound, "no %s", what)
	case errors.Is(err, books.ErrState):
		return refuseRequest(http.StatusConflict, "%s can't make that move now", what)
	}
	s.log().Error("books requests: the store failed", "project", project, "what", what, "error", err.Error())
	return refuseRequest(http.StatusInternalServerError, "the books store failed")
}

// mayWrite refuses a session whose role the project's books.writers
// doesn't list; every member may write in the app.
func mayWrite(p Project, w BookWriter) error {
	if w.session() && !slices.Contains(p.Books.Writers, w.Role) {
		return refuseRequest(http.StatusForbidden, "role %s may not write project %s's requests: its books.writers doesn't list it", w.Role, p.Name)
	}
	return nil
}

// mayApprove refuses all but a person in the project's books.approvers: a
// session never approves.
func mayApprove(p Project, w BookWriter, move string) error {
	if w.session() {
		return refuseRequest(http.StatusForbidden, "a session may not %s a request: only an approver may", move)
	}
	if !slices.Contains(p.Books.Approvers, w.ID) {
		return refuseRequest(http.StatusForbidden, "only project %s's approvers (books.approvers) may %s a request", p.Name, move)
	}
	return nil
}

// RequestMoves is the moves w may make on rq now, as the Jam app's request
// panel offers them: edit, propose, approve, apply, and remove, each when
// rq's state allows it and w has the right (Who may do what). Apply is
// offered on any approved request: Jam still refuses one whose books have a
// generated copy.
func RequestMoves(p Project, w BookWriter, rq books.Request) []string {
	out := []string{}
	if !rq.State.Open() {
		return out
	}
	write, approve := mayWrite(p, w) == nil, mayApprove(p, w, "") == nil
	if write && rq.State != books.Building {
		out = append(out, "edit")
	}
	if write && rq.State == books.Draft {
		out = append(out, "propose")
	}
	if approve && rq.State == books.Proposed {
		out = append(out, "approve")
	}
	if approve && rq.State == books.Approved {
		out = append(out, "apply")
	}
	if approve || write && rq.State == books.Draft && rq.Author == w.Name {
		out = append(out, "remove")
	}
	return out
}

// RequestID is the id of the request whose parent unit is u: its tracker
// key, or its id for a unit with no issue.
func RequestID(u UnitState) string {
	if u.Ref != nil && u.Ref.Key != "" {
		return u.Ref.Key
	}
	return string(u.ID)
}

// unit is project p's unit that ref names, by its tracker key or its id.
func (s *BookRequests) unit(p Project, ref string) (UnitState, bool) {
	return ItemUnit(s.Units, p.ID, ref)
}

// request reads request id, a 404 when the project has none.
func (s *BookRequests) request(ctx context.Context, p Project, id string) (books.Request, error) {
	rq, err := s.Books.Request(ctx, string(p.ID), id)
	if err != nil {
		return books.Request{}, s.storeFailed(err, p.Name, "request "+id)
	}
	return rq, nil
}

// Create makes a new request in draft on parent unit unit (its tracker key
// or its id), with the unit's key as its id: request_create, and the app's
// New request.
func (s *BookRequests) Create(ctx context.Context, p Project, w BookWriter, unit, title, changelog string) (books.Request, error) {
	if err := mayWrite(p, w); err != nil {
		return books.Request{}, err
	}
	title, changelog = strings.TrimSpace(title), strings.TrimSpace(changelog)
	if title == "" || changelog == "" {
		return books.Request{}, refuseRequest(http.StatusBadRequest, "a request needs a title and a changelog")
	}
	u, ok := s.unit(p, strings.TrimSpace(unit))
	if !ok {
		return books.Request{}, refuseRequest(http.StatusNotFound, "unit %q isn't one of project %s's", unit, p.Name)
	}
	id := RequestID(u)
	config, err := anchors.WriteMarkRequest(&anchors.MarkRequest{ID: id, Title: title, Changelog: changelog, Files: map[string]string{}})
	if err != nil {
		return books.Request{}, refuseRequest(http.StatusUnprocessableEntity, "%v", err)
	}
	err = s.locked(ctx, p, func() error {
		_, err := s.Books.CreateRequest(ctx, string(p.ID), books.Request{ID: id, Unit: string(u.ID), Config: []byte(config), Author: w.Name})
		switch {
		case errors.Is(err, books.ErrExists):
			return refuseRequest(http.StatusConflict, "unit %s has a request, %s", unit, id)
		case errors.Is(err, books.ErrNotFound):
			return refuseRequest(http.StatusConflict, "project %s has no books in Jam yet: import them first", p.Name)
		case err != nil:
			return s.storeFailed(err, p.Name, "request "+id)
		}
		return nil
	})
	if err != nil {
		return books.Request{}, err
	}
	return s.changed(ctx, p, w, id, fmt.Sprintf("created request %s, %q, as a draft", id, title))
}

// errMoved is an edit whose pages or other requests changed under it.
var errMoved = errors.New("books: the books changed while the edit ran")

// Edit applies ops to request id, written against version: all of them, or
// none (request_edit, and the app's Save). An edit to an approved request
// returns it to proposed; a building request takes no edit.
func (s *BookRequests) Edit(ctx context.Context, p Project, w BookWriter, id string, version int, ops []anchors.Op) (books.Request, error) {
	if err := mayWrite(p, w); err != nil {
		return books.Request{}, err
	}
	if len(ops) == 0 {
		return books.Request{}, refuseRequest(http.StatusBadRequest, "an edit needs ops")
	}
	move := ""
	err := s.locked(ctx, p, func() error {
		var err error
		move, err = s.edit(ctx, p, id, version, ops)
		return err
	})
	if err != nil {
		return books.Request{}, err
	}
	return s.changed(ctx, p, w, id, move)
}

// edit is Edit's change, under the project's lock: it answers the move to
// say in the request's conversation ("" for none).
func (s *BookRequests) edit(ctx context.Context, p Project, id string, version int, ops []anchors.Op) (string, error) {
	project := string(p.ID)
	move := ""
	err := func() error {
		for range maxEditTries {
			rq, err := s.request(ctx, p, id)
			if err != nil {
				return err
			}
			if !rq.State.Open() {
				return refuseRequest(http.StatusConflict, "request %s is %s: it takes no edit", id, rq.State)
			}
			if rq.Version != version {
				return &BookRequestError{Status: http.StatusConflict, Version: rq.Version,
					Msg: fmt.Sprintf("request %s is at version %d, not %d: read it again and redo the edit", id, rq.Version, version)}
			}
			if rq.State == books.Building {
				return refuseRequest(http.StatusConflict, "request %s is building: it takes no edit", id)
			}
			state := rq.State
			if state == books.Approved {
				state = books.Proposed
			}
			tree, configs, err := s.tree(ctx, project)
			if err != nil {
				return s.storeFailed(err, p.Name, "books")
			}
			ed, err := anchors.ApplyOps(tree, id, ops)
			if err != nil {
				return editRefused(err)
			}
			config, err := anchors.WriteMarkRequest(ed.Request)
			if err != nil {
				return editRefused(err)
			}
			files := make([]books.File, 0, len(ed.Request.Files))
			for _, path := range slices.Sorted(maps.Keys(ed.Request.Files)) {
				files = append(files, books.File{Path: path, Data: []byte(ed.Request.Files[path])})
			}
			pages := make([]books.File, 0, len(ed.Pages))
			for _, path := range slices.Sorted(maps.Keys(ed.Pages)) {
				pages = append(pages, books.File{Path: path, Data: []byte(ed.Pages[path])})
			}
			others, err := otherConfigs(ed.Requests)
			if err != nil {
				return editRefused(err)
			}
			_, err = s.Books.UpdateRequest(ctx, project, id, version, func(e *books.RequestEdit) error {
				// What the ops read must be what the edit writes over.
				for _, pg := range pages {
					if now, err := e.Read(pg.Path); err != nil || string(now) != tree.Pages[pg.Path] {
						return errMoved
					}
				}
				for _, o := range others {
					if now, err := e.ReadRequest(o.ID); err != nil || string(now.Config) != configs[o.ID] || !filesAre(now.Files, tree.Requests[o.ID].Files) {
						return errMoved
					}
				}
				e.Config, e.Files, e.State, e.Pages, e.Requests = []byte(config), files, state, pages, others
				return nil
			})
			switch {
			case errors.Is(err, errMoved):
				continue
			case errors.Is(err, books.ErrVersion):
				now, _ := s.Books.Request(ctx, project, id)
				return &BookRequestError{Status: http.StatusConflict, Version: now.Version,
					Msg: fmt.Sprintf("request %s has moved on to version %d: read it again and redo the edit", id, now.Version)}
			case errors.Is(err, books.ErrAsIs):
				return refuseRequest(http.StatusUnprocessableEntity, "the edit changes a page's as-is text, which only applying a request does")
			case err != nil:
				return s.storeFailed(err, p.Name, "request "+id)
			}
			if state != rq.State {
				move = fmt.Sprintf("edited request %s, so it's %s again: an approver approves it again", id, state)
			}
			return nil
		}
		return refuseRequest(http.StatusConflict, "the books kept changing while request %s's edit ran: try it again", id)
	}()
	return move, err
}

// filesAre says whether a request's new files in the store are files, by
// path.
func filesAre(stored []books.File, files map[string]string) bool {
	if len(stored) != len(files) {
		return false
	}
	for _, f := range stored {
		if text, ok := files[f.Path]; !ok || string(f.Data) != text {
			return false
		}
	}
	return true
}

// editRefused is an engine's refusal, or a WriteMarkRequest error, as a
// 422: a refusal names the move and why.
func editRefused(err error) error {
	if r, ok := errors.AsType[*anchors.Refusal](err); ok {
		return refuseRequest(http.StatusUnprocessableEntity, "%s", strings.Join(r.Reasons, "; "))
	}
	return refuseRequest(http.StatusUnprocessableEntity, "%v", err)
}

// otherConfigs is the request.yml and new files of each request the
// engine changed.
func otherConfigs(reqs map[string]*anchors.MarkRequest) ([]books.RequestConfig, error) {
	out := make([]books.RequestConfig, 0, len(reqs))
	for _, q := range slices.Sorted(maps.Keys(reqs)) {
		config, err := anchors.WriteMarkRequest(reqs[q])
		if err != nil {
			return nil, err
		}
		files := []books.File{}
		for _, path := range slices.Sorted(maps.Keys(reqs[q].Files)) {
			files = append(files, books.File{Path: path, Data: []byte(reqs[q].Files[path])})
		}
		out = append(out, books.RequestConfig{ID: q, Config: []byte(config), Files: files})
	}
	return out, nil
}

// Propose moves a draft to proposed, and asks the project's reviewer for a
// review in the request's conversation.
func (s *BookRequests) Propose(ctx context.Context, p Project, w BookWriter, id string) (books.Request, error) {
	if err := mayWrite(p, w); err != nil {
		return books.Request{}, err
	}
	err := s.locked(ctx, p, func() error { return s.move(ctx, p, id, books.Draft, books.Proposed) })
	if err != nil {
		return books.Request{}, err
	}
	rq, err := s.changed(ctx, p, w, id, fmt.Sprintf("proposed request %s: it's ready for review and approval", id))
	if err == nil {
		s.askReview(p, w, id)
	}
	return rq, err
}

// Approve moves a proposed request to approved, for an approver, unless
// Check has an error in it. version is the version the approver read, and
// is required (400 without it): a request that has moved on since is
// refused (409), so what is approved is what they read.
func (s *BookRequests) Approve(ctx context.Context, p Project, w BookWriter, id string, version int) (books.Request, error) {
	if err := mayApprove(p, w, "approve"); err != nil {
		return books.Request{}, err
	}
	if version < 1 {
		return books.Request{}, &BookRequestError{Status: http.StatusBadRequest,
			Msg: fmt.Sprintf("approving request %s needs the version you read", id)}
	}
	err := s.locked(ctx, p, func() error {
		rq, err := s.request(ctx, p, id)
		if err != nil {
			return err
		}
		if rq.Version != version {
			return &BookRequestError{Status: http.StatusConflict, Version: rq.Version,
				Msg: fmt.Sprintf("request %s is at version %d, not %d: read it again before approving it", id, rq.Version, version)}
		}
		if errs := checkErrors(rq); len(errs) > 0 || rq.Check != nil && rq.Check.Errors > 0 {
			return &BookRequestError{Status: http.StatusConflict, Findings: errs,
				Msg: fmt.Sprintf("request %s has Check errors: fix them before approving it", id)}
		}
		if err := s.move(ctx, p, id, books.Proposed, books.Approved); err != nil {
			return err
		}
		// The item, or a unit under it, that started while the request
		// was proposed moves it to building now: approving sends no unit
		// signal. The builds take no lock: this holds the project's.
		if item, ok := s.specUnit(ctx, p, id); ok {
			builds := &RequestBuilds{Units: s.Units, Books: s.specs(), Trees: s.Trees, Log: s.Log}
			if err := builds.StartedUnder(ctx, item); err != nil {
				s.log().Warn("books: moving an approved request to building failed", "project", p.ID, "request", id, "err", err.Error())
			}
		}
		return nil
	})
	if err != nil {
		return books.Request{}, err
	}
	return s.changed(ctx, p, w, id, fmt.Sprintf("approved request %s", id))
}

// checkErrors is rq's findings at the error level.
func checkErrors(rq books.Request) []books.Finding {
	var out []books.Finding
	for _, f := range rq.Findings {
		if f.Level == "error" {
			out = append(out, f)
		}
	}
	return out
}

// move moves request id from state from to state to, a 409 when it isn't
// in from.
func (s *BookRequests) move(ctx context.Context, p Project, id string, from, to books.State) error {
	rq, err := s.request(ctx, p, id)
	if err != nil {
		return err
	}
	if rq.State != from {
		return refuseRequest(http.StatusConflict, "request %s is %s: only a %s request moves to %s", id, rq.State, from, to)
	}
	if _, err := s.Books.SetRequestState(ctx, string(p.ID), id, to); err != nil {
		return s.storeFailed(err, p.Name, "request "+id)
	}
	return nil
}

// Apply applies an approved request whose books have no generated copy, for
// an approver: the app's Apply.
func (s *BookRequests) Apply(ctx context.Context, p Project, w BookWriter, id string) (books.Request, error) {
	if err := mayApprove(p, w, "apply"); err != nil {
		return books.Request{}, err
	}
	err := s.locked(ctx, p, func() error {
		rq, err := s.request(ctx, p, id)
		if err != nil {
			return err
		}
		if rq.State != books.Approved {
			return refuseRequest(http.StatusConflict, "request %s is %s: Apply applies only an approved request", id, rq.State)
		}
		return s.apply(ctx, p, id)
	})
	if err != nil {
		return books.Request{}, err
	}
	return s.changed(ctx, p, w, id, fmt.Sprintf("applied request %s: its text is the books' now", id))
}

// apply applies request id to the store, with no merge commit, when every
// book it changes has no generated copy. It refuses (409) a request the
// engine won't apply, saying why.
func (s *BookRequests) apply(ctx context.Context, p Project, id string) error {
	tree, _, err := s.tree(ctx, string(p.ID))
	if err != nil {
		return s.storeFailed(err, p.Name, "books")
	}
	if copied := copiedBooks(p, requestPaths(tree, id)); len(copied) > 0 {
		return &BookRequestError{Status: http.StatusConflict, copied: true,
			Msg: fmt.Sprintf("request %s changes book %s, which has a generated copy: it applies when its build pull request merges", id, strings.Join(copied, ", "))}
	}
	return s.applyTree(ctx, p, tree, id, "")
}

// applyTree applies request id to tree, the project's books now, and
// stores the result, each revision recorded with commit ("" for none). It
// refuses (409) a request the engine won't apply, saying why.
func (s *BookRequests) applyTree(ctx context.Context, p Project, tree anchors.Books, id, commit string) error {
	res, err := anchors.ApplyMarks(tree, id)
	if err != nil {
		findings, _ := s.Books.Findings(ctx, string(p.ID))
		return &BookRequestError{Status: http.StatusConflict, Msg: editRefused(err).Error(), Findings: books.FindingsOf(findings, id)}
	}
	if res.Dropped == "" || len(res.Requests) > 0 {
		return refuseRequest(http.StatusConflict, "request %s changes other requests as it applies (a standing request), which Jam doesn't apply yet", id)
	}
	var writes []books.Write
	for _, path := range slices.Sorted(maps.Keys(res.Written)) {
		writes = append(writes, books.Write{Path: path, Data: []byte(res.Written[path])})
	}
	for _, path := range res.Deleted {
		if _, written := res.Written[path]; !written {
			writes = append(writes, books.Write{Path: path, Remove: true})
		}
	}
	if _, err := s.Books.Apply(ctx, string(p.ID), id, writes, commit); err != nil {
		return s.storeFailed(err, p.Name, "request "+id)
	}
	return nil
}

// requestPaths is the files under metafore/books/ that request id changes
// in tree: the pages with its marks, its new files, the pages it removes,
// and those whose front matter it changes.
func requestPaths(tree anchors.Books, id string) []string {
	var out []string
	if r := tree.Requests[id]; r != nil {
		out = slices.Collect(maps.Keys(r.Files))
		for _, rm := range r.Removes {
			out = append(out, rm.Page)
		}
		for _, f := range r.Front {
			if !slices.Contains(out, f.Page) {
				out = append(out, f.Page)
			}
		}
	}
	for path, text := range tree.Pages {
		if !strings.Contains(text, id) {
			continue
		}
		found, _ := anchors.FindMarks(text)
		if slices.ContainsFunc(found, func(m anchors.Mark) bool { return m.Req == id }) {
			out = append(out, path)
		}
	}
	return out
}

// copiedBooks is the folders of the books that paths (under
// metafore/books/) are in that have a generated copy.
func copiedBooks(p Project, paths []string) []string {
	var out []string
	for _, path := range paths {
		folder, _, _ := books.SplitPath(path)
		if _, ok := p.Books.Copies[folder]; ok && !slices.Contains(out, folder) {
			out = append(out, folder)
		}
	}
	slices.Sort(out)
	return out
}

// Remove drops an open request, taking its marks out and keeping the
// as-is text: an approver removes any; its author, a writer, only their
// own draft.
func (s *BookRequests) Remove(ctx context.Context, p Project, w BookWriter, id string) (books.Request, error) {
	err := s.locked(ctx, p, func() error {
		rq, err := s.request(ctx, p, id)
		if err != nil {
			return err
		}
		if !rq.State.Open() {
			return refuseRequest(http.StatusConflict, "request %s is %s already", id, rq.State)
		}
		if mayApprove(p, w, "remove") != nil {
			if err := mayWrite(p, w); err != nil {
				return err
			}
			if rq.Author != w.Name || rq.State != books.Draft {
				return refuseRequest(http.StatusForbidden, "only project %s's approvers may remove request %s: you may remove only a draft you created", p.Name, id)
			}
		}
		tree, _, err := s.tree(ctx, string(p.ID))
		if err != nil {
			return s.storeFailed(err, p.Name, "books")
		}
		res, err := anchors.RemoveMarks(tree, id)
		if err != nil {
			return refuseRequest(http.StatusConflict, "%s", editRefused(err).Error())
		}
		var pages []books.File
		for _, path := range slices.Sorted(maps.Keys(res.Written)) {
			pages = append(pages, books.File{Path: path, Data: []byte(res.Written[path])})
		}
		others, err := otherConfigs(res.Requests)
		if err != nil {
			return editRefused(err)
		}
		if _, err := s.Books.Remove(ctx, string(p.ID), id, pages, others); err != nil {
			return s.storeFailed(err, p.Name, "request "+id)
		}
		return nil
	})
	if err != nil {
		return books.Request{}, err
	}
	return s.changed(ctx, p, w, id, fmt.Sprintf("removed request %s: the books stay as they were", id))
}

// changed follows a stored change to request id, Checked (locked), once
// the project's lock is let go: it posts move (when it isn't "") to the
// request's conversation as w, and answers the request as it is now.
func (s *BookRequests) changed(ctx context.Context, p Project, w BookWriter, id, move string) (books.Request, error) {
	if move != "" {
		s.post(p, id, w.ID, w.Name+" "+move+".")
	}
	return s.request(ctx, p, id)
}

// recheck runs Check over the project's books, map, and open requests and
// stores it, then sends a books signal: Check over trees on a project on
// the block model (checkTree), Check over marks otherwise. A failure is
// logged: the change it follows is stored.
func (s *BookRequests) recheck(ctx context.Context, p Project) {
	model, err := s.model(ctx, p)
	if err == nil && model == books.ModelTree {
		if err := s.checkTree(ctx, p); err != nil {
			s.log().Error("books requests: Check failed", "project", p.Name, "error", err.Error())
		}
		return
	}
	if err == nil {
		var set books.Set
		if set, err = books.StoredSet(ctx, s.Books, string(p.ID)); err == nil {
			findings, states := books.Check(set)
			err = s.Books.SetCheck(ctx, string(p.ID), findings, states)
		}
	}
	if err != nil {
		s.log().Error("books requests: Check failed", "project", p.Name, "error", err.Error())
	}
	s.signalBooks(p)
}

// signalBooks sends the books signal for p.
func (s *BookRequests) signalBooks(p Project) {
	if s.Bus != nil {
		now := time.Now()
		s.Bus.Publish(signal.Signal{V: signal.Version, ID: fmt.Sprintf("books:%s:%d", p.ID, now.UnixNano()), At: now, Source: signal.SourceBooks,
			Books: &signal.Books{Project: string(p.ID)}})
	}
}

// tree is the project's books and open requests as the engine reads them,
// and each open request's request.yml by id.
func (s *BookRequests) tree(ctx context.Context, project string) (anchors.Books, map[string]string, error) {
	var t anchors.Books
	var reqs []books.Request
	err := s.Books.View(ctx, project, func(r books.Reader) error {
		var err error
		t, reqs, err = treeIn(ctx, r, project)
		return err
	})
	if err != nil {
		return t, nil, err
	}
	configs := make(map[string]string, len(reqs))
	for _, rq := range reqs {
		configs[rq.ID] = string(rq.Config)
	}
	return t, configs, nil
}

// post posts body to request id's conversation, its parent unit's work log,
// from from. A request with no unit has none; a failure is logged.
func (s *BookRequests) post(p Project, id string, from ident.ID, body string) {
	s.postAs(p, id, fmt.Sprintf("books:%s:%d", id, time.Now().UnixNano()), from, body)
}

// postAs is post with the entry's id, msgID: a second post with one id is
// refused, and says nothing again. It reports whether the conversation has
// the entry.
func (s *BookRequests) postAs(p Project, id, msgID string, from ident.ID, body string) bool {
	if s.Talk == nil {
		return false
	}
	u, ok := s.unit(p, id)
	if !ok {
		return false
	}
	m := intercom.Squawk{ID: msgID, From: from, Body: body, ContentType: intercom.ContentMarkdown}
	if err := s.Talk.PostToUnit(u, m); err != nil && !errors.Is(err, intercom.ErrDuplicateID) {
		s.log().Warn("books requests: posting to the conversation failed", "project", p.Name, "request", id, "error", err.Error())
		return false
	}
	return true
}

// askReview calls the reviewer role's standing session into request id's
// conversation and asks it for a review. With no reviewer, or a reviewer
// role with no standing session, it asks no one.
func (s *BookRequests) askReview(p Project, w BookWriter, id string) {
	s.askReviewWith(p, w, id, fmt.Sprintf("Please review request %s: read it with `request_read(%s)` and its pages with `book_read(page, [%s])`, and post your notes here for the approver.", id, id, id))
}

// askReviewWith is askReview with the text it asks in.
func (s *BookRequests) askReviewWith(p Project, w BookWriter, id, body string) {
	if s.Talk == nil || p.Books.Reviewer == "" {
		return
	}
	u, ok := s.unit(p, id)
	if !ok {
		return
	}
	reviewer := s.reviewer(p)
	if reviewer == "" {
		s.log().Warn("books requests: the reviewer role has no standing session to ask", "project", p.Name, "role", p.Books.Reviewer)
		return
	}
	if err := s.Talk.CallIntoUnit(u, w.ID, reviewer); err != nil {
		s.log().Warn("books requests: calling the reviewer in failed", "project", p.Name, "request", id, "error", err.Error())
		return
	}
	m := intercom.Squawk{ID: fmt.Sprintf("books:%s:review:%d", id, time.Now().UnixNano()), From: w.ID, Body: body, ContentType: intercom.ContentMarkdown,
		Parts: []intercom.Part{intercom.MentionsPart([]ident.ID{reviewer})}}
	if err := s.Talk.PostToUnit(u, m); err != nil {
		s.log().Warn("books requests: asking for a review failed", "project", p.Name, "request", id, "error", err.Error())
	}
}

// reviewer is the project's books.reviewer role's standing session: its
// first declared one's ("" when it has none).
func (s *BookRequests) reviewer(p Project) ident.ID {
	role, ok := s.Store.GetRole(p.Name, p.Books.Reviewer)
	if !ok || len(role.Allocation.Standing) == 0 {
		return ""
	}
	pid, _ := s.Store.StandingSessionID(p.ID, role.Name, role.Allocation.Standing[0].Name)
	return ident.ID(pid)
}

// UnitDone applies u's spec (UnitSpec), now u is done, when every
// book it changes has no generated copy (books-lifecycle.md, "Applying").
// A request it doesn't apply stays as it is, and Jam says why in its
// conversation; one whose books have a copy applies when its build merges,
// so it says nothing of those.
func (s *BookRequests) UnitDone(ctx context.Context, u UnitState) { s.unitDone(ctx, u, true) }

// unitDone is UnitDone, saying why it didn't apply the request only with
// tell.
func (s *BookRequests) unitDone(ctx context.Context, u UnitState, tell bool) {
	p, ok := s.Store.GetProject(string(u.Project))
	if !ok || p.Status == StatusRemoved {
		return
	}
	s.unitDoneIn(ctx, p, u, tell)
}

// unitDoneIn is unitDone in u's project, p. It says in the request's
// conversation what it did, once the project's lock is let go.
func (s *BookRequests) unitDoneIn(ctx context.Context, p Project, u UnitState, tell bool) {
	model, err := s.model(ctx, p)
	if err != nil {
		s.log().Error("books requests: reading the books' model failed", "project", p.Name, "error", err.Error())
		return
	}
	id := RequestID(u)
	if rq, ok, err := UnitSpec(ctx, s.specs(), u); err == nil && ok {
		id = rq.ID
	}
	from := unitFrom(u)
	apply := s.applyDone
	if model == books.ModelTree {
		apply = s.applyDoneTree
	}
	if say := apply(ctx, p, id, tell); say != "" {
		s.post(p, id, from, say)
	}
}

// applyDone is unitDoneIn's change, under the project's lock: it applies
// request id and answers what to say in its conversation ("" for nothing).
// A failure to read or apply is logged; a refused apply only said.
func (s *BookRequests) applyDone(ctx context.Context, p Project, id string, tell bool) string {
	unlock, err := s.lock(ctx, p.ID)
	if err != nil {
		s.log().Warn("books requests: applying a done unit's request stopped", "project", p.Name, "request", id, "error", err.Error())
		return ""
	}
	defer unlock()
	rq, err := s.Books.Request(ctx, string(p.ID), id)
	if err != nil {
		if !errors.Is(err, books.ErrNotFound) {
			s.log().Error("books requests: reading the request failed", "project", p.Name, "request", id, "error", err.Error())
		}
		return ""
	}
	if !rq.State.Open() {
		return ""
	}
	tree, _, err := s.tree(ctx, string(p.ID))
	if err != nil {
		s.log().Error("books requests: reading the books failed", "project", p.Name, "request", id, "error", err.Error())
		return ""
	}
	if len(copiedBooks(p, requestPaths(tree, id))) > 0 {
		return "" // it applies when its build pull request merges
	}
	if rq.State != books.Approved && rq.State != books.Building {
		if tell {
			return fmt.Sprintf("Jam didn't apply request %s when %s was done: it's %s, not approved.", id, id, rq.State)
		}
		return ""
	}
	err = s.applyTree(ctx, p, tree, id, "")
	if err != nil {
		if _, refused := errors.AsType[*BookRequestError](err); !refused {
			s.log().Warn("books requests: applying a done unit's request failed", "project", p.Name, "request", id, "error", err.Error())
		}
		if tell {
			return fmt.Sprintf("Jam didn't apply request %s when %s was done: %v", id, id, err)
		}
		return ""
	}
	s.recheck(ctx, p)
	return fmt.Sprintf("Jam applied request %s, as %s is done: its text is the books' now.", id, id)
}

// WatchUnits applies the requests of units as they go done (UnitDone), and
// those their merged pull requests built (books_apply_merge.go), from the
// unit signals on bus, until ctx ends. A unit counts once each time it is
// seen go done. A github push signal has it follow at once the copies'
// manifests in the repo pushed (pushed), from a subscription of its own,
// taken in its own goroutine, so GitHub's signals never fill the unit
// signals' buffer. That goroutine only keeps the latest push of each repo's
// branch for a worker of its own, so a burst of pushes never fills the
// subscription's buffer either, while a push waits on GitHub or the lock. It sweeps every unit's merged pull requests, and
// follows every copy's manifest on the default branch, when it starts and
// every sweepEvery, for a merge or a push it missed or couldn't check.
// The units signalled, and the sweeps, are worked in a goroutine of their
// own, so the unit signals are drained while a change waits on its
// project's books lock or on GitHub: a unit signalled again before it is
// worked is worked once.
func (s *BookRequests) WatchUnits(ctx context.Context, bus signal.Bus) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	s.mu.Lock()
	s.started = time.Now()
	s.mu.Unlock()
	ch, cancel := bus.Subscribe(signal.Filter{Sources: []signal.Source{signal.SourceUnit}})
	defer cancel()
	pushes, cancelPushes := bus.Subscribe(signal.Filter{Sources: []signal.Source{signal.SourceGitHub}})
	defer cancelPushes()
	pq := &pushQueue{ready: make(chan struct{}, 1)}
	go s.workPushes(ctx, pq)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case sig, ok := <-pushes:
				if !ok {
					return
				}
				pq.add(sig)
			}
		}
	}()
	q := &unitQueue{ready: make(chan struct{}, 1)}
	go s.workUnits(ctx, q)
	for {
		select {
		case <-ctx.Done():
			return
		case sig, ok := <-ch:
			if !ok {
				return
			}
			if sig.Unit != nil {
				q.add(ident.ID(sig.Unit.Unit))
			}
		}
	}
}

// workUnits is WatchUnits' work: the sweeps, and the units signalled in q,
// in the order they were first signalled, until ctx ends.
func (s *BookRequests) workUnits(ctx context.Context, q *unitQueue) {
	s.sweepMerges(ctx)
	last := time.Now()
	sweep := time.NewTimer(s.sweepWait(last))
	defer sweep.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-sweep.C:
			if every, _ := s.sweepEvery(); !time.Now().Before(last.Add(every)) {
				s.sweepMerges(ctx)
				last = time.Now()
			}
			sweep.Reset(s.sweepWait(last))
		case <-q.ready:
			for _, unit := range q.take() {
				if ctx.Err() != nil {
					return
				}
				s.unitChanged(ctx, unit)
			}
		}
	}
}

// unitQueue is the units signalled and not yet worked, each once.
type unitQueue struct {
	mu    sync.Mutex
	units []ident.ID
	ready chan struct{} // holds a token while units isn't empty
}

// add queues unit, unless it is queued already.
func (q *unitQueue) add(unit ident.ID) {
	q.mu.Lock()
	if !slices.Contains(q.units, unit) {
		q.units = append(q.units, unit)
	}
	q.mu.Unlock()
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

// take empties the queue, answering what it held.
func (q *unitQueue) take() []ident.ID {
	q.mu.Lock()
	defer q.mu.Unlock()
	units := q.units
	q.units = nil
	return units
}

// workPushes follows the pushes in q (pushed), in the order their repo's
// branch was first pushed, until ctx ends.
func (s *BookRequests) workPushes(ctx context.Context, q *pushQueue) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-q.ready:
			for _, sig := range q.take() {
				if ctx.Err() != nil {
					return
				}
				s.pushed(ctx, sig)
			}
		}
	}
}

// pushQueue is the github pushes not yet followed: only the latest of each
// repo's branch, as following it lists every manifest commit before it.
type pushQueue struct {
	mu     sync.Mutex
	keys   []string                 // repo and ref, in the order first pushed
	latest map[string]signal.Signal // by key
	ready  chan struct{}            // holds a token while keys isn't empty
}

// add queues sig, a github push, in place of an earlier push of its repo's
// branch not yet taken. Another signal is dropped.
func (q *pushQueue) add(sig signal.Signal) {
	g := sig.GitHub
	if g == nil || g.Event != "push" {
		return
	}
	key := strings.ToLower(g.Repo) + " " + g.Ref
	q.mu.Lock()
	if q.latest == nil {
		q.latest = map[string]signal.Signal{}
	}
	if _, ok := q.latest[key]; !ok {
		q.keys = append(q.keys, key)
	}
	q.latest[key] = sig
	q.mu.Unlock()
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

// take empties the queue, answering what it held.
func (q *pushQueue) take() []signal.Signal {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]signal.Signal, 0, len(q.keys))
	for _, k := range q.keys {
		out = append(out, q.latest[k])
	}
	q.keys, q.latest = nil, nil
	return out
}

// unitChanged calls UnitDone when unit has gone done since it was last
// seen. A unit first seen done, that went done before WatchUnits started
// (Jam restarted since), still has its request applied, but Jam doesn't say
// again why it didn't.
func (s *BookRequests) unitChanged(ctx context.Context, unit ident.ID) {
	if s.Units == nil {
		return
	}
	u, ok := s.Units.Unit(unit)
	if !ok {
		return
	}
	s.mu.Lock()
	if s.done == nil {
		s.done = map[ident.ID]bool{}
	}
	was, seen := s.done[unit]
	s.done[unit] = u.Status == UnitDone
	before := !seen && !u.DoneAt.IsZero() && u.DoneAt.Before(s.started)
	s.mu.Unlock()
	if u.Status == UnitDone && !was {
		s.unitDone(ctx, u, !before)
	}
	s.unitMerges(ctx, u, false)
}
