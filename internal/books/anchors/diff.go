package anchors

// diff.go: the page op, which takes a whole page with the request applied
// and writes the request's slots from the differences (books-lifecycle.md,
// "Editing a whole page"). Its base is the page with the request, and the
// requests in its after, applied, worked out block by block so that each
// block knows where it came from: the page's as-is text, one of the
// request's slots, or an after request's slot text.

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// baseBlock is a top-level block of a page op's base.
type baseBlock struct {
	// key is what a block of the new text matches it on.
	key string
	// where is the text an edit of it goes in (the page, or an after
	// request's slot text), and span its lines there. A block from one of
	// the request's own slots has the anchor's span: an edit takes the
	// slot in.
	where Place
	span  Span
	// locked says why the block may not change, or is "".
	locked string
	// owns lists the request's own slots the block holds text of.
	owns []string
}

// blockKey is what top-level block n of text matches on: a code block or a
// table its exact text, front matter its exact text, any other block its
// hash, as an anchor's is taken, with applied the block's text with the
// chosen requests applied.
func blockKey(n *node, raw, applied string) string {
	switch n.kind {
	case kindCode, kindTable:
		return "exact\x00" + raw
	case kindYAML:
		return "yaml\x00" + raw
	}
	return "hash\x00" + Hash(Strip(applied))
}

// pageOp is the page op.
func (w *working) page(op Op) string {
	if op.Text == nil {
		return "it needs text"
	}
	if why := w.pageFor(op.Page); why != "" {
		return why
	}
	r := w.request()
	if _, ok := r.Files[op.Page]; ok {
		w.mutable(w.id).Files[op.Page] = *op.Text
		return ""
	}
	chosen := w.chosen()
	text, why := w.pageFront(op.Page, *op.Text, chosen)
	if why != "" {
		return why
	}
	base, why := w.expand(Place{Page: op.Page}, w.pages[op.Page], chosen)
	if why != "" {
		return why
	}
	var news []*node
	var newKeys []string
	for _, n := range parse(text).children {
		raw := text[lineStart(text, n.start):n.end]
		news = append(news, n)
		newKeys = append(newKeys, blockKey(n, raw, raw))
	}
	var baseKeys []string
	for _, b := range base {
		baseKeys = append(baseKeys, b.key)
	}

	// Line the base and the text up: each entry is a base block, a block of
	// the text, or a pair that match.
	type entry struct{ b, n int }
	var line []entry
	bi, ni := 0, 0
	for _, p := range append(lcs(baseKeys, newKeys), [2]int{len(base), len(news)}) {
		for ; bi < p[0]; bi++ {
			line = append(line, entry{bi, -1})
		}
		for ; ni < p[1]; ni++ {
			line = append(line, entry{-1, ni})
		}
		if p[0] < len(base) {
			line = append(line, entry{p[0], p[1]})
		}
		bi, ni = p[0]+1, p[1]+1
	}
	changed := make([]bool, len(line))
	for k, e := range line {
		changed[k] = e.b < 0 || e.n < 0
	}
	// An edit that touches one of the request's own slots takes all of it
	// in, and so does an insert between two of its blocks.
	owns := func(k int) []string {
		if k < 0 || k >= len(line) || line[k].b < 0 {
			return nil
		}
		return base[line[k].b].owns
	}
	shares := func(x, y []string) bool {
		for _, o := range x {
			if slices.Contains(y, o) {
				return true
			}
		}
		return false
	}
	for k := range line {
		if !changed[k] || line[k].b >= 0 {
			continue
		}
		prev, next := k-1, k+1
		for prev >= 0 && line[prev].b < 0 {
			prev--
		}
		for next < len(line) && line[next].b < 0 {
			next++
		}
		if shares(owns(prev), owns(next)) {
			changed[prev] = true
		}
	}
	for more := true; more; {
		more = false
		for k := range line {
			if !changed[k] {
				continue
			}
			for j := range line {
				if !changed[j] && shares(owns(k), owns(j)) {
					changed[j], more = true, true
				}
			}
		}
	}

	// Each run of changed entries is one edit.
	type run struct {
		bases []baseBlock
		text  string
		// where and at are an insert's place and point.
		where Place
		at    int
		slot  string
	}
	var runs []run
	for k := 0; k < len(line); {
		if !changed[k] {
			k++
			continue
		}
		j := k
		var rn run
		var first, last *node
		for ; j < len(line) && changed[j]; j++ {
			if e := line[j]; e.b >= 0 {
				rn.bases = append(rn.bases, base[e.b])
			}
			if e := line[j]; e.n >= 0 {
				if first == nil {
					first = news[e.n]
				}
				last = news[e.n]
			}
		}
		if first != nil {
			rn.text = text[lineStart(text, first.start):last.end] + "\n"
		}
		if len(rn.bases) == 0 {
			prev, next := -1, -1
			for i := k - 1; i >= 0 && prev < 0; i-- {
				prev = line[i].b
			}
			for i := j; i < len(line) && next < 0; i++ {
				next = line[i].b
			}
			switch {
			case prev >= 0:
				rn.where, rn.at = base[prev].where, base[prev].span.End
			case next >= 0:
				rn.where, rn.at = base[next].where, base[next].span.Start
			default:
				rn.where, rn.at = Place{Page: op.Page}, len(w.pages[op.Page])
			}
		}
		runs = append(runs, rn)
		k = j
	}
	for i := range runs {
		rn := &runs[i]
		for _, b := range rn.bases {
			if b.locked != "" {
				return b.locked
			}
			if b.where != rn.bases[0].where {
				return "a change runs across the text of two places (the page, or a request's slot text): make it in two edits"
			}
		}
		if len(rn.bases) > 0 {
			rn.where = rn.bases[0].where
		}
		rn.slot = w.nextSlot()
		w.setSlot(w.id, rn.slot, nil, nil)
	}

	// The edits go in from the last, so that offsets before them stay.
	order := make([]int, len(runs))
	for i := range order {
		order[i] = i
	}
	start := func(rn run) int {
		if len(rn.bases) == 0 {
			return rn.at
		}
		at := rn.bases[0].span.Start
		for _, b := range rn.bases {
			at = min(at, b.span.Start)
		}
		return at
	}
	sort.SliceStable(order, func(i, j int) bool { return start(runs[order[i]]) > start(runs[order[j]]) })
	for _, i := range order {
		rn := runs[i]
		if why := w.writeRun(rn.where, rn.bases, rn.at, rn.slot, rn.text); why != "" {
			return why
		}
		if rn.where.Req != "" && !slices.Contains(w.request().After, rn.where.Req) {
			m := w.mutable(w.id)
			m.After = append(m.After, rn.where.Req)
		}
	}
	return ""
}

