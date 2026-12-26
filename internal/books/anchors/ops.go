package anchors

// ops.go: ApplyOps, which edits a request as request_edit's ops say
// (books-lifecycle.md, "Editing a request"): Jam writes the request's marks
// (books-requests.md, "Marks"), never the writer. It works on Books in
// memory and returns what changes, for the caller to store.

import (
	"encoding/base64"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"
)

// MaxFileSize is the largest file add-file takes.
const MaxFileSize = 10 << 20

// Op is one of request_edit's ops: Op names it, and the other fields are
// its arguments, as books-lifecycle.md's ops table has them.
type Op struct {
	Op   string `json:"op"`
	Page string `json:"page,omitempty"`
	// Path is add-page's, remove-page's and add-file's page or file.
	Path string `json:"path,omitempty"`
	// Field is the front-matter field front sets or deletes.
	Field string `json:"field,omitempty"`
	// Find is the text change, insert, delete and drop take; Before puts
	// an insert before it rather than after.
	Find   string `json:"find,omitempty"`
	Before bool   `json:"before,omitempty"`
	// In has change, insert and delete find their text in the text that
	// request adds (its mf-ins marks and its new pages), and write their
	// marks there.
	In   string  `json:"in,omitempty"`
	Text *string `json:"text,omitempty"`
	// Data is add-file's bytes, in base64.
	Data      string    `json:"data,omitempty"`
	Title     *string   `json:"title,omitempty"`
	Changelog *string   `json:"changelog,omitempty"`
	After     *[]string `json:"after,omitempty"`
}

// Edited is what ApplyOps changes: the pages whose text changes (a mark
// written or dropped), by path; the request edited; and the other requests
// whose new pages change (a mark of this one written in the text they
// add), by id.
type Edited struct {
	Pages    map[string]string
	Request  *MarkRequest
	Requests map[string]*MarkRequest
}

// working is the books as the ops so far have left them.
type working struct {
	b        Books
	id       string
	pages    map[string]string
	requests map[string]*MarkRequest
}

func (w *working) request() *MarkRequest { return w.requests[w.id] }

// mutable returns request id for editing, copied the first time.
func (w *working) mutable(id string) *MarkRequest {
	r := w.requests[id]
	if r == w.b.Requests[id] {
		c := *r
		c.After = slices.Clone(r.After)
		c.Removes = slices.Clone(r.Removes)
		c.Front = slices.Clone(r.Front)
		c.Files = make(map[string]string, len(r.Files))
		for p, f := range r.Files {
			c.Files[p] = f
		}
		w.requests[id] = &c
		r = &c
	}
	return r
}

// books returns the books as they are now.
func (w *working) books() Books {
	return Books{Pages: w.pages, Files: w.b.Files, Requests: w.requests, Broken: w.b.Broken}
}

// textOf returns the text at where: a page, or a request's new page.
func (w *working) textOf(where Place) string {
	if where.Req == "" {
		return w.pages[where.Page]
	}
	return w.requests[where.Req].Files[where.Page]
}

// setText sets the text at where.
func (w *working) setText(where Place, text string) {
	if where.Req == "" {
		w.pages[where.Page] = text
		return
	}
	w.mutable(where.Req).Files[where.Page] = text
}

// ApplyOps applies ops to request id in b, in order: all of them, or none.
// It refuses an op the request, the books or the format don't allow, naming
// the op and the reason, and an edit that would add a format error.
//
// change, insert and delete find their text in the page as it is stored,
// marks and all, or with in, in the text that request adds; it must occur
// there once. A change or delete within a line of text writes inline marks;
// any other writes container marks around the top-level blocks it touches.
// An insert whose text ends with a line break is blocks, which go after the
// top-level block that holds the end of find (before the one that holds its
// start, with before); any other insert goes in at that point, in the line.
// In the text one of the request's own mf-ins holds, and on one of its new
// pages, they edit the text as it is.
func ApplyOps(b Books, id string, ops []Op) (Edited, error) {
	if b.Requests[id] == nil {
		return Edited{}, refusal("request_edit", id, missingMarks(b, id))
	}
	w := &working{b: b, id: id, pages: make(map[string]string, len(b.Pages)), requests: make(map[string]*MarkRequest, len(b.Requests))}
	for p, text := range b.Pages {
		w.pages[p] = text
	}
	for r, req := range b.Requests {
		w.requests[r] = req
	}
	for i, op := range ops {
		if why := w.apply(op); why != "" {
			return Edited{}, refusal("request_edit", id, fmt.Sprintf("op %d (%s): %s", i+1, op.Op, why))
		}
	}
	r := w.request()
	if _, err := WriteMarkRequest(r); err != nil {
		return Edited{}, err
	}
	// The format errors the ops made: those in the texts they changed and
	// the pages the request's front entries name, which are all an edit
	// can make.
	before := Books{Pages: map[string]string{}, Requests: b.Requests, Broken: b.Broken}
	now := Books{Pages: map[string]string{}, Requests: w.requests, Broken: b.Broken}
	for p, text := range w.pages {
		if b.Pages[p] != text {
			before.Pages[p], now.Pages[p] = b.Pages[p], text
		}
	}
	for _, f := range r.Front {
		if text, ok := b.Pages[f.Page]; ok {
			before.Pages[f.Page], now.Pages[f.Page] = text, w.pages[f.Page]
		}
	}
	had := markErrorMessages(before)
	var added []string
	for _, m := range markErrorMessages(now) {
		if !slices.Contains(had, m) {
			added = append(added, m)
		}
	}
	if len(added) > 0 {
		return Edited{}, refusal("request_edit", id, "it makes format errors: "+strings.Join(added, ", "))
	}
	out := Edited{Pages: map[string]string{}, Request: r, Requests: map[string]*MarkRequest{}}
	for p, text := range w.pages {
		if b.Pages[p] != text {
			out.Pages[p] = text
		}
	}
	for q, req := range w.requests {
		if q != id && req != b.Requests[q] {
			out.Requests[q] = req
		}
	}
	return out, nil
}

