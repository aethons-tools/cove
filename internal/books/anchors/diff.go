package anchors

// diff.go: the page op, which takes a whole page with the request applied
// and writes the request's marks from the differences (books-lifecycle.md,
// "Editing a whole page"). Its base is the page with the request, and the
// requests in its after, applied, worked out block by block so that each
// block knows where it came from: the page's as-is text, one of the
// request's own marks, the text an after request's mf-ins adds, or another
// open request's mark.

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// baseBlock is a top-level block of a page op's base.
type baseBlock struct {
	// key is what a block of the new text matches it on, and text its
	// text in the base.
	key  string
	text string
	// region is the after request's mf-ins, by its index among the page's
	// marks, whose text an edit of the block goes in; -1 for the page's
	// own text. span is the block's lines there: for a block of one of the
	// request's own marks, the mark's (and its change's mf-del's), so that
	// an edit takes the mark in.
	region int
	span   Span
	// locked says why the block may not change, or is "".
	locked string
	// owns lists the request's own marks the block holds text of, by their
	// index among the page's marks.
	owns []int
}

// blockKey is what block text, of kind k, matches on: a code block, a
// table or front matter its exact text, any other block its text with each
// run of white space one space.
func blockKey(k kind, text string) string {
	switch k {
	case kindCode, kindTable:
		return "exact\x00" + text
	case kindYAML:
		return "yaml\x00" + text
	}
	return "text\x00" + collapseSpace(text)
}

