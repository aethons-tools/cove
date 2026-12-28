package jam

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// editTree sends edits to request ACME-7 at its current version, then
// rechecks the books (the request routes do it after an edit).
func (f *reqFixture) editTree(edits ...tree.Edit) {
	f.t.Helper()
	body, _ := json.Marshal(map[string]any{"version": f.treeRequest("ACME-7").Version, "edits": edits})
	f.okTree(f.ticket, "/requests/ACME-7/edit", string(body))
	f.rq.recheck(context.Background(), f.project)
}

// proposeSeven makes ACME-7 and edits it with edits, then proposes it.
func (f *reqFixture) proposeSeven(edits ...tree.Edit) {
	f.t.Helper()
	f.create()
	if len(edits) > 0 {
		f.editTree(edits...)
	}
	if _, err := f.rq.TreePropose(context.Background(), f.project, f.alicePerson(), "ACME-7"); err != nil {
		f.t.Fatal(err)
	}
	f.rq.recheck(context.Background(), f.project)
}

// approveSeven is alice approving ACME-7 at its current version.
func (f *reqFixture) approveSeven() (books.TreeRequest, error) {
	f.t.Helper()
	return f.rq.TreeApprove(context.Background(), f.project, f.alicePerson(), "ACME-7", f.treeRequest("ACME-7").Version)
}

// refusal409 is err as a 409 BookRequestError.
func refusal409(t *testing.T, err error) *BookRequestError {
	t.Helper()
	var re *BookRequestError
	if !errors.As(err, &re) || re.Status != http.StatusConflict {
		t.Fatalf("err = %v; want a 409 BookRequestError", err)
	}
	return re
}

func TestTreeApproveRefusedOnCheckErrors(t *testing.T) {
	f := newTreeFixture(t)
	start := f.treePage(treeStartID)
	hello := f.nodeOf(treeStartID, "Hello.")
	img := &tree.Node{Type: tree.TypeImage, Attrs: map[string]any{"id": "n900", "src": "x.png", "alt": ""}}
	f.proposeSeven(tree.Edit{Op: tree.OpInsert, Page: start.ID, After: hello, Content: img})
	_, err := f.approveSeven()
	re := refusal409(t, err)
	if len(re.Findings) == 0 || re.Findings[0].Code != "no-alt" {
		t.Fatalf("findings = %+v; want no-alt", re.Findings)
	}
	if got := f.treeRequest("ACME-7").State; got != books.Proposed {
		t.Fatalf("state = %s; want proposed", got)
	}

	// Setting the alt makes it a proposed request again (it was edited).
	f.editTree(tree.Edit{Op: tree.OpAttrs, Page: start.ID, Node: "n900", Attrs: map[string]any{"alt": "An x"}})
	if _, err := f.rq.TreePropose(context.Background(), f.project, f.alicePerson(), "ACME-7"); err != nil && f.treeRequest("ACME-7").State != books.Proposed {
		t.Fatal(err)
	}
	got, err := f.approveSeven()
	if err != nil || got.State != books.Approved {
		t.Fatalf("approve = %+v, %v; want approved", got, err)
	}
}

// A request Jam hasn't checked yet can't be approved; once Check has run it
// can.
func TestTreeApproveRefusedUnchecked(t *testing.T) {
	f := newTreeFixtureWith(t, books.TreeRequest{ID: "ACME-7", Title: "x", Changelog: "x", State: books.Proposed, Version: 1})
	if c := f.treeRequest("ACME-7").Check; c != nil {
		t.Fatalf("Check = %+v before a recheck; want nil", c)
	}
	_, err := f.approveSeven()
	if re := refusal409(t, err); !strings.Contains(re.Msg, "hasn't checked") {
		t.Fatalf("msg = %q; want it to say Jam hasn't checked the request", re.Msg)
	}
	if got := f.treeRequest("ACME-7").State; got != books.Proposed {
		t.Fatalf("state = %s; want proposed", got)
	}

	f.rq.recheck(context.Background(), f.project)
	got, err := f.approveSeven()
	if err != nil || got.State != books.Approved {
		t.Fatalf("approve = %+v, %v; want approved", got, err)
	}
}

