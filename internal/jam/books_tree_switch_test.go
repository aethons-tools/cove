package jam

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/signal/signaltest"
)

type switchFixture struct {
	sw      *BooksSwitch
	books   *books.Mem
	project Project
	locks   *BooksLocks
	sigs    <-chan signal.Signal
}

func newSwitchFixture(t *testing.T, reqConfig string) *switchFixture {
	t.Helper()
	store := NewMemStore()
	if err := store.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	p, _ := store.GetProject("acme")
	b := books.NewMem(anchors.StripMarks)
	set := books.Set{
		Commit: c1,
		Books: []books.BookFiles{{Book: books.Book{Name: "help", Folder: "help", Config: []byte("name: help\ntitle: Help\n")}, Files: []books.File{
			{Path: "start.md", Data: []byte(reqStart)},
		}}},
	}
	ctx := context.Background()
	if _, err := b.Replace(ctx, string(p.ID), set); err != nil {
		t.Fatal(err)
	}
	if err := b.SeedRequest(string(p.ID), books.Request{ID: "COV-1", Unit: "ACME-7", Author: "user:ada", Config: []byte(reqConfig)}); err != nil {
		t.Fatal(err)
	}
	bus := signaltest.Bus(t)
	sigs, cancel := bus.Subscribe(signal.Filter{Sources: []signal.Source{signal.SourceBooks}})
	t.Cleanup(cancel)
	locks := &BooksLocks{}
	return &switchFixture{sw: &BooksSwitch{Store: store, Books: b, Trees: b, Locks: locks, Bus: bus}, books: b, project: p, locks: locks, sigs: sigs}
}

const switchReq = "title: One\nchangelog: Welcomes\n"

func (f *switchFixture) model(t *testing.T) string {
	t.Helper()
	m, err := f.books.Model(context.Background(), string(f.project.ID))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func (f *switchFixture) signals() int {
	n := 0
	for {
		select {
		case <-f.sigs:
			n++
		case <-time.After(200 * time.Millisecond):
			return n
		}
	}
}

func TestBooksSwitchDryRun(t *testing.T) {
	f := newSwitchFixture(t, switchReq)
	rep, err := f.sw.Switch(context.Background(), "acme", false)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Switched || rep.Pages != 1 || rep.Requests != 1 || rep.Edits < 1 {
		t.Errorf("report = %+v", rep)
	}
	if m := f.model(t); m != books.ModelMarks {
		t.Errorf("model = %q; want marks", m)
	}
	if n := f.signals(); n != 0 {
		t.Errorf("%d signals; want none", n)
	}
}

func TestBooksSwitchApplies(t *testing.T) {
	f := newSwitchFixture(t, switchReq)
	ctx := context.Background()
	id := string(f.project.ID)
	rep, err := f.sw.Switch(ctx, "acme", true)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Switched {
		t.Fatalf("report = %+v", rep)
	}
	if m := f.model(t); m != books.ModelTree {
		t.Fatalf("model = %q; want tree", m)
	}
	r, err := f.books.TreeRequest(ctx, id, "COV-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Edits) != rep.Edits || r.Check == nil {
		t.Errorf("request = %d edits (report %d), check %v", len(r.Edits), rep.Edits, r.Check)
	}
	spec, err := f.books.TreeSpec(ctx, id, "ACME-7")
	if err != nil {
		t.Fatal(err)
	}
	if spec.ID != "COV-1" || spec.Unit != "ACME-7" || spec.State != r.State || spec.Author != "user:ada" {
		t.Errorf("spec = %+v", spec)
	}
	if sig := signaltest.Recv(t, f.sigs); sig.Books == nil || sig.Books.Project != id {
		t.Errorf("signal = %+v", sig)
	}
	if n := f.signals(); n != 0 {
		t.Errorf("%d more signals; want one", n)
	}
}

func TestBooksSwitchTwice(t *testing.T) {
	f := newSwitchFixture(t, switchReq)
	ctx := context.Background()
	if _, err := f.sw.Switch(ctx, "acme", true); err != nil {
		t.Fatal(err)
	}
	signaltest.Recv(t, f.sigs)
	before, _ := f.books.TreeRequest(ctx, string(f.project.ID), "COV-1")
	if _, err := f.sw.Switch(ctx, "acme", true); !errors.Is(err, books.ErrModel) {
		t.Fatalf("err = %v; want ErrModel", err)
	}
	after, _ := f.books.TreeRequest(ctx, string(f.project.ID), "COV-1")
	if len(after.Edits) != len(before.Edits) || after.Version != before.Version {
		t.Errorf("request changed: %+v -> %+v", before, after)
	}
	if n := f.signals(); n != 0 {
		t.Errorf("%d signals; want none", n)
	}
}

func TestBooksSwitchRefusesErrors(t *testing.T) {
	f := newSwitchFixture(t, "- not\n- a mapping\n")
	rep, err := f.sw.Switch(context.Background(), "acme", true)
	if !errors.Is(err, ErrSwitchProblems) {
		t.Fatalf("err = %v; want ErrSwitchProblems", err)
	}
	found := false
	for _, p := range rep.Problems {
		found = found || p.Code == "bad-request"
	}
	if !found || rep.Switched {
		t.Errorf("report = %+v; want a bad-request problem, not switched", rep)
	}
	if m := f.model(t); m != books.ModelMarks {
		t.Errorf("model = %q; want marks", m)
	}
}

func TestBooksSwitchUnknown(t *testing.T) {
	f := newSwitchFixture(t, switchReq)
	ctx := context.Background()
	if _, err := f.sw.Switch(ctx, "nope", true); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("unknown project: err = %v; want ErrNotFound", err)
	}
	if err := f.sw.Store.CreateProject("bare"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.sw.Switch(ctx, "bare", true); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("no books: err = %v; want ErrNotFound", err)
	}
}