// markErrorMessages returns the format errors in b, each with its place.
func markErrorMessages(b Books) []string {
	var out []string
	for _, p := range analyzeMarks(b).problems {
		if p.Level != "error" {
			continue
		}
		where := ""
		if p.Place != nil {
			where = p.Place.Page
			if p.Place.Req != "" {
				where = p.Place.Req + "'s new page " + p.Place.Page
			}
		}
		out = append(out, strings.TrimSpace(where+" "+p.Message))
	}
	return out
}

// apply applies one op, or says why it can't.
func (w *working) apply(op Op) string {
	switch op.Op {
	case "change", "insert", "delete":
		return w.edit(op)
	case "drop":
		return w.drop(op)
	case "add-page":
		return w.addPage(op)
	case "remove-page":
		return w.removePage(op)
	case "add-file":
		return w.addFile(op)
	case "fields":
		return w.fields(op)
	case "page":
		return w.page(op)
	case "front":
		return w.front(op)
	}
	return fmt.Sprintf("there's no op %q", op.Op)
}

// edit is change, insert and delete.
func (w *working) edit(op Op) string {
	if op.Find == "" {
		return "it needs find"
	}
	if op.Op != "delete" && op.Text == nil {
		return "it needs text"
	}
	if op.Op == "delete" && op.Text != nil {
		return "a delete takes no text"
	}
	if op.Op == "insert" && *op.Text == "" {
		return "an insert needs text"
	}
	r := w.request()
	var places []Place
	switch {
	case op.In != "":
		if op.In == w.id {
			return fmt.Sprintf("in names %s itself: edit its text without in", w.id)
		}
		if !slices.Contains(r.After, op.In) {
			return fmt.Sprintf("%s isn't in %s's after: add it with {op: fields, after} first", op.In, w.id)
		}
		x := w.requests[op.In]
		if x == nil {
			return fmt.Sprintf("there's no open request %s", op.In)
		}
		if op.Page != "" {
			if _, ok := x.Files[op.Page]; ok {
				places = []Place{{Page: op.Page, Req: op.In}}
			} else if _, ok := w.pages[op.Page]; ok {
				places = []Place{{Page: op.Page}}
			} else {
				return fmt.Sprintf("there's no page %s", op.Page)
			}
			break
		}
		for _, p := range sortedKeys(w.pages) {
			if strings.Contains(w.pages[p], op.In) {
				places = append(places, Place{Page: p})
			}
		}
		for _, p := range sortedKeys(x.Files) {
			if strings.HasSuffix(p, ".md") {
				places = append(places, Place{Page: p, Req: op.In})
			}
		}
	case op.Page == "":
		return "it needs a page"
	default:
		if why := w.pageFor(op.Page); why != "" {
			return why
		}
		if text, ok := r.Files[op.Page]; ok {
			return w.editNew(op, text)
		}
		places = []Place{{Page: op.Page}}
	}

	// Where find is: once in the page, or with in, once in the text that
	// request adds.
	type found struct {
		where      Place
		start, end int
	}
	var all []found
	for _, where := range places {
		text := w.textOf(where)
		marks, _ := FindMarks(text)
		for _, at := range occurrences(text, op.Find) {
			end := at + len(op.Find)
			if op.In != "" && where.Req != op.In && !slices.ContainsFunc(marks, func(m Mark) bool {
				return m.Req == op.In && m.Kind == Ins && m.Inner != nil && m.Inner.Start <= at && end <= m.Inner.End
			}) {
				continue
			}
			all = append(all, found{where, at, end})
		}
	}
	switch {
	case len(all) == 0 && op.In != "":
		return fmt.Sprintf("find isn't in the text %s adds", op.In)
	case len(all) == 0:
		return "find isn't in the text"
	case len(all) > 1:
		return fmt.Sprintf("find is in the text %d times: give more of it", len(all))
	}
	f := all[0]
	return w.mark(f.where, f.start, f.end, op)
}

