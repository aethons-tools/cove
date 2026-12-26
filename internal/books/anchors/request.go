package anchors

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"gopkg.in/yaml.v3"
)

// RequestYML is the name of a request's file in its directory.
const RequestYML = "request.yml"

// Request is a request.yml, read (metafore-requests.md, "request.yml").
type Request struct {
	ID        string
	Title     string
	Changelog string
	Standing  bool
	// After lists the ids of the requests this one is written against.
	After []string
	// Removes lists the pages the request removes, by their path under
	// metafore/books/, each with the hash of the whole page.
	Removes []Removal
	// Slots lists the request's slots in request.yml's order (slot ids
	// that are numbers first, ascending, as JavaScript orders them).
	Slots []Slot
	// Front lists the front-matter fields the request changes, in
	// request.yml's order (books-requests.md, "Front matter").
	Front []FrontEntry
	// Files maps each new file in the request's directory, by its path
	// under metafore/books/, to its content.
	Files map[string]string
}

// Removal is a page a request removes and the hash of the page.
type Removal struct {
	Page string
	Hash string
}

// Slot is a request's slot: the hash of the text its anchor encloses, the
// text that replaces it, or both, as the anchor's kind needs. A field the
// slot doesn't have is nil.
type Slot struct {
	ID       string
	Anchored *string
	Text     *string
}

// FrontEntry is a front-matter field a request changes: the hash of the
// field's as-is value, its new value, or both, as a slot has them. Text is
// the value as YAML, as it reads after the field's key (frontValue).
type FrontEntry struct {
	Page     string
	Field    string
	Anchored *string
	Text     *string
}

// FrontEntry returns the request's front entry for page's field.
func (r *Request) FrontEntry(page, field string) (FrontEntry, bool) {
	for _, f := range r.Front {
		if f.Page == page && f.Field == field {
			return f, true
		}
	}
	return FrontEntry{}, false
}

// Slot returns the request's slot with id.
func (r *Request) Slot(id string) (Slot, bool) {
	for _, s := range r.Slots {
		if s.ID == id {
			return s, true
		}
	}
	return Slot{}, false
}

var (
	reHash        = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	requestFields = map[string]bool{"title": true, "changelog": true, "standing": true, "after": true, "removes": true, "slots": true, "front": true}
	slotFields    = map[string]bool{"anchored": true, "text": true}
)

