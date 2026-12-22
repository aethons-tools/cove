package anchors

// edit.go: the request writer, as protophor's requests/edit.js is (the
// Requests page, "The writer"): it places, drops and re-hashes anchors, and
// writes a request.yml. Each function takes text and returns text; where the
// format doesn't allow an edit, it refuses with a *Refusal that says why.
// What it writes has no format error that Check finds.

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Refusal is the error the writer, Apply, Remove and ApplyOps return when
// the format or a request's state doesn't allow what was asked: Reasons
// says why, one entry per reason.
type Refusal struct {
	Command string
	ID      string
	Reasons []string
}

func (e *Refusal) Error() string {
	return fmt.Sprintf("%s %s: refused: %s", e.Command, e.ID, strings.Join(e.Reasons, "; "))
}

func refusal(command, id string, reasons ...string) *Refusal {
	return &Refusal{Command: command, ID: id, Reasons: reasons}
}

// Placement is where PlaceAnchor puts an anchor of request Req's slot: on
// the span Start..End (byte offsets) for a change or a delete, or at Start
// for an insert.
type Placement struct {
	Req, Slot  string
	Kind       Kind
	Start, End int
}

// Placed is a text with an anchor placed: the text, the hash of what a
// change or delete encloses ("" for an insert), and the anchor's form.
type Placed struct {
	Text     string
	Anchored string
	Form     Form
}

// isTextBlock says whether n is a block whose children are a line of text,
// where an anchor takes the inline form: a paragraph (or a definition
// term) or a heading.
func isTextBlock(t *textTree, n *node) bool {
	return (n.kind == kindParagraph || n.kind == kindHeading) && len(t.inlines[n]) > 0
}

// PlaceAnchor places an anchor in text (a page or a slot's text) as
// p says. A span within one line of text (a paragraph, a heading or a
// term) takes the inline form, widened so that it cuts no emphasis, link or
// other inline markup; a span across blocks takes a container around the
// whole top-level blocks it touches, and so does a delete. An insert
// between top-level blocks is a leaf. A container's fence is longer than
// any colon fence it holds, and a blank line goes before and after each
// fence and leaf where there isn't one; the text's line ending, \n or \r\n,
// is kept. It refuses a span in front matter, a table or code, across part
// of an anchor, or inside or around an anchor, of another request or of
// p.Req itself, and an insert inside inline markup.
func PlaceAnchor(text string, p Placement) (Placed, error) {
	return placeAnchor(text, p, false)
}

