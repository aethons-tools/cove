package anchors

// convert.go: Convert (books-requests.md, "From protophor's format"), which
// turns books in protophor's format, anchors in the pages and slots in
// request.yml, into the marks model, mark by mark:
//
//	mf-change, a container or inline  an mf-del of what it encloses, then an
//	                                  mf-ins of its slot's text, in the same form
//	mf-insert, a leaf or inline       an mf-ins of its slot's text: a container
//	                                  for a leaf, inline for inline
//	mf-delete                         an mf-del of the blocks it encloses
//
// Another request's anchors in a slot's text become marks inside the new
// mf-ins, and a removes entry's page hash becomes the id of the page's
// revision at the conversion.

import (
	"regexp"
	"sort"
	"strings"
)

// MarkBooks is a project's books and requests in the marks model: the
// pages, by their path under metafore/books/, with the open requests'
// marks; the books' other files, by path; the requests, by id; and the
// ids of the requests whose request.yml can't be read.
type MarkBooks struct {
	Pages    map[string]string
	Files    map[string]string
	Requests map[string]*MarkRequest
	Broken   map[string]bool
}

// Convert returns b in the marks model, with revision giving the id of a
// page's revision now, for the pages the requests remove. Its problems say
// what didn't convert as written, each with its request and place:
//   - stale (decision): a slot whose anchor encloses text other than it was
//     written against, which converts with the text it encloses now; a
//     front entry whose field's value has changed, which converts with the
//     value now as its was; a page a request removes that has changed,
//     whose revision is the one now; and a removed page or front entry
//     whose page or field is gone, which is dropped.
//   - unanchored (decision): a slot no anchor uses, which is dropped.
//   - no-request (error): an anchor of a request b hasn't (or whose
//     request.yml can't be read), which is stripped, leaving the as-is
//     text.
//   - no-slot (error): an anchor whose request has no slot fit for it, which
//     is stripped too.
//   - self-nested (error): an anchor of a request in the text of one of its
//     own slots, which is stripped there.
//   - bad-mark (error): an inline slot's text that can't be a text
//     directive's label (it holds a blank line, or a bracket with no
//     partner in code), whose anchor is stripped, so that the slot's text
//     is lost; and a mark in the result that FindMarks doesn't read.
//
// A mark's container fence is longer than any fence in what it holds, and
// a container directive that holds a mark gets a longer fence too when it
// needs one.
func Convert(b Books, revision func(page string) string) (MarkBooks, []Problem) {
	c := &converter{b: b, used: map[string]bool{}, active: map[string]int{}}
	out := MarkBooks{Pages: map[string]string{}, Files: map[string]string{}, Requests: map[string]*MarkRequest{}, Broken: map[string]bool{}}
	for id := range b.Broken {
		out.Broken[id] = true
	}
	for _, p := range sortedKeys(b.Pages) {
		out.Pages[p] = c.convertText(b.Pages[p], Place{Page: p})
	}
	for p, f := range b.Files {
		out.Files[p] = f
	}
	for _, id := range sortedKeys(b.Requests) {
		r := b.Requests[id]
		m := &MarkRequest{ID: id, Title: r.Title, Changelog: r.Changelog, Standing: r.Standing, After: r.After, Files: map[string]string{}}
		for _, p := range sortedKeys(r.Files) {
			if strings.HasSuffix(p, ".md") {
				m.Files[p] = c.convertText(r.Files[p], Place{Page: p, Req: id})
			} else {
				m.Files[p] = r.Files[p]
			}
		}
		for _, rm := range r.Removes {
			text, ok := b.Pages[rm.Page]
			if !ok {
				c.note("decision", "stale", id, "", Place{Page: rm.Page}, id+" removes "+rm.Page+", which is gone: the entry is dropped")
				continue
			}
			if PageHash(text) != rm.Hash {
				c.note("decision", "stale", id, "", Place{Page: rm.Page}, id+" removes "+rm.Page+", which has changed since it was written")
			}
			m.Removes = append(m.Removes, PageRevision{Page: rm.Page, Revision: revision(rm.Page)})
		}
		for _, f := range r.Front {
			fc := FrontChange{Page: f.Page, Field: f.Field, Text: f.Text}
			if f.Anchored != nil {
				var base *string
				if text, ok := b.Pages[f.Page]; ok {
					base = frontBase(b, id, f, text)
				}
				if base == nil {
					p := Problem{Level: "decision", Code: "stale", Req: id, Field: f.Field, Place: &Place{Page: f.Page},
						Message: id + "'s front entry for " + f.Field + " in " + f.Page + ": the field is gone: the entry is dropped"}
					c.problems = append(c.problems, p)
					continue
				}
				if Hash(*base) != *f.Anchored {
					p := Problem{Level: "decision", Code: "stale", Req: id, Field: f.Field, Place: &Place{Page: f.Page},
						Message: id + "'s front entry for " + f.Field + " in " + f.Page + ": the field's value has changed since it was written"}
					c.problems = append(c.problems, p)
				}
				was := *base
				fc.Was = &was
			}
			m.Front = append(m.Front, fc)
		}
		out.Requests[id] = m
	}
	for _, id := range sortedKeys(b.Requests) {
		for _, s := range b.Requests[id].Slots {
			if !c.used[id+"/"+s.ID] {
				c.note("decision", "unanchored", id, s.ID, Place{Req: id, Slot: s.ID}, id+"'s slot "+s.ID+" has no anchor: it is dropped")
			}
		}
	}
	check := func(text string, place Place) {
		_, problems := FindMarks(text)
		for _, p := range problems {
			p.Place = &place
			c.problems = append(c.problems, p)
		}
	}
	for _, p := range sortedKeys(out.Pages) {
		check(out.Pages[p], Place{Page: p})
	}
	for _, id := range sortedKeys(out.Requests) {
		for _, p := range sortedKeys(out.Requests[id].Files) {
			if strings.HasSuffix(p, ".md") {
				check(out.Requests[id].Files[p], Place{Page: p, Req: id})
			}
		}
	}
	return out, c.problems
}

