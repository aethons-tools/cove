package jam

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/signal/signaltest"
)

// c1 is a commit id, as the books tests name one.
var c1 = strings.Repeat("1", 40)

// reqFixture is a logsFixture (project acme, its unit ACME-7, the ticket
// session on it, of role impl) with a marks set: help/start.md, and COV-1,
// an imported request inserting into it, which a project still on marks
// keeps read-only (newTreeFixture switches it). impl writes requests, alice
// approves, and role reviewer's standing session rev reviews.
type reqFixture struct {
	*logsFixture
	books    *books.Mem
	rq       *BookRequests
	w        *BookRequestWrites
	sigs     <-chan signal.Signal
	reviewer ident.ID
	other    Instance // a session of role impl, on no unit
}

const reqStart = "# Start\n\nHello.\n\n:::mf-ins{req=COV-1}\nWelcome.\n:::\n"

func newReqFixture(t *testing.T) *reqFixture {
	t.Helper()
	f := &reqFixture{logsFixture: newLogsFixture(t), books: books.NewMem(anchors.StripMarks)}
	ctx := context.Background()
	if err := f.store.PutRole("acme", Role{Name: "reviewer", Allocation: RoleAllocation{Standing: []StandingSession{{Name: "rev"}}}}); err != nil {
		t.Fatal(err)
	}
	f.reviewer = ident.ID(SeedStandingSession(f.store, "acme", "reviewer", "rev"))
	if err := f.store.SetProjectBooks("acme", ProjectBooks{Writers: []string{"impl"}, Reviewer: "reviewer", Approvers: []ident.ID{f.alice.ID}}); err != nil {
		t.Fatal(err)
	}
	f.project, _ = f.store.GetProject("acme")
	set := books.Set{
		Commit: c1,
		Books: []books.BookFiles{{Book: books.Book{Name: "help", Folder: "help", Config: []byte("name: help\n")}, Files: []books.File{
			{Path: "start.md", Data: []byte(reqStart)},
		}}},
		Requests: []books.Request{{ID: "COV-1", Config: []byte("title: One\nchangelog: Welcomes\n")}},
	}
	if _, err := f.books.Replace(ctx, string(f.project.ID), set); err != nil {
		t.Fatal(err)
	}
	bus := signaltest.Bus(t)
	sigs, cancel := bus.Subscribe(signal.Filter{Sources: []signal.Source{signal.SourceBooks}})
	t.Cleanup(cancel)
	f.sigs = sigs
	f.rq = &BookRequests{Store: f.store, Books: f.books, Units: f.units, Talk: f.ic, Bus: bus}
	f.w = &BookRequestWrites{Requests: f.rq}
	f.other = Instance{ActorID: string(ident.New(ident.Session)), Project: "acme", Role: "impl", Name: "other", Phase: PhaseLive}
	return f
}

// do serves a POST to /squawks/books{rest} for inst.
func (f *reqFixture) do(inst Instance, rest, body string) *httptest.ResponseRecorder {
	f.t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/squawks/books"+rest, strings.NewReader(body))
	if !f.w.Serve(rec, req, inst, f.project, rest) {
		f.t.Fatalf("Serve didn't take %s", rest)
	}
	return rec
}

func (f *reqFixture) ok(inst Instance, rest, body string) TreeRequestRead {
	f.t.Helper()
	rec := f.do(inst, rest, body)
	if rec.Code != http.StatusOK {
		f.t.Fatalf("POST %s = %d %s", rest, rec.Code, rec.Body)
	}
	var out TreeRequestRead
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		f.t.Fatal(err)
	}
	return out
}

// refused asserts a POST is refused with code, and returns the refusal.
func (f *reqFixture) refused(inst Instance, rest, body string, code int) BookRequestRefusal {
	f.t.Helper()
	rec := f.do(inst, rest, body)
	if rec.Code != code {
		f.t.Fatalf("POST %s = %d %s; want %d", rest, rec.Code, rec.Body, code)
	}
	var out BookRequestRefusal
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f *reqFixture) create() TreeRequestRead {
	f.t.Helper()
	return f.ok(f.ticket, "/requests", `{"unit":"ACME-7","title":"Seven","changelog":"Says hi"}`)
}

// alice is alice, an approver, writing in the app.
func (f *reqFixture) alicePerson() BookWriter { return PersonWriter(f.alice.ID, f.alice.Name) }

// log is ACME-7's work log's entries.
func (f *reqFixture) log() []intercom.Squawk {
	f.t.Helper()
	u, _ := f.units.Unit(f.unit.ID)
	if u.Log == "" {
		return nil
	}
	return f.logsFixture.log.ChannelSince(u.Log, 0, 100)
}

// posted reports whether ACME-7's work log has an entry containing text.
func (f *reqFixture) posted(text string) bool {
	return slices.ContainsFunc(f.log(), func(m intercom.Squawk) bool { return strings.Contains(m.Body, text) })
}