// writeRun writes one run of differences in the text at where: the base
// blocks it covers (none for an insert at point at) take text ("" when the
// run only drops blocks), in a slot with id slot. The request's own anchors
// in the blocks go first, and their slots with them.
func (w *working) writeRun(where Place, bases []baseBlock, at int, slot, text string) string {
	doc := w.textOf(where)
	setSlot := func(placed Placed) {
		var anchored *string
		if placed.Anchored != "" {
			anchored = &placed.Anchored
		}
		t := text
		w.setSlot(w.id, slot, anchored, &t)
	}
	if len(bases) == 0 {
		placed, err := placeAnchor(doc, Placement{Req: w.id, Slot: slot, Kind: Insert, Start: at}, true)
		if err != nil {
			return reasons(err)
		}
		w.setText(where, placed.Text)
		setSlot(placed)
		return ""
	}
	s, e := bases[0].span.Start, bases[0].span.End
	for _, b := range bases {
		s, e = min(s, b.span.Start), max(e, b.span.End)
	}
	inner := doc[s:e]
	anchors, _ := FindAnchors(inner)
	for i := len(anchors) - 1; i >= 0; i-- {
		a := anchors[i]
		if a.Req != w.id || len(a.Within) > 0 {
			continue
		}
		dropped, err := DropAnchor(inner, a.Req, a.ID)
		if err != nil {
			return reasons(err)
		}
		inner = dropped
		w.dropSlot(w.id, a.ID)
	}
	doc = doc[:s] + inner + doc[e:]
	e = s + len(inner)
	hasBlocks := false
	for _, n := range parse(inner).children {
		hasBlocks = hasBlocks || n.kind != kindYAML
	}
	var placed Placed
	var err error
	switch {
	case !hasBlocks && text == "":
		// It only dropped the request's own text.
		w.setText(where, doc)
		w.dropSlot(w.id, slot)
		return ""
	case !hasBlocks:
		placed, err = placeAnchor(doc, Placement{Req: w.id, Slot: slot, Kind: Insert, Start: s}, true)
	case text == "":
		placed, err = placeAnchor(doc, Placement{Req: w.id, Slot: slot, Kind: Delete, Start: s, End: e}, true)
	default:
		placed, err = placeAnchor(doc, Placement{Req: w.id, Slot: slot, Kind: Change, Start: s, End: e}, true)
	}
	if err != nil {
		return reasons(err)
	}
	w.setText(where, placed.Text)
	if text == "" {
		w.setSlot(w.id, slot, &placed.Anchored, nil)
		return ""
	}
	setSlot(placed)
	return ""
}

