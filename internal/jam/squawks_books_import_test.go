package jam

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/signal/signaltest"
	"github.com/aethons-tools/cove/internal/tracker"
)

// fakeHistory is a default branch's history, oldest first.
type fakeHistory struct {
	commits []string
	err     error
}

func (f *fakeHistory) OnDefaultBranch(_ context.Context, _ ProjectRepo, c string) (bool, error) {
	return slices.Contains(f.commits, c), f.err
}

func (f *fakeHistory) Descends(_ context.Context, _ ProjectRepo, base, c string) (bool, error) {
	b, i := slices.Index(f.commits, base), slices.Index(f.commits, c)
	return b >= 0 && i >= b, f.err
}

var (
	c1 = strings.Repeat("1", 40)
	c2 = strings.Repeat("2", 40)
	c3 = strings.Repeat("3", 40)
)

type importFixture struct {
	st    *MemStore
	books *books.Mem
	hist  *fakeHistory
	h     *BooksImport
	sigs  <-chan signal.Signal
	app   Project
}

func newImportFixture(t *testing.T) *importFixture {
	t.Helper()
	files := map[string]string{
		"connections/gh.yml":             "kind: connection\nversion: 1\nservice: github\ncred: gh-pat\n",
		"projects/app/project.yml":       "kind: project\nversion: 1\nrepos:\n  - {repo: acme/app, connection: gh}\nbooks:\n  importers: [editor]\n  writers: [editor]\n",
		"projects/app/roles/editor.yml":  "kind: role\nversion: 1\n",
		"projects/app/roles/coder.yml":   "kind: role\nversion: 1\n",
		"projects/bare/project.yml":      "kind: project\nversion: 1\nbooks:\n  importers: [editor]\n",
		"projects/bare/roles/editor.yml": "kind: role\nversion: 1\n",
	}
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	// A synchronous bus: a signal is on sigs when the import answers.
	bus := &unitBus{ch: make(chan signal.Signal, 64)}
	f := &importFixture{st: st, books: books.NewMem(anchors.StripMarks), hist: &fakeHistory{commits: []string{c1, c2}}, sigs: bus.ch}
	f.h = NewBooksImport(st, f.books, f.hist, bus, nil, nil)
	f.app, _ = st.GetProject("app")
	return f
}

func importBundle(commit string) books.Bundle {
	return books.Bundle{
		Commit: commit,
		Books: map[string]books.BundleDir{"help": {Files: map[string][]byte{
			"book.yml": []byte("name: help\ntitle: Help\n"),
			"nav.md":   []byte("* [A](a.md)\n* [B](b.md)\n"),
			"a.md":     []byte("# A\n\nOne.\n"),
			"b.md":     []byte("# B\n\nTwo.\n"),
		}}},
		Requests: map[string]books.BundleDir{"COV-1": {Files: map[string][]byte{"request.yml": []byte("title: T\n")}}},
		Map:      "title: App\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 1]}\n",
	}
}

func (f *importFixture) post(t *testing.T, project, role string, body io.Reader) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/squawks/books/import", body)
	w := httptest.NewRecorder()
	f.h.Handle(w, r, Instance{ActorID: "act_1", Project: project, Role: role})
	return w
}

func (f *importFixture) postBundle(t *testing.T, role string, b books.Bundle) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return f.post(t, "app", role, bytes.NewReader(body))
}

func importOK(t *testing.T, w *httptest.ResponseRecorder) BooksImportResult {
	t.Helper()
	var res BooksImportResult
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &res) != nil {
		t.Fatalf("import = %d %s, want 200", w.Code, w.Body)
	}
	return res
}

// noImportSignal fails the test if the import published a signal: the
// fixture's bus is synchronous, so one sent is on ch already.
func noImportSignal(t *testing.T, ch <-chan signal.Signal) {
	t.Helper()
	select {
	case s := <-ch:
		t.Fatalf("unexpected signal %+v", s)
	default:
	}
}

// expectRefusal checks the answer's code and error text, and that the
// refused import changed nothing.
func (f *importFixture) expectRefusal(t *testing.T, w *httptest.ResponseRecorder, code int, text string, before string) booksImportRefusal {
	t.Helper()
	var res booksImportRefusal
	if w.Code != code || json.Unmarshal(w.Body.Bytes(), &res) != nil || !strings.Contains(res.Error, text) {
		t.Fatalf("import = %d %s, want %d with %q", w.Code, w.Body, code, text)
	}
	got, err := f.books.Commit(context.Background(), string(f.app.ID))
	if before == "" && !errors.Is(err, books.ErrNotFound) || before != "" && got != before {
		t.Fatalf("after a refusal, the last import's commit = %q (%v), want %q", got, err, before)
	}
	noImportSignal(t, f.sigs)
	return res
}

