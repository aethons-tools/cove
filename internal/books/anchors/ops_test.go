package anchors

import (
	"encoding/base64"
	"errors"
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

// opsBooks returns books with pages and requests (request.yml texts, by id).
func opsBooks(t *testing.T, pages map[string]string, requests map[string]string) Books {
	t.Helper()
	files := map[string]string{}
	for p, text := range pages {
		files[BooksDir+"/"+p] = text
	}
	for id, yml := range requests {
		files[RequestsDir+"/"+id+"/"+RequestYML] = yml
	}
	return loadTree(t, files)
}

func str(s string) *string { return &s }

// edited applies ops to request id and returns the books after, failing on
// a refusal, or when the request is left with a finding Check would report.
func edited(t *testing.T, b Books, id string, ops ...Op) (Books, Edited) {
	t.Helper()
	e, err := ApplyOps(b, id, ops)
	if err != nil {
		t.Fatalf("ApplyOps: %v", err)
	}
	after := Books{Pages: map[string]string{}, Files: b.Files, Requests: map[string]*Request{}, Broken: b.Broken}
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
	for _, p := range analyze(after).problems {
		if p.Req == id && p.Code != "unanchored" {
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

const reqR = "title: R\nchangelog: R\n"

func slotOf(t *testing.T, r *Request, id string) Slot {
	t.Helper()
	s, ok := r.Slot(id)
	if !ok {
		t.Fatalf("no slot %s in %+v", id, r.Slots)
	}
	return s
}

func TestOpChange(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": opsPage}, map[string]string{"R": reqR})
	after, e := edited(t, b, "R", Op{Op: "change", Page: "p.md", Find: "and a tag", Text: str("and a signed tag")})
	if !strings.Contains(after.Pages["p.md"], ":mf-change[and a tag]{req=R id=1}") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	s := slotOf(t, e.Request, "1")
	if *s.Text != "and a signed tag" || *s.Anchored != Hash("and a tag") {
		t.Errorf("slot %+v", s)
	}
	// A second change takes the next slot.
	_, e = edited(t, after, "R", Op{Op: "change", Page: "p.md", Find: "Fridays", Text: str("Mondays")})
	slotOf(t, e.Request, "2")
}

func TestOpChangeRefusals(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": opsPage, "q.md": "Keep :mf-change[this]{req=O id=1} here.\n"},
		map[string]string{"R": reqR, "O": "title: O\nchangelog: O\nslots:\n  1:\n    anchored: " + Hash("this") + "\n    text: that\n"})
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
		{"other request", Op{Op: "change", Page: "q.md", Find: "is", Text: str("x")}, "inside O's anchor for slot 1"},
		{"in not after", Op{Op: "change", In: &SlotRef{"O", "1"}, Find: "that", Text: str("x")}, "O isn't in R's after"},
		{"unknown op", Op{Op: "rename"}, `there's no op "rename"`},
	} {
		t.Run(c.name, func(t *testing.T) { refusedOps(t, b, "R", c.want, c.op) })
	}
	// The refusal names the op, and the ops before it don't stay.
	_, err := ApplyOps(b, "R", []Op{{Op: "change", Page: "p.md", Find: "Fridays", Text: str("x")}, {Op: "drop", Slot: "9"}})
	if err == nil || !strings.Contains(err.Error(), "op 2 (drop): R has no slot 9") {
		t.Errorf("got %v", err)
	}
	if strings.Contains(b.Pages["p.md"], "mf-") {
		t.Error("ApplyOps changed the books it was given")
	}
}

func TestOpInsert(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": opsPage}, map[string]string{"R": reqR})
	after, e := edited(t, b, "R", Op{Op: "insert", Page: "p.md", Find: "a tag", Text: str(" and a date")})
	if !strings.Contains(after.Pages["p.md"], "a tag:mf-insert{req=R id=1}.") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	if s := slotOf(t, e.Request, "1"); s.Anchored != nil || *s.Text != " and a date" {
		t.Errorf("slot %+v", s)
	}
	after, _ = edited(t, b, "R", Op{Op: "insert", Page: "p.md", Find: "Each", Before: true, Text: str("Before ")})
	if !strings.Contains(after.Pages["p.md"], ":mf-insert{req=R id=1}Each release") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	// Text that ends with a line break is blocks, after the block find ends
	// in, or before the one it starts in.
	after, _ = edited(t, b, "R", Op{Op: "insert", Page: "p.md", Find: "ship notes", Text: str("A new paragraph.\n")})
	if !strings.Contains(after.Pages["p.md"], "It ships on Fridays.\n\n::mf-insert{req=R id=1}\n\n* One item") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	after, _ = edited(t, b, "R", Op{Op: "insert", Page: "p.md", Find: "Two items", Before: true, Text: str("Intro.\n")})
	if !strings.Contains(after.Pages["p.md"], "It ships on Fridays.\n\n::mf-insert{req=R id=1}\n\n* One item") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	after, _ = edited(t, b, "R", Op{Op: "insert", Page: "p.md", Find: "to ship.", Text: str("The end.\n")})
	if !strings.HasSuffix(after.Pages["p.md"], "to ship.\n\n::mf-insert{req=R id=1}\n") {
		t.Errorf("page:\n%q", after.Pages["p.md"])
	}
	refusedOps(t, b, "R", "in code", Op{Op: "insert", Page: "p.md", Find: "`just", Text: str("x")})
	refusedOps(t, b, "R", "a delete takes no text", Op{Op: "delete", Page: "p.md", Find: "Fridays", Text: str("x")})
}

func TestOpDelete(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": opsPage}, map[string]string{"R": reqR})
	after, e := edited(t, b, "R", Op{Op: "delete", Page: "p.md", Find: "Two"})
	if !strings.Contains(after.Pages["p.md"], ":::mf-delete{req=R id=1}\n\n* One item\n* Two items\n\n:::") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	if s := slotOf(t, e.Request, "1"); s.Text != nil || *s.Anchored != Hash("* One item * Two items") {
		t.Errorf("slot %+v", s)
	}
}

// afterBooks has request A, whose change slot text holds a paragraph, and
// R, after A.
func afterBooks(t *testing.T) Books {
	page := "One.\n\n:::mf-change{req=A id=1}\n\nOld.\n\n:::\n\nTwo.\n"
	return opsBooks(t, map[string]string{"p.md": page}, map[string]string{
		"A": "title: A\nchangelog: A\nslots:\n  1:\n    anchored: " + Hash("Old.") + "\n    text: |\n      New text here.\n",
		"R": reqR + "after: [A]\n",
	})
}

func TestOpsInAnotherRequestsSlot(t *testing.T) {
	b := afterBooks(t)
	after, e := edited(t, b, "R", Op{Op: "change", In: &SlotRef{"A", "1"}, Find: "text", Text: str("words")})
	if got := *slotOf(t, after.Requests["A"], "1").Text; got != "New :mf-change[text]{req=R id=1} here.\n" {
		t.Errorf("A's slot text %q", got)
	}
	if _, ok := e.Requests["A"]; !ok {
		t.Error("A isn't among the requests edited")
	}
	if len(e.Pages) != 0 {
		t.Errorf("pages edited: %v", e.Pages)
	}
	// Dropping the slot strips the anchor from A's slot text.
	after, _ = edited(t, after, "R", Op{Op: "drop", Slot: "1"})
	if got := *slotOf(t, after.Requests["A"], "1").Text; got != "New text here.\n" {
		t.Errorf("A's slot text %q", got)
	}
}

func TestOpSlotDropReanchor(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": opsPage}, map[string]string{"R": reqR})
	after, _ := edited(t, b, "R",
		Op{Op: "change", Page: "p.md", Find: "and a tag", Text: str("x")},
		Op{Op: "delete", Page: "p.md", Find: "Two items"},
		Op{Op: "slot", Slot: "1", Text: str("and two tags")})
	if got := *slotOf(t, after.Requests["R"], "1").Text; got != "and two tags" {
		t.Errorf("slot 1 text %q", got)
	}
	refusedOps(t, after, "R", "slot 2 is a delete's", Op{Op: "slot", Slot: "2", Text: str("x")})
	refusedOps(t, after, "R", "R has no slot 7", Op{Op: "slot", Slot: "7", Text: str("x")})

	// A stale slot reanchors to what its anchor encloses now.
	stale := after.Pages["p.md"]
	after.Pages = map[string]string{"p.md": strings.Replace(stale, "[and a tag]", "[and a\n  big tag]", 1)}
	if s := analyze(after).states["R"]; len(s.Stale) != 1 {
		t.Fatalf("stale %v", s.Stale)
	}
	after, _ = edited(t, after, "R", Op{Op: "reanchor", Slot: "1"})
	if got := *slotOf(t, after.Requests["R"], "1").Anchored; got != Hash("and a big tag") {
		t.Errorf("anchored %s", got)
	}

	after, e := edited(t, after, "R", Op{Op: "drop", Slot: "2"})
	if strings.Contains(after.Pages["p.md"], "mf-delete") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
	if _, ok := e.Request.Slot("2"); ok {
		t.Error("slot 2 is still there")
	}
	// A slot with no anchor drops too.
	b.Requests["R"].Slots = []Slot{{ID: "5", Text: str("x")}}
	_, e = edited(t, b, "R", Op{Op: "drop", Slot: "5"})
	if len(e.Request.Slots) != 0 {
		t.Errorf("slots %+v", e.Request.Slots)
	}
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
	if len(r.Removes) != 1 || r.Removes[0] != (Removal{"old.md", PageHash("# Old\n")}) {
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
	// A folder where a page the request removes was is fine, as for Apply.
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
	refusedOps(t, afterBooks(t), "NOPE", "there's no request NOPE", Op{Op: "fields", Title: str("x")})
}

// A new slot's id is past those of the request's anchors already in the
// books, even one with no slot, so that no two anchors share an id.
func TestOpsNewSlotPassesStrayAnchors(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": opsPage, "q.md": "# Q\n\n:mf-change[Stray]{req=R id=1}\n"}, map[string]string{"R": reqR})
	e, err := ApplyOps(b, "R", []Op{{Op: "change", Page: "p.md", Find: "Fridays", Text: str("Mondays")}})
	if err != nil {
		t.Fatalf("ApplyOps: %v", err)
	}
	if len(e.Request.Slots) != 1 || e.Request.Slots[0].ID != "2" {
		t.Errorf("slots %+v, want one slot 2", e.Request.Slots)
	}
	after := Books{Pages: map[string]string{"p.md": e.Pages["p.md"], "q.md": b.Pages["q.md"]}, Requests: map[string]*Request{"R": e.Request}}
	for _, p := range analyze(after).problems {
		if p.Code == "duplicate-slot" {
			t.Errorf("finding after the op: %+v", p)
		}
	}
	// The page op takes the same ids.
	text := strings.Replace(opsPage, "Two items", "Two more items", 1)
	e, err = ApplyOps(b, "R", []Op{{Op: "page", Page: "p.md", Text: &text}})
	if err != nil {
		t.Fatalf("ApplyOps: %v", err)
	}
	if len(e.Request.Slots) != 1 || e.Request.Slots[0].ID != "2" {
		t.Errorf("slots %+v, want one slot 2", e.Request.Slots)
	}
}

func TestOpsRefuseAFormatError(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": opsPage}, map[string]string{"R": reqR})
	// A slot's text with an anchor of its own request.
	refusedOps(t, b, "R", "it makes format errors", Op{Op: "change", Page: "p.md", Find: "Fridays", Text: str(":mf-insert{req=R id=9}")})
}

// frontOf returns request r's front entry for p.md's field.
func frontOf(t *testing.T, r *Request, field string) FrontEntry {
	t.Helper()
	f, ok := r.FrontEntry("p.md", field)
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
	if f := frontOf(t, e.Request, "summary"); *f.Anchored != Hash("A page") || *f.Text != `"Releases: how they ship."` {
		t.Errorf("set: %+v", f)
	}
	if f := frontOf(t, e.Request, "read_when"); f.Anchored != nil || *f.Text != "- you ship\n- you tag\n" {
		t.Errorf("add: %+v", f)
	}
	want := "---\nsummary: \"Releases: how they ship.\"\nread_when:\n  - you ship\n  - you tag\n---\n"
	if got := Overlay(after, []string{"R"}).Pages["p.md"]; !strings.HasPrefix(got, want) {
		t.Errorf("view:\n%s", got)
	}
	// Deleting a field the request adds drops its entry; deleting one the
	// page has writes an anchored-only entry.
	after, e = edited(t, after, "R",
		Op{Op: "front", Page: "p.md", Field: "read_when"},
		Op{Op: "front", Page: "p.md", Field: "summary"})
	if _, ok := e.Request.FrontEntry("p.md", "read_when"); ok {
		t.Errorf("read_when kept: %+v", e.Request.Front)
	}
	if f := frontOf(t, e.Request, "summary"); *f.Anchored != Hash("A page") || f.Text != nil {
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
	yml, err := WriteRequest(frontRequest(t, b))
	if err != nil || !strings.Contains(yml, "front:\n  p.md:\n    summary:\n") {
		t.Errorf("request.yml %v:\n%s", err, yml)
	}
}

// frontRequest returns R with a front op for p.md's summary applied.
func frontRequest(t *testing.T, b Books) *Request {
	t.Helper()
	_, e := edited(t, b, "R", Op{Op: "front", Page: "p.md", Field: "summary", Text: str("x")})
	return e.Request
}

func TestOpFrontRefusals(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": opsPage}, map[string]string{
		"R": reqR,
		"O": "title: O\nchangelog: O\nfront:\n  p.md:\n    summary:\n      anchored: " + Hash("A page") + "\n      text: B page\n",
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
	if f := frontOf(t, e.Request, "summary"); *f.Anchored != Hash("B page") {
		t.Errorf("after O: %+v", f)
	}
}

func TestPageOpFront(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": "---\nsummary: A page\ntitle: T\nread_when: never\n---\n# P\n\nText.\n"}, map[string]string{
		"R": reqR,
		"O": "title: O\nchangelog: O\nfront:\n  p.md:\n    title:\n      anchored: " + Hash("T") + "\n      text: U\n",
	})
	view := viewOf(b)
	text := strings.Replace(strings.Replace(view, "summary: A page", "summary: B page", 1), "read_when: never\n", "owns: it\n", 1)
	text = strings.Replace(text, "Text.\n", "Text.\n\nMore.\n", 1)
	after, e := pageOp(t, b, text)
	if len(e.Request.Front) != 3 {
		t.Errorf("front %+v", e.Request.Front)
	}
	if f := frontOf(t, e.Request, "summary"); *f.Anchored != Hash("A page") || *f.Text != "B page" {
		t.Errorf("summary %+v", f)
	}
	if f := frontOf(t, e.Request, "read_when"); *f.Anchored != Hash("never") || f.Text != nil {
		t.Errorf("read_when %+v", f)
	}
	if f := frontOf(t, e.Request, "owns"); f.Anchored != nil || *f.Text != "it" {
		t.Errorf("owns %+v", f)
	}
	if strings.Contains(after.Pages["p.md"], "B page") || !strings.Contains(after.Pages["p.md"], "::mf-insert{req=R id=1}") {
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
	if f := frontOf(t, e.Request, "title"); *f.Anchored != Hash("U") || *f.Text != "V" {
		t.Errorf("title %+v", f)
	}
}