// page is the page op.
func (w *working) page(op Op) string {
	if op.Text == nil {
		return "it needs text"
	}
	if why := w.pageFor(op.Page); why != "" {
		return why
	}
	r := w.request()
	if file, ok := r.Files[op.Page]; ok {
		// Another request's marks in it, written after this one, stay.
		marks, _ := FindMarks(file)
		for _, m := range marks {
			if m.Req != w.id && !strings.Contains(*op.Text, file[m.Start:m.End]) {
				return fmt.Sprintf("it changes text that holds %s's mark, written after %s: %s's writer drops it first", m.Req, w.id, m.Req)
			}
		}
		w.mutable(w.id).Files[op.Page] = *op.Text
		return ""
	}
	chosen := w.chosen()
	text, why := w.pageFront(op.Page, *op.Text, chosen)
	if why != "" {
		return why
	}
	doc := w.pages[op.Page]
	marks, _ := FindMarks(doc)
	tree := parse(doc)
	base := w.expand(doc, marks, chosen)
	var news []string
	var newKeys []string
	for _, n := range parse(text).children {
		raw := text[lineStart(text, n.start):n.end]
		news = append(news, raw)
		newKeys = append(newKeys, blockKey(n.kind, raw))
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
	// An edit that touches one of the request's own marks takes all of it
	// in, and so does an insert between two of its blocks.
	owns := func(k int) []int {
		if k < 0 || k >= len(line) || line[k].b < 0 {
			return nil
		}
		return base[line[k].b].owns
	}
	shares := func(x, y []int) bool {
		return slices.ContainsFunc(x, func(o int) bool { return slices.Contains(y, o) })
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
		// region and at are an insert's place and point.
		region int
		at     int
	}
	var runs []run
	for k := 0; k < len(line); {
		if !changed[k] {
			k++
			continue
		}
		j := k
		rn := run{region: -1}
		first, last := -1, -1
		for ; j < len(line) && changed[j]; j++ {
			if e := line[j]; e.b >= 0 {
				rn.bases = append(rn.bases, base[e.b])
			}
			if e := line[j]; e.n >= 0 {
				if first < 0 {
					first = e.n
				}
				last = e.n
			}
		}
		if first >= 0 {
			rn.text = strings.Join(news[first:last+1], "\n\n")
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
				rn.region, rn.at = base[prev].region, base[prev].span.End
			case next >= 0:
				rn.region, rn.at = base[next].region, base[next].span.Start
			default:
				rn.at = len(doc)
			}
		}
		// Added blocks in the page's own text with no blank line where they
		// go would leave one in the as-is text: the block before them (or
		// after them) takes them in.
		if len(rn.bases) == 0 && rn.region < 0 && tight(doc, leafEdit(doc, tree.children, rn.at, len(doc), "").from) {
			switch {
			case k > 0 && line[k-1].b >= 0 && line[k-1].n >= 0 && base[line[k-1].b].region < 0:
				rn.bases = []baseBlock{base[line[k-1].b]}
				rn.text = news[line[k-1].n] + "\n\n" + rn.text
			case j < len(line) && line[j].b >= 0 && line[j].n >= 0 && base[line[j].b].region < 0:
				rn.bases = []baseBlock{base[line[j].b]}
				rn.text += "\n\n" + news[line[j].n]
				j++
			}
		}
		k = j
		// A run whose blocks only break apart or join anew changes nothing.
		var was []string
		for _, b := range rn.bases {
			was = append(was, b.text)
		}
		if len(rn.bases) > 0 && first >= 0 && slices.Equal(keysOf(strings.Join(was, "\n\n")), newKeys[first:last+1]) &&
			!slices.ContainsFunc(rn.bases, func(b baseBlock) bool { return len(b.owns) > 0 }) {
			continue
		}
		runs = append(runs, rn)
	}

	var edits []edit
	need := map[int]int{}
	for _, rn := range runs {
		for _, b := range rn.bases {
			if b.locked != "" {
				return b.locked
			}
			if b.region != rn.bases[0].region {
				return "a change runs across the text of two places (the page, or the text a request adds): make it in two edits"
			}
		}
		if len(rn.bases) > 0 {
			rn.region = rn.bases[0].region
		}
		var ed edit
		if len(rn.bases) == 0 {
			root, limit := regionOf(doc, tree, marks, rn.region)
			if root == nil {
				return "the format can't hold a mark there"
			}
			ed = leafEdit(doc, root.children, rn.at, limit, w.container("mf-ins", trimJSSpaceEnd(rn.text), eolOf(doc)))
		} else {
			s, e := rn.bases[0].span.Start, rn.bases[0].span.End
			for _, b := range rn.bases {
				s, e = min(s, b.span.Start), max(e, b.span.End)
			}
			if lead := doc[lineStart(doc, s):s]; trimJSSpace(lead) != "" || lead != "" && rn.region >= 0 {
				return "it changes blocks in a list or a quote that a mark holds"
			}
			added := trimJSSpaceEnd(rn.text)
			if slices.Equal(keysOf(settle(doc[s:e], w.id, true)), keysOf(added)) {
				// The request's marks there already give the text.
				continue
			}
			old := strings.Trim(settle(doc[s:e], w.id, false), "\r\n")
			// The marks take the blocks' lines and no others, so the as-is
			// text keeps its blank lines.
			ed = edit{s, e, w.change(old, added, eolOf(doc))}
		}
		edits = append(edits, ed)
		if rn.region >= 0 {
			need[rn.region] = max(need[rn.region], longestFence(ed.put))
			if x := marks[rn.region].Req; !slices.Contains(w.request().After, x) {
				m := w.mutable(w.id)
				m.After = append(m.After, x)
			}
		}
	}
	regions := slices.Sorted(maps.Keys(need))
	for _, region := range regions {
		fences, why := growFences(doc, tree, marks, region, need[region])
		if why != "" {
			return why
		}
		edits = append(edits, fences...)
	}
	put := splice(doc, edits)
	if CollapseBlank(StripMarks(put)) != CollapseBlank(StripMarks(doc)) {
		return "the format can't hold the marks for that edit: make it in smaller steps"
	}
	w.pages[op.Page] = put
	return ""
}

