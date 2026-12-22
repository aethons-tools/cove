package anchors

// apply.go: Apply and Remove, which land a request in the books or drop
// it, as protophor's requests/apply.js does (the Requests page, "The
// commands"). Both edit text only: every byte outside the anchors they take
// out and the slots they put in stays as it was, but for a block anchor's
// lines, which go with it, and the blank lines that keep blocks apart where
// it was. They work on Books in memory and return what changes, for the
// caller to store.

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Result is what Apply or Remove changes: the files under metafore/books/
// written (their new content, by path) and deleted; the requests whose
// fields change (another request's slot text with this one's anchors
// stripped, or a standing request emptied), by id; and the request dropped,
// which is the one applied or removed, unless Apply kept it as standing.
type Result struct {
	Written  map[string]string
	Deleted  []string
	Requests map[string]*Request
	Dropped  string
}

// Apply lands request id in b: it puts each slot's text in place of its
// anchor, sets, adds and deletes the front-matter fields its front entries
// change, deletes what an mf-delete encloses, removes the pages in removes,
// puts the request's new files in the books, and strips its anchors in
// other requests' slot text. A standing request stays, with no slots,
// removes or new files left. It refuses a request that isn't ready (in
// conflict, stale, after an open request, with a slot with no anchor, not
// after a request whose slot text holds its anchors, or with format
// errors), or whose new file is already in the books or needs a folder
// where the books hold a file.
func Apply(b Books, id string) (Result, error) {
	res := analyze(b)
	r := b.Requests[id]
	if r == nil {
		return Result{}, refusal("apply", id, missing(b, id))
	}
	reasons := notReady(res, id)
	removes := map[string]bool{}
	for _, rm := range r.Removes {
		removes[rm.Page] = true
	}
	inBooks := func(p string) bool {
		_, page := b.Pages[p]
		_, file := b.Files[p]
		return page || file
	}
	for _, p := range sortedKeys(r.Files) {
		if inBooks(p) && !removes[p] {
			reasons = append(reasons, fmt.Sprintf("its new file %s is already in the books", p))
		}
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			if inBooks(d) && !removes[d] {
				reasons = append(reasons, fmt.Sprintf("its new file %s needs a folder where the books have a file, %s", p, d))
			}
		}
	}
	if len(reasons) > 0 {
		return Result{}, refusal("apply", id, reasons...)
	}

	// A page it removes isn't edited first.
	var own []placed
	for _, a := range res.anchors {
		if a.Req == id && a.place.Req != id && !removes[a.place.Page] {
			own = append(own, a)
		}
	}
	out := Result{Written: map[string]string{}, Requests: map[string]*Request{}}
	writeEdits(b, own, func(a placed) []edit {
		if a.place.Req != "" {
			return stripEdits(a.text, a)
		}
		s, _ := r.Slot(a.ID)
		return putEdits(a.text, a, s)
	}, &out)
	pages, entries := frontPages(r)
	for _, p := range pages {
		text, ok := out.Written[p]
		if !ok {
			text = b.Pages[p]
		}
		out.Written[p] = applyFront(text, entries[p])
	}
	for _, rm := range r.Removes {
		out.Deleted = append(out.Deleted, rm.Page)
		delete(out.Written, rm.Page)
	}
	for _, p := range sortedKeys(r.Files) {
		out.Written[p] = r.Files[p]
	}
	if !r.Standing {
		out.Dropped = id
		return out, nil
	}
	kept := *r
	kept.Slots, kept.Removes, kept.Front, kept.Files = nil, nil, nil, map[string]string{}
	out.Requests[id] = &kept
	return out, nil
}

// Remove drops request id from b: it strips its anchors wherever they are,
// keeping the as-is text they enclose. It refuses a request that another
// request lists in after, since that request's anchors are in its slot
// text. A request whose request.yml can't be read can still be removed.
func Remove(b Books, id string) (Result, error) {
	if b.Requests[id] == nil && !b.Broken[id] {
		return Result{}, refusal("remove", id, missing(b, id))
	}
	var later []string
	for _, q := range sortedKeys(b.Requests) {
		if slices.Contains(b.Requests[q].After, id) {
			later = append(later, q)
		}
	}
	if len(later) > 0 {
		verb := "is"
		if len(later) > 1 {
			verb = "are"
		}
		return Result{}, refusal("remove", id, fmt.Sprintf("%s %s after it", strings.Join(later, ", "), verb))
	}
	res := analyze(b)
	var own []placed
	for _, a := range res.anchors {
		if a.Req == id && a.place.Req != id {
			own = append(own, a)
		}
	}
	out := Result{Written: map[string]string{}, Requests: map[string]*Request{}, Dropped: id}
	writeEdits(b, own, func(a placed) []edit { return stripEdits(a.text, a) }, &out)
	return out, nil
}

