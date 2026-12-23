package jam

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// lockWait is how long a test waits to see that a writer is still waiting.
const lockWait = 100 * time.Millisecond

// One project's writers take turns; another project's don't wait on them;
// a writer whose context ends stops waiting, holding nothing.
func TestBooksLocks(t *testing.T) {
	ctx := context.Background()
	var l BooksLocks
	unlock, err := l.Lock(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("another project doesn't wait", func(t *testing.T) {
		other, err := l.Lock(ctx, "b")
		if err != nil {
			t.Fatal(err)
		}
		other()
	})

	t.Run("a cancelled context stops the wait", func(t *testing.T) {
		cctx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() {
			_, err := l.Lock(cctx, "a")
			done <- err
		}()
		select {
		case err := <-done:
			t.Fatalf("Lock while held = %v, want it to wait", err)
		case <-time.After(lockWait):
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) || !errors.Is(err, errLockWait) {
			t.Fatalf("Lock after cancel = %v, want errLockWait with context.Canceled", err)
		}
		if _, err := l.Lock(cctx, "a"); !errors.Is(err, context.Canceled) {
			t.Fatalf("Lock on a cancelled context = %v, want context.Canceled", err)
		}
	})

	t.Run("the same project waits its turn", func(t *testing.T) {
		got := make(chan func(), 1)
		go func() {
			u, err := l.Lock(ctx, "a")
			if err != nil {
				t.Error(err)
				close(got)
				return
			}
			got <- u
		}()
		select {
		case <-got:
			t.Fatal("a second writer got the lock while the first held it")
		case <-time.After(lockWait):
		}
		unlock()
		select {
		case u := <-got:
			u()
		case <-time.After(5 * time.Second):
			t.Fatal("the second writer didn't get the lock once the first let it go")
		}
	})

	t.Run("a second unlock does nothing", func(t *testing.T) {
		first, err := l.Lock(ctx, "c")
		if err != nil {
			t.Fatal(err)
		}
		first()
		second, err := l.Lock(ctx, "c")
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			first() // must neither block nor let go of second's hold
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("a second unlock blocked")
		}
		wctx, cancel := context.WithTimeout(ctx, lockWait)
		defer cancel()
		if _, err := l.Lock(wctx, "c"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Lock after a second unlock = %v, want it to wait on second's hold", err)
		}
		second()
	})

	var none *BooksLocks
	u, err := none.Lock(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	u()
}

// gatedBooks is a books store whose ReplaceChecked waits for release, and
// which records when SetMap runs.
type gatedBooks struct {
	books.Store
	entered  chan struct{} // closed once ReplaceChecked is waiting
	release  chan struct{}
	replaced atomic.Bool // ReplaceChecked has returned
	mapAfter atomic.Bool // SetMap ran after ReplaceChecked returned
	mapRan   atomic.Bool
}

func (g *gatedBooks) ReplaceChecked(ctx context.Context, project string, set books.Set, findings []books.Finding, states map[string]status.Request) (bool, error) {
	close(g.entered)
	<-g.release
	defer g.replaced.Store(true)
	return g.Store.ReplaceChecked(ctx, project, set, findings, states)
}

func (g *gatedBooks) SetMap(ctx context.Context, project string, yaml []byte, version int) (books.Map, error) {
	g.mapAfter.Store(g.replaced.Load())
	g.mapRan.Store(true)
	return g.Store.SetMap(ctx, project, yaml, version)
}

// An import and a map edit of one project, sharing the books locks, run one
// after the other: the edit doesn't store while the import stores.
func TestBooksImportAndMapEditTakeTurns(t *testing.T) {
	f := newImportFixture(t)
	app := f.app
	importOK(t, f.postBundle(t, "editor", importBundle(c1)))
	version, err := f.books.MapVersion(context.Background(), string(app.ID))
	if err != nil {
		t.Fatal(err)
	}

	g := &gatedBooks{Store: f.books, entered: make(chan struct{}), release: make(chan struct{})}
	locks := &BooksLocks{}
	imp := NewBooksImport(f.st, g, f.hist, nil, locks, nil)
	edit := NewBooksMap(f.st, g, nil, locks, nil)

	next := importBundle(c2)
	next.Books["help"].Files["a.md"] = []byte("# A\n\nOne, again.\n")
	body, _ := json.Marshal(next)
	imported := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		imp.Handle(w, httptest.NewRequest(http.MethodPost, "/squawks/books/import", strings.NewReader(string(body))), Instance{ActorID: "act_1", Project: "app", Role: "editor"})
		imported <- w
	}()
	<-g.entered

	edited := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		b, _ := json.Marshal(BookMapEdit{YAML: mapV1, Version: version})
		w := httptest.NewRecorder()
		edit.Handle(w, httptest.NewRequest(http.MethodPost, "/squawks/books/map", strings.NewReader(string(b))), Instance{ActorID: "act_1", Project: "app", Role: "editor"})
		edited <- w
	}()
	time.Sleep(lockWait)
	if g.mapRan.Load() {
		t.Fatal("the map edit stored while the import held the project's lock")
	}
	close(g.release)
	if w := <-imported; w.Code != http.StatusOK {
		t.Fatalf("import = %d %s, want 200", w.Code, w.Body)
	}
	if w := <-edited; w.Code != http.StatusOK {
		t.Fatalf("map edit = %d %s, want 200", w.Code, w.Body)
	}
	if !g.mapAfter.Load() {
		t.Fatal("the map edit stored before the import's store returned")
	}
}

