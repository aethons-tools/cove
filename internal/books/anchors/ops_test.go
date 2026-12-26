package anchors

import (
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
)

const opsPage = `---
summary: A page
---
# Releases

Each release has *ship notes* and a tag.
It ships on Fridays.

* One item
* Two items

Run ` + "`just ship`" + ` to ship.
`

// opsBooks returns books with pages and requests (request.yml texts, by
// id), in the marks model.
func opsBooks(t *testing.T, pages map[string]string, requests map[string]string) Books {
	t.Helper()
	b := Books{Pages: map[string]string{}, Files: map[string]string{}, Requests: map[string]*MarkRequest{}, Broken: map[string]bool{}}
	for p, text := range pages {
		b.Pages[p] = text
	}
	for id, yml := range requests {
		r, problems := ParseMarkRequest(id, yml)
		if len(problems) > 0 {
			t.Fatalf("%s: %+v", id, problems)
		}
		b.Requests[id] = r
	}
	return b
}

func str(s string) *string { return &s }

// withEdit returns b with e's changes to request id in it.
func withEdit(b Books, id string, e Edited) Books {
	after := Books{Pages: map[string]string{}, Files: b.Files, Requests: map[string]*MarkRequest{}, Broken: b.Broken}
	for p, text := range b.Pages {
		after.Pages[p] = text
	}
	for p, text := range e.Pages {
		after.Pages[p] = text
	}
	for q, r := range b.Requests {
		after.Requests[q] = r
	}
	for q, r := range e.Requests {
		after.Requests[q] = r
	}
	after.Requests[id] = e.Request
	return after
}

// edited applies ops to request id and returns the books after, failing on
// a refusal, or when the request is left with a finding Check would report.
func edited(t *testing.T, b Books, id string, ops ...Op) (Books, Edited) {
	t.Helper()
	e, err := ApplyOps(b, id, ops)
	if err != nil {
		t.Fatalf("ApplyOps: %v", err)
	}
	after := withEdit(b, id, e)
	problems, _ := Analyze(after)
	for _, p := range problems {
		if p.Req == id {
			t.Errorf("finding after the ops: %+v", p)
		}
	}
	return after, e
}

// refusedOps asserts that ApplyOps refuses with a reason that holds want.
func refusedOps(t *testing.T, b Books, id, want string, ops ...Op) {
	t.Helper()
	_, err := ApplyOps(b, id, ops)
	var r *Refusal
	if !errors.As(err, &r) || !strings.Contains(strings.Join(r.Reasons, "; "), want) {
		t.Fatalf("got %v, want a refusal with %q", err, want)
	}
}

// viewOf returns page p.md as book_read(p.md, [R]) gives it.
func viewOf(b Books) string { return OverlayMarks(b, []string{"R"}).Pages["p.md"] }

const reqR = "title: R\nchangelog: R\n"

func TestOpChange(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": opsPage}, map[string]string{"R": reqR})
	after, e := edited(t, b, "R", Op{Op: "change", Page: "p.md", Find: "and a tag", Text: str("and a signed tag")})
	if !strings.Contains(after.Pages["p.md"], ":mf-del[and a tag]{req=R}:mf-ins[and a signed tag]{req=R}.") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	if len(e.Requests) != 0 {
		t.Errorf("other requests changed: %v", e.Requests)
	}
	if got := viewOf(after); !strings.Contains(got, "*ship notes* and a signed tag.") {
		t.Errorf("view:\n%s", got)
	}
	// A change that cuts emphasis takes all of it.
	after, _ = edited(t, b, "R", Op{Op: "change", Page: "p.md", Find: "ship notes* and", Text: str("notes* and")})
	if !strings.Contains(after.Pages["p.md"], "has :mf-del[*ship notes* and]{req=R}:mf-ins[*notes* and]{req=R} a tag") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	// A change across blocks is container marks around the blocks it
	// touches.
	after, _ = edited(t, b, "R", Op{Op: "change", Page: "p.md", Find: "Fridays.\n\n* One", Text: str("Mondays.\n\n* First")})
	want := ":::mf-del{req=R}\n\nEach release has *ship notes* and a tag.\nIt ships on Fridays.\n\n* One item\n* Two items\n\n:::\n\n" +
		":::mf-ins{req=R}\n\nEach release has *ship notes* and a tag.\nIt ships on Mondays.\n\n* First item\n* Two items\n\n:::\n\nRun"
	if !strings.Contains(after.Pages["p.md"], want) {
		t.Errorf("page:\n%s\nwant it to hold:\n%s", after.Pages["p.md"], want)
	}
	// A change to text with a blank line in it is blocks.
	after, _ = edited(t, b, "R", Op{Op: "change", Page: "p.md", Find: "Fridays.", Text: str("Fridays.\n\nAnd Mondays.")})
	if !strings.Contains(after.Pages["p.md"], ":::mf-ins{req=R}\n\nEach release has *ship notes* and a tag.\nIt ships on Fridays.\n\nAnd Mondays.\n\n:::") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
}

