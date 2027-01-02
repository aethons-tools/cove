package books_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// treeSet is a one-book set of files, by path, for the conversion tests.
func treeSet(bookYML string, files map[string]string) books.Set {
	b := books.BookFiles{Book: books.Book{Name: "jam", Folder: "help", Config: []byte(bookYML)}}
	for p, data := range files {
		b.Files = append(b.Files, books.File{Path: p, Data: []byte(data)})
	}
	return books.Set{Commit: "c1", Books: []books.BookFiles{b}}
}

func errorsOf(ps []tree.Problem) []tree.Problem {
	var out []tree.Problem
	for _, p := range ps {
		if p.Level == "error" {
			out = append(out, p)
		}
	}
	return out
}

func codes(ps []tree.Problem, code string) []tree.Problem {
	var out []tree.Problem
	for _, p := range ps {
		if p.Code == code {
			out = append(out, p)
		}
	}
	return out
}

// aliasAt is the alias of the file at path in book.
func aliasAt(t *testing.T, ts books.TreeSet, book, path string) books.PageAlias {
	t.Helper()
	for _, a := range ts.Aliases {
		if a.Folder == book && a.Path == strings.TrimSuffix(path, ".md") {
			return a
		}
	}
	t.Fatalf("no alias %s/%s in %+v", book, path, ts.Aliases)
	return books.PageAlias{}
}