// occurrences returns where find is in text, overlaps and all.
func occurrences(text, find string) []int {
	var out []int
	for i := 0; i <= len(text)-len(find); {
		j := strings.Index(text[i:], find)
		if j < 0 {
			break
		}
		out = append(out, i+j)
		i += j + 1
	}
	return out
}

// findOnce returns where find is in text, or says why not: it must occur
// there once.
func findOnce(text, find string) (int, string) {
	at := occurrences(text, find)
	switch {
	case len(at) == 0:
		return 0, "find isn't in the text"
	case len(at) > 1:
		return 0, fmt.Sprintf("find is in the text %d times: give more of it", len(at))
	}
	return at[0], ""
}

// pageFor says why op may not edit page, or "".
func (w *working) pageFor(page string) string {
	r := w.request()
	if _, ok := r.Files[page]; ok {
		return ""
	}
	if _, ok := w.pages[page]; !ok {
		return fmt.Sprintf("there's no page %s", page)
	}
	for _, rm := range r.Removes {
		if rm.Page == page {
			return fmt.Sprintf("%s removes %s", w.id, page)
		}
	}
	return ""
}

// whose names mark m for a refusal.
func (w *working) whose(m Mark) string {
	if m.Req == w.id {
		return fmt.Sprintf("%s's own %s", w.id, m.Kind.name())
	}
	return fmt.Sprintf("%s's %s", m.Req, m.Kind.name())
}

func (k MarkKind) name() string { return "mf-" + string(k) }

// spanMarks returns the indexes of the marks that hold the span start..end
// of text (a point, when they're equal), outermost first, or says why the
// span may not be marked: it is across part of a mark, around one, or in
// a mark's markup.
func (w *working) spanMarks(marks []Mark, start, end int) ([]int, string) {
	var holding []int
	for i, m := range marks {
		inStart := m.Start < start && start < m.End
		inEnd := m.Start < end && end < m.End
		switch {
		case inStart && (inEnd || start == end):
			if m.Inner == nil || start < m.Inner.Start || end > m.Inner.End {
				return nil, "it's in the markup of " + w.whose(m)
			}
			holding = append(holding, i)
		case inStart || inEnd:
			return nil, "it's across part of " + w.whose(m)
		case start < end && start <= m.Start && m.End <= end:
			if m.Req == w.id {
				return nil, "it's around " + w.whose(m) + ": drop it first, with {op: drop, page, find}, or edit the whole page with {op: page}"
			}
			return nil, fmt.Sprintf("it's around %s: add %s to %s's after, and edit its text with in: %s", w.whose(m), m.Req, w.id, m.Req)
		}
	}
	sort.SliceStable(holding, func(i, j int) bool { return marks[holding[i]].Start < marks[holding[j]].Start })
	return holding, ""
}

// mark writes op's marks on the span start..end of the text at where.
func (w *working) mark(where Place, start, end int, op Op) string {
	text := w.textOf(where)
	marks, problems := FindMarks(text)
	if op.Op == "insert" {
		if op.Before {
			end = start
		} else {
			start = end
		}
	}
	holding, why := w.spanMarks(marks, start, end)
	if why != "" {
		return why
	}
	// region is the mark whose text the marks go in: the innermost that
	// holds the span, or -1 for the page's (or new page's) own text.
	region := -1
	for k, i := range holding {
		m := marks[i]
		innermost := k == len(holding)-1
		switch {
		case m.Req == w.id && m.Kind == Ins && innermost:
			return w.editOwn(where, text, marks, i, start, end, op)
		case m.Req == w.id && m.Kind == Del:
			return "it's in text " + w.id + " removes: drop that mark first, with {op: drop, page, find}"
		case m.Req == w.id:
			return "it's in " + w.whose(m)
		case m.Kind == Del:
			return fmt.Sprintf("it's in text %s removes", m.Req)
		case innermost && m.Req == op.In:
			region = i
		case innermost:
			return fmt.Sprintf("it's in text %s adds: add %s to %s's after, and edit it with in: %s", m.Req, m.Req, w.id, m.Req)
		}
	}
	if op.In != "" && region < 0 && where.Req != op.In {
		return fmt.Sprintf("find isn't in the text %s adds", op.In)
	}

	tree := parseText(text)
	if top := tree.root.children; len(top) > 0 && top[0].kind == kindYAML && start < top[0].end {
		return "it's in the front matter: change a field with {op: front, page, field, text}"
	}
	if why := codeOrTable(tree, start, end); why != "" {
		return why
	}
	added := ""
	if op.Text != nil {
		added = *op.Text
	}
	blocks := op.Op == "insert" && strings.HasSuffix(added, "\n") || op.Op == "change" && reBlankRun.MatchString(added)
	tb := textBlock(tree, start, end)
	if tb != nil && op.Op == "delete" {
		// A delete of all of a line of text is a delete of its block.
		kids := tree.inlines[tb]
		blocks = blocks || start <= kids[0].start && kids[len(kids)-1].end <= end
	}
	var put string
	var why2 string
	if tb != nil && !blocks {
		put, why2 = w.markInline(text, tree, tb, marks, start, end, op.Op, added)
	} else {
		if region >= 0 && marks[region].Form == Inline {
			return fmt.Sprintf("the text %s adds there is in a line: write text with no blank line in it", marks[region].Req)
		}
		put, why2 = w.markBlocks(text, tree, marks, region, start, end, op, added, region < 0 && where.Req == "")
	}
	if why2 != "" {
		return why2
	}
	if why := w.readsBack(text, put, marks, problems); why != "" {
		if op.Op == "insert" {
			return "it's inside markup, such as a link, emphasis, an escape, an entity or HTML: put it before or after that"
		}
		return why
	}
	w.setText(where, put)
	if region >= 0 && !slices.Contains(w.request().After, marks[region].Req) {
		m := w.mutable(w.id)
		m.After = append(m.After, marks[region].Req)
	}
	return ""
}