// chosen returns the request and the open requests in its after, and
// theirs, in the order they apply.
func (w *working) chosen() []string {
	seen := map[string]bool{}
	var walk func(id string)
	walk = func(id string) {
		if seen[id] || w.requests[id] == nil {
			return
		}
		seen[id] = true
		for _, a := range w.requests[id].After {
			walk(a)
		}
	}
	walk(w.id)
	sorted, cycle := afterOrder(sortedKeys(seen), func(id string) []string { return w.requests[id].After })
	return append(sorted, cycle...)
}

// segment is a stretch of a page op's base: its offsets in the base, the
// text an edit of it goes in and its lines there, the request's own slots
// it holds text of, and why it may not change ("" when it may).
type segment struct {
	from, to int
	where    Place
	span     Span
	owns     []string
	locked   string
}

// expand returns the top-level blocks of text, at where, with the chosen
// requests applied, each with where an edit of it goes. The base is the
// text as book_read gives it: each top-level anchor of a chosen request
// takes its slot's text, as Overlay puts it; it is parsed as a whole, so a
// slot's block joins the page's next to it as it does there.
func (w *working) expand(where Place, text string, chosen []string) ([]baseBlock, string) {
	base, segs := w.applied(where, text, chosen)
	var out []baseBlock
	for _, n := range parse(base).children {
		from := lineStart(base, n.start)
		raw := base[from:n.end]
		b := baseBlock{key: blockKey(n, raw, raw)}
		first := true
		for _, sg := range segs {
			if sg.to <= from || sg.from >= n.end {
				continue
			}
			switch {
			case first:
				b.where, b.span = sg.where, sg.span
				first = false
			case sg.where != b.where:
				b.locked = "it changes a block that joins text from two places (the page, or a request's slot text): edit them one at a time"
			default:
				b.span = Span{min(b.span.Start, sg.span.Start), max(b.span.End, sg.span.End)}
			}
			for _, o := range sg.owns {
				if !slices.Contains(b.owns, o) {
					b.owns = append(b.owns, o)
				}
			}
			if b.locked == "" {
				b.locked = sg.locked
			}
		}
		if first {
			b.locked = "it changes text that isn't in the page"
		}
		out = append(out, b)
	}
	return out, ""
}

