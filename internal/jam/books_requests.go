package jam

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/signal"
)

// BookRequests makes a project's requests' lifecycle moves (the
// architecture book's books-lifecycle.md): create, edit, propose, approve,
// apply, and remove, for the editing tools' routes (squawks_books_requests.go)
// and the Jam app's (userui), on the block model (books_tree_requests.go,
// books_tree_land.go). Each change stores its result, runs Check, and sends
// a books signal; each move posts to the request's conversation, its parent
// unit's work log.
type BookRequests struct {
	Store Store
	Books books.Store
	Trees books.TreeStore // the block model's store; nil: no project is on it, so every request move is refused
	Units UnitStore       // finds a request's parent unit; nil: none is found, so create is refused
	Talk  BookTalk        // the conversation; nil: nothing is posted
	Bus   signal.Bus      // nil: no books signal
	// Publish publishes a public book's export after a landing that changed it (books_export_public.go); nil: nothing is published.
	Publish *ManualPublisher
	// Locks is the projects' books locks, shared with map_edit, the switch
	// to the block model, and the request builds; nil: the requests' own.
	Locks *BooksLocks
	Log   *slog.Logger

	mu      sync.Mutex
	done    map[ident.ID]bool // the units WatchUnits has seen done
	started time.Time         // when WatchUnits started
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
// offered on any approved request.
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

// recheck runs Check over the project's trees and stores it, then sends a
// books signal. A project not on the block model has nothing to check. A
// failure is logged: the change it follows is stored.
func (s *BookRequests) recheck(ctx context.Context, p Project) {
	model, err := s.model(ctx, p)
	if err == nil && model == books.ModelTree {
		err = s.checkTree(ctx, p)
	}
	if err != nil {
		s.log().Error("books requests: Check failed", "project", p.Name, "error", err.Error())
	}
}

// signalBooks sends the books signal for p.
func (s *BookRequests) signalBooks(p Project) {
	if s.Bus != nil {
		now := time.Now()
		s.Bus.Publish(signal.Signal{V: signal.Version, ID: fmt.Sprintf("books:%s:%d", p.ID, now.UnixNano()), At: now, Source: signal.SourceBooks,
			Books: &signal.Books{Project: string(p.ID)}})
	}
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

// tellAuthor posts body, a move w made on request rq, to its conversation
// for its author. An author that is a running session of p's is called in
// and named, which wakes it; a person, or a session that has ended, reads
// the post. A failure is logged.
func (s *BookRequests) tellAuthor(p Project, w BookWriter, rq books.TreeRequest, body string) {
	if s.Talk == nil || rq.Author == "" {
		return
	}
	u, ok := s.unit(p, rq.ID)
	if !ok {
		return
	}
	m := intercom.Squawk{ID: fmt.Sprintf("books:%s:author:%d", rq.ID, time.Now().UnixNano()), From: w.ID, Body: body, ContentType: intercom.ContentMarkdown}
	if label, ok := strings.CutPrefix(rq.Author, "session:"); ok {
		if author := s.runningSession(p, label); author != "" {
			if err := s.Talk.CallIntoUnit(u, w.ID, author); err != nil {
				s.log().Warn("books requests: calling the author in failed", "project", p.Name, "request", rq.ID, "error", err.Error())
			} else {
				m.Parts = []intercom.Part{intercom.MentionsPart([]ident.ID{author})}
			}
		}
	}
	if err := s.Talk.PostToUnit(u, m); err != nil {
		s.log().Warn("books requests: telling the author failed", "project", p.Name, "request", rq.ID, "error", err.Error())
	}
}

// runningSession is the id of p's session labelled label that is still
// running ("" when none is).
func (s *BookRequests) runningSession(p Project, label string) ident.ID {
	for _, inst := range s.Store.ListInstances() {
		switch inst.Phase {
		case PhaseGone, PhaseTerminating, PhaseLost:
			continue
		}
		if sessionLabel(inst) == label && SameProject(s.Store, inst.Project, string(p.ID)) {
			return ident.ID(inst.ActorID)
		}
	}
	return ""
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

// UnitDone applies u's spec (UnitSpec), now u is done: unit done is the
// only trigger that lands a request (books-lifecycle.md, "Applying"). A
// request it doesn't apply stays as it is, and Jam says why in its
// conversation.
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
	if model != books.ModelTree {
		return
	}
	id := RequestID(u)
	if rq, ok, err := UnitSpec(ctx, s.specs(), u); err == nil && ok {
		id = rq.ID
	}
	from := unitFrom(u)
	if say := s.applyDoneTree(ctx, p, id, tell); say != "" {
		s.post(p, id, from, say)
	}
}

// WatchUnits applies the requests of units as they go done (UnitDone),
// from the unit signals on bus, until ctx ends. A unit counts once each time
// it is seen go done. The units signalled are worked in a goroutine of their
// own, so the unit signals are drained while a change waits on its
// project's books lock: a unit signalled again before it is worked is
// worked once.
func (s *BookRequests) WatchUnits(ctx context.Context, bus signal.Bus) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	s.mu.Lock()
	s.started = time.Now()
	s.mu.Unlock()
	ch, cancel := bus.Subscribe(signal.Filter{Sources: []signal.Source{signal.SourceUnit}})
	defer cancel()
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

// workUnits is WatchUnits' work: the units signalled in q,
// in the order they were first signalled, until ctx ends.
func (s *BookRequests) workUnits(ctx context.Context, q *unitQueue) {
	for {
		select {
		case <-ctx.Done():
			return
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
}