// codeOrTable says why a span from start to end may not be marked because
// it's in a table or code, or "".
func codeOrTable(tree *textTree, start, end int) string {
	strictly := func(s, e, x int) bool { return s < x && x < e }
	ends := []int{start, end}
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
	switch {
	case inTable:
		return "it's in a table"
	case inCode:
		return "it's in code"
	}
	return ""
}

// readsBack says why text put, the text with the op's marks written, isn't
// as it should be, or "": it has no format error text hadn't, and the same
// as-is text.
func (w *working) readsBack(text, put string, marks []Mark, problems []Problem) string {
	after, afterProblems := FindMarks(put)
	if len(afterProblems) > len(problems) || len(after) <= len(marks) && put != text {
		return "the format can't hold a mark around that text: select more or less of it"
	}
	for _, m := range after {
		if m.Req != w.id {
			continue
		}
		for _, i := range m.Within {
			if after[i].Req == w.id {
				return "it makes format errors: a mark of " + w.id + " in text its own request adds or removes"
			}
		}
	}
	if CollapseBlank(StripMarks(put)) != CollapseBlank(StripMarks(text)) {
		return "the format can't hold a mark around that text: select more or less of it"
	}
	return ""
}

// markInline writes inline marks on the span start..end of line of text
// tb: an mf-del of the span, widened so that it cuts no emphasis, link or
// other inline markup, an mf-ins of the text in its place, or both.
func (w *working) markInline(text string, tree *textTree, tb *node, marks []Mark, start, end int, kind, added string) (string, string) {
	span := Span{start, end}
	if kind != "insert" {
		span = widen(tree.inlines[tb], start, end)
		if _, why := w.spanMarks(marks, span.Start, span.End); why != "" {
			return "", why
		}
	} else if insideMarkup(tree.inlines[tb], start) {
		return "", "it's inside markup, such as a link, emphasis, an escape, an entity or HTML: put it before or after that"
	}
	attrs := "{req=" + quote(w.id) + "}"
	lead := text[lineStart(text, span.Start):span.Start]
	newText := text[span.Start:start] + indentLines(added, reQuoteLeadPrefix.FindString(lead), eolOf(text)) + text[end:span.End]
	var b strings.Builder
	if kind != "insert" {
		b.WriteString(":mf-del[" + text[span.Start:span.End] + "]" + attrs)
	}
	if kind != "delete" && newText != "" {
		l, ok := label(newText)
		if !ok {
			return "", "the text can't go in a line: a bracket in code in it has no partner"
		}
		b.WriteString(":mf-ins[" + l + "]" + attrs)
	}
	return text[:span.Start] + b.String() + text[span.End:], ""
}

// insideMarkup says whether point at is in the markup of an inline node
// (a link's destination, an escape, an entity, HTML), not in text it holds.
func insideMarkup(nodes []*inline, at int) bool {
	inside := false
	walkInlines(nodes, func(n *inline) {
		if n.kind == "text" || !(n.start < at && at < n.end) {
			return
		}
		if !slices.ContainsFunc(n.children, func(c *inline) bool { return c.start <= at && at <= c.end }) {
			inside = true
		}
	})
	return inside
}