func TestOpChangeRefusals(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": opsPage, "q.md": "Keep :mf-del[this]{req=O}:mf-ins[that]{req=O} here.\n"},
		map[string]string{"R": reqR, "O": "title: O\nchangelog: O\n"})
	for _, c := range []struct {
		name string
		op   Op
		want string
	}{
		{"not there", Op{Op: "change", Page: "p.md", Find: "nowhere", Text: str("x")}, "find isn't in the text"},
		{"twice", Op{Op: "change", Page: "p.md", Find: "ship", Text: str("x")}, "find is in the text 4 times"},
		{"front matter", Op{Op: "change", Page: "p.md", Find: "A page", Text: str("x")}, "front matter"},
		{"code", Op{Op: "change", Page: "p.md", Find: "just ship", Text: str("x")}, "in code"},
		{"no page", Op{Op: "change", Page: "none.md", Find: "x", Text: str("x")}, "there's no page none.md"},
		{"no text", Op{Op: "change", Page: "p.md", Find: "Fridays"}, "it needs text"},
		{"no find", Op{Op: "change", Page: "p.md", Text: str("x")}, "it needs find"},
		{"in another's mf-del", Op{Op: "change", Page: "q.md", Find: "his", Text: str("x")}, "it's in text O removes"},
		{"in another's mf-ins", Op{Op: "change", Page: "q.md", Find: "hat", Text: str("x")}, "it's in text O adds: add O to R's after"},
		{"around another's mark", Op{Op: "change", Page: "q.md", Find: "Keep :mf-del[this]{req=O}", Text: str("x")}, "it's around O's mf-del"},
		{"across part of a mark", Op{Op: "change", Page: "q.md", Find: "Keep :mf-del[th", Text: str("x")}, "it's across part of O's mf-del"},
		{"in not after", Op{Op: "change", In: "O", Find: "that", Text: str("x")}, "O isn't in R's after"},
		{"unknown op", Op{Op: "rename"}, `there's no op "rename"`},
		{"slot is gone", Op{Op: "slot", Text: str("x")}, `there's no op "slot"`},
		{"reanchor is gone", Op{Op: "reanchor"}, `there's no op "reanchor"`},
	} {
		t.Run(c.name, func(t *testing.T) { refusedOps(t, b, "R", c.want, c.op) })
	}
	// The refusal names the op, and the ops before it don't stay.
	_, err := ApplyOps(b, "R", []Op{{Op: "change", Page: "p.md", Find: "Fridays", Text: str("x")}, {Op: "drop", Page: "p.md", Find: "nowhere"}})
	if err == nil || !strings.Contains(err.Error(), "op 2 (drop): find isn't in the text") {
		t.Errorf("got %v", err)
	}
	if strings.Contains(b.Pages["p.md"], "mf-") {
		t.Error("ApplyOps changed the books it was given")
	}
}

func TestOpInsert(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": opsPage}, map[string]string{"R": reqR})
	after, _ := edited(t, b, "R", Op{Op: "insert", Page: "p.md", Find: "a tag", Text: str(" and a date")})
	if !strings.Contains(after.Pages["p.md"], "a tag:mf-ins[ and a date]{req=R}.") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	after, _ = edited(t, b, "R", Op{Op: "insert", Page: "p.md", Find: "Each", Before: true, Text: str("Before ")})
	if !strings.Contains(after.Pages["p.md"], ":mf-ins[Before ]{req=R}Each release") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	// Text with a bracket that has no partner is written as a character
	// reference, which the view turns back.
	after, _ = edited(t, b, "R", Op{Op: "insert", Page: "p.md", Find: "a tag", Text: str(" [sic")})
	if got := viewOf(after); !strings.Contains(got, "a tag [sic.") {
		t.Errorf("view:\n%s\npage:\n%s", got, after.Pages["p.md"])
	}
	// Text that ends with a line break is blocks, after the block find ends
	// in, or before the one it starts in.
	after, _ = edited(t, b, "R", Op{Op: "insert", Page: "p.md", Find: "ship notes", Text: str("A new paragraph.\n")})
	if !strings.Contains(after.Pages["p.md"], "It ships on Fridays.\n\n:::mf-ins{req=R}\n\nA new paragraph.\n\n:::\n\n* One item") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	after, _ = edited(t, b, "R", Op{Op: "insert", Page: "p.md", Find: "Two items", Before: true, Text: str("Intro.\n")})
	if !strings.Contains(after.Pages["p.md"], "It ships on Fridays.\n\n:::mf-ins{req=R}\n\nIntro.\n\n:::\n\n* One item") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	after, _ = edited(t, b, "R", Op{Op: "insert", Page: "p.md", Find: "to ship.", Text: str("The end.\n")})
	if !strings.HasSuffix(after.Pages["p.md"], "to ship.\n\n:::mf-ins{req=R}\n\nThe end.\n\n:::\n") {
		t.Errorf("page:\n%q", after.Pages["p.md"])
	}
	refusedOps(t, b, "R", "in code", Op{Op: "insert", Page: "p.md", Find: "`just", Text: str("x")})
	refusedOps(t, b, "R", "a delete takes no text", Op{Op: "delete", Page: "p.md", Find: "Fridays", Text: str("x")})
	refusedOps(t, b, "R", "an insert needs text", Op{Op: "insert", Page: "p.md", Find: "Fridays", Text: str("")})
	refusedOps(t, opsBooks(t, map[string]string{"p.md": "A [link](https://example.com) here.\n"}, map[string]string{"R": reqR}), "R",
		"it's inside markup", Op{Op: "insert", Page: "p.md", Find: "https://", Text: str("x")})
}