// ParseRequest validates the text of request id's request.yml and returns
// the request (nil when the text isn't a YAML mapping) and its bad-request
// problems.
func ParseRequest(id, text string) (*Request, []Problem) {
	var problems []Problem
	bad := func(format string, args ...any) {
		problems = append(problems, Problem{Level: "error", Code: "bad-request", Req: id, Message: RequestYML + ": " + fmt.Sprintf(format, args...)})
	}
	doc, err := parseYAML(text)
	if err != nil {
		bad("isn't valid YAML: %s", err)
		return nil, problems
	}
	// A key twice is a duplicate, and so are 1 and "1", which JavaScript
	// takes as one key.
	duplicate := false
	visitMappings(doc, func(m *yaml.Node) {
		seen := map[string]bool{}
		for i := 0; i < len(m.Content); i += 2 {
			k := keyString(m.Content[i])
			if seen[k] {
				bad("duplicate key %q", k)
				duplicate = true
			}
			seen[k] = true
		}
	})
	if duplicate {
		return nil, problems
	}
	if doc == nil || doc.Kind != yaml.MappingNode {
		bad("isn't a mapping of fields")
		return nil, problems
	}
	fields := entries(doc)
	for _, f := range fields {
		if !requestFields[f.key] {
			bad("unknown field %q", f.key)
		}
	}
	get := func(name string) *yaml.Node {
		for _, f := range fields {
			if f.key == name {
				return f.value
			}
		}
		return nil
	}
	title, titleOK := stringValue(get("title"))
	changelog, changelogOK := stringValue(get("changelog"))
	if !titleOK || trimJSSpace(title) == "" {
		bad("title must be text")
	}
	if !changelogOK || trimJSSpace(changelog) == "" {
		bad("changelog must be text")
	}
	if changelogOK && strings.Contains(trimJSSpace(changelog), "\n") {
		bad("changelog must be one line")
	}
	r := &Request{ID: id, Title: title, Changelog: changelog, Files: map[string]string{}}
	if n := get("standing"); n != nil {
		if n.Kind != yaml.ScalarNode || tagOf(n) != "!!bool" {
			bad("standing must be true or false")
		} else {
			r.Standing, _ = strconv.ParseBool(strings.ToLower(n.Value))
		}
	}
	if n := get("after"); n != nil && !isNull(n) {
		ok := n.Kind == yaml.SequenceNode
		var after []string
		for _, c := range seqItems(n) {
			s, isString := stringValue(c)
			ok = ok && isString && s != ""
			after = append(after, s)
		}
		switch {
		case !ok:
			bad("after must be a list of request ids")
		case slices.Contains(after, id):
			bad("after can't name the request itself")
		}
		if n.Kind == yaml.SequenceNode {
			r.After = after
		}
	}
	if n := get("removes"); n != nil && !isNull(n) {
		if n.Kind != yaml.MappingNode {
			bad("removes must map pages to hashes")
		} else {
			for _, e := range entries(n) {
				h, _ := stringValue(e.value)
				if !reHash.MatchString(h) {
					bad("removes: %s needs a sha256: hash", e.key)
				}
				r.Removes = append(r.Removes, Removal{Page: e.key, Hash: h})
			}
		}
	}
	if n := get("slots"); n != nil && !isNull(n) {
		if n.Kind != yaml.MappingNode {
			bad("slots must map slot ids to slots")
		} else {
			for _, e := range entries(n) {
				if e.value.Kind != yaml.MappingNode {
					bad("slot %s must be a mapping with anchored, text or both", e.key)
					continue
				}
				slot := Slot{ID: e.key}
				for _, f := range entries(e.value) {
					if !slotFields[f.key] {
						bad("slot %s: unknown field %q", e.key, f.key)
					}
				}
				for _, f := range entries(e.value) {
					v, isString := stringValue(f.value)
					if !isString && !isNull(f.value) {
						// Not text, and not empty either.
						v = "\x00" + f.value.Value
					}
					switch f.key {
					case "anchored":
						slot.Anchored = &v
					case "text":
						slot.Text = &v
					}
				}
				if slot.Anchored == nil && slot.Text == nil {
					bad("slot %s has neither anchored nor text", e.key)
				}
				if slot.Anchored != nil && !reHash.MatchString(*slot.Anchored) {
					bad("slot %s: anchored must be a sha256: hash", e.key)
				}
				if slot.Text != nil {
					if _, isString := stringValue(fieldOf(e.value, "text")); !isString {
						bad("slot %s: text must be text", e.key)
					}
				}
				r.Slots = append(r.Slots, slot)
			}
		}
	}
	if n := get("front"); n != nil && !isNull(n) {
		if n.Kind != yaml.MappingNode {
			bad("front must map pages to fields")
		} else {
			for _, p := range entries(n) {
				if p.value.Kind != yaml.MappingNode {
					bad("front: %s must map fields to entries", p.key)
					continue
				}
				for _, e := range entries(p.value) {
					r.Front = append(r.Front, frontEntry(p.key, e, func(format string, args ...any) {
						bad("front: %s: %s: "+format, append([]any{p.key, e.key}, args...)...)
					}))
				}
			}
		}
	}
	return r, problems
}

// frontEntry reads front entry e of page, saying what is wrong with it to
// bad.
func frontEntry(page string, e entry, bad func(string, ...any)) FrontEntry {
	f := FrontEntry{Page: page, Field: e.key}
	if e.value.Kind != yaml.MappingNode {
		bad("must be a mapping with anchored, text or both")
		return f
	}
	for _, x := range entries(e.value) {
		v, isString := stringValue(x.value)
		switch x.key {
		case "anchored":
			if !reHash.MatchString(v) {
				bad("anchored must be a sha256: hash")
			}
			f.Anchored = &v
		case "text":
			if !isString {
				bad("text must be text")
			} else if !frontValueOK(v) {
				bad("text isn't a YAML value")
			}
			f.Text = &v
		default:
			bad("unknown field %q", x.key)
		}
	}
	if f.Anchored == nil && f.Text == nil {
		bad("has neither anchored nor text")
	}
	return f
}