// missing says why there's no request id to take.
func missing(b Books, id string) string {
	if b.Broken[id] {
		return "its " + RequestYML + " can't be read"
	}
	return fmt.Sprintf("there's no request %s in %s", id, RequestsDir)
}

// notReady lists why Apply may not take request id, from its state.
func notReady(res analysis, id string) []string {
	s := res.states[id]
	var reasons []string
	var errors []string
	for _, p := range res.problems {
		if p.Level == "error" && p.Req == id {
			errors = append(errors, p.Message)
		}
	}
	if len(errors) > 0 {
		reasons = append(reasons, "it has format errors: "+strings.Join(errors, ", "))
	}
	if len(s.Conflicts) > 0 {
		reasons = append(reasons, "it's in conflict with "+strings.Join(s.Conflicts, ", "))
	}
	for _, x := range s.Stale {
		switch {
		case x.Field != "" && x.Actual != "":
			reasons = append(reasons, fmt.Sprintf("its front entry for %s in %s is stale: the field's value has changed", x.Field, x.Page))
		case x.Field != "":
			reasons = append(reasons, fmt.Sprintf("its front entry for %s in %s is stale: the field isn't there", x.Field, x.Page))
		case x.Slot != "":
			reasons = append(reasons, fmt.Sprintf("slot %s is stale: the text its anchor encloses has changed", x.Slot))
		case x.Actual != "":
			reasons = append(reasons, fmt.Sprintf("the page it removes, %s, has changed", x.Page))
		default:
			reasons = append(reasons, fmt.Sprintf("the page it removes, %s, isn't there", x.Page))
		}
	}
	if len(s.BlockedBy) > 0 {
		reasons = append(reasons, fmt.Sprintf("it's after %s, still open", strings.Join(s.BlockedBy, ", ")))
	}
	if n := len(s.Unanchored); n > 0 {
		if n > 1 {
			reasons = append(reasons, fmt.Sprintf("its slots %s have no anchor", strings.Join(s.Unanchored, ", ")))
		} else {
			reasons = append(reasons, fmt.Sprintf("its slot %s has no anchor", s.Unanchored[0]))
		}
	}
	if n := len(s.NotAfter); n > 0 {
		them := "it"
		if n > 1 {
			them = "them"
		}
		reasons = append(reasons, fmt.Sprintf("its anchors are in %s's slot text, but it isn't after %s", strings.Join(s.NotAfter, ", "), them))
	}
	return reasons
}

// edit replaces text's span from..to with put.
type edit struct {
	from, to int
	put      string
}

// writeEdits makes the edits fn gives for each anchor in its place: a page,
// written to out.Written, or another request's slot text, whose request
// goes in out.Requests.
func writeEdits(b Books, anchors []placed, fn func(placed) []edit, out *Result) {
	type key struct{ page, req, slot string }
	var order []key
	byPlace := map[key][]edit{}
	texts := map[key]string{}
	for _, a := range anchors {
		k := key{a.place.Page, a.place.Req, a.place.Slot}
		if _, ok := byPlace[k]; !ok {
			order = append(order, k)
			texts[k] = a.text
		}
		byPlace[k] = append(byPlace[k], fn(a)...)
	}
	for _, k := range order {
		text := splice(texts[k], byPlace[k])
		if k.req == "" {
			out.Written[k.page] = text
			continue
		}
		r := out.Requests[k.req]
		if r == nil {
			copied := *b.Requests[k.req]
			copied.Slots = slices.Clone(copied.Slots)
			r = &copied
			out.Requests[k.req] = r
		}
		for i, s := range r.Slots {
			if s.ID != k.slot {
				continue
			}
			// A value with no final newline keeps none.
			if !strings.HasSuffix(*s.Text, "\n") {
				text = strings.TrimRight(text, "\n")
			}
			r.Slots[i].Text = &text
		}
	}
}