type converter struct {
	b Books
	// used holds the slots an anchor has used, as req/slot.
	used map[string]bool
	// active counts, by request, its slots whose text is being converted.
	active   map[string]int
	problems []Problem
}

func (c *converter) note(level, code, req, slot string, place Place, message string) {
	c.problems = append(c.problems, Problem{Level: level, Code: code, Req: req, Slot: slot, Place: &place, Message: message})
}

// convertText returns text (a page, or a slot's text) with its anchors
// converted to marks, and each container directive that holds a mark
// whose fence grew given a longer fence too, so that none of its own is
// taken by one inside it.
func (c *converter) convertText(text string, place Place) string {
	anchors, _ := FindAnchors(text)
	t := &textConv{c: c, text: text, anchors: anchors, place: place}
	isAnchor := map[int]bool{}
	for i, a := range anchors {
		isAnchor[a.Start] = true
		t.items = append(t.items, item{start: a.Start, end: a.End, anchor: i})
	}
	var visit func(n *node)
	visit = func(n *node) {
		for _, ch := range n.children {
			if ch.kind == kindContainerDirective && !isAnchor[ch.start] {
				t.items = append(t.items, item{start: ch.start, end: ch.end, anchor: -1, box: ch})
			}
			visit(ch)
		}
	}
	visit(parse(text))
	sort.SliceStable(t.items, func(i, j int) bool {
		if t.items[i].start != t.items[j].start {
			return t.items[i].start < t.items[j].start
		}
		return t.items[i].end > t.items[j].end
	})
	return t.span(0, len(text))
}

// textConv is one text being converted: its anchors, and the items
// convertText writes anew, the anchors and the other container directives,
// in source order, an item before those it holds.
type textConv struct {
	c       *converter
	text    string
	anchors []Anchor
	items   []item
	place   Place
}

// item is an anchor (anchors[anchor]), or a container directive that
// isn't one (box), at start..end.
type item struct {
	start, end int
	anchor     int
	box        *node
}

// span returns text from start to end with the items in it written anew.
func (t *textConv) span(start, end int) string {
	var b strings.Builder
	at := start
	for _, it := range t.items {
		if it.start < at || it.end > end {
			continue
		}
		b.WriteString(t.text[at:it.start])
		if it.box != nil {
			b.WriteString(t.boxText(it.box))
		} else {
			b.WriteString(t.anchorText(it.anchor))
		}
		at = it.end
	}
	b.WriteString(t.text[at:end])
	return b.String()
}

// closeFence returns where the closing fence of the container directive
// that ends at end starts, after its content, which ends at contentEnd;
// false when it has none (it runs to the end of its own container).
func (t *textConv) closeFence(contentEnd, end int) (int, bool) {
	line := lineStart(t.text, end)
	at := line + len(reQuoteLeadPrefix.FindString(lineText(t.text, line)))
	if at < contentEnd || at > end || !reColons.MatchString(strings.TrimRight(t.text[at:end], " \t\r")) {
		return 0, false
	}
	return at, true
}

// colonsAt returns the number of colons at text's offset at.
func colonsAt(text string, at int) int {
	return len(text[at:]) - len(strings.TrimLeft(text[at:], ":"))
}

// boxText returns container directive n, which isn't an anchor, with the
// anchors in it converted, and its fences lengthened when a fence in it
// is as long. One whose text Convert doesn't change stays as written.
func (t *textConv) boxText(n *node) string {
	open := colonsAt(t.text, n.start)
	openEnd := lineEnd(t.text, n.start)
	head := t.span(n.start+open, openEnd)
	bodyEnd, closeAt := n.end, -1
	if n.closed {
		if at, ok := t.closeFence(openEnd, n.end); ok {
			bodyEnd, closeAt = at, at
		}
	}
	body := t.span(openEnd, bodyEnd)
	if head == t.text[n.start+open:openEnd] && body == t.text[openEnd:bodyEnd] {
		return t.text[n.start:n.end]
	}
	fence := fenceOf(max(open, longestFence(body)+1))
	if closeAt < 0 {
		return fence + head + body
	}
	return fence + head + body + fence + t.text[closeAt+colonsAt(t.text, closeAt):n.end]
}