// pageAt is the page converted from the file at path in book, by its alias.
func pageAt(t *testing.T, ts books.TreeSet, book, path string) tree.Page {
	t.Helper()
	id := aliasAt(t, ts, book, path).Page
	for _, p := range ts.Pages {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("no page %s for %s/%s in %d pages", id, book, path, len(ts.Pages))
	return tree.Page{}
}

func TestMarksToTreeBooks(t *testing.T) {
	set := treeSet("name: jam\ntitle: Jam manual\nnav: [nav.md, projects/nav.md]\ninternal_areas: [ops]\n", map[string]string{
		"nav.md":          "* [Start](start.md)\n* Concepts\n  * [Run](usage/run.md)\n",
		"projects/nav.md": "* [Change](../change.md)\n* [Site](https://example.com)\n* [Gone](nope.md)\n",
		"start.md":        "# Start\n",
		"usage/run.md":    "# Run\n",
		"change.md":       "# Change\n",
		"ops/secret.md":   "# Secret\n",
		"opsy.md":         "# Opsy\n",
	})
	set.Books = append(set.Books, books.BookFiles{
		Book:  books.Book{Name: "architecture", Folder: "architecture", Label: "arch/", Config: []byte("name: architecture\ntitle: Architecture\nlabel: arch/\n")},
		Files: []books.File{{Path: "a.md", Data: []byte("# A\n")}},
	})
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	if errs := errorsOf(problems); len(errs) > 0 {
		t.Fatalf("errors: %+v", errs)
	}
	id := func(path string) string { return pageAt(t, ts, "help", path).ID }
	want := books.TreeBook{Folder: "help", Name: "jam", Title: "Jam manual", Nav: []books.NavEntry{
		{Page: id("start.md"), Title: "Start"},
		{Title: "Concepts", Children: []books.NavEntry{{Page: id("usage/run.md"), Title: "Run"}}},
		{Page: id("change.md"), Title: "Change"},
		{URL: "https://example.com", Title: "Site"},
	}}
	if len(ts.Books) != 2 || !reflect.DeepEqual(ts.Books[1], want) {
		t.Errorf("books = %+v\nwant %+v", ts.Books, want)
	}
	// internal_areas: [ops] marks the pages under ops/ internal: true.
	if p := pageAt(t, ts, "help", "ops/secret.md"); !p.Internal() {
		t.Errorf("ops/secret.md front = %+v, want internal: true", p.Front)
	}
	if p := pageAt(t, ts, "help", "opsy.md"); p.Internal() || len(p.Front) != 0 {
		t.Errorf("opsy.md front = %+v, want none", p.Front)
	}
	if ts.Books[0].Folder != "architecture" {
		t.Errorf("books not sorted by folder: %+v", ts.Books[0])
	}
	if a := aliasAt(t, ts, "architecture", "a.md"); a.Label != "arch/a" {
		t.Errorf("architecture/a.md's alias = %+v, want the label arch/a", a)
	}
	if gone := codes(problems, "nav-entry"); len(gone) != 1 || !strings.Contains(gone[0].Message, "Gone") {
		t.Errorf("nav-entry problems = %+v, want one naming Gone", gone)
	}
	for _, f := range ts.Files {
		t.Errorf("file %s: the navs and book.yml are neither pages nor files", f.Path)
	}
	if len(ts.Pages) != 6 || len(ts.Aliases) != 6 {
		t.Errorf("%d pages, %d aliases; want 6 of each: a nav file isn't a page", len(ts.Pages), len(ts.Aliases))
	}
	for _, a := range ts.Aliases {
		if strings.HasSuffix(a.Path, "nav") {
			t.Errorf("alias %+v: a nav file isn't a page", a)
		}
	}
}

func TestMarksToTreePages(t *testing.T) {
	run := "---\nid: run-it\nsummary: \"x\"\nread_when: [a, b]\n---\n# Run\n\n:::mf-ins{req=COV-1}\nAdded.\n:::\n\n:::mf-del{req=COV-2}\nKept.\n:::\n\nTwo.\n"
	set := treeSet("name: jam\ntitle: Jam\nlabel: arch/\n", map[string]string{"usage/run.md": run, "other.md": "# Other\n\nText.\n"})
	set.Books[0].Label = "arch/"
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	if errs := errorsOf(problems); len(errs) > 0 {
		t.Fatalf("errors: %+v", errs)
	}
	p := pageAt(t, ts, "help", "usage/run.md")
	if a := aliasAt(t, ts, "help", "usage/run.md"); a.Label != "arch/run-it" || p.Title != "Run" || !strings.HasPrefix(p.ID, "p") {
		t.Errorf("page = %q %q %q", a.Label, p.Title, p.ID)
	}
	if len(p.Front) != 3 || p.Front[0].Key != "id" || p.Front[1].Value != `"x"` || p.Front[2].Value != "[a, b]" {
		t.Errorf("front = %+v", p.Front)
	}
	seen := map[string]bool{}
	var walk func(n *tree.Node)
	walk = func(n *tree.Node) {
		if id := n.ID(); id != "" {
			if seen[id] || !strings.HasPrefix(id, "n") {
				t.Errorf("id %q repeats or isn't n…", id)
			}
			seen[id] = true
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	for _, q := range ts.Pages {
		if seen[q.ID] {
			t.Errorf("page id %s repeats", q.ID)
		}
		seen[q.ID] = true
		walk(q.Doc)
	}
	if got := strings.Join(texts(p.Doc), "|"); strings.Contains(got, "mf-") || !strings.Contains(got, "Kept.") || strings.Contains(got, "Added.") {
		t.Errorf("text = %q, want the as-is text", got)
	}
}

func texts(n *tree.Node) []string {
	var out []string
	if n.Type == tree.TypeText {
		out = append(out, n.Text)
	}
	for _, c := range n.Content {
		out = append(out, texts(c)...)
	}
	return out
}

func hrefs(n *tree.Node) []string {
	var out []string
	for _, m := range n.Marks {
		if m.Type == tree.MarkLink {
			s, _ := m.Attrs["href"].(string)
			f, _ := m.Attrs["fragment"].(string)
			out = append(out, s+"|"+f)
		}
	}
	for _, c := range n.Content {
		out = append(out, hrefs(c)...)
	}
	return out
}

func TestMarksToTreeLinks(t *testing.T) {
	set := treeSet("name: jam\ntitle: Jam\n", map[string]string{
		"a.md": "# Intro\n\n[x](b.md#second-part), [y](#intro), [z](b.md#nowhere)\n",
		"b.md": "# B\n\n## Second part\n",
		"c.md": "# C\n\n[w](./b.md)\n",
	})
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	a, b := pageAt(t, ts, "help", "a.md"), pageAt(t, ts, "help", "b.md")
	heading := func(p tree.Page, text string) string {
		for _, n := range p.Doc.Content {
			if n.Type == tree.TypeHeading && tree.HeadingText(n) == text {
				return n.ID()
			}
		}
		t.Fatalf("no heading %q", text)
		return ""
	}
	want := []string{
		"page:" + b.ID + "#" + heading(b, "Second part") + "|",
		"page:" + a.ID + "#" + heading(a, "Intro") + "|",
		"page:" + b.ID + "|nowhere",
	}
	if got := hrefs(a.Doc); !reflect.DeepEqual(got, want) {
		t.Errorf("a.md links = %q, want %q", got, want)
	}
	if got := codes(problems, "link-fragment"); len(got) != 1 || !strings.HasPrefix(got[0].Message, "help/a.md") {
		t.Errorf("link-fragment = %+v, want one for help/a.md", got)
	}
	c := pageAt(t, ts, "help", "c.md")
	if got := hrefs(c.Doc); !reflect.DeepEqual(got, []string{"page:" + b.ID + "|"}) {
		t.Errorf("c.md links = %q", got)
	}
	errs := errorsOf(problems)
	if len(errs) != 1 || errs[0].Code != "round-trip-text" || errs[0].Page != c.ID || !strings.HasPrefix(errs[0].Message, "help/c.md") {
		t.Errorf("errors = %+v, want one round-trip-text on c.md", errs)
	}
}

func TestMarksToTreeFiles(t *testing.T) {
	set := treeSet("name: jam\ntitle: Jam\nexclude: [drafts/]\n", map[string]string{
		"images/a.png": "PNG", "drafts/x.md": "# Draft\n", "start.md": "# Start\n", "nav.md": "* [Start](start.md)\n",
	})
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	want := []books.File{{Path: "help/drafts/x.md", Data: []byte("# Draft\n")}, {Path: "help/images/a.png", Data: []byte("PNG")}}
	if !reflect.DeepEqual(ts.Files, want) {
		t.Errorf("files = %+v, want %+v", ts.Files, want)
	}
	if got := codes(problems, "excluded-page"); len(got) != 1 || !strings.Contains(got[0].Message, "help/drafts/x.md") {
		t.Errorf("excluded-page = %+v", got)
	}
	if len(ts.Pages) != 1 || ts.Pages[0].ID != aliasAt(t, ts, "help", "start.md").Page {
		t.Errorf("pages = %+v, want only start.md", ts.Pages)
	}
}

func TestMarksToTreeRoundTripFailureIsAnError(t *testing.T) {
	set := treeSet("name: jam\ntitle: Jam\n", map[string]string{"b.md": "# B\n", "c.md": "# C\n\n[w](./b.md)\n"})
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	c := pageAt(t, ts, "help", "c.md")
	if len(problems) != 1 {
		t.Fatalf("problems = %+v, want one", problems)
	}
	p := problems[0]
	if p.Level != "error" || p.Code != "round-trip-text" || p.Page != c.ID || !strings.HasPrefix(p.Message, "help/c.md") || !strings.Contains(p.Message, "line 2") {
		t.Errorf("problem = %+v", p)
	}
}

func TestMarksToTreeBadBook(t *testing.T) {
	set := treeSet("name: jam\n", map[string]string{"a.md": "# A\n"})
	_, problems := books.MarksToTree(set, &tree.Counter{})
	got := codes(problems, "bad-book")
	if len(got) != 1 || got[0].Level != "error" || !strings.Contains(got[0].Message, "help/book.yml") {
		t.Errorf("bad-book = %+v", got)
	}
}

// A nav entry naming another book's page is dropped with an info, so the
// conversion passes ValidateTree, which a switch's store runs.
func TestMarksToTreeNavOtherBook(t *testing.T) {
	set := treeSet("name: jam\ntitle: Jam\nnav: [nav.md]\n", map[string]string{
		"nav.md":   "* [Start](start.md)\n* [Arch](../architecture/index.md)\n",
		"start.md": "# Start\n",
	})
	set.Books = append(set.Books, books.BookFiles{
		Book:  books.Book{Name: "arch", Folder: "architecture", Config: []byte("name: arch\ntitle: Architecture\n")},
		Files: []books.File{{Path: "index.md", Data: []byte("# Architecture\n")}},
	})
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	start := pageAt(t, ts, "help", "start.md")
	if len(ts.Books) != 2 || ts.Books[1].Folder != "help" {
		t.Fatalf("books = %+v, want architecture then help", ts.Books)
	}
	if nav := ts.Books[1].Nav; len(nav) != 1 || nav[0].Page != start.ID {
		t.Errorf("help nav = %+v, want only Start", nav)
	}
	if got := codes(problems, "nav-entry"); len(got) != 1 || !strings.Contains(got[0].Message, "Arch") {
		t.Errorf("nav-entry problems = %+v, want one naming Arch", got)
	}
	if err := books.ValidateTree(ts.Books, ts.Pages, ts.Files, ts.Requests); err != nil {
		t.Errorf("ValidateTree: %v", err)
	}
}

// A nav entry whose link can't stay keeps its children: it stays as a group
// of them, with an info. A link to a part of a page names the page, with an
// info.
func TestMarksToTreeNavDeadLinkAndFragment(t *testing.T) {
	set := treeSet("name: jam\ntitle: Jam\nnav: [nav.md]\n", map[string]string{
		"nav.md":   "* [Gone](nope.md)\n  * [Start](start.md)\n* [Frag](start.md#intro)\n",
		"start.md": "# Start\n\n## Intro\n",
	})
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	if errs := errorsOf(problems); len(errs) > 0 {
		t.Fatalf("errors: %+v", errs)
	}
	start := pageAt(t, ts, "help", "start.md")
	want := []books.NavEntry{
		{Title: "Gone", Children: []books.NavEntry{{Page: start.ID, Title: "Start"}}},
		{Page: start.ID, Title: "Frag"},
	}
	if nav := ts.Books[0].Nav; !reflect.DeepEqual(nav, want) {
		t.Errorf("nav = %+v\nwant %+v", nav, want)
	}
	got := codes(problems, "nav-entry")
	if len(got) != 2 || !strings.Contains(got[0].Message, `"Gone"`) || !strings.Contains(got[0].Message, "group") ||
		!strings.Contains(got[1].Message, `"Frag"`) || !strings.Contains(got[1].Message, "part of a page") {
		t.Errorf("nav-entry problems = %+v, want one for Gone's group and one for Frag's fragment", got)
	}
	for _, p := range got {
		if p.Level != "info" {
			t.Errorf("%+v: want info", p)
		}
	}
	if err := books.ValidateTree(ts.Books, ts.Pages, ts.Files, ts.Requests); err != nil {
		t.Errorf("ValidateTree: %v", err)
	}
}

// A nested page's relative images and file links name files from its own
// folder in the old books; the converted page stores them from the book's
// root, and the round trip writes them back as they were.
func TestMarksToTreeNestedFileLinks(t *testing.T) {
	set := treeSet("name: jam\ntitle: Jam\n", map[string]string{
		"concepts/books.md":  "# Books\n\n![Up](../images/a.png)\n\nGet [the guide](guide.pdf), [x](../files/x.pdf?v=1#p) and [y](pics/y.png).\n",
		"concepts/guide.pdf": "PDF", "files/x.pdf": "X", "images/a.png": "PNG", "concepts/pics/y.png": "Y",
	})
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	if errs := errorsOf(problems); len(errs) > 0 {
		t.Fatalf("errors = %+v", errs)
	}
	p := pageAt(t, ts, "help", "concepts/books.md")
	want := []string{"concepts/guide.pdf|", "files/x.pdf?v=1#p|", "concepts/pics/y.png|"}
	if got := hrefs(p.Doc); !reflect.DeepEqual(got, want) {
		t.Errorf("links = %q, want %q", got, want)
	}
	if got := p.Doc.Content[1].AttrString("src"); got != "images/a.png" {
		t.Errorf("image src = %q, want images/a.png", got)
	}
}

// A nav entry written as a title link ([](page.md), the page's title as its
// text) names its page: COV-1005's nav edit lost every page id to it.
func TestMarksToTreeNavTitleLink(t *testing.T) {
	set := treeSet("name: jam\ntitle: Jam\nnav: [nav.md]\n", map[string]string{
		"nav.md":       "* [](start.md)\n  * [](usage/run.md)\n* [](https://example.com)\n",
		"start.md":     "# Start\n",
		"usage/run.md": "# Run\n",
	})
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	if errs := errorsOf(problems); len(errs) > 0 {
		t.Fatalf("errors: %+v", errs)
	}
	start, run := pageAt(t, ts, "help", "start.md"), pageAt(t, ts, "help", "usage/run.md")
	want := []books.NavEntry{
		{Page: start.ID, Children: []books.NavEntry{{Page: run.ID}}},
		{URL: "https://example.com"},
	}
	if nav := ts.Books[0].Nav; !reflect.DeepEqual(nav, want) {
		t.Errorf("nav = %+v\nwant %+v", nav, want)
	}
}

// A nav item with no title and no link isn't an entry: its children take its
// place, with an info.
func TestMarksToTreeNavEmptyItem(t *testing.T) {
	set := treeSet("name: jam\ntitle: Jam\nnav: [nav.md]\n", map[string]string{
		"nav.md":   "* \n  * [Start](start.md)\n",
		"start.md": "# Start\n",
	})
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	start := pageAt(t, ts, "help", "start.md")
	want := []books.NavEntry{{Page: start.ID, Title: "Start"}}
	if nav := ts.Books[0].Nav; !reflect.DeepEqual(nav, want) {
		t.Errorf("nav = %+v\nwant %+v", nav, want)
	}
	if got := codes(problems, "nav-entry"); len(got) != 1 || !strings.Contains(got[0].Message, "no title and no link") {
		t.Errorf("nav-entry problems = %+v, want one for the empty item", got)
	}
}