func TestBooksImportStoresTheBundle(t *testing.T) {
	f := newImportFixture(t)
	res := importOK(t, f.postBundle(t, "editor", importBundle(c1)))
	if !reflect.DeepEqual(res, BooksImportResult{Commit: c1, Changed: true, Books: 1, Requests: 1, Map: true}) {
		t.Fatalf("result = %+v", res)
	}
	ctx, pid := context.Background(), string(f.app.ID)
	bs, _ := f.books.Books(ctx, pid)
	files, _ := f.books.Files(ctx, pid, "help")
	reqs, _ := f.books.Requests(ctx, pid)
	m, _ := f.books.Map(ctx, pid)
	if len(bs) != 1 || bs[0].Name != "help" || len(files) != 3 || len(reqs) != 1 || reqs[0].Check == nil || m.Map.Title != "App" || m.Commit != c1 {
		t.Fatalf("stored books %+v, files %d, requests %+v, map %+v", bs, len(files), reqs, m)
	}
	if s := signaltest.Recv(t, f.sigs); s.Books == nil || s.Books.Project != pid || s.Books.Commit != c1 {
		t.Fatalf("signal = %+v", s)
	}
}

// The import stores Jam's own Check of the set, its findings and each
// request's state, and ignores the check the bundle carries.
func TestBooksImportStoresJamsCheck(t *testing.T) {
	f := newImportFixture(t)
	b := importBundle(c1)
	b.Requests["COV-1"].Files["request.yml"] = []byte("title: T\nchangelog: C\nslots:\n  1:\n    text: See [gone](gone.md).\n")
	b.Books["help"].Files["a.md"] = []byte("# A\n\nOne.\n\n::mf-insert{req=COV-1 id=1}\n")
	b.Check = &books.BundleCheck{States: map[string]status.Request{"COV-1": {Ready: true}}}
	importOK(t, f.postBundle(t, "editor", b))
	ctx, pid := context.Background(), string(f.app.ID)
	rq, err := f.books.Request(ctx, pid, "COV-1")
	if err != nil || rq.Check == nil || rq.Check.Ready || !slices.Equal(rq.Check.DeadLinks, []string{"gone.md"}) {
		t.Fatalf("request = %+v (%v), want Jam's Check with the dead link", rq.Check, err)
	}
	if len(rq.Findings) != 1 || rq.Findings[0].Code != "dead-link" {
		t.Fatalf("request findings = %+v", rq.Findings)
	}
	all, _ := f.books.Findings(ctx, pid)
	var codes []string
	for _, fd := range all {
		codes = append(codes, fd.Code)
	}
	// The map's one district covers no page, so neither page is covered;
	// the dead link is in a.md, in COV-1's mark, converted.
	if want := []string{"map-uncovered-page", "dead-link", "map-uncovered-page", "map-empty-district"}; !slices.Equal(codes, want) {
		t.Fatalf("findings = %+v, want codes %q", all, want)
	}
}

// An import in protophor's format is converted to marks; one with a
// request Jam can't convert is refused, and stores nothing.
func TestBooksImportConvertsToMarks(t *testing.T) {
	f := newImportFixture(t)
	b := importBundle(c1)
	b.Requests["COV-1"].Files["request.yml"] = []byte("title: T\nchangelog: C\nslots:\n  1:\n    text: New.\n  2:\n    text: \"two\\n\\nparagraphs\"\n")
	b.Books["help"].Files["a.md"] = []byte("# A\n\nOne :mf-insert{req=COV-1 id=2}.\n\n::mf-insert{req=COV-1 id=1}\n")
	// The importer hears what didn't convert as written: slot 2's text is
	// lost.
	res := importOK(t, f.postBundle(t, "editor", b))
	if len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "the slot's text is lost") {
		t.Errorf("notes = %q; want the lost slot", res.Notes)
	}
	ctx, pid := context.Background(), string(f.app.ID)
	if a, _ := f.books.File(ctx, pid, "help", "a.md"); string(a.Data) != "# A\n\nOne .\n\n:::mf-ins{req=COV-1}\nNew.\n:::\n" {
		t.Errorf("a.md = %q; want COV-1's mark", a.Data)
	}
	if rq, _ := f.books.Request(ctx, pid, "COV-1"); string(rq.Config) != "title: T\nchangelog: C\n" || rq.Check == nil || !rq.Check.Ready {
		t.Errorf("COV-1 = %q, %+v; want its request.yml with no slots, ready", rq.Config, rq.Check)
	}

	f = newImportFixture(t)
	b.Requests["COV-1"].Files["request.yml"] = []byte("title: T\nslots:\n  1:\n    text: New.\n")
	w := f.postBundle(t, "editor", b)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "can't be converted") {
		t.Fatalf("import = %d %s; want 422, naming the request", w.Code, w.Body)
	}
	if _, err := f.books.Commit(ctx, pid); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("a refused import stored the books: %v", err)
	}
}