// A map edit waiting on its project's lock stops when its request's context
// ends: 503, and the map is as it was.
func TestBooksMapStopsWaitingForTheLock(t *testing.T) {
	f := newMapFixture(t)
	locks := &BooksLocks{}
	f.h.locks = locks
	unlock, err := locks.Lock(context.Background(), f.pid)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(context.Background(), lockWait)
	defer cancel()
	body, _ := json.Marshal(BookMapEdit{YAML: mapV2, Version: 1})
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/squawks/books/map", strings.NewReader(string(body)))
	w := httptest.NewRecorder()
	f.h.Handle(w, r, Instance{ActorID: "act_1", Project: "app", Role: "editor"})
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("map edit = %d %s, want 503", w.Code, w.Body)
	}
	if m, err := f.books.Map(context.Background(), f.pid); err != nil || m.Version != 1 {
		t.Fatalf("map after = version %d (%v), want 1", m.Version, err)
	}
}

// landingHistory is a history whose first Descends lands another import,
// as one would while the check asks GitHub.
type landingHistory struct {
	*fakeHistory
	land  func()
	bases []string
}

func (h *landingHistory) Descends(ctx context.Context, repo ProjectRepo, base, c string) (bool, error) {
	h.bases = append(h.bases, base)
	if h.land != nil {
		h.land()
		h.land = nil
	}
	return h.fakeHistory.Descends(ctx, repo, base, c)
}

// An import that lands while another's commit is checked without the lock
// has the other check its commit again, against the one that landed.
func TestBooksImportChecksAgainWhenAnotherLands(t *testing.T) {
	f := newImportFixture(t)
	importOK(t, f.postBundle(t, "editor", importBundle(c1)))
	f.hist.commits = append(f.hist.commits, c3)
	h := &landingHistory{fakeHistory: f.hist}
	h.land = func() {
		set, _, err := books.SetOf(importBundle(c2))
		if err == nil {
			_, err = f.books.Replace(context.Background(), string(f.app.ID), set)
		}
		if err != nil {
			t.Error(err)
		}
	}
	f.h.commits = h
	if res := importOK(t, f.postBundle(t, "editor", importBundle(c3))); res.Commit != c3 {
		t.Fatalf("import = %+v, want commit %s", res, c3)
	}
	if want := []string{c1, c2}; !slices.Equal(h.bases, want) {
		t.Fatalf("checked against %v, want %v", h.bases, want)
	}
}
