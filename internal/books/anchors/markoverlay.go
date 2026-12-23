package anchors

// markoverlay.go: OverlayMarks, the pages with the chosen requests applied
// in memory, in after order, as book_read and the Books view give them,
// marked as overlay.go says: the text a request adds as
// ::overlay{kind=new} blocks or :overlay[…] text, and the blocks it
// removes as ::overlay{kind=old}. A change shows only its new text, as
// protophor's overlay showed one. The other requests' marks stay as they
// are.

import (
	"slices"
	"sort"
	"strings"
)

// OverlayMarks returns b's pages with the requests ids names applied, and
// the requests in their after with them.
func OverlayMarks(b Books, ids []string) *Overlaid {
	return overlayOnMarks(b, ids)
}

// OverlayAllMarks returns b's pages with every request that can be applied
// applied: one in conflict is left out, and so is any request after one
// left out.
func OverlayAllMarks(b Books) *Overlaid {
	ids := sortedKeys(b.Requests)
	return overlayOnMarks(b, append(ids, sortedKeys(b.Broken)...))
}

func overlayOnMarks(b Books, ids []string) *Overlaid {
	res := analyzeMarks(b)
	o := &Overlaid{Pages: map[string]string{}, Marked: map[string]string{}, Files: map[string]string{}, Applied: []string{}, Left: []Left{}, Changes: map[string]Changes{}}
	leave := func(req, reason string, with []string) {
		o.Left = append(o.Left, Left{Req: req, Reason: reason, With: with})
	}

	seen := map[string]bool{}
	chosen := map[string]bool{}
	var choose func(id string)
	choose = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		switch {
		case b.Broken[id]:
			leave(id, "broken", nil)
			return
		case b.Requests[id] == nil:
			leave(id, "unknown", nil)
			return
		}
		chosen[id] = true
		// An after entry that has landed isn't there, and isn't chosen.
		for _, a := range b.Requests[id].After {
			if b.Requests[a] != nil || b.Broken[a] {
				choose(a)
			}
		}
	}
	for _, id := range ids {
		choose(id)
	}

	out := map[string]bool{}
	for _, l := range o.Left {
		out[l.Req] = true
	}
	picked := sortedKeys(chosen)
	for _, id := range picked {
		state := res.states[id]
		switch {
		case state.Errors > 0:
			leave(id, "errors", nil)
		case len(state.Conflicts) > 0:
			leave(id, "conflict", state.Conflicts)
		case len(state.NotAfter) > 0:
			leave(id, "not-after", state.NotAfter)
		default:
			continue
		}
		out[id] = true
	}
	// A request after one left out is left out, and so on.
	for more := true; more; {
		more = false
		for _, id := range picked {
			if out[id] {
				continue
			}
			var after []string
			for _, a := range b.Requests[id].After {
				if out[a] {
					after = append(after, a)
				}
			}
			if len(after) == 0 {
				continue
			}
			leave(id, "after", after)
			out[id] = true
			more = true
		}
	}

	var todo []string
	for _, id := range picked {
		if !out[id] {
			todo = append(todo, id)
		}
	}
	sorted, cycle := afterOrder(todo, func(id string) []string { return b.Requests[id].After })
	inCycle := func(ids []string) []string {
		var in []string
		for _, a := range ids {
			if slices.Contains(cycle, a) {
				in = append(in, a)
			}
		}
		return in
	}
	for _, id := range cycle {
		if goesRound(id, func(a string) []string { return inCycle(b.Requests[a].After) }) {
			leave(id, "cycle", nil)
		} else {
			leave(id, "after", inCycle(b.Requests[id].After))
		}
	}

	// marked keeps the pages in order: those there, sorted, then the new
	// ones as they are put in.
	order := sortedKeys(b.Pages)
	for p, text := range b.Pages {
		o.Marked[p] = text
	}
	for _, id := range sorted {
		r := b.Requests[id]
		changed := map[string]bool{}
		added := map[string]bool{}
		var removed []Removed
		for _, page := range order {
			text, ok := o.Marked[page]
			if !ok || !strings.Contains(text, id) {
				continue
			}
			placed := placeMarks(text, id)
			if placed != text {
				changed[page] = true
			}
			o.Marked[page] = placed
		}
		pages, entries := markFrontPages(r)
		for _, p := range pages {
			text, ok := o.Marked[p]
			if !ok {
				continue
			}
			if put := applyFront(text, entries[p]); put != text {
				o.Marked[p] = put
				changed[p] = true
			}
		}
		for _, p := range sortedKeys(r.Files) {
			if !strings.HasSuffix(p, ".md") {
				o.Files[p] = r.Files[p]
				continue
			}
			if _, ok := o.Marked[p]; ok {
				changed[p] = true
			} else {
				added[p] = true
				order = append(order, p)
			}
			o.Marked[p] = r.Files[p]
		}
		for _, rm := range r.Removes {
			text, ok := o.Marked[rm.Page]
			if !ok {
				continue
			}
			removed = append(removed, Removed{Page: rm.Page, Text: text})
			delete(o.Marked, rm.Page)
			order = slices.DeleteFunc(order, func(p string) bool { return p == rm.Page })
			delete(changed, rm.Page)
			delete(added, rm.Page)
		}
		sort.SliceStable(removed, func(i, j int) bool { return removed[i].Page < removed[j].Page })
		if removed == nil {
			removed = []Removed{}
		}
		o.Changes[id] = Changes{Changed: sortedKeys(changed), Added: sortedKeys(added), Removed: removed}
	}
	o.Applied = append(o.Applied, sorted...)
	for p, text := range o.Marked {
		o.Pages[p] = unmark(text)
	}
	return o
}