// Importing the same tree twice changes nothing, and sends no second signal.
func TestBooksImportIdempotent(t *testing.T) {
	f := newImportFixture(t)
	importOK(t, f.postBundle(t, "editor", importBundle(c1)))
	signaltest.Recv(t, f.sigs)
	if res := importOK(t, f.postBundle(t, "editor", importBundle(c1))); res.Changed {
		t.Fatalf("re-import = %+v, want unchanged", res)
	}
	noImportSignal(t, f.sigs)
	revs, _ := f.books.Revisions(context.Background(), string(f.app.ID), "help", "a.md")
	if len(revs) != 1 {
		t.Fatalf("revisions = %d, want 1", len(revs))
	}
}

// A later commit that changes one page gives that page, and only it, a
// revision, recorded with the commit.
func TestBooksImportRevisesOnlyAChangedFile(t *testing.T) {
	f := newImportFixture(t)
	importOK(t, f.postBundle(t, "editor", importBundle(c1)))
	b := importBundle(c2)
	b.Books["help"].Files["a.md"] = []byte("# A\n\nOne, changed.\n")
	if res := importOK(t, f.postBundle(t, "editor", b)); !res.Changed {
		t.Fatalf("import = %+v, want changed", res)
	}
	ctx, pid := context.Background(), string(f.app.ID)
	a, _ := f.books.Revisions(ctx, pid, "help", "a.md")
	bb, _ := f.books.Revisions(ctx, pid, "help", "b.md")
	if len(a) != 2 || a[1].Commit != c2 || len(bb) != 1 || bb[0].Commit != c1 {
		t.Fatalf("a.md revisions %+v, b.md revisions %+v", a, bb)
	}
}