func TestOpDelete(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": opsPage}, map[string]string{"R": reqR})
	after, _ := edited(t, b, "R", Op{Op: "delete", Page: "p.md", Find: "Two"})
	if !strings.Contains(after.Pages["p.md"], "* One item\n* :mf-del[Two]{req=R} items") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	after, _ = edited(t, b, "R", Op{Op: "delete", Page: "p.md", Find: "item\n* Two"})
	if !strings.Contains(after.Pages["p.md"], ":::mf-del{req=R}\n\n* One item\n* Two items\n\n:::") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	if got := viewOf(after); strings.Contains(got, "One item") {
		t.Errorf("view:\n%s", got)
	}
}

// afterBooks has request A, which changes a paragraph to another, and R,
// after A.
func afterBooks(t *testing.T) Books {
	page := "One.\n\n:::mf-del{req=A}\n\nOld.\n\n:::\n\n:::mf-ins{req=A}\n\nNew text here.\n\n:::\n\nTwo.\n"
	return opsBooks(t, map[string]string{"p.md": page}, map[string]string{
		"A": "title: A\nchangelog: A\n",
		"R": reqR + "after: [A]\n",
	})
}

func TestOpsInTheTextAnotherRequestAdds(t *testing.T) {
	b := afterBooks(t)
	after, e := edited(t, b, "R", Op{Op: "change", In: "A", Find: "text", Text: str("words")})
	if !strings.Contains(after.Pages["p.md"], ":::mf-ins{req=A}\n\nNew :mf-del[text]{req=R}:mf-ins[words]{req=R} here.\n\n:::") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	if len(e.Requests) != 0 {
		t.Errorf("requests edited: %v", e.Requests)
	}
	if got := viewOf(after); !strings.Contains(got, "New words here.") {
		t.Errorf("view:\n%s", got)
	}
	// Container marks inside A's mf-ins lengthen its fences.
	after, _ = edited(t, b, "R", Op{Op: "delete", In: "A", Find: "New text here."})
	want := "::::mf-ins{req=A}\n\n:::mf-del{req=R}\n\nNew text here.\n\n:::\n\n::::"
	if !strings.Contains(after.Pages["p.md"], want) {
		t.Errorf("page:\n%s\nwant it to hold:\n%s", after.Pages["p.md"], want)
	}
	// Dropping R's mark leaves A's text as it was.
	after, _ = edited(t, after, "R", Op{Op: "drop", Page: "p.md", Find: "New text here."})
	if strings.Contains(after.Pages["p.md"], "req=R") || !strings.Contains(viewOf(after), "New text here.") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	// In A's new page, a mark goes in its text.
	b.Requests["A"].Files = map[string]string{"new.md": "# New\n\nFresh words.\n"}
	_, e = edited(t, b, "R", Op{Op: "change", In: "A", Page: "new.md", Find: "Fresh", Text: str("Fresher")})
	if got := e.Requests["A"].Files["new.md"]; got != "# New\n\n:mf-del[Fresh]{req=R}:mf-ins[Fresher]{req=R} words.\n" {
		t.Errorf("A's new page %q", got)
	}
	refusedOps(t, b, "R", "find isn't in the text A adds", Op{Op: "change", In: "A", Find: "Two", Text: str("x")})
	refusedOps(t, b, "R", "it's in text A removes", Op{Op: "change", Page: "p.md", Find: "Old", Text: str("x")})
}

