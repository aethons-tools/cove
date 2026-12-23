package books_test

import (
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
)

func TestConvertSet(t *testing.T) {
	old := "---\nsummary: Old.\n---\n# Old\n"
	set := books.Set{Commit: "c1", Books: []books.BookFiles{{Book: books.Book{Name: "help", Folder: "help", Config: []byte("name: help\n")}, Files: []books.File{
		{Path: "start.md", Data: []byte("# Start\n\n:::mf-change{req=COV-1 id=1}\nIntro.\n:::\n")},
		{Path: "old.md", Data: []byte(old)},
		{Path: "img.png", Data: []byte{0x89, 'P'}},
	}}}, Requests: []books.Request{
		{ID: "COV-1", State: books.Proposed, Version: 3, Author: "user:ada", Config: []byte("title: T\nchangelog: C\nremoves:\n  help/old.md: " + anchors.PageHash(old) + "\n" +
			"front:\n  help/start.md:\n    summary:\n      text: New.\nslots:\n  1:\n    anchored: " + anchors.Hash("Intro.") + "\n    text: |\n      Welcome.\n"),
			Files: []books.File{{Path: "help/new.md", Data: []byte("# New\n")}}},
		{ID: "COV-2", Config: []byte("title: [\n")},
	}}
	if !books.NeedsConversion(set) {
		t.Fatal("NeedsConversion = false for protophor's format")
	}
	out, problems := books.ConvertSet(set)
	if len(problems) != 1 || problems[0].Code != "bad-request" || problems[0].Req != "COV-2" {
		t.Fatalf("ConvertSet's problems = %+v; want COV-2's bad-request", problems)
	}
	if books.NeedsConversion(out) {
		t.Error("NeedsConversion = true for the converted set")
	}
	if got, want := string(out.Books[0].Files[0].Data), "# Start\n\n:::mf-del{req=COV-1}\nIntro.\n:::\n:::mf-ins{req=COV-1}\nWelcome.\n:::\n"; got != want {
		t.Errorf("start.md = %q, want %q", got, want)
	}
	one := out.Requests[0]
	want := "title: T\nchangelog: C\nremoves:\n  help/old.md: " + anchors.RevisionID(old) + "\nfront:\n  help/start.md:\n    summary:\n      text: |-\n        New.\n"
	if string(one.Config) != want || one.State != books.Proposed || one.Version != 3 || one.Author != "user:ada" || string(one.Files[0].Data) != "# New\n" {
		t.Errorf("COV-1 = %+v\nconfig %q\nwant %q", one, one.Config, want)
	}
	if string(out.Requests[1].Config) != "title: [\n" {
		t.Errorf("a request.yml that can't be read = %q; want it as it was", out.Requests[1].Config)
	}
	if string(set.Books[0].Files[0].Data) == string(out.Books[0].Files[0].Data) {
		t.Error("ConvertSet changed the set it was given")
	}
	_, states := books.Check(out)
	if s := states["COV-1"]; !s.Ready {
		t.Errorf("COV-1's state = %+v; want ready", s)
	}
}

func TestNeedsConversion(t *testing.T) {
	page := func(text string) books.Set {
		return books.Set{Books: []books.BookFiles{{Book: books.Book{Folder: "help"}, Files: []books.File{{Path: "p.md", Data: []byte(text)}}}}}
	}
	request := func(yml string) books.Set {
		return books.Set{Requests: []books.Request{{ID: "COV-1", Config: []byte(yml)}}}
	}
	for name, c := range map[string]struct {
		set  books.Set
		want bool
	}{
		"an anchor":           {page("::mf-insert{req=COV-1 id=1}\n"), true},
		"a mark":              {page(":::mf-ins{req=COV-1}\nx\n:::\n"), false},
		"an anchor in code":   {page("```\n::mf-insert{req=COV-1 id=1}\n```\n"), false},
		"slots":               {request("title: T\nslots:\n  1:\n    text: x\n"), true},
		"a page's hash":       {request("title: T\nremoves:\n  help/p.md: " + anchors.PageHash("x") + "\n"), true},
		"a revision":          {request("title: T\nremoves:\n  help/p.md: " + anchors.RevisionID("x") + "\n"), false},
		"anchored":            {request("title: T\nfront:\n  help/p.md:\n    summary:\n      anchored: " + anchors.Hash("x") + "\n"), true},
		"was":                 {request("title: T\nfront:\n  help/p.md:\n    summary:\n      was: x\n"), false},
		"title and changelog": {request("title: T\nchangelog: C\n"), false},
	} {
		if got := books.NeedsConversion(c.set); got != c.want {
			t.Errorf("%s: NeedsConversion = %v, want %v", name, got, c.want)
		}
	}
}