func TestBooksImportRefusals(t *testing.T) {
	t.Run("role not an importer", func(t *testing.T) {
		f := newImportFixture(t)
		f.expectRefusal(t, f.postBundle(t, "coder", importBundle(c1)), http.StatusForbidden, "books.importers", "")
	})
	t.Run("no repos", func(t *testing.T) {
		f := newImportFixture(t)
		body, _ := json.Marshal(importBundle(c1))
		f.expectRefusal(t, f.post(t, "bare", "editor", bytes.NewReader(body)), http.StatusConflict, "no repos", "")
	})
	t.Run("repo's connection not a live github connection", func(t *testing.T) {
		for name, c := range map[string]Connection{
			"not github": {Name: "gh", Kind: "linear", Status: StatusLive},
			"not live":   {Name: "gh", Kind: "github", Status: StatusRemoved},
		} {
			t.Run(name, func(t *testing.T) {
				f := newImportFixture(t)
				f.h.commits = &GitHubCommits{Store: connectionAs{Store: f.st, c: c}, Creds: staticCreds{}, API: "http://127.0.0.1:1"}
				f.expectRefusal(t, f.postBundle(t, "editor", importBundle(c1)), http.StatusConflict, "connection "+string(f.app.Repos[0].Connection)+" is not a live github connection", "")
			})
		}
	})
	t.Run("not on the default branch", func(t *testing.T) {
		f := newImportFixture(t)
		f.expectRefusal(t, f.postBundle(t, "editor", importBundle(c3)), http.StatusConflict, "commit "+c3+" is not on the default branch of acme/app", "")
	})
	t.Run("older than the last import", func(t *testing.T) {
		f := newImportFixture(t)
		importOK(t, f.postBundle(t, "editor", importBundle(c2)))
		signaltest.Recv(t, f.sigs)
		f.expectRefusal(t, f.postBundle(t, "editor", importBundle(c1)), http.StatusConflict, "commit "+c1+" doesn't descend from the last import's commit, "+c2, c2)
	})
	t.Run("bad map", func(t *testing.T) {
		f := newImportFixture(t)
		b := importBundle(c1)
		b.Map = "title: App\ndistricts:\n  - {id: a, name: A, at: [0], size: [1, 1]}\n"
		res := f.expectRefusal(t, f.postBundle(t, "editor", b), http.StatusUnprocessableEntity, "aren't valid", "")
		if len(res.Findings) != 1 || res.Findings[0].Code != "bad-map" || res.Findings[0].Line != 3 {
			t.Fatalf("findings = %+v", res.Findings)
		}
	})
	t.Run("bad label", func(t *testing.T) {
		f := newImportFixture(t)
		b := importBundle(c1)
		b.Books["help"].Files["book.yml"] = []byte("name: help\ntitle: Help\nlabel: help\n")
		res := f.expectRefusal(t, f.postBundle(t, "editor", b), http.StatusUnprocessableEntity, "aren't valid", "")
		if len(res.Findings) != 1 || res.Findings[0].Code != "bad-label" || res.Findings[0].File != "metafore/books/help/book.yml" {
			t.Fatalf("findings = %+v", res.Findings)
		}
	})
	t.Run("bad book.yml", func(t *testing.T) {
		f := newImportFixture(t)
		b := importBundle(c1)
		b.Books["help"].Files["book.yml"] = []byte("title: Help\n")
		f.expectRefusal(t, f.postBundle(t, "editor", b), http.StatusUnprocessableEntity, "aren't valid", "")
	})
	t.Run("over 64 MiB", func(t *testing.T) {
		f := newImportFixture(t)
		body := io.MultiReader(strings.NewReader(`{"commit":"`+c1+`","map":"`), strings.NewReader(strings.Repeat("a", MaxBooksImportBytes)), strings.NewReader(`"}`))
		f.expectRefusal(t, f.post(t, "app", "editor", body), http.StatusRequestEntityTooLarge, "over 64 MiB", "")
	})
	t.Run("not a full commit", func(t *testing.T) {
		f := newImportFixture(t)
		f.expectRefusal(t, f.postBundle(t, "editor", importBundle("main")), http.StatusBadRequest, "not a full commit id", "")
	})
	t.Run("GitHub unreachable", func(t *testing.T) {
		f := newImportFixture(t)
		f.hist.err = errors.New("dial tcp: refused")
		f.expectRefusal(t, f.postBundle(t, "editor", importBundle(c1)), http.StatusBadGateway, "could not check commit", "")
	})
}

// GitHubCommits reads the default branch and compares with the repos:
// entry's connection's credential.
// connectionAs is a Store whose every connection is c.
type connectionAs struct {
	Store
	c Connection
}

func (s connectionAs) GetConnection(ident.ID) (Connection, bool) { return s.c, true }

