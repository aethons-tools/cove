package books

import (
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// IsNav reports whether a book's file is a nav.md, not a page.
func IsNav(p string) bool { return path.Base(p) == "nav.md" }

// BookPages returns a func that reports whether p, a path in book b, is one
// of its pages, as the book catalog has it: Markdown, not a nav file (a
// nav.md, or one book.yml's nav names), and not in one of book.yml's
// exclude folders. It reads book.yml once.
func BookPages(b Book) func(p string) bool {
	ex, nav := excludes(b), NavFiles(b)
	return func(p string) bool {
		return IsPage(p) && !IsNav(p) && !slices.Contains(nav, p) && !inFolders(p, ex)
	}
}

// oldPageLabel is the label a page of a project's old Markdown books had:
// its book's label and its catalog id, the front matter's id or else its
// path in the book without .md, as a ticket's page: label names it. Only
// its alias keeps it (books.md, "Pages without paths").
func oldPageLabel(bookLabel, p, text string) string {
	id := frontMatterID(text)
	if id == "" {
		id = strings.TrimSuffix(p, ".md")
	}
	return bookLabel + id
}

// splitFrontMatter splits a page into its YAML front matter (between a
// first line of --- and the next ---, each line maybe with trailing blanks
// or \r, as anchors' parser reads them) and the rest. A leading
// byte-order mark is in neither.
func splitFrontMatter(text string) (front, body string) {
	text = strings.TrimPrefix(text, "\ufeff")
	isFence := func(line string) bool { return strings.TrimRight(line, " \t\r\n") == "---" }
	first, at := 0, 0
	for line := range strings.Lines(text) {
		switch {
		case first == 0 && (!isFence(line) || !strings.HasSuffix(line, "\n")):
			return "", text
		case first == 0:
			first = len(line)
		case isFence(line):
			return text[first:at], text[at+len(line):]
		}
		at += len(line)
	}
	return "", text
}

func frontMatterID(text string) string {
	front, _ := splitFrontMatter(text)
	var fm struct {
		ID string `yaml:"id"`
	}
	if front == "" || yaml.Unmarshal([]byte(front), &fm) != nil {
		return ""
	}
	return fm.ID
}