// placeAnchor is PlaceAnchor; with block, a change takes a container and an
// insert a leaf, even within a line of text.
func placeAnchor(text string, p Placement, block bool) (Placed, error) {
	refuse := func(why string) (Placed, error) {
		return Placed{}, refusal("placeAnchor", p.Req+" slot "+p.Slot, why)
	}
	req, slot, kind, start, end := p.Req, p.Slot, p.Kind, p.Start, p.End
	if req == "" || slot == "" {
		return refuse("it needs a req and a slot")
	}
	if kind != Change && kind != Insert && kind != Delete {
		return refuse(fmt.Sprintf("kind must be one of change, insert, delete, not %s", kind))
	}
	if kind == Insert {
		end = start
	}
	if start < 0 || start > end || end > len(text) || !boundary(text, start) || !boundary(text, end) {
		return refuse(fmt.Sprintf("the span %d-%d isn't in the text, 0-%d", start, end, len(text)))
	}
	if kind != Insert && start == end {
		return refuse(fmt.Sprintf("a %s needs text to enclose, and the span is empty", kind))
	}

	tree := parseText(text)
	anchors, problems := FindAnchors(text)
	for _, a := range anchors {
		if a.Req == req && a.ID == slot {
			return refuse(fmt.Sprintf("%s already has an anchor for slot %s", req, slot))
		}
	}
	strictly := func(s, e, x int) bool { return s < x && x < e }
	ends := []int{start, end}
	if kind == Insert {
		ends = []int{start}
	}
	if top := tree.root.children; len(top) > 0 && top[0].kind == kindYAML && start < top[0].end {
		return refuse("it's in the front matter")
	}
	inTable, inCode := false, false
	walkNodes(tree.root, func(n *node) {
		for _, x := range ends {
			if strictly(n.start, n.end, x) {
				inTable = inTable || n.kind == kindTable
				inCode = inCode || n.kind == kindCode
			}
		}
	})
	tree.allInlines(func(n *inline) {
		for _, x := range ends {
			if n.kind == "inlineCode" && strictly(n.start, n.end, x) {
				inCode = true
			}
		}
	})
	if inTable {
		return refuse("it's in a table")
	}
	if inCode {
		return refuse("it's in code")
	}
	for _, a := range anchors {
		if why := refuseAnchor(req, a, start, end); why != "" {
			return refuse(why)
		}
	}

	var put string
	var form Form
	var span Span
	tb := textBlock(tree, start, end)
	switch {
	case kind != Delete && tb != nil && !block:
		// Within one line of text: inline.
		span = Span{start, end}
		if kind != Insert {
			span = widen(tree.inlines[tb], start, end)
		}
		for _, a := range anchors {
			if why := refuseAnchor(req, a, span.Start, span.End); why != "" {
				return refuse(why)
			}
		}
		markup := ":mf-insert" + attributes(req, slot)
		if kind != Insert {
			markup = ":mf-change[" + text[span.Start:span.End] + "]" + attributes(req, slot)
		}
		put = text[:span.Start] + markup + text[span.End:]
		form = Inline
	case kind == Insert:
		for _, n := range tree.root.children {
			if strictly(n.start, n.end, start) {
				return refuse("an insert goes in a line of text, or between the top-level blocks")
			}
		}
		put = placeLeaf(text, tree.root, start, "::mf-insert"+attributes(req, slot))
		form = Leaf
	default:
		var touched []*node
		for _, n := range tree.root.children {
			if n.kind != kindYAML && n.start < end && n.end > start {
				touched = append(touched, n)
			}
		}
		if len(touched) == 0 {
			return refuse("the span holds no block, only blank lines")
		}
		span = Span{lineStart(text, touched[0].start), lineEnd(text, touched[len(touched)-1].end)}
		for _, a := range anchors {
			if why := refuseAnchor(req, a, span.Start, span.End); why != "" {
				return refuse(why)
			}
		}
		put = placeContainer(text, span, "mf-"+string(kind)+attributes(req, slot))
		form = Container
	}

	// Read back what was written: the anchor, and nothing else, has
	// changed, and the page reads as it did once the anchor is taken out.
	after, afterProblems := FindAnchors(put)
	var ours []Anchor
	for _, a := range after {
		if a.Req == req && a.ID == slot {
			ours = append(ours, a)
		}
	}
	holds := len(ours) == 1 && ours[0].Kind == kind && ours[0].Form == form && len(ours[0].Within) == 0 &&
		len(after) == len(anchors)+1 && len(afterProblems) == len(problems)
	if holds && kind != Insert {
		holds = EnclosedHash(put, after, ours[0]) == Hash(text[span.Start:span.End])
	}
	if holds {
		placedTree := parseText(put)
		holds = shape(placedTree, put, req, slot) == shape(tree, text, "", "")
		// An image's text is its alt, which holds no anchor.
		placedTree.allInlines(func(n *inline) {
			if (n.kind == "image" || n.kind == "imageReference") && n.start < ours[0].Start && ours[0].Start < n.end {
				holds = false
			}
		})
	}
	if !holds {
		if kind == Insert {
			return refuse("it's inside markup, such as a link, emphasis, an escape, an entity or HTML: put it before or after that")
		}
		return refuse("the format can't hold an anchor around that text: select more or less of it")
	}
	placed := Placed{Text: put, Form: form}
	if kind != Insert {
		placed.Anchored = EnclosedHash(put, after, ours[0])
	}
	return placed, nil
}

// boundary says whether offset at in text starts a character (or ends the
// text).
func boundary(text string, at int) bool {
	return at == len(text) || utf8.RuneStart(text[at])
}

// walkNodes calls fn on every block under n, parents first.
func walkNodes(n *node, fn func(*node)) {
	for _, c := range n.children {
		fn(c)
		walkNodes(c, fn)
	}
}