func TestGitHubCommits(t *testing.T) {
	var auths []string
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auths = append(auths, r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/repos/acme/app":
			_, _ = io.WriteString(w, `{"default_branch":"main"}`)
		case "/repos/acme/app/compare/" + c1 + "...main", "/repos/acme/app/compare/" + c1 + "..." + c2:
			_, _ = io.WriteString(w, `{"status":"ahead"}`)
		case "/repos/acme/app/compare/" + c2 + "..." + c2:
			_, _ = io.WriteString(w, `{"status":"identical"}`)
		case "/repos/acme/app/compare/" + c2 + "..." + c1:
			_, _ = io.WriteString(w, `{"status":"behind"}`)
		case "/repos/acme/app/compare/" + c3 + "...main":
			_, _ = io.WriteString(w, `{"status":"diverged"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(gh.Close)
	f := newImportFixture(t)
	g := &GitHubCommits{Store: f.st, Creds: staticCreds{"gh-pat": "tok"}, API: gh.URL}
	repo, ctx := f.app.Repos[0], context.Background()
	for _, c := range []struct {
		name string
		got  func() (bool, error)
		want bool
	}{
		{"c1 on main", func() (bool, error) { return g.OnDefaultBranch(ctx, repo, c1) }, true},
		{"c3 off main", func() (bool, error) { return g.OnDefaultBranch(ctx, repo, c3) }, false},
		{"unknown commit", func() (bool, error) { return g.OnDefaultBranch(ctx, repo, strings.Repeat("9", 40)) }, false},
		{"c2 after c1", func() (bool, error) { return g.Descends(ctx, repo, c1, c2) }, true},
		{"c2 is c2", func() (bool, error) { return g.Descends(ctx, repo, c2, c2) }, true},
		{"c1 before c2", func() (bool, error) { return g.Descends(ctx, repo, c2, c1) }, false},
	} {
		if got, err := c.got(); err != nil || got != c.want {
			t.Errorf("%s = %v, %v; want %v", c.name, got, err, c.want)
		}
	}
	if auths[0] != "Bearer tok" {
		t.Fatalf("Authorization = %q", auths[0])
	}
	if _, err := g.OnDefaultBranch(ctx, ProjectRepo{Repo: "acme/gone", Connection: repo.Connection}, c1); err == nil {
		t.Fatal("a repository GitHub doesn't have should be an error")
	}
	if _, err := g.Descends(ctx, ProjectRepo{Repo: "acme/app", Connection: "con_none"}, c1, c2); err == nil {
		t.Fatal("a connection that isn't there should be an error")
	}
}

type staticCreds map[string]string

func (s staticCreds) Resolve(name string) (string, error) {
	v, ok := s[name]
	if !ok {
		return "", errors.New("no such credential")
	}
	return v, nil
}

// clearedCommit is a books.Store whose stored commit an admin cleared.
type clearedCommit struct{ *books.Mem }

func (clearedCommit) Commit(context.Context, string) (string, error) { return "", nil }

// After the default branch's history is rewritten, the last import's commit
// is on no branch and every import is refused, until an admin clears the
// stored commit (books.md, "The import"): an empty one is no last import.
func TestBooksImportAfterTheStoredCommitIsCleared(t *testing.T) {
	f := newImportFixture(t)
	importOK(t, f.postBundle(t, "editor", importBundle(c2)))
	signaltest.Recv(t, f.sigs)
	f.hist.commits = []string{c1, c3} // c2 is gone from the rewritten history
	f.expectRefusal(t, f.postBundle(t, "editor", importBundle(c3)), http.StatusConflict, "doesn't descend from the last import's commit", c2)
	f.h.books = clearedCommit{f.books}
	if res := importOK(t, f.postBundle(t, "editor", importBundle(c3))); res.Commit != c3 {
		t.Fatalf("import after the clear = %+v", res)
	}
	if got, _ := f.books.Commit(context.Background(), string(f.app.ID)); got != c3 {
		t.Fatalf("stored commit = %q, want %q", got, c3)
	}
}

// checkSaveFails is a books store whose Check fails to save while fail is
// set: SetCheck fails, and ReplaceChecked fails having stored nothing, as
// its one transaction does.
type checkSaveFails struct {
	*books.Mem
	fail bool
}

func (s *checkSaveFails) SetCheck(ctx context.Context, project string, findings []books.Finding, states map[string]status.Request) error {
	if s.fail {
		return errors.New("saving the Check failed")
	}
	return s.Mem.SetCheck(ctx, project, findings, states)
}

func (s *checkSaveFails) ReplaceChecked(ctx context.Context, project string, set books.Set, findings []books.Finding, states map[string]status.Request) (bool, error) {
	if s.fail {
		return false, errors.New("saving the Check failed")
	}
	return s.Mem.ReplaceChecked(ctx, project, set, findings, states)
}

// An import whose Check fails to store is a 500 that changes nothing, and
// its retry stores it and signals.
func TestBooksImportRetriesAFailedCheckSave(t *testing.T) {
	f := newImportFixture(t)
	importOK(t, f.postBundle(t, "editor", importBundle(c1)))
	signaltest.Recv(t, f.sigs)
	s := &checkSaveFails{Mem: f.books, fail: true}
	f.h.books = s
	next := importBundle(c2)
	next.Books["help"].Files["a.md"] = []byte("# A\n\nOne, again.\n")
	f.expectRefusal(t, f.postBundle(t, "editor", next), http.StatusInternalServerError, "could not store the import", c1)
	s.fail = false
	if res := importOK(t, f.postBundle(t, "editor", next)); !res.Changed {
		t.Fatalf("retry = %+v, want changed", res)
	}
	if sig := signaltest.Recv(t, f.sigs); sig.Books == nil || sig.Books.Commit != c2 {
		t.Fatalf("signal = %+v, want c2's", sig)
	}
}

// commitFailsUnderLock is a books store whose Commit fails from its second
// read on: the import reads the last import's commit once without the lock,
// then again under it.
type commitFailsUnderLock struct {
	*books.Mem
	reads int
}

func (s *commitFailsUnderLock) Commit(ctx context.Context, project string) (string, error) {
	if s.reads++; s.reads > 1 {
		return "", errors.New("reading the commit failed")
	}
	return s.Mem.Commit(ctx, project)
}

// An import that can't read the last import's commit under the lock says
// so, logs it once, and changes nothing.
func TestBooksImportLastCommitFailsUnderLock(t *testing.T) {
	f := newImportFixture(t)
	importOK(t, f.postBundle(t, "editor", importBundle(c1)))
	signaltest.Recv(t, f.sigs)
	var logs bytes.Buffer
	f.h.books = &commitFailsUnderLock{Mem: f.books}
	f.h.log = slog.New(slog.NewTextHandler(&logs, nil))
	f.expectRefusal(t, f.postBundle(t, "editor", importBundle(c2)), http.StatusInternalServerError, "could not read the last import", c1)
	if n := strings.Count(logs.String(), "level=ERROR"); n != 1 || !strings.Contains(logs.String(), "reading the last import's commit failed") {
		t.Errorf("logged %d errors, want the read's alone: %s", n, logs.String())
	}
}

// While the repos: entry's connection's gate is closed, an import is
// refused at once, without calling GitHub: a 429 whose Retry-After and
// error say when the limit lifts.
func TestBooksImportRateLimited(t *testing.T) {
	var calls atomic.Int32
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "unexpected call", http.StatusInternalServerError)
	}))
	t.Cleanup(gh.Close)
	f := newImportFixture(t)
	gates := &tracker.Gates{}
	conn, ok := f.st.GetConnection(f.app.Repos[0].Connection)
	if !ok {
		t.Fatal("no repos: connection")
	}
	_ = gates.For(string(conn.ID)).Do(t.Context(), tracker.PriorityPush, func(context.Context) error {
		return &tracker.RateLimitError{Service: tracker.KindGitHub, RetryAfter: time.Hour}
	})
	f.h.commits = &GitHubCommits{Store: f.st, Creds: staticCreds{"gh-pat": "tok"}, API: gh.URL, Gates: gates}
	w := f.postBundle(t, "editor", importBundle(c1))
	res := f.expectRefusal(t, w, http.StatusTooManyRequests, "github's rate limit lifts in ", "")
	if !strings.Contains(res.Error, "try again then") {
		t.Errorf("error = %q; want it to say when to try again", res.Error)
	}
	if ra, err := strconv.Atoi(w.Header().Get("Retry-After")); err != nil || ra < 3500 || ra > 3600 {
		t.Errorf("Retry-After = %q; want about an hour in seconds", w.Header().Get("Retry-After"))
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("GitHub got %d calls; want none", n)
	}
}

// A project on the block model has no import or export: the tools refuse
// with 409, and read nothing.
func TestBooksImportRefusedOnTree(t *testing.T) {
	f := newSqFixture(t)
	store := books.NewMem(anchors.StripMarks)
	pg, probs := tree.FromMarkdown("help", "start.md", "# Start\n\nHi.\n", &tree.Counter{}, nil)
	if pg == nil || len(probs) > 0 {
		t.Fatalf("FromMarkdown: %v", probs)
	}
	if _, err := store.Replace(context.Background(), string(f.project.ID), books.Set{Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
	bk := []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Label: "help/", Nav: []books.NavEntry{{Page: pg.ID, Title: "Start"}}}}
	if err := store.SwitchToTree(context.Background(), string(f.project.ID), bk, []tree.Page{*pg}, nil, nil); err != nil {
		t.Fatal(err)
	}
	f.h.SetBooks(&BooksRoutes{
		Read:   &BookReader{Store: store, Trees: store, Log: slog.New(slog.DiscardHandler)},
		Import: NewBooksImport(f.store, store, &fakeHistory{}, nil, nil, nil),
		Export: NewBooksExport(f.store, store, nil),
	})
	for _, c := range []struct{ method, path string }{{http.MethodPost, "/squawks/books/import"}, {http.MethodGet, "/squawks/books/export"}} {
		rec := f.do(c.method, c.path, f.ticket, "{}")
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "this project's books are on the block model: use the book tools") {
			t.Errorf("%s %s = %d %s, want 409 on the block model", c.method, c.path, rec.Code, rec.Body)
		}
	}
}
