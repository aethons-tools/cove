package anchors

// front.go: a page's front-matter fields, as a request's front entries
// change them (books-requests.md, "Front matter"). A field is a key at the
// start of a line in the front matter, with the lines after it that are
// indented, blank, or a "- " item of its list; its value is the text after
// the key, as YAML. Setting or deleting a field edits only its lines, so
// every other byte of the page stays as it was, and each value keeps the
// form it is written in.

import (
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// frontField is a field in a page's front matter: its name, its key as
// written, the span of its lines in the page (its last line's line ending
// left out), and its value (frontValue).
type frontField struct {
	name, key  string
	start, end int
	value      string
}

// frontPage is a page's front matter: its fields, and where the line of
// its closing fence starts. ok is false when the page has none.
type frontPage struct {
	fields []frontField
	close  int
	ok     bool
}

var (
	reFrontFence = regexp.MustCompile(`^---[ \t]*\r?$`)
	// A key, plain or quoted, then a colon and a space or the line's end.
	reFrontKey  = regexp.MustCompile(`^("(?:[^"\\]|\\.)*"|'(?:[^']|'')*'|[^\s#'"-][^\t]*?|-[^\s][^\t]*?)[ \t]*:(?:[ \t]|\r?$)`)
	reFrontItem = regexp.MustCompile(`^-(?:[ \t]|\r?$)`)
)

// readFront reads text's front matter: between a first line of --- and the
// next, as the page's Markdown parser takes it.
func readFront(text string) frontPage {
	start := bomLen(text)
	first := lineEndNL(text, start)
	if first == len(text) || !reFrontFence.MatchString(text[start:first]) {
		return frontPage{}
	}
	var fp frontPage
	cur := -1
	for at := first + 1; at <= len(text); {
		end := lineEndNL(text, at)
		line := lineText(text, at)
		if reFrontFence.MatchString(text[at:end]) {
			fp.close, fp.ok = at, true
			break
		}
		if end == len(text) {
			return frontPage{}
		}
		blank := strings.TrimSpace(line) == ""
		switch m := reFrontKey.FindStringSubmatchIndex(line); {
		case m != nil:
			key := line[:m[3]]
			fp.fields = append(fp.fields, frontField{name: keyName(key), key: key, start: at, end: at + len(line)})
			cur = len(fp.fields) - 1
		case cur >= 0 && (blank || line[0] == ' ' || line[0] == '\t' || reFrontItem.MatchString(line)):
			if !blank {
				fp.fields[cur].end = at + len(line)
			}
		default:
			cur = -1
		}
		at = end + 1
	}
	for i := range fp.fields {
		fp.fields[i].value = frontValue(text[fp.fields[i].start:fp.fields[i].end], len(fp.fields[i].key))
	}
	return fp
}

// keyName returns a key's name: a quoted key unquoted, as YAML reads it.
func keyName(key string) string {
	if key[0] != '"' && key[0] != '\'' {
		return key
	}
	var name string
	if yaml.Unmarshal([]byte(key), &name) != nil {
		return key
	}
	return name
}

// frontValue returns a field's value as YAML, from its lines and its key's
// length: the text after the key's colon, its continuation lines as they
// are; or, when the value starts on the next line (a list or a mapping),
// those lines without the indentation they share.
func frontValue(lines string, key int) string {
	lines = strings.ReplaceAll(lines, "\r\n", "\n")
	first, rest, _ := strings.Cut(lines, "\n")
	head := strings.TrimLeft(strings.TrimPrefix(strings.TrimLeft(first[key:], " \t"), ":"), " \t")
	if head != "" {
		if rest == "" {
			return head
		}
		return head + "\n" + rest
	}
	if rest == "" {
		return ""
	}
	split := strings.Split(rest, "\n")
	indent := -1
	for _, l := range split {
		if strings.TrimSpace(l) == "" {
			continue
		}
		n := len(l) - len(strings.TrimLeft(l, " "))
		if indent < 0 || n < indent {
			indent = n
		}
	}
	for i, l := range split {
		if len(l) >= indent {
			split[i] = l[indent:]
		} else {
			split[i] = ""
		}
	}
	return strings.Join(split, "\n")
}

// fieldLines writes a field with key and value (as frontValue gives it),
// its lines ending in eol but for the last: a list or a mapping on the
// lines after the key, indented, and any other value after it.
func fieldLines(key, value, eol string) string {
	value = strings.TrimRight(value, "\n")
	if value == "" {
		return key + ":"
	}
	if !blockCollection(value) {
		return key + ": " + strings.ReplaceAll(value, "\n", eol)
	}
	var b strings.Builder
	b.WriteString(key + ":")
	for _, l := range strings.Split(value, "\n") {
		b.WriteString(eol)
		if l != "" {
			b.WriteString("  " + l)
		}
	}
	return b.String()
}

// blockCollection says whether value is a list or a mapping in block
// style.
func blockCollection(value string) bool {
	root, err := parseYAML(value)
	return err == nil && root != nil && (root.Kind == yaml.SequenceNode || root.Kind == yaml.MappingNode) &&
		root.Style&yaml.FlowStyle == 0
}

// frontValueOK says whether value, written as a field's value, reads as
// one YAML value, and a page with the field reads it back with the same
// hash.
func frontValueOK(value string) bool {
	root, err := parseYAML(fieldLines("field", value, "\n") + "\n")
	if err != nil || root == nil || root.Kind != yaml.MappingNode || len(root.Content) != 2 {
		return false
	}
	back := frontValueOf(applyFront("", []FrontEntry{{Field: "field", Text: &value}}), "field")
	return back != nil && Hash(*back) == Hash(value)
}

// field returns the page's field name.
func (fp frontPage) field(name string) (frontField, bool) {
	for _, f := range fp.fields {
		if f.name == name {
			return f, true
		}
	}
	return frontField{}, false
}

// frontValueOf returns the value of page text's field name, or nil when
// the page hasn't the field.
func frontValueOf(text, name string) *string {
	f, ok := readFront(text).field(name)
	if !ok {
		return nil
	}
	return &f.value
}

// applyFront returns text with entries applied, in order: an entry with
// text sets the field to it, or adds it after the page's other fields when
// the page hasn't it (and adds front matter to a page with none); one
// without deletes the field.
func applyFront(text string, entries []FrontEntry) string {
	for _, e := range entries {
		text = applyFrontEntry(text, e)
	}
	return text
}

func applyFrontEntry(text string, e FrontEntry) string {
	eol := eolOf(text)
	fp := readFront(text)
	f, has := fp.field(e.Field)
	switch {
	case e.Text == nil && !has:
		return text
	case e.Text == nil:
		end := lineEndNL(text, f.end)
		if end < len(text) {
			end++
		}
		return text[:f.start] + text[end:]
	case has:
		return text[:f.start] + fieldLines(f.key, *e.Text, eol) + text[f.end:]
	}
	lines := fieldLines(yamlScalar(e.Field, "", true, scalarPlain), *e.Text, eol) + eol
	if !fp.ok {
		at := bomLen(text)
		return text[:at] + "---" + eol + lines + "---" + eol + text[at:]
	}
	return text[:fp.close] + lines + text[fp.close:]
}

// frontPages returns the pages r's front entries change, in the order
// first named, each with its entries.
func frontPages(r *Request) ([]string, map[string][]FrontEntry) {
	var pages []string
	by := map[string][]FrontEntry{}
	for _, f := range r.Front {
		if _, ok := by[f.Page]; !ok {
			pages = append(pages, f.Page)
		}
		by[f.Page] = append(by[f.Page], f)
	}
	return pages, by
}
