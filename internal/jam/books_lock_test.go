package jam

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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