func TestTreeApproveRefusedOnDeadLinks(t *testing.T) {
	f := newTreeFixture(t)
	start := f.treePage(treeStartID)
	hello := f.nodeOf(treeStartID, "Hello.")
	link := &tree.Node{Type: tree.TypeParagraph, Attrs: map[string]any{"id": "n901"}, Content: []*tree.Node{
		tree.Text("see "), {Type: tree.TypeText, Text: "it", Marks: []tree.Mark{{Type: tree.MarkLink, Attrs: map[string]any{"href": "page:p999"}}}},
	}}
	f.proposeSeven(tree.Edit{Op: tree.OpInsert, Page: start.ID, After: hello, Content: link})
	_, err := f.approveSeven()
	re := refusal409(t, err)
	if !strings.Contains(re.Msg, "page:p999") {
		t.Fatalf("msg = %q; want the link named", re.Msg)
	}

	f.editTree(tree.Edit{Op: tree.OpDelete, Page: start.ID, Node: "n901"})
	if f.treeRequest("ACME-7").State != books.Proposed {
		if _, err := f.rq.TreePropose(context.Background(), f.project, f.alicePerson(), "ACME-7"); err != nil {
			t.Fatal(err)
		}
	}
	got, err := f.approveSeven()
	if err != nil || got.State != books.Approved {
		t.Fatalf("approve = %+v, %v; want approved", got, err)
	}
}

func TestTreeApproveStartedUnit(t *testing.T) {
	f := newTreeFixture(t)
	f.rq.Trees = f.books
	f.proposeSeven()
	progress := UnitInProgress
	now := time.Now()
	if _, err := f.units.Append(context.Background(), f.unit.ID, NewUnitEvent("linear", now, IssueObservedData{Updated: now, Status: &progress})); err != nil {
		t.Fatal(err)
	}
	got, err := f.approveSeven()
	if err != nil || got.State != books.Building {
		t.Fatalf("approve = %+v, %v; want building at once", got, err)
	}
}

func TestTreeApproveRules(t *testing.T) {
	f := newTreeFixture(t)
	f.proposeSeven()
	ctx := context.Background()
	if _, err := f.rq.TreeApprove(ctx, f.project, f.alicePerson(), "ACME-7", 0); refusalStatus(err) != http.StatusBadRequest {
		t.Errorf("no version: %v; want 400", err)
	}
	if _, err := f.rq.TreeApprove(ctx, f.project, f.alicePerson(), "ACME-7", 99); refusalStatus(err) != http.StatusConflict {
		t.Errorf("stale version: %v; want 409", err)
	}
	if _, err := f.rq.TreeApprove(ctx, f.project, BookWriter{ID: ident.ID(f.other.ActorID), Name: "session:other", Role: "impl"}, "ACME-7", f.treeRequest("ACME-7").Version); refusalStatus(err) != http.StatusForbidden {
		t.Errorf("a session: %v; want 403", err)
	}
}

func refusalStatus(err error) int {
	var re *BookRequestError
	if errors.As(err, &re) {
		return re.Status
	}
	return 0
}

func TestTreeRequestMoves(t *testing.T) {
	f := newTreeFixture(t)
	rq := books.TreeRequest{ID: "ACME-7", State: books.Approved, Author: "user:x", Check: &status.Request{}}
	if m := TreeRequestMoves(f.project, f.alicePerson(), rq); !slices.Equal(m, []string{"edit", "remove"}) {
		t.Errorf("Check not ready: %v; want [edit remove]", m)
	}
	rq.Check = &status.Request{Ready: true}
	if m := TreeRequestMoves(f.project, f.alicePerson(), rq); !slices.Contains(m, "apply") {
		t.Errorf("Check ready: %v; want apply", m)
	}
	rq.Check = nil
	if m := TreeRequestMoves(f.project, f.alicePerson(), rq); slices.Contains(m, "apply") {
		t.Errorf("no Check: %v; want no apply", m)
	}
}
