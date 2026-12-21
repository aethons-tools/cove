package books

import (
	"path"
	"strings"

	"gopkg.in/yaml.v3"
)

// IsNav reports whether a book's file is a nav.md, not a page.
func IsNav(p string) bool { return path.Base(p) == "nav.md" }

// PageLabel is a page's label: its book's label and its catalog id, the
// front matter's id or else its path in the book without .md, as a
// ticket's page: label names it (books.md, "The records").
func PageLabel(bookLabel, p, text string) string {
	id := frontMatterID(text)
	if id == "" {
		id = strings.TrimSuffix(p, ".md")
	}
	return bookLabel + id
}

// PageTitle is a page's title: its first heading's text, outside its front
// matter and code blocks; "" when it has none.
func PageTitle(text string) string {
	_, body := splitFrontMatter(text)
	fence := ""
	for line := range strings.Lines(body) {
		t := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fence = t[:3]
			continue
		}
		hashes := len(t) - len(strings.TrimLeft(t, "#"))
		if hashes == 0 || hashes > 6 || (len(t) > hashes && t[hashes] != ' ' && t[hashes] != '\t') {
			continue
		}
		title := strings.TrimSpace(t[hashes:])
		// A closing run of #s, after a space, isn't the title's.
		if trimmed := strings.TrimRight(title, "#"); trimmed == "" || strings.HasSuffix(trimmed, " ") {
			title = strings.TrimSpace(trimmed)
		}
		return title
	}
	return ""
}

// splitFrontMatter splits a page into its YAML front matter (between a
// first line of --- and the next ---) and the rest.
func splitFrontMatter(text string) (front, body string) {
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return "", text
	}
	at := 0
	for line := range strings.Lines(rest) {
		if strings.TrimRight(line, "\r\n") == "---" {
			return rest[:at], rest[at+len(line):]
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