// markBlocks writes container marks on the top-level blocks (of the text,
// or of marks[region]'s) that the span start..end touches: an mf-del of
// them and an mf-ins of them with the span's text changed, for a change;
// an mf-del of them for a delete; and for an insert, an mf-ins of the text
// after the block that holds end (before the one that holds start, with
// before). The marks take the blocks' lines and no others, so the as-is
// text keeps its blank lines; with asIs (the page's own text), an insert
// between two blocks with no blank line between them changes the block
// before it (or after it) instead, as an mf-ins there would leave one. The
// fences of the marks around them grow where they must.
func (w *working) markBlocks(text string, tree *textTree, marks []Mark, region, start, end int, op Op, added string, asIs bool) (string, string) {
	root, limit := regionOf(text, tree.root, marks, region)
	if root == nil {
		return "", "the format can't hold a mark there"
	}
	var top []*node
	for _, n := range root.children {
		if n.kind != kindYAML && !n.isLabel {
			top = append(top, n)
		}
	}
	nl := eolOf(text)
	var ed edit
	var touched []*node
	var body string
	if op.Op == "insert" {
		body = trimJSSpaceEnd(added)
		at := start
		for _, n := range top {
			if op.Before && n.start <= start && start <= n.end {
				at = lineStart(text, n.start)
				break
			}
			if !op.Before && n.start <= end && end <= n.end {
				at = min(len(text), lineEndNL(text, n.end))
				break
			}
		}
		ed = leafEdit(text, top, at, limit, w.container("mf-ins", body, nl))
		if !asIs || !tight(text, ed.from) {
			goto placed
		}
		// No blank line there: the block before takes the text after it,
		// or the block after takes it before it.
		var prev, next *node
		for _, n := range top {
			if n.end <= ed.from {
				prev = n
			} else if next == nil {
				next = n
			}
		}
		switch {
		case prev != nil:
			touched = []*node{prev}
			start, end = prev.end, prev.end
			added = nl + nl + body
		case next != nil:
			touched = []*node{next}
			start, end = lineStart(text, next.start), lineStart(text, next.start)
			added = body + nl + nl
		default:
			goto placed
		}
		op.Op = "change"
	} else {
		for _, n := range top {
			if n.start < end && n.end > start {
				touched = append(touched, n)
			}
		}
		if len(touched) == 0 {
			return "", "find holds no block, only blank lines"
		}
	}
	{
		span := Span{lineStart(text, touched[0].start), touched[len(touched)-1].end}
		if lead := text[span.Start:touched[0].start]; strings.TrimLeft(lead, " \t") != "" || markPad(lead) != "" {
			return "", "it's in a list or a quote that a mark holds: edit the whole page with {op: page}"
		}
		if _, why := w.spanMarks(marks, span.Start, span.End); why != "" {
			return "", why
		}
		old := text[span.Start:span.End]
		parts := []string{w.container("mf-del", old, nl)}
		if op.Op == "change" {
			body = trimJSSpaceEnd(text[span.Start:start] + added + text[end:span.End])
			if body != "" {
				parts = append(parts, w.container("mf-ins", body, nl))
			}
		}
		ed = edit{span.Start, span.End, strings.Join(parts, nl+nl)}
	}
placed:
	fences, why := growFences(text, tree.root, marks, region, longestFence(ed.put))
	if why != "" {
		return "", why
	}
	return splice(text, append(fences, ed)), ""
}

// tight says whether offset at, a line's start, has no blank line before
// or after it, at the start or end of the text, so that blocks put there
// would add one to the as-is text.
func tight(text string, at int) bool {
	before, after := text[:at], text[at:]
	return before != text[:bomLen(text)] && !reBlankEnd.MatchString(before) && after != "" && !reBlankStart.MatchString(after)
}

// container returns a container mark of the request named name holding
// body, with a blank line before and after it, its fence longer than any
// in body.
func (w *working) container(name, body, nl string) string {
	fence := fenceOf(longestFence(body) + 1)
	return fence + name + "{req=" + quote(w.id) + "}" + nl + nl + body + nl + nl + fence
}

// regionOf returns the block whose children are the top-level blocks of
// marks[region]'s text (the page's root for -1), and where that text ends:
// at its closing fence's line, or the end of the page.
func regionOf(text string, root *node, marks []Mark, region int) (*node, int) {
	if region < 0 {
		return root, len(text)
	}
	m := marks[region]
	var found *node
	walkNodes(root, func(n *node) {
		if found == nil && n.kind == kindContainerDirective && n.start == m.Start {
			found = n
		}
	})
	if found == nil {
		return nil, 0
	}
	return found, lineStart(text, m.End)
}