// A directive that reads as a mark, already in protophor's text, is
// escaped, and a request already on marks stays as it is, marks and all.
func TestConvertSetMarksAlreadyThere(t *testing.T) {
	page := "# Start\n\nA :mf-ins[stray]{req=X-1} word, :mf-del[kept]{req=COV-3}:mf-ins[new]{req=COV-3}.\n\n::mf-insert{req=COV-1 id=1}\n"
	three := "title: Three\nchangelog: C\nremoves:\n  help/old.md: " + anchors.RevisionID("# Old\n") + "\n"
	set := books.Set{Commit: "c1", Books: []books.BookFiles{{Book: books.Book{Name: "help", Folder: "help"}, Files: []books.File{
		{Path: "start.md", Data: []byte(page)},
		{Path: "old.md", Data: []byte("# Old\n")},
	}}}, Requests: []books.Request{
		{ID: "COV-1", Config: []byte("title: One\nchangelog: C\nslots:\n  1:\n    text: |\n      Hi.\n")},
		{ID: "COV-3", Config: []byte(three)},
	}}
	out, problems := books.ConvertSet(set)
	want := "# Start\n\nA \\:mf-ins[stray]{req=X-1} word, :mf-del[kept]{req=COV-3}:mf-ins[new]{req=COV-3}.\n\n:::mf-ins{req=COV-1}\nHi.\n:::\n"
	if got := string(out.Books[0].Files[0].Data); got != want {
		t.Errorf("start.md = %q, want %q", got, want)
	}
	if len(problems) != 1 || problems[0].Code != "bad-mark" || problems[0].Req != "X-1" {
		t.Errorf("problems = %+v; want X-1's escaped directive alone", problems)
	}
	if string(out.Requests[1].Config) != three {
		t.Errorf("COV-3 = %q; want it as it was", out.Requests[1].Config)
	}
	if _, states := books.Check(out); !states["COV-1"].Ready || !states["COV-3"].Ready {
		t.Errorf("states = %+v; want both ready", states)
	}
}

// A request whose request.yml reads the same in both formats is converted
// with the rest: another request's anchor in its new page converts too.
func TestConvertSetAnchorInANewPage(t *testing.T) {
	set := books.Set{Commit: "c1", Books: []books.BookFiles{{Book: books.Book{Name: "help", Folder: "help"}, Files: []books.File{
		{Path: "start.md", Data: []byte("# Start\n\n::mf-insert{req=COV-1 id=1}\n")},
	}}}, Requests: []books.Request{
		{ID: "COV-1", Config: []byte("title: One\nchangelog: C\nafter: [COV-2]\nslots:\n  1:\n    text: |\n      Hi.\n  2:\n    text: |\n      There.\n")},
		{ID: "COV-2", Config: []byte("title: Two\nchangelog: C\n"), Files: []books.File{{Path: "help/new.md", Data: []byte("# New\n\n::mf-insert{req=COV-1 id=2}\n")}}},
	}}
	out, problems := books.ConvertSet(set)
	if len(problems) > 0 || books.NeedsConversion(out) {
		t.Fatalf("problems = %+v, NeedsConversion = %v; want none, and none left", problems, books.NeedsConversion(out))
	}
	if got := string(out.Requests[1].Files[0].Data); got != "# New\n\n:::mf-ins{req=COV-1}\nThere.\n:::\n" {
		t.Errorf("COV-2's new page = %q", got)
	}
}