// stripEdits returns the edits that strip anchor a from text: a change or
// delete loses its markup and keeps what it encloses, and an insert goes.
// A block anchor's markup goes with its lines, and so does an inline
// insert's, which leaves its paragraph whole.
func stripEdits(text string, a placed) []edit {
	from := lineStart(text, a.Start)
	lead := text[from:a.Start]
	// Inside another request's anchor in a block quote, the quote's markers
	// count in that anchor's hash: strip only the markup, as the hash does.
	if len(a.Within) > 0 && strings.Contains(lead, ">") {
		if a.Inner == nil {
			start := a.Start
			if reQuoteLead.MatchString(lead) {
				start = from + len(trimJSSpaceEnd(lead))
			}
			return []edit{{start, a.End, ""}}
		}
		return []edit{{a.Start, a.Inner.Start, ""}, {a.Inner.End, a.End, ""}}
	}
	if a.Inner == nil {
		return []edit{blockEdit(text, a.Start, a.End, "", a.Form != Inline)}
	}
	if a.Form == Inline {
		return []edit{{a.Start, a.Inner.Start, ""}, {a.Inner.End, a.End, ""}}
	}
	// A container's opening is its first line, and its closing fence its
	// last.
	open := lineEndNL(text, a.Start)
	closeLine := lineStart(text, a.End)
	closeAt := closeLine + len(reQuoteLeadPrefix.FindString(lineText(text, closeLine)))
	first := edit{a.Start, a.Inner.Start, ""}
	if open < a.Inner.Start && alone(text, a.Start, open, false) {
		first = blockEdit(text, a.Start, open, "", true)
	}
	last := edit{a.Inner.End, a.End, ""}
	if closeAt > a.Inner.End && reColons.MatchString(text[closeAt:a.End]) {
		last = blockEdit(text, closeAt, a.End, "", true)
	}
	return []edit{first, last}
}

var (
	reQuoteLead       = regexp.MustCompile(`^[ \t>]*$`)
	reQuoteLeadPrefix = regexp.MustCompile(`^[ \t>]*`)
	reColons          = regexp.MustCompile(`^:+$`)
	reIndentLead      = regexp.MustCompile(`^[ \t]*`)
	reEndBlank        = regexp.MustCompile(`^[ \t]*\r?$`)
	reItemLead        = regexp.MustCompile(`^([-*+]|\d{1,9}[.)])[ \t]+$`)
	reListItem        = regexp.MustCompile(`^([-*+]|\d{1,9}[.)])([ \t]|$)`)
	reInterrupts      = regexp.MustCompile(`^([-*+]|1[.)])[ \t]+\S`)
)

// putEdits returns the edit that puts slot's text in place of anchor a in
// text: a change's or an insert's text replaces the anchor, and a delete
// goes with what it encloses. Text put on several lines keeps the
// indentation and block quote markers of the anchor's line.
func putEdits(text string, a placed, slot Slot) []edit {
	if a.Kind == Delete {
		return []edit{blockEdit(text, a.Start, a.End, "", true)}
	}
	put := ""
	if slot.Text != nil {
		put = strings.TrimRight(*slot.Text, "\n")
	}
	if a.Form == Inline {
		lead := reQuoteLeadPrefix.FindString(text[lineStart(text, a.Start):a.Start])
		return []edit{{a.Start, a.End, indentLines(put, lead, eolOf(text))}}
	}
	return []edit{blockEdit(text, a.Start, a.End, put, true)}
}

// blockEdit returns the edit that puts blocks, put, in place of the span
// start..end of text, or cuts the span when put is empty. When the span is
// alone on its lines, the lines go with it, and, unless apart is false, a
// blank line goes in wherever the lines on either side would otherwise run
// together into one paragraph.
func blockEdit(text string, start, end int, put string, apart bool) edit {
	from := lineStart(text, start)
	to := lineEndNL(text, end)
	lead := text[from:start]
	pad := strings.Map(func(r rune) rune {
		if r == '>' || isJSSpace(r) {
			return r
		}
		return ' '
	}, lead)
	eol := eolOf(text)
	if !alone(text, start, end, put == "") {
		return edit{start, end, indentLines(put, pad, eol)}
	}
	// A blank line keeps the markers of pad, up to its last >.
	blank := eol
	if i := strings.LastIndexByte(pad, '>'); i >= 0 {
		blank = pad[:i+1] + eol
	}
	var above, below *string
	if from > bomLen(text) {
		l := lineText(text, lineStart(text, from-1))
		above = &l
	}
	if to < len(text) {
		l := lineText(text, to+1)
		below = &l
	}
	next := to
	if to < len(text) {
		next = to + 1
	}
	listed := itemAbove(text, from)
	if put == "" {
		gap := ""
		if apart && above != nil && below != nil && runTogether(*above, *below, listed) {
			gap = blank
		}
		return edit{from, next, gap}
	}
	lines := strings.Split(put, "\n")
	withPut := text[:from] + put + "\n"
	var b strings.Builder
	if above != nil && runTogether(*above, lines[0], listed) {
		b.WriteString(blank)
	}
	b.WriteString(lead + indentLines(put, pad, eol))
	if next > to {
		b.WriteString(eol)
	}
	if below != nil && runTogether(lines[len(lines)-1], *below, itemAbove(withPut, len(withPut))) {
		b.WriteString(blank)
	}
	return edit{from, next, b.String()}
}

