package jam

import (
	"context"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/intercom"
)

// c1 and c2 are two commit ids, as the books tests name them.
var (
	c1 = strings.Repeat("1", 40)
	c2 = strings.Repeat("2", 40)
)

// The store's books in protophor's format move to marks once: a stale
// slot converts with the text its anchor encloses, an inline slot whose
// text holds a blank line is lost, and the request's conversation says so.
func TestConvertBooks(t *testing.T) {
	f := newReqFixture(t)
	ctx, pid := context.Background(), string(f.project.ID)
	// The store's revisions are as-is text as protophor's format strips it,
	// as Jam made them before marks; from the conversion on, as marks do.
	onMarks := false
	f.books = books.NewMem(func(page string) string {
		if onMarks {
			return anchors.StripMarks(page)
		}
		return anchors.Strip(page)
	})
	f.rq.Books = f.books
	page := "# Start\n\n:::mf-change{req=ACME-7 id=1}\nHello, now.\n:::\n\nSee :mf-insert{req=ACME-7 id=2} here.\n"
	set := books.Set{
		Commit: c1,
		Books: []books.BookFiles{{Book: books.Book{Name: "help", Folder: "help", Config: []byte("name: help\n")}, Files: []books.File{
			{Path: "start.md", Data: []byte(page)},
			// A directive that reads as a mark now, which protophor's
			// format left as text.
			{Path: "stray.md", Data: []byte("# Stray\n\nA :mf-ins[word]{req=X-1}.\n")},
		}}},
		Requests: []books.Request{{ID: "ACME-7", Config: []byte("title: Seven\nchangelog: Says hi\nslots:\n  1:\n    anchored: " + anchors.Hash("Hello.") +
			"\n    text: |\n      Hi.\n  2:\n    text: \"two\\n\\nparagraphs\"\n")}},
	}
	if _, err := f.books.Replace(ctx, pid, set); err != nil {
		t.Fatal(err)
	}
	if _, err := f.books.SetRequestState(ctx, pid, "ACME-7", books.Proposed); err != nil {
		t.Fatal(err)
	}
	onMarks = true
	if err := f.rq.ConvertBooks(ctx); err != nil {
		t.Fatal(err)
	}
	if got, want := f.page(), "# Start\n\n:::mf-del{req=ACME-7}\nHello, now.\n:::\n:::mf-ins{req=ACME-7}\nHi.\n:::\n\nSee  here.\n"; got != want {
		t.Errorf("start.md = %q, want %q", got, want)
	}
	rq := f.state("ACME-7")
	if string(rq.Config) != "title: Seven\nchangelog: Says hi\n" || rq.State != books.Proposed || rq.Version != 1 || rq.Check == nil || !rq.Check.Ready {
		t.Errorf("ACME-7 = %+v, %q; want its request.yml with no slots, proposed at version 1, ready", rq, rq.Config)
	}
	notes := func() []intercom.Squawk {
		var out []intercom.Squawk
		for _, m := range f.log() {
			if strings.Contains(m.Body, "Jam moved request ACME-7 to self-contained marks") {
				out = append(out, m)
			}
		}
		return out
	}
	got := notes()
	if len(got) != 1 || !strings.Contains(got[0].Body, "slot 1: the text its anchor encloses has changed") || !strings.Contains(got[0].Body, "the slot's text is lost") {
		t.Fatalf("work log = %+v; want one note naming the stale slot and the lost one", f.log())
	}
	// The stray directive is escaped, the text it was, with a revision.
	stray, _ := f.books.File(ctx, pid, "help", "stray.md")
	revs, _ := f.books.Revisions(ctx, pid, "help", "stray.md")
	if string(stray.Data) != "# Stray\n\nA \\:mf-ins[word]{req=X-1}.\n" || len(revs) != 2 {
		t.Errorf("stray.md = %q, %d revisions; want it escaped, with a second revision", stray.Data, len(revs))
	}
	// Once on marks, the books are left alone.
	if err := f.rq.ConvertBooks(ctx); err != nil {
		t.Fatal(err)
	}
	if f.state("ACME-7").Version != 1 || len(notes()) != 1 {
		t.Errorf("a second ConvertBooks changed something: %+v, %d notes", f.state("ACME-7"), len(notes()))
	}
}