// parseYAML returns the document's root node (nil when it is empty), or why
// it isn't one valid YAML document. A key twice in a mapping is invalid, as
// the yaml package protophor uses has it.
//
// The yaml package reads YAML 1.2, yaml.v3 YAML 1.1 with some of 1.2, and
// yaml.v3 refuses or misreads some text the yaml package reads, which
// parseYAML hands it rewritten (yaml12), then puts back in the values read:
//   - U+0085, U+2028 and U+2029 are line breaks in 1.1 and text in 1.2:
//     each becomes a private-use character the text doesn't have.
//   - yaml.v3 refuses a "\uD83D\uDE00" escape (a UTF-16 surrogate pair):
//     each becomes a private-use character too, read back as the character
//     the pair encodes in a double-quoted scalar and as written elsewhere.
//   - yaml.v3 refuses a tab right after the spaces that indent a block
//     scalar's first line (as writeRequest writes text starting with one),
//     and a line holding only spaces and tabs outside a block scalar. Only
//     when yaml.v3 refuses the text, such a tab becomes a private-use
//     character and such a line an empty one; the result stands only if
//     yaml.v3 reads the block scalars where the rewrite took them to be,
//     with each such tab in a literal one.
func parseYAML(text string) (*yaml.Node, error) {
	y := newYAML12(text)
	doc, err := decodeYAML(y.src)
	if err != nil {
		if src, blocks, tabs := y.fixTabs(); src != y.src {
			if d, err2 := decodeYAML(src); err2 == nil && y.tabsFit(d, blocks, tabs) {
				doc, err = d, nil
			}
		}
	}
	if err != nil || doc == nil {
		return nil, err
	}
	y.restore(doc)
	root := resolve(doc)
	if root.Kind == yaml.DocumentNode {
		if len(root.Content) == 0 {
			return nil, nil
		}
		root = resolve(root.Content[0])
	}
	var dup error
	visitMappings(root, func(m *yaml.Node) {
		seen := map[string]bool{}
		for i := 0; i < len(m.Content) && dup == nil; i += 2 {
			k := m.Content[i]
			key := keyValue(k)
			if seen[key] {
				dup = fmt.Errorf("Map keys must be unique at line %d, column %d:", k.Line, k.Column)
			}
			seen[key] = true
		}
	})
	if dup != nil {
		return nil, dup
	}
	if isNull(root) {
		return nil, nil
	}
	return root, nil
}

// decodeYAML returns text's one document node (nil when there is none) as
// yaml.v3 reads it, or why it can't.
func decodeYAML(text string) (*yaml.Node, error) {
	dec := yaml.NewDecoder(strings.NewReader(text))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, errors.New(strings.TrimPrefix(err.Error(), "yaml: "))
	}
	var more yaml.Node
	if err := dec.Decode(&more); err == nil {
		return nil, errors.New("Source contains multiple documents; please use YAML.parseAllDocuments()")
	}
	return &doc, nil
}

// reKey matches a mapping key and its ":": quoted, or plain with no ": "
// or " #" in it.
const reKey = `(?:"(?:[^"\\]|\\.)*"|'(?:[^']|'')*'|[^\s#'"](?:[^:\s]|:\S|[ \t]+[^#\s])*?)[ \t]*:[ \t]+`

var (
	reSurrogates = regexp.MustCompile(`\\u[dD][89abAB][0-9a-fA-F]{2}\\u[dD][c-fC-F][0-9a-fA-F]{2}`)
	// reBlockHeader matches a block scalar's header line: its "|" or ">"
	// after a key, a "- ", or a tag or anchor; not a plain scalar or a
	// comment that ends in one.
	reBlockHeader = regexp.MustCompile(`^[ \t]*(?:(?:-[ \t]+)+(?:` + reKey + `)?|` + reKey + `|(?:-[ \t]+)*[!&]\S*[ \t]+)` +
		`(?:[!&]\S*[ \t]+)*[|>]([1-9]?)[+-]?([1-9]?)[ \t]*(?:#.*)?$`)
	// reProps matches a line that ends in a node's tag or anchor, after a
	// key, a "- ", or nothing: the node, a block scalar's header among
	// them, goes on on a later line.
	reProps = regexp.MustCompile(`^[ \t]*(?:(?:-[ \t]+)+(?:` + reKey + `)?|` + reKey + `)?` +
		`[!&]\S*(?:[ \t]+[!&]\S*)*[ \t]*(?:#.*)?$`)
	// rePropsHeader matches a block scalar's header line after a reProps
	// line: its "|" or ">", after more tags or anchors or none.
	rePropsHeader = regexp.MustCompile(`^[ \t]*(?:[!&]\S*[ \t]+)*[|>]([1-9]?)[+-]?([1-9]?)[ \t]*(?:#.*)?$`)
)

