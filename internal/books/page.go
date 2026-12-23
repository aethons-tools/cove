package books

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// IsNav reports whether a book's file is a nav.md, not a page.
func IsNav(p string) bool { return path.Base(p) == "nav.md" }

// BookPages returns a func that reports whether p, a path in book b, is one
// of its pages, as protophor's catalog has it: Markdown, not a nav file (a
// nav.md, or one book.yml's nav names), and not in one of book.yml's
// exclude folders. It reads book.yml once.
func BookPages(b Book) func(p string) bool {
	ex, nav := excludes(b), NavFiles(b)
	return func(p string) bool {
		return IsPage(p) && !IsNav(p) && !slices.Contains(nav, p) && !inFolders(p, ex)
	}
}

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

var (
	thematicBreak = regexp.MustCompile(`^(?:(?:\*[ \t]*){3,}|(?:-[ \t]*){3,}|(?:_[ \t]*){3,})$`)
	containerLine = regexp.MustCompile(`^(?:>|(?:[-+*]|[0-9]{1,9}[.)])(?:[ \t]|$))`)
)

// PageTitle is a page's title, as protophor's tree.js has it: the text of
// its first level-1 heading (# Title, or Title over a line of =s), outside
// its front matter and code blocks; "" when it has none. It reads the
// page's top-level blocks a line at a time: a heading in a quote or a list
// item isn't one, and the title is the heading's text as written.
func PageTitle(text string) string {
	_, body := splitFrontMatter(text)
	fence := ""       // the open code fence's run of ` or ~
	var para []string // the open paragraph's lines
	for line := range strings.Lines(body) {
		line = strings.TrimRight(line, "\r\n")
		t := strings.TrimLeft(line, " \t")
		indent := columns(line[:len(line)-len(t)])
		t = strings.TrimRight(t, " \t")
		if fence != "" {
			// A closing fence is a run of the fence's character, at least as long.
			if indent < 4 && strings.HasPrefix(t, fence) && strings.Trim(t, fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		level, title := atxHeading(t)
		switch {
		case t == "":
			para = nil
		case indent >= 4:
			if para != nil { // a paragraph's line; else indented code
				para = append(para, t)
			}
		case codeFence(t) != "":
			fence, para = codeFence(t), nil
		case level == 1:
			return title
		case level > 1:
			para = nil
		case para != nil && strings.Trim(t, "=") == "":
			return strings.Join(para, "\n")
		case thematicBreak.MatchString(t), para != nil && strings.Trim(t, "-") == "", containerLine.MatchString(t):
			para = nil
		default:
			para = append(para, t)
		}
	}
	return ""
}

// columns is how many columns indent, a line's leading spaces and tabs,
// takes, with tab stops of 4.
func columns(indent string) int {
	n := 0
	for _, c := range indent {
		if c == '\t' {
			n += 4 - n%4
		} else {
			n++
		}
	}
	return n
}

// atxHeading is the level and text of a # heading, a line without its
// indent; level 0 when the line isn't one.
func atxHeading(t string) (int, string) {
	hashes := len(t) - len(strings.TrimLeft(t, "#"))
	if hashes == 0 || hashes > 6 || (len(t) > hashes && t[hashes] != ' ' && t[hashes] != '\t') {
		return 0, ""
	}
	title := strings.TrimSpace(t[hashes:])
	// A closing run of #s, after a space, isn't the title's.
	if trimmed := strings.TrimRight(title, "#"); trimmed == "" || strings.HasSuffix(trimmed, " ") {
		title = strings.TrimSpace(trimmed)
	}
	return hashes, title
}

// codeFence is the run of ` or ~ that opens a fenced code block on a line
// without its indent; "" when it opens none.
func codeFence(t string) string {
	for _, c := range "`~" {
		run := len(t) - len(strings.TrimLeft(t, string(c)))
		if run >= 3 && (c == '~' || !strings.Contains(t[run:], "`")) {
			return t[:run]
		}
	}
	return ""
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