// Every stray directive in a page is escaped, however many, and a removes
// entry for the page names its revision with the escapes in.
func TestConvertSetEscapesEveryStrayDirective(t *testing.T) {
	page := "# Many\n\n" + strings.Repeat("A :mf-ins[word]{req=X-1} here.\n", 70)
	set := books.Set{Commit: "c1", Books: []books.BookFiles{{Book: books.Book{Name: "help", Folder: "help"}, Files: []books.File{
		{Path: "many.md", Data: []byte(page)},
	}}}, Requests: []books.Request{
		{ID: "COV-1", Config: []byte("title: One\nchangelog: C\nremoves:\n  help/many.md: " + anchors.PageHash(page) + "\n")},
	}}
	out, problems := books.ConvertSet(set)
	if len(problems) != 70 {
		t.Errorf("%d problems; want one for each of the 70 directives", len(problems))
	}
	got := string(out.Books[0].Files[0].Data)
	if marks, _ := anchors.FindMarks(got); len(marks) != 0 || strings.Count(got, "\\:mf-ins") != 70 {
		t.Errorf("many.md keeps %d marks, %d escaped", len(marks), strings.Count(got, "\\:mf-ins"))
	}
	if !books.SameConverted([]byte(page), []byte(anchors.StripMarks(got))) {
		t.Error("SameConverted = false for the escaped page")
	}
	if _, states := books.Check(out); !states["COV-1"].Ready {
		t.Errorf("COV-1 = %+v; want ready: its removes names the escaped page's revision", states["COV-1"])
	}
}

// A page whose as-is text already holds an escaped directive, in code or
// not, converts: its own backslashes aren't the conversion's change.
func TestConvertSetKeepsAnEscapeAlreadyThere(t *testing.T) {
	page := "# P\n\nWrite `\\:mf-del[y]{req=Q}` in code, or \\:mf-ins[z]{req=Q}.\n\n:::mf-change{req=COV-1 id=1}\nOld.\n:::\n"
	set := books.Set{Commit: "c1", Books: []books.BookFiles{{Book: books.Book{Name: "help", Folder: "help", Config: []byte("name: help\n")},
		Files: []books.File{{Path: "p.md", Data: []byte(page)}}}},
		Requests: []books.Request{{ID: "COV-1", Config: []byte("title: One\nchangelog: C\nslots:\n  1:\n    anchored: " + anchors.Hash("Old.") + "\n    text: |\n      New.\n")}}}
	out, problems := books.ConvertSet(set)
	if len(problems) > 0 {
		t.Fatalf("problems = %+v", problems)
	}
	converted := out.Books[0].Files[0].Data
	if !books.SameConverted([]byte(anchors.Strip(page)), []byte(anchors.StripMarks(string(converted)))) {
		t.Errorf("SameConverted = false for %q", converted)
	}
	// As the store converts it: its revision is protophor's as-is text.
	onMarks := false
	s := books.NewMem(func(p string) string {
		if onMarks {
			return anchors.StripMarks(p)
		}
		return anchors.Strip(p)
	})
	if _, err := s.Replace(t.Context(), "prj", set); err != nil {
		t.Fatal(err)
	}
	onMarks = true
	if err := s.Convert(t.Context(), "prj", []books.File{{Path: "help/p.md", Data: converted}}, out.Requests, nil, nil); err != nil {
		t.Fatalf("Convert = %v", err)
	}
}

// A request with fields only marks write, whose new page holds protophor's
// anchors, converts as protophor's, with a note saying so.
func TestConvertSetMixedFormatRequest(t *testing.T) {
	set := books.Set{Commit: "c1", Books: []books.BookFiles{{Book: books.Book{Name: "help", Folder: "help"}, Files: []books.File{
		{Path: "p.md", Data: []byte("---\nsummary: Old.\n---\n# P\n")},
	}}}, Requests: []books.Request{
		{ID: "COV-1", Config: []byte("title: One\nchangelog: C\nafter: [COV-2]\nslots:\n  1:\n    text: |\n      Hi.\n")},
		{ID: "COV-2", Config: []byte("title: Two\nchangelog: C\nfront:\n  help/p.md:\n    summary:\n      was: Old.\n      text: New.\n"),
			Files: []books.File{{Path: "help/new.md", Data: []byte("# New\n\n::mf-insert{req=COV-1 id=1}\n")}}},
	}}
	out, problems := books.ConvertSet(set)
	if len(problems) != 1 || problems[0].Code != "mixed-format" || problems[0].Req != "COV-2" || books.NeedsConversion(out) {
		t.Fatalf("problems = %+v, NeedsConversion = %v; want COV-2's mixed-format note, and none left", problems, books.NeedsConversion(out))
	}
}
