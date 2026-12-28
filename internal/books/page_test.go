package books

import "testing"

func TestOldPageLabel(t *testing.T) {
	for _, c := range []struct {
		name, path, text, label string
	}{
		{"path", "usage/jam/books.md", "# Books in Jam\n\nText.\n", "arch/usage/jam/books"},
		{"front matter id", "start/sign-in.md", "---\nid: signing-in\nsummary: \"# not a heading\"\n---\n\n# Signing in #\n", "arch/signing-in"},
		{"front matter, CRLF", "start/sign-in.md", "---\r\nid: signing-in\r\n---\r\n# Signing in\r\n", "arch/signing-in"},
		{"front matter, trailing blanks", "start/sign-in.md", "--- \nid: signing-in\n---\t\n# Signing in\n", "arch/signing-in"},
		{"byte-order mark", "a.md", "\ufeff# A\n", "arch/a"},
		{"front matter after a byte-order mark", "start/sign-in.md", "\ufeff---\nid: signing-in\n---\n# Signing in\n", "arch/signing-in"},
		{"front matter, unclosed", "d.md", "---\nid: x\n# D\n", "arch/d"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := oldPageLabel("arch/", c.path, c.text); got != c.label {
				t.Errorf("PageLabel = %q; want %q", got, c.label)
			}
		})
	}
}

// A book's pages leave out its nav files and its exclude folders, as
// protophor's catalog.js isPage has it.
func TestBookPages(t *testing.T) {
	b := Book{Name: "help", Config: []byte("name: help\ntitle: Help\nnav: [nav.md, guide.md]\nexclude: [drafts/]\n")}
	for p, want := range map[string]bool{
		"start.md": true, "sub/start.md": true, "nav.md": false, "sub/nav.md": false, "guide.md": false, "sub/guide.md": true,
		"drafts/x.md": false, "drafts.md": true, "images/x.png": false,
	} {
		if got := BookPages(b)(p); got != want {
			t.Errorf("BookPages(b)(%q) = %v; want %v", p, got, want)
		}
	}
}