// change returns the marks that change as-is blocks old to added: an
// mf-del of old and an mf-ins of added, or only one where the other is
// empty; old itself where they read the same.
func (w *working) change(old, added, nl string) string {
	switch {
	case slices.Equal(keysOf(old), keysOf(added)):
		return old
	case old == "":
		return w.container("mf-ins", added, nl)
	case added == "":
		return w.container("mf-del", old, nl)
	}
	return w.container("mf-del", old, nl) + nl + nl + w.container("mf-ins", added, nl)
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

// expand returns the top-level blocks of doc, a page whose marks are
// marks, with the chosen requests applied, as book_read gives it, each with
// where an edit of it goes: the request's own mf-del go, and its mf-ins
// and those of the requests in its after give their blocks; another
// request's container mark is one locked block, as it is.
func (w *working) expand(doc string, marks []Mark, chosen []string) []baseBlock {
	at := map[int]int{}
	for i, m := range marks {
		if m.Form == Container {
			at[m.Start] = i
		}
	}
	var out []baseBlock
	var visit func(nodes []*node, region int, owner int, ownSpan Span)
	visit = func(nodes []*node, region int, owner int, ownSpan Span) {
		for _, n := range nodes {
			if n.isLabel {
				continue
			}
			if i, ok := at[n.start]; ok && n.kind == kindContainerDirective {
				m := marks[i]
				switch {
				case m.Req == w.id && m.Kind == Ins:
					span := Span{lineStart(doc, m.Start), m.End}
					if d := changeDel(doc, marks, i); d >= 0 {
						span.Start = lineStart(doc, marks[d].Start)
					}
					visit(n.children, region, i, span)
				case m.Req == w.id, m.Kind == Del && slices.Contains(chosen, m.Req):
				case slices.Contains(chosen, m.Req):
					visit(n.children, i, owner, ownSpan)
				default:
					raw := doc[lineStart(doc, n.start):n.end]
					out = append(out, baseBlock{key: blockKey(n.kind, raw), text: raw, region: region, span: Span{lineStart(doc, n.start), n.end},
						locked: w.lockedBy(m.Req)})
				}
				continue
			}
			from := lineStart(doc, n.start)
			raw := doc[from:n.end]
			b := baseBlock{region: region, span: Span{from, n.end}}
			if owner >= 0 {
				b.owns, b.span = []int{owner}, ownSpan
			}
			applied := raw
			if strings.Contains(raw, "mf-") {
				inner, _ := FindMarks(raw)
				for _, m := range inner {
					switch {
					case m.Req == w.id:
						if i := slices.IndexFunc(marks, func(x Mark) bool { return x.Start == from+m.Start }); i >= 0 && !slices.Contains(b.owns, i) {
							b.owns = append(b.owns, i)
						}
					case b.locked != "":
					case slices.Contains(chosen, m.Req):
						b.locked = fmt.Sprintf("it changes a block that holds %s's change in a line: edit it with {op: change, page, find, text, in: %s}", m.Req, m.Req)
					default:
						b.locked = w.lockedBy(m.Req)
					}
				}
				for _, id := range chosen {
					if strings.Contains(applied, id) {
						applied = settle(applied, id, true)
					}
				}
			}
			for _, c := range parse(applied).children {
				bb := b
				bb.text = applied[lineStart(applied, c.start):c.end]
				bb.key = blockKey(c.kind, bb.text)
				out = append(out, bb)
			}
		}
	}
	visit(parse(doc).children, -1, -1, Span{})
	return out
}

// lockedBy says why a block that holds request q's mark may not change.
func (w *working) lockedBy(q string) string {
	return fmt.Sprintf("it changes a block that holds %s's mark, and %s isn't in %s's after: add %s to after first, with {op: fields, after}", q, q, w.id, q)
}

// keysOf returns the keys of text's top-level blocks, as the page op
// matches them.
func keysOf(text string) []string {
	var keys []string
	for _, n := range parse(text).children {
		keys = append(keys, blockKey(n.kind, text[lineStart(text, n.start):n.end]))
	}
	return keys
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
			_, entries := markFrontPages(w.requests[id])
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
