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
	"strings"
)

// MarkBooks is a project's books and requests in the marks model: the
// pages, by their path under metafore/books/, with the open requests'
// marks; the books' other files, by path; and the requests, by id.
type MarkBooks struct {
	Pages    map[string]string
	Files    map[string]string
	Requests map[string]*MarkRequest
}

// Convert returns b in the marks model, with revision giving the id of a
// page's revision now, for the pages the requests remove. Its problems say
// what didn't convert as written, each with its request and place:
//   - stale (decision): a slot whose anchor encloses text other than it was
//     written against, which converts with the text it encloses now; a
//     front entry whose field's value has changed, which converts with the
//     value now as its was; or a page a request removes that has changed,
//     whose revision is the one now.
//   - unanchored (decision): a slot no anchor uses, which is dropped; and
//     a removed page or front entry whose page or field is gone.
//   - no-request (error): an anchor of a request b hasn't (or whose
//     request.yml can't be read), which is stripped, leaving the as-is
//     text.
//   - no-slot (error): an anchor whose request has no slot fit for it, which
//     is stripped too.
//   - bad-mark (error): an inline slot's text that can't be a text
//     directive's label (it holds a blank line, or a bracket with no
//     partner in code), whose anchor is stripped; and a mark in the result
//     that FindMarks doesn't read.
//
// A request's anchors inside its own slot's text are stripped there.
func Convert(b Books, revision func(page string) string) (MarkBooks, []Problem) {
	c := &converter{b: b, used: map[string]bool{}, active: map[string]bool{}}
	out := MarkBooks{Pages: map[string]string{}, Files: map[string]string{}, Requests: map[string]*MarkRequest{}}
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
				c.note("decision", "unanchored", id, "", Place{Page: rm.Page}, id+" removes "+rm.Page+", which isn't there: the entry is dropped")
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
					p := Problem{Level: "decision", Code: "unanchored", Req: id, Field: f.Field, Place: &Place{Page: f.Page},
						Message: id + "'s front entry for " + f.Field + " in " + f.Page + ": the field isn't there: the entry is dropped"}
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
	// active holds the slots whose text is being converted, as req/slot.
	active   map[string]bool
	problems []Problem
}

func (c *converter) note(level, code, req, slot string, place Place, message string) {
	c.problems = append(c.problems, Problem{Level: level, Code: code, Req: req, Slot: slot, Place: &place, Message: message})
}

// convertText returns text (a page, or a slot's text) with its anchors
// converted to marks.
func (c *converter) convertText(text string, place Place) string {
	anchors, _ := FindAnchors(text)
	return c.convertSpan(text, anchors, -1, 0, len(text), place)
}

// convertSpan returns text from start to end with the anchors in it
// converted, those whose nearest enclosing anchor is parent (-1 for none)
// and, through them, those they enclose.
func (c *converter) convertSpan(text string, anchors []Anchor, parent, start, end int, place Place) string {
	var b strings.Builder
	at := start
	for i, a := range anchors {
		nearest := -1
		if len(a.Within) > 0 {
			nearest = a.Within[len(a.Within)-1]
		}
		if nearest != parent || a.Start < start || a.End > end {
			continue
		}
		b.WriteString(text[at:a.Start])
		b.WriteString(c.convertAnchor(text, anchors, i, place))
		at = a.End
	}
	b.WriteString(text[at:end])
	return b.String()
}

// convertAnchor returns anchors[i], in text, as marks.
func (c *converter) convertAnchor(text string, anchors []Anchor, i int, place Place) string {
	a := anchors[i]
	inner := ""
	if a.Inner != nil {
		inner = c.convertSpan(text, anchors, i, a.Inner.Start, a.Inner.End, place)
	}
	r := c.b.Requests[a.Req]
	if r == nil {
		c.problems = append(c.problems, Problem{Level: "error", Code: "no-request", Req: a.Req, Slot: a.ID, Place: &place, Line: a.Line,
			Message: "an anchor of " + a.Req + ", which isn't there: it is stripped"})
		return inner
	}
	key := a.Req + "/" + a.ID
	slot, ok := r.Slot(a.ID)
	if ok && !c.active[key] {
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
	if c.active[key] {
		c.problems = append(c.problems, Problem{Level: "error", Code: "no-slot", Req: a.Req, Slot: a.ID, Place: &place, Line: a.Line,
			Message: a.Req + "'s slot " + a.ID + " has its own anchor in its text: that anchor is stripped"})
		return inner
	}
	if slot.Anchored != nil && EnclosedHash(text, anchors, a) != *slot.Anchored {
		c.problems = append(c.problems, Problem{Level: "decision", Code: "stale", Req: a.Req, Slot: a.ID, Place: &place, Line: a.Line,
			Message: a.Req + "'s slot " + a.ID + ": the text its anchor encloses has changed since it was written; it converts with the text it encloses now"})
	}
	added := ""
	if slot.Text != nil {
		c.active[key] = true
		added = strings.TrimRight(c.convertText(*slot.Text, Place{Req: a.Req, Slot: a.ID}), "\n")
		delete(c.active, key)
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
					Message: a.Req + "'s slot " + a.ID + "'s text can't be an inline mark's: its anchor is stripped"})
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
	var parts []string
	if a.Inner != nil {
		fence := fenceOf(max(len(text[a.Start:])-len(strings.TrimLeft(text[a.Start:], ":")), longestFence(inner)+1))
		open := lineEndNL(text, a.Start)
		closeLine := lineStart(text, a.End)
		closeAt := closeLine + len(reQuoteLeadPrefix.FindString(lineText(text, closeLine)))
		closing := text[a.Inner.End:closeAt]
		if closeAt <= a.Inner.End || !reColons.MatchString(strings.TrimRight(text[closeAt:a.End], " \t\r")) {
			// No closing fence: the anchor ran to the end of its container.
			closing = eol + pad
		}
		parts = append(parts, fence+"mf-del"+attrs+text[open:a.Inner.Start]+inner+closing+fence)
	}
	if added != "" {
		fence := fenceOf(longestFence(added) + 1)
		parts = append(parts, fence+"mf-ins"+attrs+eol+pad+indentLines(added, pad, eol)+eol+pad+fence)
	}
	return strings.Join(parts, eol+pad)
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