// alone says whether nothing but indentation and block quote markers shares
// the lines of text's span start..end; with item, a list item's marker may
// too, when what the span cuts is all the item holds: no line below is
// indented into the item, to its column.
func alone(text string, start, end int, item bool) bool {
	lead := text[lineStart(text, start):start]
	if !reEndBlank.MatchString(text[end:lineEndNL(text, end)]) {
		return false
	}
	if reQuoteLead.MatchString(lead) {
		return true
	}
	if !item || !reItemLead.MatchString(strings.TrimLeft(lead, " \t>")) {
		return false
	}
	for s := lineEndNL(text, end) + 1; s < len(text); s = lineEndNL(text, s) + 1 {
		l := lineText(text, s)
		if strings.TrimLeft(l, " \t>") == "" {
			continue
		}
		indent := reIndentLead.FindString(l)
		if strings.Contains(lead, ">") {
			indent = reQuoteLeadPrefix.FindString(l)
		}
		return column(indent) < column(lead)
	}
	return true
}

// column returns the column that s, from the start of a line, ends at,
// with tabs expanded to stops of 4, as CommonMark takes them.
func column(s string) int {
	c := 0
	for _, r := range s {
		if r == '\t' {
			c += 4 - c%4
		} else {
			c++
		}
	}
	return c
}

// itemAbove says whether the paragraph that ends just before offset at in
// text is in a list item: one of its lines starts one.
func itemAbove(text string, at int) bool {
	for s := at; s > bomLen(text); {
		s = lineStart(text, s-1)
		l := strings.TrimLeft(lineText(text, s), " \t>")
		if l == "" {
			return false
		}
		if reListItem.MatchString(l) {
			return true
		}
	}
	return false
}

// runTogether says whether line below, put right after line above, would
// join it in one paragraph: both hold text, and below doesn't start a list
// item, which a blank line between would make loose. A list item
// interrupts a paragraph only when it isn't empty and, if it's ordered,
// starts at 1; any item follows a paragraph in another (listed).
func runTogether(above, below string, listed bool) bool {
	x, y := strings.TrimLeft(above, " \t>"), strings.TrimLeft(below, " \t>")
	if x == "" || y == "" {
		return false
	}
	if listed && reListItem.MatchString(y) {
		return false
	}
	return !reInterrupts.MatchString(y)
}

// lineEndNL returns the offset of the newline that ends at's line, or
// text's length on its last line.
func lineEndNL(text string, at int) int {
	if i := strings.IndexByte(text[at:], '\n'); i >= 0 {
		return at + i
	}
	return len(text)
}

// lineText returns the line that starts at from, without its line ending.
func lineText(text string, from int) string {
	return strings.TrimSuffix(text[from:lineEndNL(text, from)], "\r")
}

// eolOf returns text's line ending, which the text put in it takes.
func eolOf(text string) string {
	if strings.Contains(text, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// indentLines puts prefix before each of text's lines but the first,
// trimmed on a blank line, and ends each line with eol.
func indentLines(text, prefix, eol string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		switch {
		case i == 0:
		case l != "":
			lines[i] = prefix + l
		default:
			lines[i] = trimJSSpaceEnd(prefix)
		}
	}
	return strings.Join(lines, eol)
}

// splice makes edits to text. Cuts (edits that put no text but a blank
// line) may overlap, as when an anchor is nested in another of its request,
// and an overlapping cut's blank line is dropped; edits that put text may
// not, and the later one of those is dropped.
func splice(text string, edits []edit) string {
	sorted := slices.Clone(edits)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].from != sorted[j].from {
			return sorted[i].from < sorted[j].from
		}
		return sorted[i].to < sorted[j].to
	})
	var b strings.Builder
	at := 0
	for _, e := range sorted {
		put := e.put
		if e.from < at {
			put = ""
		}
		if e.from > at {
			b.WriteString(text[at:e.from])
		}
		b.WriteString(put)
		at = max(at, e.to)
	}
	return b.String() + text[at:]
}