// anchorText returns anchors[i] as marks.
func (t *textConv) anchorText(i int) string {
	c, text, place := t.c, t.text, t.place
	a := t.anchors[i]
	inner := ""
	if a.Inner != nil {
		inner = t.span(a.Inner.Start, a.Inner.End)
	}
	r := c.b.Requests[a.Req]
	if r == nil {
		c.problems = append(c.problems, Problem{Level: "error", Code: "no-request", Req: a.Req, Slot: a.ID, Place: &place, Line: a.Line,
			Message: "an anchor of " + a.Req + ", which isn't there: it is stripped"})
		return inner
	}
	key := a.Req + "/" + a.ID
	slot, ok := r.Slot(a.ID)
	if ok {
		c.used[key] = true
	}
	if why := slotMismatch(a.Kind, slot); !ok || why != "" {
		if !ok {
			why = "isn't there"
		}
		c.problems = append(c.problems, Problem{Level: "error", Code: "no-slot", Req: a.Req, Slot: a.ID, Place: &place, Line: a.Line,
			Message: a.Req + "'s slot " + a.ID + " " + why + ": its anchor is stripped"})
		return inner
	}
	if c.active[a.Req] > 0 {
		c.problems = append(c.problems, Problem{Level: "error", Code: "self-nested", Req: a.Req, Slot: a.ID, Place: &place, Line: a.Line,
			Message: "an anchor of " + a.Req + " in the text of its own slot: it is stripped"})
		return inner
	}
	if slot.Anchored != nil && EnclosedHash(text, t.anchors, a) != *slot.Anchored {
		c.problems = append(c.problems, Problem{Level: "decision", Code: "stale", Req: a.Req, Slot: a.ID, Place: &place, Line: a.Line,
			Message: a.Req + "'s slot " + a.ID + ": the text its anchor encloses has changed since it was written; it converts with the text it encloses now"})
	}
	added := ""
	if slot.Text != nil {
		c.active[a.Req]++
		added = strings.TrimRight(c.convertText(*slot.Text, Place{Req: a.Req, Slot: a.ID}), "\r\n")
		c.active[a.Req]--
	}
	attrs := "{req=" + quote(a.Req) + "}"
	eol := eolOf(text)
	lead := text[lineStart(text, a.Start):a.Start]

	if a.Form == Inline {
		var b strings.Builder
		if a.Inner != nil {
			b.WriteString(":mf-del[" + inner + "]" + attrs)
		}
		if added != "" {
			l, ok := label(added)
			if !ok || reBlankRun.MatchString(added) {
				c.problems = append(c.problems, Problem{Level: "error", Code: "bad-mark", Req: a.Req, Slot: a.ID, Place: &place, Line: a.Line,
					Message: a.Req + "'s slot " + a.ID + "'s text can't be an inline mark's: its anchor is stripped, and the slot's text is lost"})
				return inner
			}
			b.WriteString(":mf-ins[" + indentLines(l, reQuoteLeadPrefix.FindString(lead), eol) + "]" + attrs)
		}
		return b.String()
	}

	// A block mark's lines after its first keep the indentation and block
	// quote markers of the anchor's container (a list item, a quote).
	pad := ""
	if reLead.MatchString(lead) {
		pad = strings.Map(func(r rune) rune {
			if r == '>' || isJSSpace(r) {
				return r
			}
			return ' '
		}, lead)
	}
	// What follows a container with no closing fence, up to its end, stays
	// after the marks, which close their own.
	trailing := ""
	var parts []string
	if a.Form == Container {
		open := lineEnd(text, a.Start)
		contentEnd := open
		if a.Inner != nil {
			contentEnd = a.Inner.End
		}
		closeAt, closed := t.closeFence(contentEnd, a.End)
		if !closed {
			trailing = text[contentEnd:a.End]
		}
		if a.Inner != nil {
			fence := fenceOf(max(colonsAt(text, a.Start), longestFence(inner)+1))
			closing := eol + pad
			if closed {
				closing = text[a.Inner.End:closeAt]
			}
			parts = append(parts, fence+"mf-del"+attrs+text[open:a.Inner.Start]+inner+closing+fence)
		}
	}
	if added != "" {
		fence := fenceOf(longestFence(added) + 1)
		parts = append(parts, fence+"mf-ins"+attrs+eol+pad+indentLines(added, pad, eol)+eol+pad+fence)
	}
	return strings.Join(parts, eol+pad) + trailing
}

// reFence finds the colons that open or close a container directive on a
// line, after its block quote markers, indentation and list item markers.
var reFence = regexp.MustCompile(`(?m)^[ \t>]*(?:(?:[-*+]|\d{1,9}[.)])[ \t]+)*(:{3,})`)

// longestFence returns the number of colons in the longest container
// directive fence in text; 2 when it has none, so that one more is the
// least a fence takes.
func longestFence(text string) int {
	n := 2
	for _, m := range reFence.FindAllStringSubmatch(text, -1) {
		n = max(n, len(m[1]))
	}
	return n
}

func fenceOf(n int) string { return strings.Repeat(":", max(n, 3)) }