func (f *reqFixture) state(id string) books.Request {
	f.t.Helper()
	rq, err := f.books.Request(context.Background(), string(f.project.ID), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return rq
}

func (f *reqFixture) signalled() {
	f.t.Helper()
	select {
	case s := <-f.sigs:
		if s.Books == nil || s.Books.Project != string(f.project.ID) {
			f.t.Errorf("signal = %+v; want acme's books", s)
		}
	case <-time.After(2 * time.Second):
		f.t.Error("no books signal")
	}
}

// bookRequestWrites is every editing route, with a body it takes.
var bookRequestWrites = map[string]string{
	"/requests":               `{"unit":"ACME-7","title":"Seven","changelog":"Says hi"}`,
	"/requests/COV-1/edit":    `{"version":1,"ops":[{"op":"fields","title":"x"}]}`,
	"/requests/COV-1/propose": ``,
	"/requests/COV-1/remove":  ``,
	"/specs/ACME-7/edit":      `{"version":0,"ops":[{"op":"fields","title":"Seven"}]}`,
	"/specs/ACME-7/propose":   ``,
	"/specs/ACME-7/remove":    ``,
}

// A project still on marks has no requests to write: every editing route
// answers the "aren't on the block model yet" refusal.
func TestBookRequestWritesRefusedOnMarks(t *testing.T) {
	f := newReqFixture(t)
	f.rq.Trees = f.books
	for rest, body := range bookRequestWrites {
		if r := f.refused(f.ticket, rest, body, http.StatusConflict); r.Error != errNotTreeText {
			t.Errorf("POST %s refusal = %q; want %q", rest, r.Error, errNotTreeText)
		}
	}
	if _, err := f.books.Request(context.Background(), string(f.project.ID), "ACME-7"); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("a refused create left request ACME-7: %v", err)
	}
}

// A project with no books in Jam has no requests to write: every editing
// route answers the jam books put-book guidance.
func TestBookRequestWritesRefusedWithNoBooks(t *testing.T) {
	f := newReqFixture(t)
	f.rq.Trees = books.NewMem(nil) // no book set for acme
	want := "project acme has no books in Jam yet: an operator starts them with jam books put-book"
	for rest, body := range bookRequestWrites {
		if r := f.refused(f.ticket, rest, body, http.StatusConflict); r.Error != want {
			t.Errorf("POST %s refusal = %q; want %q", rest, r.Error, want)
		}
	}
}

// Proposing asks the reviewer in the request's conversation.
func TestBookRequestProposeAsksTheReviewer(t *testing.T) {
	f := newTreeFixture(t)
	f.create()
	if got := f.ok(f.ticket, "/requests/ACME-7/propose", ""); got.Lifecycle != books.Proposed {
		t.Fatalf("propose = %+v", got)
	}
	u, _ := f.units.Unit(f.unit.ID)
	if !isMember(f.store, u.Log, f.reviewer) {
		t.Fatal("the reviewer's standing session wasn't called into the conversation")
	}
	asked := slices.ContainsFunc(f.log(), func(m intercom.Squawk) bool {
		return strings.Contains(m.Body, "Please review request ACME-7") && slices.Contains(intercom.Mentions(m), f.reviewer)
	})
	if !asked || !f.posted("proposed request ACME-7") {
		t.Errorf("work log = %+v; want the move and a review asked of the reviewer", f.log())
	}
	f.refused(f.ticket, "/requests/ACME-7/propose", "", http.StatusConflict)
}

// WatchUnits calls UnitDone once as a unit goes done.
func TestBookRequestWatchUnits(t *testing.T) {
	f := newTreeFixture(t)
	ctx := context.Background()
	f.create()
	u, _ := f.units.Unit(f.unit.ID)
	f.rq.unitChanged(ctx, u.ID)
	if f.posted("didn't apply") {
		t.Fatal("UnitDone ran for a unit that isn't done")
	}
	done, now := UnitDone, time.Now()
	obs := NewUnitEvent("linear", now, IssueObservedData{Updated: now, Status: &done})
	obs.ID = ObservedEventID(string(f.tracker.ID), "iss-7", now)
	if _, err := f.units.Append(ctx, u.ID, obs); err != nil {
		t.Fatal(err)
	}
	f.rq.unitChanged(ctx, u.ID)
	f.rq.unitChanged(ctx, u.ID)
	n := 0
	for _, m := range f.log() {
		if strings.Contains(m.Body, "didn't apply") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("UnitDone posted %d times; want once: %+v", n, f.log())
	}
}

func refusedWith(err error, status int) bool {
	be, ok := errors.AsType[*BookRequestError](err)
	return ok && be.Status == status
}

