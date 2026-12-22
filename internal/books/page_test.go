package books

import "testing"

func TestPageLabelAndTitle(t *testing.T) {
	for _, c := range []struct {
		name, path, text, label, title string
	}{
		{"path", "usage/jam/books.md", "# Books in Jam\n\nText.\n", "arch/usage/jam/books", "Books in Jam"},
		{"front matter id", "start/sign-in.md", "---\nid: signing-in\nsummary: \"# not a heading\"\n---\n\n# Signing in #\n", "arch/signing-in", "Signing in"},
		{"front matter, CRLF", "start/sign-in.md", "---\r\nid: signing-in\r\n---\r\n# Signing in\r\n", "arch/signing-in", "Signing in"},
		{"front matter, trailing blanks", "start/sign-in.md", "--- \nid: signing-in\n---\t\n# Signing in\n", "arch/signing-in", "Signing in"},
		{"byte-order mark", "a.md", "\ufeff# A\n", "arch/a", "A"},
		{"front matter after a byte-order mark", "start/sign-in.md", "\ufeff---\nid: signing-in\n---\n# Signing in\n", "arch/signing-in", "Signing in"},
		{"front matter, unclosed", "d.md", "---\nid: x\n# D\n", "arch/d", "D"},
		{"code first", "a.md", "```\n# not it\n```\nText\n# It\n", "arch/a", "It"},
		{"no heading", "b.md", "#hashtag\n", "arch/b", ""},
		{"closing hashes kept", "c.md", "# C#\n", "arch/c", "C#"},
		// Protophor's title is the first level-1 heading (tree.js).
		{"level 2 first", "e.md", "## Sub\n\n# Main\n", "arch/e", "Main"},
		{"level 2 only", "e.md", "## Sub ##\n", "arch/e", ""},
		{"indented code", "e.md", "    # code\n\n# Real\n", "arch/e", "Real"},
		{"paragraph's indented line", "e.md", "Para\n    # more\n# Real\n", "arch/e", "Real"},
		{"longer fence", "e.md", "````\n```\n# in\n````\n# Out\n", "arch/e", "Out"},
		{"other fence", "e.md", "~~~\n```\n# in\n~~~\n# Out\n", "arch/e", "Out"},
		{"not a fence", "e.md", "``` `x`\n# Out\n", "arch/e", "Out"},
		{"setext", "e.md", "Intro\n\nTitle  \n  ===  \n", "arch/e", "Title"},
		{"setext, two lines", "e.md", "A\nB\n=\n", "arch/e", "A\nB"},
		{"setext level 2", "e.md", "Foo\n---\n# T\n", "arch/e", "T"},
		{"no setext after a break", "e.md", "***\n===\n", "arch/e", ""},
		{"no setext after a quote", "e.md", "> x\n===\n", "arch/e", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := PageLabel("arch/", c.path, c.text); got != c.label {
				t.Errorf("PageLabel = %q; want %q", got, c.label)
			}
			if got := PageTitle(c.text); got != c.title {
				t.Errorf("PageTitle = %q; want %q", got, c.title)
			}
		})
	}
}

// A book's pages leave out its nav files and its exclude folders, as
// protophor's catalog.js isPage has it.
func TestIsBookPage(t *testing.T) {
	b := Book{Name: "help", Config: []byte("name: help\ntitle: Help\nnav: [nav.md, guide.md]\nexclude: [drafts/]\n")}
	for p, want := range map[string]bool{
		"start.md": true, "sub/start.md": true, "nav.md": false, "sub/nav.md": false, "guide.md": false, "sub/guide.md": true,
		"drafts/x.md": false, "drafts.md": true, "images/x.png": false,
	} {
		if got := IsBookPage(b, p); got != want {
			t.Errorf("IsBookPage(%q) = %v; want %v", p, got, want)
		}
	}
}