func TestOpsOnTheRequestsOwnMarks(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": opsPage}, map[string]string{"R": reqR})
	after, _ := edited(t, b, "R", Op{Op: "change", Page: "p.md", Find: "and a tag", Text: str("and a signed tag")})
	// An edit in the text the request adds edits it as it is.
	again, _ := edited(t, after, "R", Op{Op: "change", Page: "p.md", Find: "signed", Text: str("dated")})
	if !strings.Contains(again.Pages["p.md"], ":mf-del[and a tag]{req=R}:mf-ins[and a dated tag]{req=R}.") {
		t.Errorf("page:\n%s", again.Pages["p.md"])
	}
	// Deleting all of it drops the mf-ins, leaving the mf-del.
	again, _ = edited(t, after, "R", Op{Op: "delete", Page: "p.md", Find: "and a signed tag"})
	if !strings.Contains(again.Pages["p.md"], "*ship notes* :mf-del[and a tag]{req=R}.") {
		t.Errorf("page:\n%s", again.Pages["p.md"])
	}
	refusedOps(t, after, "R", "it's in text R removes: drop that mark first", Op{Op: "change", Page: "p.md", Find: "and a tag", Text: str("x")})
	refusedOps(t, after, "R", "it's around R's own mf-del", Op{Op: "change", Page: "p.md", Find: "notes* :mf-del[and a tag]{req=R}", Text: str("x")})

	// drop takes a mark out: an mf-del keeps its text, an mf-ins goes.
	dropped, _ := edited(t, after, "R", Op{Op: "drop", Page: "p.md", Find: "signed"})
	if !strings.Contains(dropped.Pages["p.md"], "*ship notes* :mf-del[and a tag]{req=R}.") {
		t.Errorf("page:\n%s", dropped.Pages["p.md"])
	}
	dropped, _ = edited(t, dropped, "R", Op{Op: "drop", Page: "p.md", Find: "and a tag"})
	if dropped.Pages["p.md"] != opsPage {
		t.Errorf("page:\n%s", dropped.Pages["p.md"])
	}
	blocks, _ := edited(t, b, "R", Op{Op: "delete", Page: "p.md", Find: "item\n* Two"})
	dropped, _ = edited(t, blocks, "R", Op{Op: "drop", Page: "p.md", Find: "One item"})
	if dropped.Pages["p.md"] != opsPage {
		t.Errorf("page:\n%q", dropped.Pages["p.md"])
	}
	refusedOps(t, b, "R", "find isn't in a mark of R", Op{Op: "drop", Page: "p.md", Find: "Fridays"})
	refusedOps(t, b, "R", "it needs a page and find", Op{Op: "drop", Page: "p.md"})
	added, _ := edited(t, b, "R", Op{Op: "add-page", Path: "new.md", Text: str("# New\n\nText.\n")})
	refusedOps(t, added, "R", "new.md is R's own new page, which holds no marks of its to drop", Op{Op: "drop", Page: "new.md", Find: "Text."})
}

func TestOpPages(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": opsPage, "old.md": "# Old\n"}, map[string]string{"R": reqR})
	b.Files = map[string]string{"images/a.png": "PNG"}
	after, e := edited(t, b, "R",
		Op{Op: "add-page", Path: "guide/new.md", Text: str("# New\n\nText.\n")},
		Op{Op: "remove-page", Path: "old.md"},
		Op{Op: "add-file", Path: "images/b.png", Data: base64.StdEncoding.EncodeToString([]byte("BYTES"))},
		Op{Op: "change", Page: "guide/new.md", Find: "Text.", Text: str("More text.")},
		Op{Op: "insert", Page: "guide/new.md", Find: "# New", Text: str("Intro.\n")},
	)
	r := e.Request
	if got := r.Files["guide/new.md"]; got != "# New\n\nIntro.\n\nMore text.\n" {
		t.Errorf("new page %q", got)
	}
	if r.Files["images/b.png"] != "BYTES" {
		t.Errorf("files %v", r.Files)
	}
	if len(r.Removes) != 1 || r.Removes[0] != (PageRevision{"old.md", PageRevisionID("# Old\n")}) {
		t.Errorf("removes %+v", r.Removes)
	}
	// Removing a new page drops it; a page op on one rewrites it.
	_, e = edited(t, after, "R", Op{Op: "page", Page: "guide/new.md", Text: str("# Newer\n")}, Op{Op: "remove-page", Path: "guide/new.md"})
	if _, ok := e.Request.Files["guide/new.md"]; ok {
		t.Error("the new page is still there")
	}
	for _, c := range []struct {
		op   Op
		want string
	}{
		{Op{Op: "add-page", Path: "p.md", Text: str("x")}, "p.md is already in the books"},
		{Op{Op: "add-page", Path: "../x.md", Text: str("x")}, "isn't a path under"},
		{Op{Op: "add-page", Path: "x.txt", Text: str("x")}, "a page's path ends in .md"},
		{Op{Op: "add-page", Path: ".hidden/x.md", Text: str("x")}, "dot file"},
		{Op{Op: "add-file", Path: "images/a.png", Data: ""}, "images/a.png is already in the books"},
		{Op{Op: "add-file", Path: "x.md", Data: ""}, "a page goes in with add-page"},
		{Op{Op: "add-file", Path: "x.png", Data: "!!"}, "data isn't base64"},
		{Op{Op: "add-file", Path: "x.png", Data: base64.StdEncoding.EncodeToString(make([]byte, MaxFileSize+1))}, "over 10 MiB"},
		{Op{Op: "remove-page", Path: "none.md"}, "there's no page none.md"},
		{Op{Op: "add-file", Path: "p.md/img.png", Data: ""}, "p.md/img.png needs a folder where the books have a file, p.md"},
		{Op{Op: "add-page", Path: "images/a.png/x/y.md", Text: str("x")}, "needs a folder where the books have a file, images/a.png"},
	} {
		refusedOps(t, b, "R", c.want, c.op)
	}
	// A folder where a page the request removes was is fine, as for
	// ApplyMarks.
	edited(t, after, "R", Op{Op: "add-page", Path: "old.md/new.md", Text: str("# New\n")})
	refusedOps(t, after, "R", "R already removes old.md", Op{Op: "remove-page", Path: "old.md"})
	refusedOps(t, after, "R", "R removes old.md", Op{Op: "change", Page: "old.md", Find: "Old", Text: str("x")})
}

