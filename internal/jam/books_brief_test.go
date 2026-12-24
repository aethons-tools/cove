package jam

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
)

func TestSpecBrief(t *testing.T) {
	ctx := context.Background()
	f := newTreeFixture(t)
	f.sevenReq(nil, f.reword(2, "Log in first.")...)
	f.setTreeState("ACME-7", books.Approved)
	u, _ := f.units.Unit(f.unit.ID)
	got, err := f.rq.SpecBrief(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## The spec: ACME-7 (approved)", "This work item's spec", "- Start: ", "book_read(help/start.md, specs: [ACME-7], ids: true)", "spec_read(ACME-7)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("brief lacks %q:\n%s", want, got)
		}
	}

	m := newReqFixture(t)
	mu, _ := m.units.Unit(m.unit.ID)
	if got, err := m.rq.SpecBrief(ctx, mu); err != nil || got != "" {
		t.Fatalf("marks project brief = %q, %v; want empty", got, err)
	}
}

func TestSpecBriefCaps(t *testing.T) {
	f := newTreeFixture(t)
	page := f.treePage("start.md")
	var edits []tree.Edit
	for i := range 60 {
		edits = append(edits, tree.Edit{Op: tree.OpInsert, Page: page.ID, After: "", Content: idPara(fmt.Sprintf("n%03d", i), fmt.Sprintf("Added %d.", i))})
	}
	f.sevenReq(nil, edits...)
	u, _ := f.units.Unit(f.unit.ID)
	got, err := f.rq.SpecBrief(context.Background(), u)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(got, "\n- "); n != maxBriefChanges+1 {
		t.Fatalf("%d bullet lines, want %d:\n%s", n, maxBriefChanges+1, got)
	}
	if !strings.Contains(got, "- … and 10 more: spec_read(ACME-7) lists them all") {
		t.Fatalf("no cap line:\n%s", got)
	}
}