// refuseAnchor says why a span from start to end (a point, when they're
// equal) may not be placed: it is inside anchor a, across part of it, or
// around it; or "".
func refuseAnchor(req string, a Anchor, start, end int) string {
	own := a.Req == req
	whose := fmt.Sprintf("%s's anchor for slot %s", a.Req, a.ID)
	if own {
		whose = fmt.Sprintf("%s's own anchor for slot %s", req, a.ID)
	}
	inStart := a.Start < start && start < a.End
	inEnd := a.Start < end && end < a.End
	switch {
	case inStart && inEnd:
		if own {
			return "it's inside " + whose
		}
		return fmt.Sprintf("it's inside %s: write it in that slot's text, after %s", whose, a.Req)
	case inStart || inEnd:
		return "it's across part of " + whose
	case start < end && start <= a.Start && a.End <= end:
		if own {
			return "it's around " + whose
		}
		return fmt.Sprintf("it's around %s: write it in that slot's text, after %s", whose, a.Req)
	}
	return ""
}

// textBlock returns the deepest line of text (a paragraph, heading or
// term) whose text holds the span from start to end, or nil.
func textBlock(t *textTree, start, end int) *node {
	var found *node
	walkNodes(t.root, func(n *node) {
		if !isTextBlock(t, n) {
			return
		}
		kids := t.inlines[n]
		if kids[0].start <= start && end <= kids[len(kids)-1].end {
			found = n
		}
	})
	return found
}

// widen returns the span from start to end in a line of text, widened until
// it cuts no inline node but text.
func widen(nodes []*inline, start, end int) Span {
	span := Span{start, end}
	for changed := true; changed; {
		changed = false
		walkInlines(nodes, func(n *inline) {
			if n.kind == "text" {
				return
			}
			if (n.start < span.Start && span.Start < n.end) || (n.start < span.End && span.End < n.end) {
				span.Start = min(span.Start, n.start)
				span.End = max(span.End, n.end)
				changed = true
			}
		})
	}
	return span
}

var (
	reBlankEnd   = regexp.MustCompile(`(^|\n)[ \t]*\r?\n$`)
	reBlankStart = regexp.MustCompile(`^[ \t]*\r?\n`)
	reColonFence = regexp.MustCompile(`(?m)^[ \t>]*(:{3,})`)
)

// placeLeaf puts a leaf anchor, markup, on a line of its own between the
// top-level blocks around offset at, adding the blank lines that set it off
// and keeping those already there.
func placeLeaf(text string, root *node, at int, markup string) string {
	p := len(text)
	for _, n := range root.children {
		if n.start >= at {
			p = lineStart(text, n.start)
			break
		}
	}
	nl := newline(text)
	before, after := text[:p], text[p:]
	gapBefore := nl + nl
	switch {
	case before == text[:bomLen(text)] || reBlankEnd.MatchString(before):
		gapBefore = ""
	case strings.HasSuffix(before, "\n"):
		gapBefore = nl
	}
	tail := nl + nl
	switch {
	case after == "" && strings.HasSuffix(before, "\n"):
		tail = nl
	case after == "":
		tail = ""
	case reBlankStart.MatchString(after):
		tail = nl
	}
	return before + gapBefore + markup + tail + after
}

// placeContainer puts a container anchor, opened with open, around the
// whole lines of span, with a blank line before and after each fence.
func placeContainer(text string, span Span, open string) string {
	inner := text[span.Start:span.End]
	longest := 0
	for _, m := range reColonFence.FindAllStringSubmatch(inner, -1) {
		longest = max(longest, len(m[1]))
	}
	fence := strings.Repeat(":", max(3, longest+1))
	nl := newline(text)
	before, after := text[:span.Start], text[span.End:]
	gapBefore := nl
	if before == text[:bomLen(text)] || reBlankEnd.MatchString(before) {
		gapBefore = ""
	}
	rest := after
	if strings.HasPrefix(rest, "\r\n") {
		rest = rest[2:]
	} else if strings.HasPrefix(rest, "\n") {
		rest = rest[1:]
	}
	gapAfter := nl
	if rest == "" || reBlankStart.MatchString(rest) {
		gapAfter = ""
	}
	return before + gapBefore + fence + open + nl + nl + inner + nl + nl + fence + gapAfter + after
}