// placeMarks returns text with request id's marks settled, marked: an
// mf-ins by what it holds, marked as new, an mf-del on its own by what it
// holds, marked as removed, and an mf-del before an mf-ins of a change
// gone.
func placeMarks(text, id string) string {
	marks, _ := FindMarks(text)
	type place struct{ del, ins int }
	var places []place
	paired := map[int]bool{}
	for i, m := range marks {
		if m.Req != id || paired[i] || ownParent(marks, i) >= 0 {
			continue
		}
		p := place{del: -1, ins: -1}
		if m.Kind == Ins {
			p.ins = i
		} else {
			p.del = i
			if k := pairedIns(text, marks, i); k >= 0 {
				p.ins = k
				paired[k] = true
			}
		}
		places = append(places, p)
	}
	attrs := "req=" + quote(id)
	for k := len(places) - 1; k >= 0; k-- {
		p := places[k]
		start, end := 0, 0
		if p.del >= 0 {
			start, end = marks[p.del].Start, marks[p.del].End
		}
		if p.ins >= 0 {
			if p.del < 0 {
				start = marks[p.ins].Start
			}
			end = marks[p.ins].End
		}
		lead := text[lineStart(text, start):start]
		// The prefix of the mark's container (a list item, a quote) for
		// each line after the first.
		prefix := markPad(lead)
		var by strings.Builder
		switch {
		case p.ins >= 0 && marks[p.ins].Form == Inline:
			by.WriteString(inlineSlotMarked(text[:start], markContent(text, marks, p.ins, id, true), text[end:], attrs))
		case p.ins >= 0:
			// A blank line ends the text's last block (raw HTML runs to
			// one) before the end marker.
			added := trimJSSpaceEnd(markContent(text, marks, p.ins, id, true))
			by.WriteString("::overlay{" + attrs + " kind=new}\n" + prefix)
			for i, l := range strings.Split(added, "\n") {
				if i > 0 {
					by.WriteByte('\n')
					if l != "" {
						by.WriteString(prefix)
					} else {
						by.WriteString(trimJSSpaceEnd(prefix))
					}
				}
				by.WriteString(l)
			}
			by.WriteString("\n" + trimJSSpaceEnd(prefix) + "\n" + prefix + "::overlay-end")
		case marks[p.del].Form == Inline:
		default:
			// The blocks it removes keep their place and their indentation.
			source := text[start:end]
			by.WriteString("::overlay{" + attrs + " kind=old}")
			if open := strings.IndexByte(source, '\n'); open >= 0 {
				stop := end
				if nl := strings.LastIndexByte(source, '\n'); nl >= 0 && reCloseLine.MatchString(source[nl:]) {
					stop = start + nl
				}
				by.WriteString(text[start+open : stop])
			}
			by.WriteString("\n" + prefix + "::overlay-end")
		}
		if (p.ins < 0 || marks[p.ins].Form != Inline) && by.Len() > 0 && followedByText(text, end) {
			// unmark takes the end marker's line and the blank line before
			// it: a blank line keeps the blocks after apart from them.
			by.WriteString("\n" + trimJSSpaceEnd(prefix))
		}
		text = text[:start] + by.String() + text[end:]
	}
	return text
}

// followedByText says whether the line after the one that ends at offset
// end of text holds text, with no blank line between: a mark written with
// no blank line after it.
func followedByText(text string, end int) bool {
	rest := strings.TrimPrefix(text[end:], "\r")
	if !strings.HasPrefix(rest, "\n") {
		return false
	}
	next := rest[1:]
	if i := strings.IndexByte(next, '\n'); i >= 0 {
		next = next[:i]
	}
	return strings.Trim(next, " \t\r>") != ""
}
