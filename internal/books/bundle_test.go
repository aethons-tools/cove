package books_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

const commit = "b86eb3b1c0ffee00000000000000000000000000"

func bundle() books.Bundle {
	return books.Bundle{
		Commit: commit,
		Books: map[string]books.BundleDir{
			"help":         {Files: map[string][]byte{"book.yml": []byte("name: help\ntitle: Help\n"), "nav.md": []byte("* [A](a.md)\n"), "a.md": []byte("# A\n")}},
			"architecture": {Files: map[string][]byte{"book.yml": []byte("name: arch\ntitle: Arch\nlabel: arch/\n"), "images/x.png": {1, 2}}},
		},
		Requests: map[string]books.BundleDir{
			"COV-1": {Files: map[string][]byte{"request.yml": []byte("title: T\n"), "help/b.md": []byte("# B\n")}},
			"COV-2": {Files: map[string][]byte{"request.yml": []byte("title: U\n")}},
		},
		Map:   "title: T\ndistricts: []\n",
		Check: &books.BundleCheck{States: map[string]status.Request{"COV-1": {Ready: true}}},
	}
}

func TestSetOf(t *testing.T) {
	set, fs, err := books.SetOf(bundle())
	if err != nil || len(fs) > 0 {
		t.Fatalf("err = %v, findings = %+v", err, fs)
	}
	want := books.Set{
		Commit: commit,
		Books: []books.BookFiles{
			{Book: books.Book{Name: "arch", Folder: "architecture", Config: []byte("name: arch\ntitle: Arch\nlabel: arch/\n"), Label: "arch/"},
				Files: []books.File{{Path: "images/x.png", Data: []byte{1, 2}}}},
			{Book: books.Book{Name: "help", Folder: "help", Config: []byte("name: help\ntitle: Help\n")},
				Files: []books.File{{Path: "a.md", Data: []byte("# A\n")}, {Path: "nav.md", Data: []byte("* [A](a.md)\n")}}},
		},
		Requests: []books.Request{
			{ID: "COV-1", Config: []byte("title: T\n"), Files: []books.File{{Path: "help/b.md", Data: []byte("# B\n")}}, Check: &status.Request{Ready: true}},
			{ID: "COV-2", Config: []byte("title: U\n"), Files: []books.File{}},
		},
		Map:     &status.Map{Title: "T", Districts: []status.District{}, Links: [][]string{}},
		MapYAML: []byte("title: T\ndistricts: []\n"),
	}
	if !reflect.DeepEqual(set, want) {
		t.Fatalf("set = %+v\nwant %+v", set, want)
	}
	if err := books.Check(set); err != nil {
		t.Fatal(err)
	}
}

// No check: no request has a state; no map: the set has none.
func TestSetOfNoCheckNoMap(t *testing.T) {
	b := bundle()
	b.Check, b.Map = nil, ""
	set, _, err := books.SetOf(b)
	if err != nil || set.Map != nil || set.Requests[0].Check != nil {
		t.Fatalf("set = %+v, err = %v", set, err)
	}
}

func TestSetOfFindings(t *testing.T) {
	b := bundle()
	b.Map = "title: T\n"
	b.Books["help"].Files["book.yml"] = []byte("name: help\ntitle: Help\nlabel: 'a b'\n")
	delete(b.Books["architecture"].Files, "book.yml")
	delete(b.Requests["COV-2"].Files, "request.yml")
	_, fs, err := books.SetOf(b)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range fs {
		got = append(got, f.Code+" "+f.File)
	}
	want := []string{
		" metafore/books/architecture/book.yml",
		"bad-label metafore/books/help/book.yml",
		" metafore/requests/COV-2/request.yml",
		"bad-map metafore/map.yml",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("findings = %q, want %q", got, want)
	}
}

func TestSetOfRefuses(t *testing.T) {
	for name, edit := range map[string]func(*books.Bundle){
		"short commit":  func(b *books.Bundle) { b.Commit = "b86eb3b1" },
		"branch":        func(b *books.Bundle) { b.Commit = "main" },
		"folder ..":     func(b *books.Bundle) { b.Books[".."] = books.BundleDir{} },
		"folder a/b":    func(b *books.Bundle) { b.Books["a/b"] = books.BundleDir{} },
		"request id /":  func(b *books.Bundle) { b.Requests["a/b"] = books.BundleDir{} },
		"path escapes":  func(b *books.Bundle) { b.Books["help"].Files["../x.md"] = nil },
		"path absolute": func(b *books.Bundle) { b.Books["help"].Files["/x.md"] = nil },
		"path unclean":  func(b *books.Bundle) { b.Requests["COV-1"].Files["a//b.md"] = nil },
	} {
		b := bundle()
		edit(&b)
		if _, _, err := books.SetOf(b); err == nil || strings.TrimSpace(err.Error()) == "" {
			t.Errorf("%s: no error", name)
		}
	}
}