// DropAnchor returns text with req's anchor for slot stripped: a change or
// delete keeps what it encloses, and an insert goes. A block anchor's lines
// go with it, and so does a blank line beside each where one is on both
// sides, so it undoes what PlaceAnchor did, but for a blank line
// PlaceAnchor added between two blocks that had none: that one stays.
func DropAnchor(text, req, slot string) (string, error) {
	// It works on lines, and the first holds a byte-order mark.
	if b := bomLen(text); b > 0 {
		rest, err := DropAnchor(text[b:], req, slot)
		if err != nil {
			return "", err
		}
		return text[:b] + rest, nil
	}
	a, err := anchorOf("dropAnchor", text, req, slot)
	if err != nil {
		return "", err
	}
	marks := [][2]int{{a.Start, a.End}}
	if a.Inner != nil {
		marks = [][2]int{{a.Start, a.Inner.Start}, {a.Inner.End, a.End}}
	}
	if a.Form == Inline {
		return cutSpans(text, marks), nil
	}
	// A leaf, or a container whose opening and closing fence are each
	// alone on their line, goes with its lines; any other, only its markup.
	open := lineStart(text, a.Start)
	closeAt := lineStart(text, a.End)
	innerStart := closeAt
	if a.Inner != nil {
		innerStart = a.Inner.Start
	}
	alone := strings.TrimFunc(text[open:a.Start]+text[a.End:lineEnd(text, a.End)], isJSSpace) == "" &&
		(a.Form == Leaf || (lineEnd(text, a.Start) < innerStart && reFenceLine.MatchString(text[closeAt:a.End])))
	if !alone {
		return cutSpans(text, marks), nil
	}
	lines := []int{lineIndex(text, closeAt), lineIndex(text, open)}
	if a.Form == Leaf {
		lines = []int{lineIndex(text, open)}
	}
	eol := strings.HasSuffix(text, "\n")
	body := text
	if eol {
		body = text[:len(text)-1]
	}
	all := strings.Split(body, "\n")
	blank := func(i int) bool { return i < 0 || i >= len(all) || strings.TrimFunc(all[i], isJSSpace) == "" }
	for _, i := range lines {
		all = slices.Delete(all, i, i+1)
		if !blank(i-1) || !blank(i) {
			continue
		}
		if i < len(all) {
			all = slices.Delete(all, i, i+1)
		} else if i > 0 {
			all = slices.Delete(all, i-1, i)
		}
	}
	out := strings.Join(all, "\n")
	if eol && len(all) > 0 {
		out += "\n"
	}
	return out, nil
}

var reFenceLine = regexp.MustCompile(`^[ \t]*:{3,}$`)

// Reanchor returns the hash of what req's anchor for slot encloses in text
// now, to write as the slot's anchored. An insert has none.
func Reanchor(text, req, slot string) (string, error) {
	a, err := anchorOf("reanchor", text, req, slot)
	if err != nil {
		return "", err
	}
	if a.Kind == Insert {
		return "", refusal("reanchor", req+" slot "+slot, "an insert has no hash")
	}
	anchors, _ := FindAnchors(text)
	return EnclosedHash(text, anchors, a), nil
}

// anchorOf returns req's anchor for slot in text, or refuses for command.
func anchorOf(command, text, req, slot string) (Anchor, error) {
	anchors, _ := FindAnchors(text)
	for _, a := range anchors {
		if a.Req == req && a.ID == slot {
			return a, nil
		}
	}
	return Anchor{}, refusal(command, req+" slot "+slot, fmt.Sprintf("there's no anchor of %s for slot %s", req, slot))
}

// attributes returns an anchor's attributes, quoting a value that needs
// it; in quotes, & and " are written as character references.
func attributes(req, slot string) string {
	return "{req=" + attrValue(req) + " id=" + attrValue(slot) + "}"
}

var reWordValue = regexp.MustCompile(`^[\w.-]+$`)

func attrValue(v string) string {
	if reWordValue.MatchString(v) {
		return v
	}
	return `"` + strings.ReplaceAll(strings.ReplaceAll(v, "&", "&amp;"), `"`, "&quot;") + `"`
}

// lineStart returns the offset of the start of the line at offset at; the
// first line starts after a byte-order mark.
func lineStart(text string, at int) int {
	if i := strings.LastIndexByte(text[:at], '\n'); i >= 0 {
		return i + 1
	}
	return min(at, bomLen(text))
}