// The editing tools' routes are the POSTs under /requests; the reading
// route keeps GET /requests/{id}.
func TestBookRequestRoutes(t *testing.T) {
	f := newTreeFixture(t)
	for _, rest := range []string{"/pages", "/requests/COV-1/approve", "/requests/COV-1/edit/x", "/requestsx", "/map"} {
		if f.w.Serve(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/squawks/books"+rest, nil), f.ticket, f.project, rest) {
			t.Errorf("Serve took %s", rest)
		}
	}
	rec := httptest.NewRecorder()
	if !f.w.Serve(rec, httptest.NewRequest(http.MethodGet, "/squawks/books/requests/COV-1/edit", nil), f.ticket, f.project, "/requests/COV-1/edit") ||
		rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET …/edit = %d; want 405", rec.Code)
	}
	reader := &BookReader{Store: f.books, Trees: f.books}
	for rest, want := range map[string]bool{"/requests/COV-1": true, "/requests/COV-1/edit": false, "/requests": false} {
		if got := reader.ServeRead(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/squawks/books"+rest, nil), string(f.project.ID), rest); got != want {
			t.Errorf("ServeRead(%s) = %v; want %v", rest, got, want)
		}
	}
	rec = httptest.NewRecorder()
	(&BookRequestWrites{}).Serve(rec, httptest.NewRequest(http.MethodPost, "/squawks/books/requests", strings.NewReader("{}")), f.ticket, f.project, "/requests")
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("with no BookRequests = %d; want 503", rec.Code)
	}
}

// recordingBus is a bus that records the filters subscribed to it.
type recordingBus struct {
	*signal.Hub
	mu      sync.Mutex
	filters []signal.Filter
}

func (b *recordingBus) Subscribe(f signal.Filter) (<-chan signal.Signal, func()) {
	b.mu.Lock()
	b.filters = append(b.filters, f)
	b.mu.Unlock()
	return b.Hub.Subscribe(f)
}

// A github push applies nothing and isn't subscribed to.
func TestBookRequestWatchUnitsIgnoresPushes(t *testing.T) {
	f := newTreeFixture(t)
	f.proposeSeven()
	if _, err := f.approveSeven(); err != nil {
		t.Fatal(err)
	}
	bus := &recordingBus{Hub: signaltest.Bus(t)}
	ctx, stop := context.WithCancel(context.Background())
	finished := make(chan struct{})
	go func() { f.rq.WatchUnits(ctx, bus); close(finished) }()
	t.Cleanup(func() { stop(); <-finished })

	deadline := time.Now().Add(5 * time.Second)
	for {
		bus.mu.Lock()
		n := len(bus.filters)
		bus.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("WatchUnits never subscribed")
		}
		time.Sleep(time.Millisecond)
	}
	bus.Publish(signal.Signal{V: 1, ID: "gh:push1", At: time.Now(), Source: signal.SourceGitHub, Connection: "gh", GitHub: &signal.GitHub{Repo: "acme/app", Event: "push", Ref: "refs/heads/main", SHA: "abc"}})
	time.Sleep(50 * time.Millisecond)

	bus.mu.Lock()
	defer bus.mu.Unlock()
	for _, flt := range bus.filters {
		if slices.Contains(flt.Sources, signal.SourceGitHub) {
			t.Errorf("WatchUnits subscribed to github signals: %+v", flt)
		}
	}
	if got := f.treeRequest("ACME-7").State; got != books.Approved {
		t.Errorf("a push changed ACME-7 to %s; want approved", got)
	}
}

// A unit that went done before WatchUnits started (Jam restarted) has its
// request applied, but Jam doesn't say again why it didn't.
func TestBookRequestWatchUnitsAfterARestart(t *testing.T) {
	f := newTreeFixture(t)
	ctx := context.Background()
	f.create()
	done, past := UnitDone, time.Now().Add(-time.Hour)
	obs := NewUnitEvent("linear", past, IssueObservedData{Updated: past, Status: &done, DoneAt: &past})
	obs.ID = ObservedEventID(string(f.tracker.ID), "iss-7", past)
	if _, err := f.units.Append(ctx, f.unit.ID, obs); err != nil {
		t.Fatal(err)
	}
	f.rq.started = time.Now()
	f.rq.unitChanged(ctx, f.unit.ID)
	if f.posted("didn't apply") {
		t.Errorf("work log = %+v; want nothing said again after a restart", f.log())
	}
}

// Each change holds its project's lock from reading the books to writing
// them, so no other change lands in between.
func TestBookRequestChangesHoldTheProjectLock(t *testing.T) {
	f := newTreeFixture(t)
	f.create()
	unlock, err := f.rq.lock(context.Background(), f.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	ran := make(chan error, 1)
	go func() {
		_, err := f.rq.TreeRemove(context.Background(), f.project, f.alicePerson(), "ACME-7")
		ran <- err
	}()
	select {
	case <-ran:
		t.Fatal("TreeRemove ran while another change held the project's lock")
	case <-time.After(50 * time.Millisecond):
	}
	unlock()
	if err := <-ran; err != nil {
		t.Fatal(err)
	}
}
