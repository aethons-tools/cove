package books

import "testing"

func TestPageLabelAndTitle(t *testing.T) {
	for _, c := range []struct {
		name, path, text, label, title string
	}{
		{"path", "usage/jam/books.md", "# Books in Jam\n\nText.\n", "arch/usage/jam/books", "Books in Jam"},
		{"front matter id", "start/sign-in.md", "---\nid: signing-in\nsummary: \"# not a heading\"\n---\n\n## Signing in ##\n", "arch/signing-in", "Signing in"},
		{"code first", "a.md", "```\n# not it\n```\nText\n# It\n", "arch/a", "It"},
		{"no heading", "b.md", "#hashtag\n", "arch/b", ""},
		{"closing hashes kept", "c.md", "# C#\n", "arch/c", "C#"},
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