func TestOpFields(t *testing.T) {
	b := afterBooks(t)
	_, e := edited(t, b, "R", Op{Op: "fields", Title: str("New title"), Changelog: str("New line"), After: &[]string{}})
	if e.Request.Title != "New title" || e.Request.Changelog != "New line" || len(e.Request.After) != 0 {
		t.Errorf("request %+v", e.Request)
	}
	refusedOps(t, b, "R", "after can't name the request itself", Op{Op: "fields", After: &[]string{"R"}})
	refusedOps(t, b, "R", "there's no open request NOPE", Op{Op: "fields", After: &[]string{"NOPE"}})
	refusedOps(t, b, "R", "changelog must be one line", Op{Op: "fields", Changelog: str("two\nlines")})
	refusedOps(t, b, "R", "it needs title, changelog or after", Op{Op: "fields"})
}

func TestOpsRefuseARequestThatIsntThere(t *testing.T) {
	refusedOps(t, afterBooks(t), "NOPE", "there's no open request NOPE", Op{Op: "fields", Title: str("x")})
}

func TestOpsRefuseAFormatError(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": opsPage}, map[string]string{"R": reqR})
	// Text with a mark of its own request in it.
	refusedOps(t, b, "R", "it makes format errors", Op{Op: "change", Page: "p.md", Find: "Fridays", Text: str(":mf-ins[x]{req=R}")})
}

// frontOf returns request r's front entry for p.md's field.
func frontOf(t *testing.T, r *MarkRequest, field string) FrontChange {
	t.Helper()
	f, ok := r.frontChange("p.md", field)
	if !ok {
		t.Fatalf("no front entry for %s in %+v", field, r.Front)
	}
	return f
}

func TestOpFront(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": opsPage}, map[string]string{"R": reqR})
	after, e := edited(t, b, "R",
		Op{Op: "front", Page: "p.md", Field: "summary", Text: str(`"Releases: how they ship."`)},
		Op{Op: "front", Page: "p.md", Field: "read_when", Text: str("- you ship\n- you tag\n")})
	if len(e.Pages) != 0 {
		t.Errorf("the page changed:\n%s", e.Pages["p.md"])
	}
	if f := frontOf(t, e.Request, "summary"); *f.Was != "A page" || *f.Text != `"Releases: how they ship."` {
		t.Errorf("set: %+v", f)
	}
	if f := frontOf(t, e.Request, "read_when"); f.Was != nil || *f.Text != "- you ship\n- you tag\n" {
		t.Errorf("add: %+v", f)
	}
	want := "---\nsummary: \"Releases: how they ship.\"\nread_when:\n  - you ship\n  - you tag\n---\n"
	if got := viewOf(after); !strings.HasPrefix(got, want) {
		t.Errorf("view:\n%s", got)
	}
	// Deleting a field the request adds drops its entry; deleting one the
	// page has writes an entry with only was.
	after, e = edited(t, after, "R",
		Op{Op: "front", Page: "p.md", Field: "read_when"},
		Op{Op: "front", Page: "p.md", Field: "summary"})
	if _, ok := e.Request.frontChange("p.md", "read_when"); ok {
		t.Errorf("read_when kept: %+v", e.Request.Front)
	}
	if f := frontOf(t, e.Request, "summary"); *f.Was != "A page" || f.Text != nil {
		t.Errorf("delete: %+v", f)
	}
	// Setting a field back to its value drops its entry, a line break
	// after it or not.
	for _, v := range []string{"A page", "A page\n"} {
		_, e = edited(t, after, "R", Op{Op: "front", Page: "p.md", Field: "summary", Text: str(v)})
		if len(e.Request.Front) != 0 {
			t.Errorf("%q: front %+v", v, e.Request.Front)
		}
	}
	// A change only in whitespace is a change.
	for _, v := range []string{"A  page", "\"A page\"", "|\n  A page\n"} {
		_, e = edited(t, after, "R", Op{Op: "front", Page: "p.md", Field: "summary", Text: str(v)})
		if f := frontOf(t, e.Request, "summary"); *f.Text != v {
			t.Errorf("%q: %+v", v, f)
		}
	}
	yml, err := WriteMarkRequest(e.Request)
	if err != nil || !strings.Contains(yml, "front:\n  p.md:\n    summary:\n      was: |-\n        A page\n") {
		t.Errorf("request.yml %v:\n%s", err, yml)
	}
}