// applied returns text, at where, with the chosen requests applied, and
// its segments: each top-level block of text, and each block of the slot
// text a top-level anchor of a chosen request puts in place, recursively.
func (w *working) applied(where Place, text string, chosen []string) (string, []segment) {
	anchors, _ := FindAnchors(text)
	var b strings.Builder
	var segs []segment
	at := 0
	for _, n := range parse(text).children {
		var top *Anchor
		var inside []Anchor
		for _, a := range anchors {
			if a.Start == n.start && a.Form != Inline && len(a.Within) == 0 {
				top = &a
			} else if a.Start >= n.start && a.End <= n.end {
				inside = append(inside, a)
			}
		}
		if top != nil && slices.Contains(chosen, top.Req) {
			b.WriteString(text[at:top.Start])
			at = top.End
			slot, ok := w.requests[top.Req].Slot(top.ID)
			if top.Kind == Delete || !ok || slot.Text == nil {
				continue
			}
			// Overlay puts a line break and the slot's text, its end
			// trimmed, in place of the anchor.
			sub, subSegs := w.applied(Place{Req: top.Req, Slot: top.ID}, *slot.Text, chosen)
			sub = trimJSSpaceEnd(sub)
			b.WriteByte('\n')
			offset := b.Len()
			b.WriteString(sub)
			for _, sg := range subSegs {
				sg.from, sg.to = sg.from+offset, min(sg.to, len(sub))+offset
				if top.Req == w.id {
					// An edit takes the request's own slot in.
					sg.where, sg.span = where, Span{lineStart(text, top.Start), top.End}
					sg.owns = append(sg.owns, top.ID)
				}
				segs = append(segs, sg)
			}
			continue
		}
		start := lineStart(text, n.start)
		if start < at {
			start = at
		}
		b.WriteString(text[at:start])
		raw := text[start:n.end]
		applied := raw
		for _, id := range chosen {
			if strings.Contains(applied, id) {
				applied = unmark(place(applied, w.requests[id]))
			}
		}
		sg := segment{from: b.Len(), where: where, span: Span{start, n.end}}
		b.WriteString(applied)
		sg.to = b.Len()
		at = n.end
		if top != nil {
			inside = append(inside, *top)
		}
		for _, a := range inside {
			switch {
			case a.Req == w.id:
				if !slices.Contains(sg.owns, a.ID) {
					sg.owns = append(sg.owns, a.ID)
				}
			case sg.locked != "":
			case slices.Contains(chosen, a.Req):
				sg.locked = fmt.Sprintf("it changes a block that holds %s's change for slot %s: edit that slot's text with {in: {request: %s, slot: %s}}", a.Req, a.ID, a.Req, a.ID)
			default:
				sg.locked = fmt.Sprintf("it changes text in %s's anchor for slot %s, which isn't in %s's after: add %s to after first, with {op: fields, after}", a.Req, a.ID, w.id, a.Req)
			}
		}
		segs = append(segs, sg)
	}
	b.WriteString(text[at:])
	return b.String(), segs
}

// maxLCSCells bounds lcs's table: about 32 MB.
const maxLCSCells = 1 << 22

// lcs returns the pairs of indexes of a longest common subsequence of a
// and b, in order.
//
// The table is only for what lies between the start and the end a and b
// share; the pairs are the same as a full table's. The walk matches the
// shared start as it goes. Past the start of the shared end, in a or b, the
// full table's walk skips blocks of the one with more left until two are
// equal (what is left of the shorter is then a suffix of the longer), which
// needs no table. When the table would have more than maxLCSCells cells,
// lcs pairs only the shared start and end.
func lcs(a, b []string) [][2]int {
	n, m := len(a), len(b)
	head := 0
	for head < n && head < m && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < n-head && tail < m-head && a[n-1-tail] == b[m-1-tail] {
		tail++
	}
	// table[i][j] is the length of an LCS of a[head+i:n-tail] and
	// b[head+j:m-tail]; the full table's is that plus tail.
	rows, cols := n-tail-head, m-tail-head
	if rows > 0 && cols > maxLCSCells/rows {
		// Too big a table: the blocks between replace each other whole.
		out := make([][2]int, 0, head+tail)
		for i := range head {
			out = append(out, [2]int{i, i})
		}
		for k := range tail {
			out = append(out, [2]int{n - tail + k, m - tail + k})
		}
		return out
	}
	table := make([][]int, rows+1)
	for i := range table {
		table[i] = make([]int, cols+1)
	}
	for i := rows - 1; i >= 0; i-- {
		for j := cols - 1; j >= 0; j-- {
			if a[head+i] == b[head+j] {
				table[i][j] = table[i+1][j+1] + 1
			} else {
				table[i][j] = max(table[i+1][j], table[i][j+1])
			}
		}
	}
	var out [][2]int
	for i, j := 0, 0; i < n && j < m; {
		switch {
		case a[i] == b[j]:
			out = append(out, [2]int{i, j})
			i++
			j++
		case i >= n-tail || j >= m-tail:
			if n-i > m-j {
				i++
			} else {
				j++
			}
		case table[i+1-head][j-head] >= table[i-head][j+1-head]:
			i++
		default:
			j++
		}
	}
	return out
}