// yaml12 is a request.yml's text rewritten for yaml.v3 (parseYAML says
// how), and how to put back what it rewrote.
type yaml12 struct {
	src  string
	used map[rune]bool
	next rune
	// back maps each private-use character in src to what it stands for,
	// [0] in a double-quoted scalar and [1] elsewhere.
	back map[rune][2]string
	tab  rune
}

func newYAML12(text string) *yaml12 {
	y := &yaml12{src: text, used: map[rune]bool{}, next: 0xE000, back: map[rune][2]string{}}
	for _, c := range text {
		y.used[c] = true
	}
	for _, br := range []rune{0x85, 0x2028, 0x2029} {
		if !strings.ContainsRune(y.src, br) {
			continue
		}
		if p, ok := y.placeholder(); ok {
			y.src = strings.ReplaceAll(y.src, string(br), string(p))
			y.back[p] = [2]string{string(br), string(br)}
		}
	}
	pairs := map[string]rune{}
	var b strings.Builder
	at := 0
	for _, m := range reSurrogates.FindAllStringIndex(y.src, -1) {
		// An escape only when its backslash isn't itself escaped.
		if (m[0]-len(strings.TrimRight(y.src[:m[0]], `\`)))%2 == 1 {
			continue
		}
		esc := y.src[m[0]:m[1]]
		p, ok := pairs[esc]
		if !ok {
			if p, ok = y.placeholder(); !ok {
				continue
			}
			hi, _ := strconv.ParseUint(esc[2:6], 16, 16)
			lo, _ := strconv.ParseUint(esc[8:12], 16, 16)
			pairs[esc] = p
			y.back[p] = [2]string{string(utf16.DecodeRune(rune(hi), rune(lo))), esc}
		}
		b.WriteString(y.src[at:m[0]])
		b.WriteRune(p)
		at = m[1]
	}
	b.WriteString(y.src[at:])
	y.src = b.String()
	return y
}

// placeholder returns a private-use character the text doesn't have and
// none stands for yet.
func (y *yaml12) placeholder() (rune, bool) {
	for ; y.next <= 0xEFFF; y.next++ {
		if !y.used[y.next] {
			y.used[y.next] = true
			return y.next, true
		}
	}
	return 0, false
}

// fixTabs returns src with the tabs and lines yaml.v3 refuses rewritten,
// the lines (from 1) of the block scalars' headers it took them to be at,
// and how many tabs it rewrote, as y.tab.
func (y *yaml12) fixTabs() (string, map[int]bool, int) {
	tab, ok := y.placeholder()
	if !ok {
		return y.src, nil, 0
	}
	y.tab = tab
	y.back[tab] = [2]string{"\t", "\t"}
	tabs := 0
	lines := strings.Split(y.src, "\n")
	blocks := map[int]bool{}
	// header: after a block scalar's header, before its first line;
	// parent is the header's indentation and step its indentation
	// indicator. inside: in the block scalar, its lines indented by indent.
	header, inside := false, false
	parent, step, indent := 0, 0, 0
	// props: the last line that isn't blank or a comment ended in a
	// node's tag or anchor (reProps), in a block collection at propsAt;
	// the node's first tag or anchor is on line propsLine, where yaml.v3
	// has the node start.
	props, propsAt, propsLine := false, 0, 0
	for i, line := range lines {
		text := strings.TrimSuffix(line, "\r")
		lead := len(text) - len(strings.TrimLeft(text, " "))
		blank := strings.TrimLeft(text, " \t") == ""
		if header {
			if lead == len(text) {
				continue
			}
			header, inside, indent = false, true, lead
			if step > 0 {
				indent = parent + step
			} else if lead > parent && text[lead] == '\t' {
				lines[i] = line[:lead] + string(tab) + line[lead+1:]
				tabs++
			}
			inside = indent > parent
		}
		if inside {
			if blank || lead >= indent {
				continue
			}
			inside = false
		}
		if blank && strings.Contains(text, "\t") {
			lines[i] = ""
			continue
		}
		if m := reBlockHeader.FindStringSubmatchIndex(text); m != nil {
			step, _ = strconv.Atoi(text[m[2]:m[3]] + text[m[4]:m[5]])
			header, parent = true, blockParent(text)
			blocks[i+1] = true
		} else if m := rePropsHeader.FindStringSubmatchIndex(text); m != nil && props {
			step, _ = strconv.Atoi(text[m[2]:m[3]] + text[m[4]:m[5]])
			header, parent = true, propsAt
			blocks[propsLine] = true
		}
		switch {
		case header:
			props = false
		case reProps.MatchString(text):
			// A line holding only tags and anchors goes on with the node
			// before it, if there is one.
			if !props || !strings.ContainsAny(strings.TrimLeft(text, " \t")[:1], "!&") {
				props, propsAt, propsLine = true, blockParent(text), i+1
			}
		case !blank && !strings.HasPrefix(strings.TrimLeft(text, " \t"), "#"):
			props = false
		}
	}
	return strings.Join(lines, "\n"), blocks, tabs
}

// blockParent returns the indentation of the block collection a block
// scalar's header line is in: the column of its key, or of its "- " when
// the header, or a tag or anchor before it, follows that.
func blockParent(line string) int {
	col := len(line) - len(strings.TrimLeft(line, " "))
	for strings.HasPrefix(line[col:], "- ") {
		next := col + 2 + len(line[col+2:]) - len(strings.TrimLeft(line[col+2:], " "))
		if next < len(line) && strings.IndexByte("|>!&", line[next]) >= 0 {
			break
		}
		col = next
	}
	return col
}

// tabsFit reports whether doc, read from fixTabs' text, has its block
// scalars at the headers fixTabs found, and each of the tabs it rewrote in
// a literal one (a folded one folds a line starting with a tab otherwise).
func (y *yaml12) tabsFit(doc *yaml.Node, blocks map[int]bool, tabs int) bool {
	found := map[int]bool{}
	var walk func(*yaml.Node)
	walk = func(n *yaml.Node) {
		if n == nil {
			return
		}
		if n.Kind == yaml.ScalarNode && n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
			found[n.Line] = true
			if n.Style&yaml.LiteralStyle != 0 {
				tabs -= strings.Count(n.Value, string(y.tab))
			}
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(doc)
	return maps.Equal(found, blocks) && tabs == 0
}

// restore puts back in doc's scalars what the private-use characters in
// them stand for.
func (y *yaml12) restore(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && strings.ContainsFunc(n.Value, func(c rune) bool { _, ok := y.back[c]; return ok }) {
		as := 1
		if n.Style&yaml.DoubleQuotedStyle != 0 {
			as = 0
		}
		var b strings.Builder
		for _, c := range n.Value {
			if s, ok := y.back[c]; ok {
				b.WriteString(s[as])
			} else {
				b.WriteRune(c)
			}
		}
		n.Value = b.String()
	}
	for _, c := range n.Content {
		y.restore(c)
	}
}

func resolve(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

func visitMappings(n *yaml.Node, fn func(*yaml.Node)) {
	if n == nil {
		return
	}
	if n.Kind == yaml.MappingNode {
		fn(n)
	}
	if n.Kind == yaml.AliasNode {
		return
	}
	for _, c := range n.Content {
		visitMappings(c, fn)
	}
}

type entry struct {
	key   string
	value *yaml.Node
}

// entries returns a mapping's entries in the order JavaScript gives an
// object's keys: those that are array indexes first, ascending, then the
// others in the order written. A null key is "", as JavaScript has it, and
// so ~ and "" are one key: where the first is, with the last's value.
func entries(m *yaml.Node) []entry {
	var out []entry
	at := map[string]int{}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k := keyString(m.Content[i])
		if isNull(m.Content[i]) {
			k = ""
		}
		if j, ok := at[k]; ok {
			out[j].value = resolve(m.Content[i+1])
			continue
		}
		at[k] = len(out)
		out = append(out, entry{k, resolve(m.Content[i+1])})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, aIndex := arrayIndex(out[i].key)
		b, bIndex := arrayIndex(out[j].key)
		if aIndex && bIndex {
			return a < b
		}
		return aIndex && !bIndex
	})
	return out
}

func arrayIndex(key string) (uint64, bool) {
	n, err := strconv.ParseUint(key, 10, 32)
	if err != nil || n == math.MaxUint32 || strconv.FormatUint(n, 10) != key {
		return 0, false
	}
	return n, true
}

// keyString returns a key as JavaScript's String() writes the value the
// yaml package reads.
func keyString(k *yaml.Node) string {
	k = resolve(k)
	if k.Kind != yaml.ScalarNode {
		return "[object Object]"
	}
	switch tagOf(k) {
	case "!!null":
		return "null"
	case "!!bool":
		return strings.ToLower(k.Value)
	case "!!int", "!!float":
		if f, ok := number(k); ok {
			return jsNumber(f)
		}
	}
	return k.Value
}

// keyValue identifies a key by its type and value, as the yaml package
// compares keys for uniqueness.
func keyValue(k *yaml.Node) string {
	k = resolve(k)
	if k.Kind != yaml.ScalarNode {
		return fmt.Sprintf("%p", k)
	}
	switch tagOf(k) {
	case "!!int", "!!float":
		return "n:" + keyString(k)
	case "!!str":
		return "s:" + k.Value
	}
	return tagOf(k) + ":" + keyString(k)
}

// coreTags is YAML 1.2's core schema as the yaml package tests a plain
// scalar against it, in its order; a scalar none matches is a string.
var coreTags = []struct {
	tag string
	re  *regexp.Regexp
}{
	{"!!null", regexp.MustCompile(`^(?:~|[Nn]ull|NULL)?$`)},
	{"!!bool", regexp.MustCompile(`^(?:[Tt]rue|TRUE|[Ff]alse|FALSE)$`)},
	{"!!int", regexp.MustCompile(`^(?:0o[0-7]+|[-+]?[0-9]+|0x[0-9a-fA-F]+)$`)},
	{"!!float", regexp.MustCompile(`^(?:[-+]?\.(?:inf|Inf|INF)|\.nan|\.NaN|\.NAN|[-+]?(?:\.[0-9]+|[0-9]+(?:\.[0-9]*)?)[eE][-+]?[0-9]+|[-+]?(?:\.[0-9]+|[0-9]+\.[0-9]*))$`)},
}

// tagOf returns a node's tag as the yaml package resolves it. yaml.v3
// resolves a plain scalar by YAML 1.1's rules too, so 2026-12-21 is a
// timestamp, 1_000 and 0b1 are numbers and 017 is octal 15, where the core
// schema has strings and 17; a plain scalar with no tag written is resolved
// here by the core schema.
func tagOf(n *yaml.Node) string {
	if n.Kind != yaml.ScalarNode || n.Style != 0 {
		return n.Tag
	}
	for _, c := range coreTags {
		if c.re.MatchString(n.Value) {
			return c.tag
		}
	}
	return "!!str"
}

// number reads a number that tagOf finds !!int or !!float.
func number(n *yaml.Node) (float64, bool) {
	v := n.Value
	if tagOf(n) == "!!int" && (strings.HasPrefix(v, "0o") || strings.HasPrefix(v, "0x")) {
		base := 8
		if v[1] == 'x' {
			base = 16
		}
		i, err := strconv.ParseUint(v[2:], base, 64)
		return float64(i), err == nil
	}
	switch strings.ToLower(strings.TrimLeft(v, "+")) {
	case ".inf":
		return math.Inf(1), true
	case "-.inf":
		return math.Inf(-1), true
	case ".nan":
		return math.NaN(), true
	}
	f, err := strconv.ParseFloat(v, 64)
	return f, err == nil
}

// jsNumber writes a number as JavaScript's String() does, for the numbers
// a key is likely to be.
func jsNumber(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case math.IsNaN(f):
		return "NaN"
	case f == 0:
		return "0" // -0 too
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// stringValue returns a node's text, and whether it is text (a string,
// as the yaml package reads it).
func stringValue(n *yaml.Node) (string, bool) {
	n = resolve(n)
	if n == nil || n.Kind != yaml.ScalarNode || tagOf(n) != "!!str" {
		return "", false
	}
	return n.Value, true
}

func isNull(n *yaml.Node) bool {
	n = resolve(n)
	return n == nil || (n.Kind == yaml.ScalarNode && tagOf(n) == "!!null")
}

func seqItems(n *yaml.Node) []*yaml.Node {
	if n.Kind != yaml.SequenceNode {
		return nil
	}
	return n.Content
}

func fieldOf(m *yaml.Node, key string) *yaml.Node {
	for _, e := range entries(m) {
		if e.key == key {
			return e.value
		}
	}
	return nil
}
