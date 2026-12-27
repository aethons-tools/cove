package jam

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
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

// reqFixture is a logsFixture (project acme, its unit ACME-7, the ticket
// session on it, of role impl) with books: help/start.md, and COV-1, an
// imported request inserting into it. impl writes requests, alice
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

func (f *reqFixture) ok(inst Instance, rest, body string) BookRequestRead {
	f.t.Helper()
	rec := f.do(inst, rest, body)
	if rec.Code != http.StatusOK {
		f.t.Fatalf("POST %s = %d %s", rest, rec.Code, rec.Body)
	}
	var out BookRequestRead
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

func (f *reqFixture) create() BookRequestRead {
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

func (f *reqFixture) page() string {
	f.t.Helper()
	pg, err := f.books.File(context.Background(), string(f.project.ID), "help", "start.md")
	if err != nil {
		f.t.Fatal(err)
	}
	return string(pg.Data)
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

// change writes request id's change of find, in start.md, to text into the
// store, as an edit does, and runs Check.
func (f *reqFixture) change(id, find, text string) {
	f.t.Helper()
	marked := strings.Replace(f.page(), find, ":mf-del["+find+"]{req="+id+"}:mf-ins["+text+"]{req="+id+"}", 1)
	f.write(id, func(e *books.RequestEdit) { e.Pages = []books.File{{Path: "help/start.md", Data: []byte(marked)}} })
}

// write writes an edit of request id into the store at its version now, and
// runs Check.
func (f *reqFixture) write(id string, edit func(*books.RequestEdit)) {
	f.t.Helper()
	ctx := context.Background()
	if _, err := f.books.UpdateRequest(ctx, string(f.project.ID), id, f.state(id).Version, func(e *books.RequestEdit) error {
		edit(e)
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
	f.rq.recheck(ctx, f.project)
}

func TestBookRequestCreate(t *testing.T) {
	f := newReqFixture(t)
	got := f.create()
	if got.ID != "ACME-7" || got.Lifecycle != books.Draft || got.Version != 1 || got.State == nil {
		t.Fatalf("create = %+v; want ACME-7, a draft at version 1, checked", got)
	}
	if !strings.Contains(got.RequestYML, "title: Seven") || !strings.Contains(got.RequestYML, "changelog: Says hi") {
		t.Errorf("request.yml = %q", got.RequestYML)
	}
	if rq := f.state("ACME-7"); rq.Author != "session:"+sessionLabel(f.ticket) {
		t.Errorf("author = %q", rq.Author)
	}
	f.signalled()
	if !f.posted("created request ACME-7") {
		t.Errorf("work log = %+v; want the move", f.log())
	}

	// By the unit's id, the same unit: it has a request now.
	f.refused(f.ticket, "/requests", `{"unit":"`+string(f.unit.ID)+`","title":"Again","changelog":"x"}`, http.StatusConflict)
	f.refused(f.ticket, "/requests", `{"unit":"ACME-99","title":"None","changelog":"x"}`, http.StatusNotFound)
	f.refused(f.ticket, "/requests", `{"unit":"ACME-7","title":"No changelog"}`, http.StatusBadRequest)
	f.refused(f.ticket, "/requests", `{"unit":`, http.StatusBadRequest)
	stranger := f.other
	stranger.Role = "reviewer"
	if r := f.refused(stranger, "/requests", `{"unit":"ACME-7","title":"x","changelog":"x"}`, http.StatusForbidden); !strings.Contains(r.Error, "books.writers") {
		t.Errorf("refusal = %q; want it to name books.writers", r.Error)
	}
}

func TestBookRequestEdit(t *testing.T) {
	f := newReqFixture(t)
	f.create()
	got := f.ok(f.ticket, "/requests/ACME-7/edit", `{"version":1,"ops":[{"op":"change","page":"help/start.md","find":"Hello.","text":"Hi."}]}`)
	if got.Version != 2 || got.Lifecycle != books.Draft {
		t.Fatalf("edit = %+v; want version 2, still a draft", got)
	}
	if page := f.page(); !strings.Contains(page, ":mf-del[Hello.]{req=ACME-7}:mf-ins[Hi.]{req=ACME-7}") || anchors.StripMarks(page) != anchors.StripMarks(reqStart) {
		t.Errorf("start.md = %q; want ACME-7's marks, its as-is text unchanged", page)
	}
	tree, _, _ := f.rq.tree(context.Background(), string(f.project.ID))
	if o := anchors.OverlayMarks(tree, []string{"ACME-7"}); !strings.Contains(o.Pages["help/start.md"], "Hi.") {
		t.Errorf("start.md with ACME-7 = %q; want Hi.", o.Pages["help/start.md"])
	}

	// An older version: 409, with the version now.
	if r := f.refused(f.ticket, "/requests/ACME-7/edit", `{"version":1,"ops":[{"op":"fields","title":"x"}]}`, http.StatusConflict); r.Version != 2 {
		t.Errorf("refusal = %+v; want version 2", r)
	}
	// An op the engine refuses: 422, naming it; nothing changes.
	r := f.refused(f.ticket, "/requests/ACME-7/edit", `{"version":2,"ops":[{"op":"fields","title":"y"},{"op":"change","page":"help/start.md","find":"Nowhere","text":"x"}]}`, http.StatusUnprocessableEntity)
	if !strings.Contains(r.Error, "op 2 (change)") {
		t.Errorf("refusal = %q; want it to name op 2", r.Error)
	}
	if rq := f.state("ACME-7"); rq.Version != 2 || strings.Contains(string(rq.Config), "title: y") {
		t.Errorf("ACME-7 after a refused edit = %+v; want it unchanged", rq)
	}
	f.refused(f.ticket, "/requests/ACME-7/edit", `{"version":2,"ops":[]}`, http.StatusBadRequest)
	f.refused(f.ticket, "/requests/ACME-9/edit", `{"version":1,"ops":[{"op":"fields","title":"x"}]}`, http.StatusNotFound)
	// The old model's ops are gone.
	f.refused(f.ticket, "/requests/ACME-7/edit", `{"version":2,"ops":[{"op":"reanchor","slot":"1"}]}`, http.StatusUnprocessableEntity)

	// An edit to an approved request returns it to proposed; a building
	// one takes no edit.
	ctx, pid := context.Background(), string(f.project.ID)
	for _, s := range []books.State{books.Proposed, books.Approved} {
		if _, err := f.books.SetRequestState(ctx, pid, "ACME-7", s); err != nil {
			t.Fatal(err)
		}
	}
	got = f.ok(f.ticket, "/requests/ACME-7/edit", `{"version":2,"ops":[{"op":"fields","changelog":"Says hi, edited"}]}`)
	if got.Lifecycle != books.Proposed || got.Version != 3 {
		t.Errorf("edit of an approved request = %+v; want proposed, version 3", got)
	}
	if !f.posted("so it's proposed again") {
		t.Errorf("work log = %+v; want the move back to proposed", f.log())
	}
	for _, s := range []books.State{books.Approved, books.Building} {
		if _, err := f.books.SetRequestState(ctx, pid, "ACME-7", s); err != nil {
			t.Fatal(err)
		}
	}
	if r := f.refused(f.ticket, "/requests/ACME-7/edit", `{"version":3,"ops":[{"op":"fields","title":"z"}]}`, http.StatusConflict); !strings.Contains(r.Error, "building") {
		t.Errorf("refusal = %q; want it to say the request is building", r.Error)
	}
}

// An edit in the text an after request adds writes its marks in that
// request's mf-ins.
func TestBookRequestEditInAnotherRequest(t *testing.T) {
	f := newReqFixture(t)
	f.create()
	f.ok(f.ticket, "/requests/ACME-7/edit", `{"version":1,"ops":[{"op":"fields","after":["COV-1"]},`+
		`{"op":"change","in":"COV-1","find":"Welcome.","text":"Welcome back."}]}`)
	if page := f.page(); !strings.Contains(page, ":::mf-ins{req=COV-1}\n:mf-del[Welcome.]{req=ACME-7}:mf-ins[Welcome back.]{req=ACME-7}\n:::") {
		t.Errorf("start.md = %q; want ACME-7's marks in COV-1's mf-ins", page)
	}
	if s := f.state("ACME-7"); s.Check == nil || s.Check.Errors > 0 || len(s.Check.NotAfter) > 0 || !slices.Equal(s.Check.BlockedBy, []string{"COV-1"}) {
		t.Errorf("ACME-7's Check = %+v; want it only after COV-1", s.Check)
	}
}

// The front op writes a front entry, with the field's as-is value as its
// was; a null text deletes the field.
func TestBookRequestEditFront(t *testing.T) {
	f := newReqFixture(t)
	f.create()
	got := f.ok(f.ticket, "/requests/ACME-7/edit", `{"version":1,"ops":[{"op":"front","page":"help/start.md","field":"summary","text":"Where to start."}]}`)
	if want := "front:\n  help/start.md:\n    summary:\n      text: |-\n        Where to start.\n"; !strings.Contains(got.RequestYML, want) {
		t.Errorf("request.yml = %q; want %q in it", got.RequestYML, want)
	}
	got = f.ok(f.ticket, "/requests/ACME-7/edit", `{"version":2,"ops":[{"op":"front","page":"help/start.md","field":"summary","text":null}]}`)
	if strings.Contains(got.RequestYML, "front:") {
		t.Errorf("request.yml = %q; want no front entry", got.RequestYML)
	}
	f.refused(f.ticket, "/requests/ACME-7/edit", `{"version":3,"ops":[{"op":"front","page":"help/start.md","field":"summary","text":null}]}`, http.StatusUnprocessableEntity)
}

// A block insert writes a container mf-ins, keeping the page's as-is text.
func TestBookRequestEditBlockInsert(t *testing.T) {
	f := newReqFixture(t)
	f.create()
	f.ok(f.ticket, "/requests/ACME-7/edit", `{"version":1,"ops":[{"op":"insert","page":"help/start.md","find":"Hello.","text":"A new paragraph.\n"}]}`)
	if page := f.page(); !strings.Contains(page, ":::mf-ins{req=ACME-7}\n\nA new paragraph.\n\n:::") {
		t.Errorf("start.md = %q; want ACME-7's container mf-ins", page)
	}
}

func TestBookRequestProposeAsksTheReviewer(t *testing.T) {
	f := newReqFixture(t)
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

func TestBookRequestApprove(t *testing.T) {
	f := newReqFixture(t)
	ctx := context.Background()
	f.create()
	f.change("ACME-7", "Hello.", "Hi.")
	if _, err := f.rq.Approve(ctx, f.project, f.alicePerson(), "ACME-7", 2); !refusedWith(err, http.StatusConflict) {
		t.Errorf("approving a draft = %v; want 409", err)
	}
	f.ok(f.ticket, "/requests/ACME-7/propose", "")
	if _, err := f.rq.Approve(ctx, f.project, SessionWriter(f.ticket), "ACME-7", 2); !refusedWith(err, http.StatusForbidden) {
		t.Errorf("a session approving = %v; want 403", err)
	}
	if _, err := f.rq.Approve(ctx, f.project, PersonWriter(f.bob.ID, f.bob.Name), "ACME-7", 2); !refusedWith(err, http.StatusForbidden) {
		t.Errorf("bob, no approver, approving = %v; want 403", err)
	}
	// The version is required.
	if _, err := f.rq.Approve(ctx, f.project, f.alicePerson(), "ACME-7", 0); !refusedWith(err, http.StatusBadRequest) {
		t.Errorf("approving without a version = %v; want 400", err)
	}
	// Approving a version the approver didn't read: 409, with the version now.
	if _, err := f.rq.Approve(ctx, f.project, f.alicePerson(), "ACME-7", 1); !refusedWith(err, http.StatusConflict) {
		t.Errorf("approving version 1 of version 2 = %v; want 409", err)
	}
	rq, err := f.rq.Approve(ctx, f.project, f.alicePerson(), "ACME-7", 2)
	if err != nil || rq.State != books.Approved {
		t.Fatalf("approve = %+v, %v", rq, err)
	}
	if !f.posted("user:alice approved request ACME-7") {
		t.Errorf("work log = %+v; want the approval", f.log())
	}
}

// Approving is refused while Check has an error in the request.
func TestBookRequestApproveRefusedOnCheckErrors(t *testing.T) {
	f := newReqFixture(t)
	ctx, pid := context.Background(), string(f.project.ID)
	f.create()
	f.ok(f.ticket, "/requests/ACME-7/propose", "")
	findings := []books.Finding{{Level: "error", Code: "bad-request", Request: "ACME-7", File: "metafore/requests/ACME-7/request.yml", Message: "broken"}}
	if err := f.books.SetCheck(ctx, pid, findings, nil); err != nil {
		t.Fatal(err)
	}
	_, err := f.rq.Approve(ctx, f.project, f.alicePerson(), "ACME-7", f.state("ACME-7").Version)
	be, ok := errors.AsType[*BookRequestError](err)
	if !ok || be.Status != http.StatusConflict || len(be.Findings) != 1 {
		t.Fatalf("approve = %v; want 409 with the finding", err)
	}
	if f.state("ACME-7").State != books.Proposed {
		t.Error("a refused approval moved the request")
	}
}

func TestBookRequestApply(t *testing.T) {
	f := newReqFixture(t)
	ctx, pid := context.Background(), string(f.project.ID)
	alice := f.alicePerson()
	f.create()
	f.change("ACME-7", "Hello.", "Hi.")
	f.ok(f.ticket, "/requests/ACME-7/propose", "")
	if _, err := f.rq.Apply(ctx, f.project, alice, "ACME-7"); !refusedWith(err, http.StatusConflict) {
		t.Errorf("applying a proposed request = %v; want 409", err)
	}
	if _, err := f.rq.Approve(ctx, f.project, alice, "ACME-7", f.state("ACME-7").Version); err != nil {
		t.Fatal(err)
	}
	if _, err := f.rq.Apply(ctx, f.project, SessionWriter(f.ticket), "ACME-7"); !refusedWith(err, http.StatusForbidden) {
		t.Errorf("a session applying = %v; want 403", err)
	}
	rq, err := f.rq.Apply(ctx, f.project, alice, "ACME-7")
	if err != nil || rq.State != books.Applied {
		t.Fatalf("apply = %+v, %v", rq, err)
	}
	if page := f.page(); strings.Contains(page, "ACME-7") || !strings.Contains(page, "Hi.") || !strings.Contains(page, "req=COV-1") {
		t.Errorf("start.md = %q; want ACME-7's text in place, COV-1's mark kept", page)
	}
	revs, _ := f.books.Revisions(ctx, pid, "help", "start.md")
	if last := revs[len(revs)-1]; len(revs) != 2 || last.Request != "ACME-7" || last.Commit != "" {
		t.Errorf("revisions = %+v; want a second, by ACME-7, with no commit", revs)
	}
	if !f.posted("applied request ACME-7") {
		t.Errorf("work log = %+v; want the move", f.log())
	}
}

func TestBookRequestRemove(t *testing.T) {
	f := newReqFixture(t)
	ctx := context.Background()
	f.create()
	f.change("ACME-7", "Hello.", "Hi.")
	// Another writer may not remove the ticket session's draft.
	if r := f.refused(f.other, "/requests/ACME-7/remove", "", http.StatusForbidden); !strings.Contains(r.Error, "draft you created") {
		t.Errorf("refusal = %q", r.Error)
	}
	got := f.ok(f.ticket, "/requests/ACME-7/remove", "")
	if got.Lifecycle != books.Removed {
		t.Fatalf("remove = %+v", got)
	}
	if page := f.page(); page != reqStart {
		t.Errorf("start.md = %q; want ACME-7's marks taken out", page)
	}
	if !f.posted("removed request ACME-7") {
		t.Errorf("work log = %+v; want the move", f.log())
	}
	f.refused(f.ticket, "/requests/ACME-7/remove", "", http.StatusConflict)

	// A session removes only its own draft; an approver removes any
	// open request.
	if r := f.refused(f.ticket, "/requests/COV-1/remove", "", http.StatusForbidden); r.Error == "" {
		t.Error("no reason")
	}
	if _, err := f.rq.Remove(ctx, f.project, PersonWriter(f.bob.ID, f.bob.Name), "COV-1"); !refusedWith(err, http.StatusForbidden) {
		t.Errorf("bob removing COV-1 = %v; want 403", err)
	}
	if rq, err := f.rq.Remove(ctx, f.project, f.alicePerson(), "COV-1"); err != nil || rq.State != books.Removed {
		t.Errorf("alice removing COV-1 = %+v, %v", rq, err)
	}
	if page := f.page(); strings.Contains(page, "COV-1") {
		t.Errorf("start.md = %q; want COV-1's mark taken out", page)
	}
}

// A request is refused removal while another open request is after it.
func TestBookRequestRemoveRefusedWhileAfter(t *testing.T) {
	f := newReqFixture(t)
	f.create()
	f.write("ACME-7", func(e *books.RequestEdit) { e.Config = []byte("title: Seven\nchangelog: Says hi\nafter:\n  - COV-1\n") })
	if _, err := f.rq.Remove(context.Background(), f.project, f.alicePerson(), "COV-1"); !refusedWith(err, http.StatusConflict) {
		t.Errorf("removing COV-1, which ACME-7 is after = %v; want 409", err)
	}
}

func TestBookRequestUnitDone(t *testing.T) {
	f := newReqFixture(t)
	ctx := context.Background()
	f.create()
	f.change("ACME-7", "Hello.", "Hi.")
	u, _ := f.units.Unit(f.unit.ID)

	// A draft isn't applied; Jam says why.
	f.rq.UnitDone(ctx, u)
	if f.state("ACME-7").State != books.Draft || !f.posted("didn't apply request ACME-7") {
		t.Fatalf("UnitDone on a draft: %s, work log %+v", f.state("ACME-7").State, f.log())
	}
	f.ok(f.ticket, "/requests/ACME-7/propose", "")
	if _, err := f.rq.Approve(ctx, f.project, f.alicePerson(), "ACME-7", f.state("ACME-7").Version); err != nil {
		t.Fatal(err)
	}
	f.rq.UnitDone(ctx, u)
	if f.state("ACME-7").State != books.Applied || !f.posted("Jam applied request ACME-7") {
		t.Errorf("UnitDone on an approved request: %s, work log %+v", f.state("ACME-7").State, f.log())
	}
	if page := f.page(); !strings.Contains(page, "Hi.") {
		t.Errorf("start.md = %q; want ACME-7 applied", page)
	}
}

// requestsFail is a books store whose Requests fails, in a View too, so
// reading the books' tree fails.
type requestsFail struct{ books.Store }

func (requestsFail) Requests(context.Context, string) ([]books.Request, error) {
	return nil, errors.New("store down")
}

func (s requestsFail) View(ctx context.Context, project string, read func(books.Reader) error) error {
	return s.Store.View(ctx, project, func(r books.Reader) error { return read(requestsFailReader{r}) })
}

type requestsFailReader struct{ books.Reader }

func (requestsFailReader) Requests(context.Context, string) ([]books.Request, error) {
	return nil, errors.New("store down")
}

// UnitDone logs a failure to read the books, and applies nothing.
func TestBookRequestUnitDoneLogsATreeFailure(t *testing.T) {
	f := newReqFixture(t)
	ctx := context.Background()
	f.create()
	f.ok(f.ticket, "/requests/ACME-7/propose", "")
	if _, err := f.rq.Approve(ctx, f.project, f.alicePerson(), "ACME-7", f.state("ACME-7").Version); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	f.rq.Log = slog.New(slog.NewTextHandler(&logs, nil))
	f.rq.Books = requestsFail{f.books}
	u, _ := f.units.Unit(f.unit.ID)
	f.rq.UnitDone(ctx, u)
	if !strings.Contains(logs.String(), "reading the books failed") || !strings.Contains(logs.String(), "store down") {
		t.Errorf("log = %q; want the failure", logs.String())
	}
	if f.state("ACME-7").State != books.Approved {
		t.Errorf("state = %s; want approved", f.state("ACME-7").State)
	}
}

// WatchUnits calls UnitDone once as a unit goes done.
func TestBookRequestWatchUnits(t *testing.T) {
	f := newReqFixture(t)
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
	f := newReqFixture(t)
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
	reader := &BookReader{Store: f.books}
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

// A request in a book that once had a generated copy lands on unit done
// like any other (books-lifecycle.md, "Applying").
func TestBookRequestUnitDoneAppliesACopiedBook(t *testing.T) {
	f := newReqFixture(t)
	ctx := context.Background()
	f.create()
	f.change("ACME-7", "Hello.", "Hi.")
	f.ok(f.ticket, "/requests/ACME-7/propose", "")
	if _, err := f.rq.Approve(ctx, f.project, f.alicePerson(), "ACME-7", f.state("ACME-7").Version); err != nil {
		t.Fatal(err)
	}
	copied := f.project
	copied.Books.Copies = map[string]BookCopy{"help": {Repo: "acme/app", Path: "docs/help"}}
	u, _ := f.units.Unit(f.unit.ID)
	f.rq.unitDoneIn(ctx, copied, u, true)
	if got := f.state("ACME-7").State; got != books.Applied {
		t.Errorf("state %s, want applied: work log %+v", got, f.log())
	}
	if !strings.Contains(f.page(), "Hi.") {
		t.Errorf("start.md = %q; want ACME-7 applied", f.page())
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
	f := newReqFixture(t)
	f.create()
	f.change("ACME-7", "Hello.", "Hi.")
	f.ok(f.ticket, "/requests/ACME-7/propose", "")
	if _, err := f.rq.Approve(context.Background(), f.project, f.alicePerson(), "ACME-7", f.state("ACME-7").Version); err != nil {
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
	if got := f.state("ACME-7").State; got != books.Approved {
		t.Errorf("a push changed ACME-7 to %s; want approved", got)
	}
}

// A unit that went done before WatchUnits started (Jam restarted) has its
// request applied, but Jam doesn't say again why it didn't.
func TestBookRequestWatchUnitsAfterARestart(t *testing.T) {
	f := newReqFixture(t)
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
	f := newReqFixture(t)
	unlock, err := f.rq.lock(context.Background(), f.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	ran := make(chan error, 1)
	go func() {
		_, err := f.rq.Remove(context.Background(), f.project, f.alicePerson(), "COV-1")
		ran <- err
	}()
	select {
	case <-ran:
		t.Fatal("Remove ran while another change held the project's lock")
	case <-time.After(50 * time.Millisecond):
	}
	unlock()
	if err := <-ran; err != nil {
		t.Fatal(err)
	}
}

// Approving a request moves it to building when a unit under its parent
// started while it was proposed: approving sends no unit signal.
func TestBookRequestApproveStartedUnit(t *testing.T) {
	f := newReqFixture(t)
	ctx := context.Background()
	f.create()
	f.ok(f.ticket, "/requests/ACME-7/propose", "")
	child, err := f.units.Create(ctx, f.project.ID, &UnitRef{Connection: "linear", Key: "ACME-8"}, false)
	if err != nil {
		t.Fatal(err)
	}
	started, parent := UnitInProgress, f.unit.ID
	if _, err := f.units.Append(ctx, child.ID, NewUnitEvent("linear", time.Now(), IssueObservedData{Updated: time.Now(), Status: &started, Parent: &parent})); err != nil {
		t.Fatal(err)
	}
	rq, err := f.rq.Approve(ctx, f.project, f.alicePerson(), "ACME-7", f.state("ACME-7").Version)
	if err != nil || rq.State != books.Building {
		t.Fatalf("approve = %s, %v; want building", rq.State, err)
	}
}