// lineEnd returns the end of the line at offset at, before its \n or \r\n.
func lineEnd(text string, at int) int {
	i := strings.IndexByte(text[at:], '\n')
	if i < 0 {
		return len(text)
	}
	i += at
	if i > 0 && text[i-1] == '\r' {
		return i - 1
	}
	return i
}

// newline returns the line ending text uses: \r\n if it has one, else \n.
func newline(text string) string {
	if strings.Contains(text, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

func lineIndex(text string, at int) int {
	return strings.Count(text[:at], "\n")
}

// cutSpans returns text without the spans, in order and apart.
func cutSpans(text string, spans [][2]int) string {
	for i := len(spans) - 1; i >= 0; i-- {
		text = text[:spans[i][0]] + text[spans[i][1]:]
	}
	return text
}

// NextSlot returns the id of a new slot in r: one more than its highest
// slot id that is a number, or 1.
func NextSlot(r *Request) string {
	most := 0
	for _, s := range r.Slots {
		if n, err := strconv.Atoi(s.ID); err == nil && isDigits(s.ID) {
			most = max(most, n)
		}
	}
	return strconv.Itoa(most + 1)
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// WriteRequest returns the text of r's request.yml: its fields in the
// format's order, standing and after only when they aren't the defaults,
// removes, slots and front only when they hold something, the slots by id,
// the front entries by page, and each slot's or entry's text as a literal block, or in double quotes where a literal
// block can't hold it, as protophor's writer (which uses the yaml package)
// writes them. It refuses a request whose text ParseRequest would find a
// problem in, or would read otherwise.
func WriteRequest(r *Request) (string, error) {
	id := r.ID
	if id == "" {
		id = "request"
	}
	slots := append([]Slot(nil), r.Slots...)
	sort.SliceStable(slots, func(i, j int) bool { return slotLess(slots[i].ID, slots[j].ID) })
	// The front entries go by page, the pages in order, and each page's
	// fields in the order given.
	pages, front := frontPages(r)
	sort.Strings(pages)
	write := func(double map[string]bool) string {
		var b strings.Builder
		pair := func(key, value string) {
			b.WriteString(key + ":")
			if value != "" && value[0] != '\n' {
				b.WriteByte(' ')
			}
			b.WriteString(value)
			b.WriteByte('\n')
		}
		pair("title", yamlScalar(r.Title, "  ", false, scalarPlain))
		pair("changelog", yamlScalar(r.Changelog, "  ", false, scalarPlain))
		if r.Standing {
			pair("standing", "true")
		}
		if len(r.After) > 0 {
			b.WriteString("after:\n")
			for _, a := range r.After {
				b.WriteString("  - " + yamlScalar(a, "    ", false, scalarPlain) + "\n")
			}
		}
		if len(r.Removes) > 0 {
			removes := append([]Removal(nil), r.Removes...)
			sort.SliceStable(removes, func(i, j int) bool { return removes[i].Page < removes[j].Page })
			b.WriteString("removes:\n")
			for _, rm := range removes {
				pair("  "+yamlScalar(rm.Page, "  ", true, scalarPlain), yamlScalar(rm.Hash, "    ", false, scalarPlain))
			}
		}
		if len(slots) > 0 {
			b.WriteString("slots:\n")
			for _, s := range slots {
				key := s.ID
				if !reNumberKey.MatchString(key) {
					key = yamlScalar(key, "  ", true, scalarPlain)
				}
				if s.Anchored == nil && s.Text == nil {
					pair("  "+key, "{}")
					continue
				}
				b.WriteString("  " + key + ":\n")
				if s.Anchored != nil {
					pair("    anchored", yamlScalar(*s.Anchored, "      ", false, scalarPlain))
				}
				if s.Text != nil {
					typ := scalarLiteral
					if double[s.ID] {
						typ = scalarDouble
					}
					pair("    text", yamlScalar(*s.Text, "      ", false, typ))
				}
			}
		}
		if len(r.Front) > 0 {
			b.WriteString("front:\n")
			for _, page := range pages {
				b.WriteString("  " + yamlScalar(page, "  ", true, scalarPlain) + ":\n")
				for _, f := range front[page] {
					key := "    " + yamlScalar(f.Field, "    ", true, scalarPlain)
					if f.Anchored == nil && f.Text == nil {
						pair(key, "{}")
						continue
					}
					b.WriteString(key + ":\n")
					if f.Anchored != nil {
						pair("      anchored", yamlScalar(*f.Anchored, "        ", false, scalarPlain))
					}
					if f.Text != nil {
						typ := scalarLiteral
						if double[frontKey(f)] {
							typ = scalarDouble
						}
						pair("      text", yamlScalar(*f.Text, "        ", false, typ))
					}
				}
			}
		}
		return b.String()
	}
	// A literal block can't hold some text, such as lines of only spaces:
	// that slot's (or front entry's) text is written in double quotes
	// instead.
	double := map[string]bool{}
	literal := func(key, text string) {
		root, err := parseYAML("    text: " + yamlScalar(text, "      ", false, scalarLiteral) + "\n")
		if err != nil || root == nil || root.Kind != yaml.MappingNode {
			double[key] = true
		} else if back, ok := stringValue(fieldOf(root, "text")); !ok || back != text {
			double[key] = true
		}
	}
	for _, s := range slots {
		if s.Text != nil {
			literal(s.ID, *s.Text)
		}
	}
	for _, f := range r.Front {
		if f.Text != nil {
			literal(frontKey(f), *f.Text)
		}
	}
	out := write(double)
	back, problems := ParseRequest(id, out)
	if len(problems) > 0 {
		var reasons []string
		for _, p := range problems {
			reasons = append(reasons, p.Message)
		}
		return "", refusal("writeRequest", id, reasons...)
	}
	if differs := requestDifferences(r, slots, back); len(differs) > 0 {
		var reasons []string
		for _, f := range differs {
			reasons = append(reasons, f+" doesn't read back as it was given")
		}
		return "", refusal("writeRequest", id, reasons...)
	}
	return out, nil
}

var reNumberKey = regexp.MustCompile(`^(0|[1-9]\d{0,14})$`)

// requestDifferences returns the fields of r that back, the request read
// from what WriteRequest wrote, holds otherwise.
func requestDifferences(r *Request, slots []Slot, back *Request) []string {
	var out []string
	if back == nil {
		return []string{"the request"}
	}
	if r.Title != back.Title {
		out = append(out, "title")
	}
	if r.Changelog != back.Changelog {
		out = append(out, "changelog")
	}
	if r.Standing != back.Standing {
		out = append(out, "standing")
	}
	if !slices.Equal(r.After, back.After) && !(len(r.After) == 0 && len(back.After) == 0) {
		out = append(out, "after")
	}
	removes := append([]Removal(nil), r.Removes...)
	sort.SliceStable(removes, func(i, j int) bool { return removes[i].Page < removes[j].Page })
	if !slices.Equal(removes, back.Removes) && !(len(removes) == 0 && len(back.Removes) == 0) {
		out = append(out, "removes")
	}
	same := func(x, y *string) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
	for _, s := range slots {
		got, ok := back.Slot(s.ID)
		if !ok || !same(got.Anchored, s.Anchored) || !same(got.Text, s.Text) {
			out = append(out, "slot "+s.ID)
		}
	}
	if len(r.Front) != len(back.Front) {
		out = append(out, "front")
	}
	for _, f := range r.Front {
		got, ok := back.FrontEntry(f.Page, f.Field)
		if !ok || !same(got.Anchored, f.Anchored) || !same(got.Text, f.Text) {
			out = append(out, "front entry "+f.Field+" of "+f.Page)
		}
	}
	return out
}

// frontKey keys a front entry apart from the slot ids.
func frontKey(f FrontEntry) string { return "\x00" + f.Page + "\x00" + f.Field }

// slotLess orders slot ids: those that are numbers first, by value, then
// the rest.
func slotLess(x, y string) bool {
	nx, ny := isDigits(x), isDigits(y)
	switch {
	case nx && ny:
		a, _ := strconv.ParseFloat(x, 64)
		b, _ := strconv.ParseFloat(y, 64)
		if a != b {
			return a < b
		}
		return x < y
	case nx:
		return true
	case ny:
		return false
	}
	return x < y
}