func TestOpFrontRefusals(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": opsPage}, map[string]string{
		"R": reqR,
		"O": "title: O\nchangelog: O\nfront:\n  p.md:\n    summary:\n      was: A page\n      text: B page\n",
	})
	for _, c := range []struct {
		name string
		op   Op
		want string
	}{
		{"no field", Op{Op: "front", Page: "p.md"}, "it needs a page and a field"},
		{"no page", Op{Op: "front", Page: "none.md", Field: "x", Text: str("x")}, "there's no page none.md"},
		{"not YAML", Op{Op: "front", Page: "p.md", Field: "x", Text: str("[a")}, "isn't a YAML value"},
		{"delete a field it hasn't", Op{Op: "front", Page: "p.md", Field: "x"}, "p.md hasn't the field x"},
		{"another request's field", Op{Op: "front", Page: "p.md", Field: "summary", Text: str("x")}, "O changes summary in p.md too, and isn't in R's after: add O to after first"},
	} {
		t.Run(c.name, func(t *testing.T) { refusedOps(t, b, "R", c.want, c.op) })
	}
	refusedOps(t, b, "R", "change a field with {op: front", Op{Op: "change", Page: "p.md", Find: "A page", Text: str("x")})
	// With O in after, the entry is written over O's text.
	_, e := edited(t, b, "R", Op{Op: "fields", After: &[]string{"O"}}, Op{Op: "front", Page: "p.md", Field: "summary", Text: str("C page")})
	if f := frontOf(t, e.Request, "summary"); *f.Was != "B page" {
		t.Errorf("after O: %+v", f)
	}
}

func TestPageOpFront(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": "---\nsummary: A page\ntitle: T\nread_when: never\n---\n# P\n\nText.\n"}, map[string]string{
		"R": reqR,
		"O": "title: O\nchangelog: O\nfront:\n  p.md:\n    title:\n      was: T\n      text: U\n",
	})
	view := viewOf(b)
	text := strings.Replace(strings.Replace(view, "summary: A page", "summary: B page", 1), "read_when: never\n", "owns: it\n", 1)
	text = strings.Replace(text, "Text.\n", "Text.\n\nMore.\n", 1)
	after, e := pageOp(t, b, text)
	if len(e.Request.Front) != 3 {
		t.Errorf("front %+v", e.Request.Front)
	}
	if f := frontOf(t, e.Request, "summary"); *f.Was != "A page" || *f.Text != "B page" {
		t.Errorf("summary %+v", f)
	}
	if f := frontOf(t, e.Request, "read_when"); *f.Was != "never" || f.Text != nil {
		t.Errorf("read_when %+v", f)
	}
	if f := frontOf(t, e.Request, "owns"); f.Was != nil || *f.Text != "it" {
		t.Errorf("owns %+v", f)
	}
	if strings.Contains(after.Pages["p.md"], "B page") || !strings.Contains(after.Pages["p.md"], ":::mf-ins{req=R}\n\nMore.\n\n:::") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	if got, want := viewOf(after), text[:frontEnd(text)]; !strings.HasPrefix(got, want) {
		t.Errorf("view:\n%s\nwant its front matter:\n%s", got, want)
	}
	// Front matter the op can't write as fields' values is refused: YAML
	// that doesn't parse as a whole, an edit that isn't a field's value,
	// and front matter with no closing fence.
	for _, c := range []struct{ name, from, to, want string }{
		{"not YAML", "summary: A page", "summary: a: b", "the front matter isn't valid YAML"},
		{"a comment", "summary: A page\n", "summary: A page\n# note\n", "the front matter changes more than its fields' values"},
		{"reordered", "summary: A page\ntitle: T\n", "title: T\nsummary: A page\n", "the front matter changes more than its fields' values"},
		{"a field added between", "title: T\n", "owns: it\ntitle: T\n", "the front matter changes more than its fields' values"},
		{"unclosed", "read_when: never\n---\n", "read_when: never\n", "the front matter has no closing ---"},
	} {
		t.Run(c.name, func(t *testing.T) {
			refusedOps(t, b, "R", c.want, Op{Op: "page", Page: "p.md", Text: str(strings.Replace(viewOf(b), c.from, c.to, 1))})
		})
	}
	// A change only in whitespace is a change.
	_, e = pageOp(t, b, strings.Replace(viewOf(b), "summary: A page", "summary: \"A  page\"", 1))
	if f := frontOf(t, e.Request, "summary"); *f.Text != "\"A  page\"" {
		t.Errorf("summary %+v", f)
	}
	// A blank line, and a field's value written otherwise, aren't refused.
	_, e = pageOp(t, b, strings.Replace(viewOf(b), "read_when: never\n", "read_when:   never\n\n", 1))
	if len(e.Request.Front) != 0 {
		t.Errorf("front %+v", e.Request.Front)
	}
	// O's field is refused until O is in after.
	refusedOps(t, b, "R", "add O to after first", Op{Op: "page", Page: "p.md", Text: str(strings.Replace(view, "title: T", "title: V", 1))})
	b.Requests["R"].After = []string{"O"}
	view = viewOf(b)
	_, e = pageOp(t, b, strings.Replace(view, "title: U", "title: V", 1))
	if f := frontOf(t, e.Request, "title"); *f.Was != "U" || *f.Text != "V" {
		t.Errorf("title %+v", f)
	}
}