func TestBooksSwitchHoldsTheLock(t *testing.T) {
	f := newSwitchFixture(t, switchReq)
	unlock, err := f.locks.Lock(context.Background(), string(f.project.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := f.sw.Switch(ctx, "acme", true); !errors.Is(err, errLockWait) {
		t.Errorf("err = %v; want errLockWait", err)
	}
	if m := f.model(t); m != books.ModelMarks {
		t.Errorf("model = %q", m)
	}
}

// A conversion the store would refuse (here a label ValidateTree refuses)
// is an error problem in the dry run, and the apply is ErrSwitchProblems.
func TestBooksSwitchInvalidTree(t *testing.T) {
	f := newSwitchFixture(t, switchReq)
	ctx := context.Background()
	set := books.Set{Commit: c1, Books: []books.BookFiles{{
		Book:  books.Book{Name: "help", Folder: "help", Label: "help", Config: []byte("name: help\ntitle: Help\n")},
		Files: []books.File{{Path: "start.md", Data: []byte(reqStart)}},
	}}}
	if _, err := f.books.Replace(ctx, string(f.project.ID), set); err != nil {
		t.Fatal(err)
	}
	invalid := func(rep TreeSwitchReport) bool {
		for _, p := range rep.Problems {
			if p.Code == "invalid-tree" && p.Level == "error" {
				return true
			}
		}
		return false
	}
	rep, err := f.sw.Switch(ctx, "acme", false)
	if err != nil || !invalid(rep) {
		t.Fatalf("dry run = %+v, %v; want an invalid-tree error problem", rep, err)
	}
	rep, err = f.sw.Switch(ctx, "acme", true)
	if !errors.Is(err, ErrSwitchProblems) || !invalid(rep) || rep.Switched {
		t.Fatalf("apply = %+v, %v; want ErrSwitchProblems with invalid-tree", rep, err)
	}
	if m := f.model(t); m != books.ModelMarks {
		t.Errorf("model = %q; want marks", m)
	}
}

func TestBooksSwitchGivesNavIDs(t *testing.T) {
	f := newSwitchFixture(t, switchReq)
	ctx, id := context.Background(), string(f.project.ID)
	set := books.Set{Commit: c1, Books: []books.BookFiles{{
		Book:  books.Book{Name: "help", Folder: "help", Config: []byte("name: help\ntitle: Help\nnav: [nav.md]\n")},
		Files: []books.File{{Path: "start.md", Data: []byte(reqStart)}, {Path: "nav.md", Data: []byte("* [Start](start.md)\n* Usage\n  * [Start again](start.md)\n")}},
	}}}
	if _, err := f.books.Replace(ctx, id, set); err != nil {
		t.Fatal(err)
	}
	if _, err := f.sw.Switch(ctx, "acme", true); err != nil {
		t.Fatal(err)
	}
	bs, err := f.books.TreeBooks(ctx, id)
	if err != nil || len(bs) != 1 {
		t.Fatalf("books = %+v, %v", bs, err)
	}
	nav := bs[0].Nav
	if len(nav) != 2 || len(nav[1].Children) != 1 || tree.NavMissingIDs(nav) || tree.CheckNavIDs(nav) != nil {
		t.Fatalf("nav = %+v; want every entry given its own id", nav)
	}
}