// pageFront writes the request's front entries from the differences
// between text's front matter and the base's, the page's with the chosen
// requests' front entries applied: one for each field that differs. It
// returns text with the page's as-is front matter in place of its own, so
// that the blocks see no difference in it. It refuses front matter that
// isn't YAML, has no closing fence, or differs from the base's in more
// than its fields' values (a comment, the fields' order), as entries
// can't write those.
func (w *working) pageFront(page, text string, chosen []string) (string, string) {
	asIs := w.pages[page]
	viewed := func() string {
		v := asIs
		for _, id := range chosen {
			_, entries := frontPages(w.requests[id])
			v = applyFront(v, entries[page])
		}
		return v
	}
	base := viewed()
	was, now := readFront(base), readFront(text)
	if why := frontMatterOK(text, now, was.ok); why != "" {
		return "", why
	}
	seen := map[string]bool{}
	for _, f := range now.fields {
		if seen[f.name] {
			return "", fmt.Sprintf("the front matter has the field %s twice", f.name)
		}
		seen[f.name] = true
		if old, ok := was.field(f.name); ok && old.value == f.value {
			continue
		}
		v := f.value
		if why := w.setFront(page, f.name, &v); why != "" {
			return "", why
		}
	}
	for _, f := range was.fields {
		if seen[f.name] {
			continue
		}
		if why := w.setFront(page, f.name, nil); why != "" {
			return "", why
		}
	}
	if v := viewed(); !slices.Equal(frontShape(v, readFront(v)), frontShape(text, now)) {
		return "", "the front matter changes more than its fields' values: edit those with {op: front}"
	}
	return asIs[:frontEnd(asIs)] + text[frontEnd(text):], ""
}

// frontMatterOK says why text's front matter, read as fp, is one a page op
// can't take ("" when it can): YAML that doesn't parse as a whole, or,
// when the base had front matter (had), an opening fence with no closing
// one.
func frontMatterOK(text string, fp frontPage, had bool) string {
	start := bomLen(text)
	first := lineEndNL(text, start)
	opens := reFrontFence.MatchString(text[start:first])
	switch {
	case !fp.ok && opens && had:
		return "the front matter has no closing ---"
	case !fp.ok:
		return ""
	}
	root, err := parseYAML(text[min(first+1, fp.close):fp.close])
	if err != nil {
		return "the front matter isn't valid YAML: " + err.Error()
	}
	if root != nil && root.Kind != yaml.MappingNode {
		return "the front matter isn't a mapping of fields"
	}
	return ""
}

// frontShape is text's front matter, read as fp, with each field's lines
// one line of its name and blank lines left out: what entries can't change.
func frontShape(text string, fp frontPage) []string {
	if !fp.ok {
		return nil
	}
	var out []string
	at := lineEndNL(text, bomLen(text)) + 1
	for at < fp.close {
		if i := slices.IndexFunc(fp.fields, func(f frontField) bool { return at >= f.start && at <= f.end }); i >= 0 {
			out = append(out, "field\x00"+fp.fields[i].name)
			at = lineEndNL(text, fp.fields[i].end) + 1
			continue
		}
		if line := lineText(text, at); strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
		at = lineEndNL(text, at) + 1
	}
	return out
}

// frontEnd returns where text's front matter ends, its closing fence's
// line ending and all; 0 when it has none.
func frontEnd(text string) int {
	if top := parse(text).children; len(top) > 0 && top[0].kind == kindYAML {
		return min(len(text), lineEndNL(text, top[0].end)+1)
	}
	return 0
}