// leafEdit returns the edit that puts blocks, markup, on lines of their own
// between the top-level blocks top around offset at, before limit, adding
// the blank lines that set them off and keeping those already there.
func leafEdit(text string, top []*node, at, limit int, markup string) edit {
	p := limit
	for _, n := range top {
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
	return edit{p, p, gapBefore + markup + tail}
}

// growFences returns the edits that lengthen the fences of the container
// marks that hold marks[region] (and its own), from the inside out, so that
// each is longer than one of need colons in it; none for region -1. It
// refuses when a container directive that isn't a mark holds them and its
// fence would have to grow, since that changes the as-is text.
func growFences(text string, root *node, marks []Mark, region, need int) ([]edit, string) {
	if region < 0 {
		return nil, ""
	}
	chain := append(slices.Clone(marks[region].Within), region)
	var edits []edit
	grown := map[int]bool{}
	for k := len(chain) - 1; k >= 0; k-- {
		m := marks[chain[k]]
		if m.Form != Container {
			continue
		}
		cur := colonsAt(text, m.Start)
		if cur > need {
			need = cur
			continue
		}
		want := strings.Repeat(":", need+1)
		edits = append(edits, edit{m.Start, m.Start + cur, want})
		if closeAt, ok := closingFence(text, m.End); ok {
			edits = append(edits, edit{closeAt, closeAt + colonsAt(text, closeAt), want})
		}
		grown[m.Start] = true
		need++
	}
	var why string
	walkNodes(root, func(n *node) {
		if why != "" || n.kind != kindContainerDirective || slices.ContainsFunc(marks, func(m Mark) bool { return m.Start == n.start }) {
			return
		}
		if n.start < marks[region].Start && marks[region].End <= n.end && colonsAt(text, n.start) <= need {
			why = "it's in a container directive whose fence is too short to hold the mark: edit the whole page with {op: page}"
		}
	})
	return edits, why
}

// closingFence returns where the colons of the closing fence of a
// container that ends at end start.
func closingFence(text string, end int) (int, bool) {
	line := lineStart(text, end)
	at := line + len(reQuoteLeadPrefix.FindString(lineText(text, line)))
	if at > end || colonsAt(text, at) < 3 {
		return 0, false
	}
	return at, true
}

// editOwn makes op's edit in the text the request's own mf-ins,
// marks[i], holds, as it is; an mf-ins left holding nothing goes.
func (w *working) editOwn(where Place, text string, marks []Mark, i, start, end int, op Op) string {
	m := marks[i]
	put := ""
	if op.Text != nil {
		put = *op.Text
		if m.Form == Inline {
			l, ok := label(put)
			if !ok {
				return "the text can't go in a line: a bracket in code in it has no partner"
			}
			put = l
		}
	}
	if op.Op == "delete" {
		put = ""
	}
	out := text[:start] + put + text[end:]
	// The mark, now: it starts where it did.
	after, _ := FindMarks(out)
	k := slices.IndexFunc(after, func(x Mark) bool { return x.Start == m.Start && x.Req == w.id && x.Kind == Ins })
	if k >= 0 && (after[k].Inner == nil || trimJSSpace(out[after[k].Inner.Start:after[k].Inner.End]) == "") {
		out = splice(out, []edit{dropEdit(out, after, k)})
	}
	w.setText(where, out)
	return ""
}

// editNew makes op's edit to one of the request's new pages, whose text is
// text, as it is.
func (w *working) editNew(op Op, text string) string {
	start, why := findOnce(text, op.Find)
	if why != "" {
		return why
	}
	end := start + len(op.Find)
	if op.Op != "insert" {
		if why := w.holdsOthers(text, start, end); why != "" {
			return why
		}
	}
	switch op.Op {
	case "change":
		text = text[:start] + *op.Text + text[end:]
	case "insert":
		at := end
		if op.Before {
			at = start
		}
		if strings.HasSuffix(*op.Text, "\n") {
			root := parse(text)
			for _, n := range root.children {
				if n.kind == kindYAML {
					continue
				}
				if op.Before && n.start <= start && start <= n.end {
					at = lineStart(text, n.start)
					break
				}
				if !op.Before && n.start <= end && end <= n.end {
					at = min(len(text), lineEndNL(text, n.end))
					break
				}
			}
			if why := w.insideOthers(text, at); why != "" {
				return why
			}
			text = splice(text, []edit{leafEdit(text, root.children, at, len(text), strings.TrimRight(*op.Text, "\n"))})
		} else {
			if why := w.insideOthers(text, at); why != "" {
				return why
			}
			text = text[:at] + *op.Text + text[at:]
		}
	case "delete":
		var touched []*node
		for _, n := range parse(text).children {
			if n.kind != kindYAML && n.start < end && n.end > start {
				touched = append(touched, n)
			}
		}
		if len(touched) == 0 {
			return "find holds no block, only blank lines"
		}
		if why := w.holdsOthers(text, touched[0].start, touched[len(touched)-1].end); why != "" {
			return why
		}
		text = splice(text, []edit{blockEdit(text, lineStart(text, touched[0].start), touched[len(touched)-1].end, "", true)})
	}
	w.mutable(w.id).Files[op.Page] = text
	return ""
}

// drop is the drop op: it drops the request's mark that find is in, the
// innermost: an mf-del's text stays as-is, and an mf-ins goes with its
// text. page is a page, or another request's new page that holds the
// request's marks, the first in id order whose mark holds find; the
// request's own new pages hold none of its marks. It
// refuses an mf-ins that holds another request's mark, which would go with
// it; an mf-del keeps what it holds.
func (w *working) drop(op Op) string {
	if op.Page == "" || op.Find == "" {
		return "it needs a page and find"
	}
	where := Place{Page: op.Page}
	if _, ok := w.pages[op.Page]; !ok {
		where.Page = ""
		for _, q := range sortedKeys(w.requests) {
			if text, ok := w.requests[q].Files[op.Page]; ok && q != w.id && w.ownMark(text, op.Find) >= 0 {
				where = Place{Page: op.Page, Req: q}
				break
			}
		}
		if _, ok := w.request().Files[op.Page]; ok && where.Page == "" {
			return fmt.Sprintf("%s is %s's own new page, which holds no marks of its to drop: change its text instead", op.Page, w.id)
		}
		if where.Page == "" {
			for _, q := range sortedKeys(w.requests) {
				if text, ok := w.requests[q].Files[op.Page]; ok && q != w.id {
					if _, why := findOnce(text, op.Find); why != "" {
						return why
					}
					return fmt.Sprintf("find isn't in a mark of %s on %s", w.id, op.Page)
				}
			}
			return fmt.Sprintf("there's no page %s", op.Page)
		}
	}
	text := w.textOf(where)
	if _, why := findOnce(text, op.Find); why != "" {
		return why
	}
	marks, _ := FindMarks(text)
	at := w.ownMark(text, op.Find)
	if at < 0 {
		return fmt.Sprintf("find isn't in a mark of %s", w.id)
	}
	if marks[at].Kind == Ins {
		for _, m := range marks {
			if m.Req != w.id && slices.Contains(m.Within, at) {
				return fmt.Sprintf("the mark holds %s's mark, which would go with it: %s's writer drops it first", m.Req, m.Req)
			}
		}
	}
	w.setText(where, splice(text, []edit{dropEdit(text, marks, at)}))
	return ""
}

// ownMark returns the index in FindMarks(text) of the request's innermost
// mark that holds find, which occurs once in text; -1 when none does.
func (w *working) ownMark(text, find string) int {
	start, why := findOnce(text, find)
	if why != "" {
		return -1
	}
	end := start + len(find)
	marks, _ := FindMarks(text)
	at := -1
	for i, m := range marks {
		if m.Req == w.id && m.Start <= start && end <= m.End && (at < 0 || m.Start >= marks[at].Start) {
			at = i
		}
	}
	return at
}

// insideOthers says why the request may not insert at at in one of its new
// pages, which is inside another request's mark; "" when it may.
func (w *working) insideOthers(text string, at int) string {
	marks, _ := FindMarks(text)
	for _, m := range marks {
		if m.Req != w.id && m.Start < at && at < m.End {
			return fmt.Sprintf("it inserts inside %s's mark: %s's writer edits it there", m.Req, m.Req)
		}
	}
	return ""
}

// otherMark returns the request of the first mark in text, not of request
// id, that lies in or across from..to; "" when none does.
func otherMark(text string, from, to int, id string) string {
	marks, _ := FindMarks(text)
	for _, m := range marks {
		if m.Req != id && m.Start < to && from < m.End {
			return m.Req
		}
	}
	return ""
}

// holdsOthers says why the request may not change the text from..to of
// one of its new pages, which holds another request's mark; "" when it may.
func (w *working) holdsOthers(text string, from, to int) string {
	if q := otherMark(text, from, to, w.id); q != "" {
		return fmt.Sprintf("it changes text that holds %s's mark, written after %s: %s's writer drops it first", q, w.id, q)
	}
	return ""
}

// dropEdit returns the edit that drops marks[i]: an mf-del keeps what it
// holds, and an mf-ins goes with it. A block mark's lines go with it.
func dropEdit(text string, marks []Mark, i int) edit {
	m := marks[i]
	put := ""
	if m.Kind == Del {
		put = markContent(text, marks, i, m.Req, false)
	}
	switch {
	case m.Form != Inline:
		return blockEdit(text, m.Start, m.End, put, true)
	case put == "":
		return blockEdit(text, m.Start, m.End, "", false)
	}
	return edit{m.Start, m.End, put}
}

// checkPath says why p isn't a path for a new file under metafore/books/,
// or "".
func checkPath(p string) string {
	if p == "" || path.Clean(p) != p || path.IsAbs(p) || p == "." || strings.HasPrefix(p, "../") || p == ".." || strings.Contains(p, "\\") {
		return fmt.Sprintf("%q isn't a path under %s", p, BooksDir)
	}
	for _, part := range strings.Split(p, "/") {
		if strings.HasPrefix(part, ".") {
			return fmt.Sprintf("%q has a dot file or folder in it", p)
		}
	}
	return ""
}

// removes says whether the request removes page p.
func (w *working) removes(p string) bool {
	return slices.ContainsFunc(w.request().Removes, func(rm PageRevision) bool { return rm.Page == p })
}

// newFile says why the request may not add a new file at p, or "".
func (w *working) newFile(p string) string {
	if why := checkPath(p); why != "" {
		return why
	}
	_, page := w.pages[p]
	_, file := w.b.Files[p]
	if (page || file) && !w.removes(p) {
		return fmt.Sprintf("%s is already in the books", p)
	}
	if _, ok := w.request().Files[p]; ok {
		return fmt.Sprintf("%s already adds %s", w.id, p)
	}
	// ApplyMarks's rule: no folder of p may be a file the books keep.
	for d := path.Dir(p); d != "."; d = path.Dir(d) {
		_, page := w.pages[d]
		_, file := w.b.Files[d]
		if (page || file) && !w.removes(d) {
			return fmt.Sprintf("%s needs a folder where the books have a file, %s", p, d)
		}
	}
	return ""
}

func (w *working) addPage(op Op) string {
	if op.Text == nil {
		return "it needs text"
	}
	if !strings.HasSuffix(op.Path, ".md") {
		return "a page's path ends in .md"
	}
	if why := w.newFile(op.Path); why != "" {
		return why
	}
	w.mutable(w.id).Files[op.Path] = *op.Text
	return ""
}

func (w *working) removePage(op Op) string {
	r := w.request()
	if text, ok := r.Files[op.Path]; ok {
		if why := w.holdsOthers(text, 0, len(text)); why != "" {
			return why
		}
		delete(w.mutable(w.id).Files, op.Path)
		return ""
	}
	text, ok := w.pages[op.Path]
	if !ok {
		return fmt.Sprintf("there's no page %s", op.Path)
	}
	if w.removes(op.Path) {
		return fmt.Sprintf("%s already removes %s", w.id, op.Path)
	}
	m := w.mutable(w.id)
	m.Removes = append(m.Removes, PageRevision{Page: op.Path, Revision: PageRevisionID(text)})
	slices.SortFunc(m.Removes, func(x, y PageRevision) int { return strings.Compare(x.Page, y.Page) })
	return ""
}

func (w *working) addFile(op Op) string {
	if strings.HasSuffix(op.Path, ".md") {
		return "a page goes in with add-page"
	}
	if why := w.newFile(op.Path); why != "" {
		return why
	}
	if base64.StdEncoding.DecodedLen(len(op.Data)) > MaxFileSize+2 {
		return "the file is over 10 MiB"
	}
	data, err := base64.StdEncoding.DecodeString(op.Data)
	if err != nil {
		return "data isn't base64"
	}
	if len(data) > MaxFileSize {
		return "the file is over 10 MiB"
	}
	w.mutable(w.id).Files[op.Path] = string(data)
	return ""
}

func (w *working) fields(op Op) string {
	if op.Title == nil && op.Changelog == nil && op.After == nil {
		return "it needs title, changelog or after"
	}
	r := w.mutable(w.id)
	if op.Title != nil {
		r.Title = *op.Title
	}
	if op.Changelog != nil {
		r.Changelog = *op.Changelog
	}
	if op.After != nil {
		for _, a := range *op.After {
			if a == w.id {
				return "after can't name the request itself"
			}
			if w.requests[a] == nil {
				return fmt.Sprintf("there's no open request %s", a)
			}
		}
		r.After = slices.Clone(*op.After)
	}
	return ""
}

// front is the front op: it sets the page's field to text, or deletes it
// when text is null or left out (books-requests.md, "Front matter").
func (w *working) front(op Op) string {
	if op.Page == "" || op.Field == "" {
		return "it needs a page and a field"
	}
	if why := w.pageFor(op.Page); why != "" {
		return why
	}
	return w.setFront(op.Page, op.Field, op.Text)
}

// setFront writes the request's front entry for page's field, as the front
// op says: its value text, or none to delete it, with the value it is
// written over as its was: the field's as-is value, or the text of the
// latest request in its after that changes it. On one of the request's new
// pages it edits the page's front matter as it is. An entry that comes to
// change nothing goes: its text the value but for one trailing line break.
func (w *working) setFront(page, field string, text *string) string {
	if strings.ContainsAny(field, "\r\n") || strings.TrimSpace(field) != field {
		return fmt.Sprintf("%q isn't a field's name", field)
	}
	if text != nil && !frontValueOK(*text) {
		return fmt.Sprintf("the text for %s isn't a YAML value", field)
	}
	if file, ok := w.request().Files[page]; ok {
		if text == nil && frontValueOf(file, field) == nil {
			return fmt.Sprintf("%s hasn't the field %s", page, field)
		}
		w.mutable(w.id).Files[page] = applyFront(file, []FrontEntry{{Field: field, Text: text}})
		return ""
	}
	b := w.books()
	for _, q := range sortedKeys(w.requests) {
		if _, ok := w.requests[q].frontChange(page, field); q == w.id || !ok || isMarkAfter(b, w.id, q) || isMarkAfter(b, q, w.id) {
			continue
		}
		return fmt.Sprintf("%s changes %s in %s too, and isn't in %s's after: add %s to after first, with {op: fields, after}", q, field, page, w.id, q)
	}
	base := markFrontBase(b, w.id, FrontChange{Page: page, Field: field}, w.pages[page])
	r := w.mutable(w.id)
	at := slices.IndexFunc(r.Front, func(f FrontChange) bool { return f.Page == page && f.Field == field })
	e := FrontChange{Page: page, Field: field, Text: text}
	switch {
	case base == nil && text == nil:
		if at < 0 {
			return fmt.Sprintf("%s hasn't the field %s", page, field)
		}
	case base != nil && text != nil && strings.TrimSuffix(*text, "\n") == strings.TrimSuffix(*base, "\n"):
	default:
		if base != nil {
			was := *base
			e.Was = &was
		}
		if at >= 0 {
			r.Front[at] = e
		} else {
			r.Front = append(r.Front, e)
		}
		return ""
	}
	if at >= 0 {
		r.Front = slices.Delete(r.Front, at, at+1)
	}
	return ""
}