// Blocks put between two blocks with no blank line between them would
// leave one in the as-is text: the block before takes them in, as a
// change.
func TestOpInsertWithNoBlankLine(t *testing.T) {
	page := "---\nsummary: S\n---\n# Title\nFirst paragraph.\n"
	b := opsBooks(t, map[string]string{"p.md": page}, map[string]string{"R": reqR})
	after, _ := edited(t, b, "R", Op{Op: "insert", Page: "p.md", Find: "# Title", Text: str("Intro.\n")})
	want := "---\nsummary: S\n---\n:::mf-del{req=R}\n\n# Title\n\n:::\n\n:::mf-ins{req=R}\n\n# Title\n\nIntro.\n\n:::\nFirst paragraph.\n"
	if after.Pages["p.md"] != want {
		t.Errorf("page:\n%q\nwant:\n%q", after.Pages["p.md"], want)
	}
	if StripMarks(after.Pages["p.md"]) != page {
		t.Errorf("as-is:\n%q", StripMarks(after.Pages["p.md"]))
	}
	if got := viewOf(after); !slices.Equal(keysOf(got), keysOf("---\nsummary: S\n---\n# Title\n\nIntro.\n\nFirst paragraph.\n")) {
		t.Errorf("view:\n%s", got)
	}
	// The page op does the same.
	after, _ = pageOp(t, b, "---\nsummary: S\n---\n# Title\n\nIntro.\n\nFirst paragraph.\n")
	if StripMarks(after.Pages["p.md"]) != page || !strings.Contains(after.Pages["p.md"], ":::mf-ins{req=R}\n\n# Title\n\nIntro.\n\n:::") {
		t.Errorf("page op:\n%q", after.Pages["p.md"])
	}
}

// A container mark in a team-only block would need the block's fence to
// grow, which changes the as-is text: such an edit is refused, but a
// change in a line of it isn't.
func TestOpsInAContainerDirective(t *testing.T) {
	page := "# P\n\n::::mf-ins{req=A}\n\n:::internal\nTeam.\n:::\n\n::::\n"
	b := opsBooks(t, map[string]string{"p.md": page}, map[string]string{"A": "title: A\nchangelog: A\n", "R": reqR + "after: [A]\n"})
	// The internal block is the top-level block of A's text that the mark
	// goes around, so A's fence grows, not the internal block's.
	after, _ := edited(t, b, "R", Op{Op: "delete", In: "A", Find: "Team."})
	if !strings.Contains(after.Pages["p.md"], ":::::mf-ins{req=A}\n\n::::mf-del{req=R}\n\n:::internal\nTeam.\n:::\n\n::::\n\n:::::") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	after, _ = edited(t, b, "R", Op{Op: "change", In: "A", Find: "Team.", Text: str("The team.")})
	if !strings.Contains(after.Pages["p.md"], ":::internal\n:mf-del[Team.]{req=R}:mf-ins[The team.]{req=R}\n:::") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
}

// The page op leaves another open request's marks as they are, and edits
// around them.
func TestPageOpAroundAnotherRequestsMarks(t *testing.T) {
	page := "# P\n\nOne.\n\n:::mf-del{req=O}\nOld.\n:::\n:::mf-ins{req=O}\nNew.\n:::\n\nTwo.\n"
	b := opsBooks(t, map[string]string{"p.md": page}, map[string]string{"O": "title: O\nchangelog: O\n", "R": reqR})
	view := viewOf(b)
	if !strings.Contains(view, ":::mf-ins{req=O}\nNew.\n:::") {
		t.Fatalf("view:\n%s", view)
	}
	_, e := pageOp(t, b, view)
	if len(e.Pages) != 0 {
		t.Errorf("the view as it is changed the page:\n%s", e.Pages["p.md"])
	}
	after, _ := pageOp(t, b, strings.Replace(view, "Two.", "Two more.", 1))
	if !strings.Contains(after.Pages["p.md"], ":::mf-ins{req=O}\nNew.\n:::\n\n:::mf-del{req=R}\n\nTwo.\n\n:::\n\n:::mf-ins{req=R}\n\nTwo more.\n\n:::\n") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
}

// A request's own text that holds a later request's marks keeps them: drop,
// and edits to its new page, refuse to take them out; and the later
// request drops its marks in that new page.
func TestOpsKeepALaterRequestsMarks(t *testing.T) {
	b := afterBooks(t)
	after, _ := edited(t, b, "R", Op{Op: "change", In: "A", Find: "text", Text: str("words")})
	refusedOps(t, after, "A", "the mark holds R's mark", Op{Op: "drop", Page: "p.md", Find: "New"})

	b.Requests["A"].Files = map[string]string{"new.md": "# New\n\nFresh words.\n"}
	after, _ = edited(t, b, "R", Op{Op: "change", In: "A", Page: "new.md", Find: "Fresh", Text: str("Fresher")})
	refusedOps(t, after, "A", "holds R's mark", Op{Op: "change", Page: "new.md", Find: "Fresh]", Text: str("x")})
	refusedOps(t, after, "A", "holds R's mark", Op{Op: "delete", Page: "new.md", Find: "words."})
	refusedOps(t, after, "A", "holds R's mark", Op{Op: "page", Page: "new.md", Text: str("# New\n")})
	refusedOps(t, after, "A", "holds R's mark", Op{Op: "remove-page", Path: "new.md"})
	edited(t, after, "A", Op{Op: "change", Page: "new.md", Find: "# New", Text: str("# Newer")})
	refusedOps(t, after, "A", "inside R's mark", Op{Op: "insert", Page: "new.md", Find: "Fresher", Text: str(" and")})
	edited(t, after, "A", Op{Op: "insert", Page: "new.md", Find: "words.", Text: str(" More.")})
	refusedOps(t, after, "R", "times", Op{Op: "drop", Page: "new.md", Find: "e"})
	_, e := edited(t, after, "R", Op{Op: "drop", Page: "new.md", Find: "Fresher"})
	if got := e.Requests["A"].Files["new.md"]; got != "# New\n\n:mf-del[Fresh]{req=R} words.\n" {
		t.Errorf("A's new page %q", got)
	}

	// R's drop finds the new page that holds its mark, not an earlier
	// request's page of the same path that only names R.
	b.Requests["0"] = &MarkRequest{ID: "0", Title: "0", Changelog: "0", Files: map[string]string{"new.md": "# New\n\nFresher, as R said.\n"}}
	after, _ = edited(t, b, "R", Op{Op: "change", In: "A", Page: "new.md", Find: "Fresh", Text: str("Fresher")})
	_, e = edited(t, after, "R", Op{Op: "drop", Page: "new.md", Find: "Fresher]"})
	if got := e.Requests["A"].Files["new.md"]; got != "# New\n\n:mf-del[Fresh]{req=R} words.\n" {
		t.Errorf("A's new page %q", got)
	}
}

// Dropping an mf-del keeps what it holds, another request's mark too.
func TestDropADelThatHoldsAMark(t *testing.T) {
	page := "# P\n\n::::mf-del{req=A}\n\n:::mf-del{req=R}\nOld.\n:::\n\n::::\n"
	b := opsBooks(t, map[string]string{"p.md": page}, map[string]string{"A": "title: A\nchangelog: A\n", "R": reqR})
	after, _ := edited(t, b, "A", Op{Op: "drop", Page: "p.md", Find: "Old."})
	if got := after.Pages["p.md"]; !strings.Contains(got, ":::mf-del{req=R}\nOld.\n:::") || strings.Contains(got, "req=A") {
		t.Errorf("page:\n%s", got)
	}
}
