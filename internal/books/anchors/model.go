package anchors

// model.go: Check (books-requests.md, "The findings", "A request's Check
// state"): Analyze, which works out the findings about a project's marks
// and requests, and each request's Check state.

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sort"
	"strings"
)

// Books is a project's books and requests in Jam's format: the
// pages, by their path under metafore/books/, with the open requests'
// marks; the books' other files, by path; the requests, by id; and the
// ids of the requests whose request.yml can't be read.
type Books struct {
	Pages    map[string]string
	Files    map[string]string
	Requests map[string]*MarkRequest
	Broken   map[string]bool
}

// State is a request's Check state: the requests it
// is in conflict with, its stale pages and front entries, the open requests
// in its after, the requests whose mf-ins hold its marks outside its after,
// its count of format errors, and whether it may be applied.
type State struct {
	Conflicts []string `json:"conflicts"`
	Stale     []Stale  `json:"stale"`
	BlockedBy []string `json:"blockedBy"`
	NotAfter  []string `json:"notAfter"`
	Errors    int      `json:"errors"`
	Ready     bool     `json:"ready"`
}

// Stale is a page a request removes that has changed or is gone since
// the request was written, or, with Field, a front-matter field of Page
// that its front entry changes, whose value has changed or is gone.
type Stale struct {
	Page  string `json:"page"`
	Node  string `json:"node,omitempty"` // a node id; the block model only
	Field string `json:"field,omitempty"`
}

// RevisionID returns the id of the revision of a page whose as-is text is
// asIs, as a removes entry holds it: the hex SHA-256 of the text with each
// run of blank lines outside fenced code one blank line, and none at its
// ends. A page's id changes exactly when the page gets a new revision,
// which a change of its as-is text but for the blank lines between blocks
// makes (books.SameAsIs).
func RevisionID(asIs string) string {
	sum := sha256.Sum256([]byte(CollapseBlank(asIs)))
	return hex.EncodeToString(sum[:])
}

// PageRevisionID returns the id of the revision of a page whose text, marks
// and all, is text.
func PageRevisionID(text string) string { return RevisionID(StripMarks(text)) }

// CollapseBlank returns text with each run of blank lines outside fenced
// code one blank line, and none at its start, after a byte-order mark, or
// at its end. Blank lines in fenced code count.
func CollapseBlank(text string) string {
	if b := bomLen(text); b > 0 {
		return text[:b] + CollapseBlank(text[b:])
	}
	var out []string
	blank := true // at the start: drop leading blank lines
	fence := ""
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case fence != "":
			if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]) == "" {
				fence = ""
			}
		case strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~"):
			fence = trimmed[:len(trimmed)-len(strings.TrimLeft(trimmed, trimmed[:1]))]
		case trimmed == "":
			if !blank {
				out = append(out, "")
			}
			blank = true
			continue
		}
		out = append(out, line)
		blank = false
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

// placedMark is a mark with the place it was found in, and that place's
// text and marks.
type placedMark struct {
	Mark
	place Place
	text  string
	marks []Mark
}

type markAnalysis struct {
	marks    []placedMark
	problems []Problem
	states   map[string]*State
	// has holds the requests with a mark in a page or a new page.
	has map[string]bool
}

// Analyze works out the findings about b's marks and requests, and
// each request's Check state, by its id (books-requests.md, "The
// findings"): bad-mark, no-request and self-nested at the error level, and
// conflict, stale, not-after and after-cycle at the decision level, with
// the front entries' bad-request. A request's own bad-request findings,
// from its request.yml, are the caller's, as is dead-link.
func Analyze(b Books) ([]Problem, map[string]*State) {
	res := analyzeMarks(b)
	return res.problems, res.states
}

// scanMarks returns the marks in b's pages and its requests' new pages,
// each placed: a page by its path, a new page by its path and its
// request; and the bad-mark problems.
func scanMarks(b Books) ([]placedMark, []Problem) {
	var out []placedMark
	var problems []Problem
	scan := func(place Place, text string) {
		found, bad := FindMarks(text)
		for _, m := range found {
			out = append(out, placedMark{Mark: m, place: place, text: text, marks: found})
		}
		for _, p := range bad {
			pl := place
			p.Place = &pl
			problems = append(problems, p)
		}
	}
	for _, page := range sortedKeys(b.Pages) {
		scan(Place{Page: page}, b.Pages[page])
	}
	for _, id := range sortedKeys(b.Requests) {
		r := b.Requests[id]
		for _, p := range sortedKeys(r.Files) {
			if strings.HasSuffix(p, ".md") {
				scan(Place{Page: p, Req: id}, r.Files[p])
			}
		}
	}
	return out, problems
}

func analyzeMarks(b Books) markAnalysis {
	res := markAnalysis{states: map[string]*State{}, has: map[string]bool{}}
	res.marks, res.problems = scanMarks(b)
	ids := sortedKeys(b.Requests)
	for _, id := range ids {
		res.states[id] = &State{Conflicts: []string{}, Stale: []Stale{}, BlockedBy: []string{}, NotAfter: []string{}}
	}
	report := func(level, code string, m placedMark, message string) {
		pl := m.place
		res.problems = append(res.problems, Problem{Level: level, Code: code, Req: m.Req, Place: &pl, Line: m.Line, Message: message})
	}
	for _, m := range res.marks {
		res.has[m.Req] = true
		r := b.Requests[m.Req]
		if r == nil {
			if !b.Broken[m.Req] {
				report("error", "no-request", m, "a mark of "+m.Req+", which isn't an open request")
			}
			continue
		}
		state := res.states[m.Req]
		// holder is the request whose added text the mark is in: the
		// innermost mf-ins around it, or the request whose new page it is
		// in.
		holder := m.place.Req
		for i := len(m.Within) - 1; i >= 0; i-- {
			if outer := m.marks[m.Within[i]]; outer.Kind == Ins {
				holder = outer.Req
				break
			}
		}
		selfNested := holder == m.Req
		for _, i := range m.Within {
			outer := m.marks[i]
			switch {
			case outer.Req == m.Req:
				selfNested = true
			case outer.Kind == Del && !slices.Contains(state.Conflicts, outer.Req):
				state.Conflicts = append(state.Conflicts, outer.Req)
				report("decision", "conflict", m, m.Req+" is in conflict: its mark is inside "+outer.Req+"'s mf-del, in text "+outer.Req+" removes")
			}
		}
		switch {
		case selfNested:
			report("error", "self-nested", m, "a mark of "+m.Req+" inside text its own request adds or removes")
		case holder != "" && !slices.Contains(r.After, holder) && !slices.Contains(state.NotAfter, holder):
			state.NotAfter = append(state.NotAfter, holder)
			report("decision", "not-after", m, m.Req+" has a mark in text "+holder+" adds, but isn't after "+holder)
		}
	}

	for _, id := range ids {
		r := b.Requests[id]
		state := res.states[id]
		for _, rm := range r.Removes {
			text, ok := b.Pages[rm.Page]
			if ok && PageRevisionID(text) == rm.Revision {
				continue
			}
			state.Stale = append(state.Stale, Stale{Page: rm.Page})
			message := id + " removes " + rm.Page + ", which has changed since it was written"
			if !ok {
				message = id + " removes " + rm.Page + ", which isn't there"
			}
			res.problems = append(res.problems, Problem{Level: "decision", Code: "stale", Req: id, Place: &Place{Page: rm.Page}, Message: message})
		}
		res.problems = append(res.problems, checkMarkFront(b, id, state)...)
		for _, a := range r.After {
			if q := b.Requests[a]; q != nil && !(q.Standing && res.emptied(q)) || b.Broken[a] {
				state.BlockedBy = append(state.BlockedBy, a)
			}
		}
		// The cycle goes only through the requests in after that block: an
		// emptied standing request doesn't.
		if goesRound(id, func(x string) []string {
			r := b.Requests[x]
			if r == nil {
				return nil
			}
			return slices.DeleteFunc(slices.Clone(r.After), func(a string) bool {
				q := b.Requests[a]
				return q != nil && q.Standing && res.emptied(q)
			})
		}) {
			res.problems = append(res.problems, Problem{Level: "decision", Code: "after-cycle", Req: id, Message: id + "'s after leads back to " + id + ", so it and the requests on the way block each other for good"})
		}
	}

	for _, p := range res.problems {
		if s := res.states[p.Req]; p.Level == "error" && s != nil {
			s.Errors++
		}
	}
	for _, s := range res.states {
		sort.Strings(s.Conflicts)
		sort.Strings(s.NotAfter)
		s.Ready = s.Errors == 0 && len(s.Conflicts) == 0 && len(s.Stale) == 0 && len(s.BlockedBy) == 0 && len(s.NotAfter) == 0
	}
	return res
}

// emptied reports whether r holds nothing, as applying a standing request
// leaves it: no marks, removes, front entries or new files. An emptied
// standing request blocks no request after it (books-requests.md, "After").
func (res markAnalysis) emptied(r *MarkRequest) bool {
	return !res.has[r.ID] && len(r.Removes) == 0 && len(r.Front) == 0 && len(r.Files) == 0
}

// frontChange returns the request's front entry for page's field.
func (r *MarkRequest) frontChange(page, field string) (FrontChange, bool) {
	for _, f := range r.Front {
		if f.Page == page && f.Field == field {
			return f, true
		}
	}
	return FrontChange{}, false
}

// checkMarkFront checks request id's front entries (books-requests.md,
// "Front matter"), noting in state the stale ones and the requests it is in
// conflict with over a field, and returns its findings.
func checkMarkFront(b Books, id string, state *State) []Problem {
	r := b.Requests[id]
	var problems []Problem
	report := func(level, code string, f FrontChange, message string) {
		problems = append(problems, Problem{Level: level, Code: code, Req: id, Field: f.Field, Place: &Place{Page: f.Page}, Message: message})
	}
	for _, f := range r.Front {
		at := id + "'s front entry for " + f.Field + " in " + f.Page
		if slices.ContainsFunc(r.Removes, func(rm PageRevision) bool { return rm.Page == f.Page }) {
			report("error", "bad-request", f, at+": the request removes the page")
			continue
		}
		if _, ok := r.Files[f.Page]; ok {
			report("error", "bad-request", f, at+": the request adds the page, whose front matter is in its new file")
			continue
		}
		for _, q := range sortedKeys(b.Requests) {
			if _, ok := b.Requests[q].frontChange(f.Page, f.Field); q == id || !ok || isMarkAfter(b, id, q) || isMarkAfter(b, q, id) {
				continue
			}
			if !slices.Contains(state.Conflicts, q) {
				state.Conflicts = append(state.Conflicts, q)
			}
			report("decision", "conflict", f, id+" is in conflict: "+q+" changes "+f.Field+" in "+f.Page+" too")
		}
		text, ok := b.Pages[f.Page]
		if !ok {
			state.Stale = append(state.Stale, Stale{Page: f.Page, Field: f.Field})
			report("decision", "stale", f, at+": the page isn't there")
			continue
		}
		base := markFrontBase(b, id, f, text)
		switch {
		case f.Was == nil && base != nil:
			report("error", "bad-request", f, at+" adds the field, which the page has")
		case f.Was == nil:
		case base == nil:
			state.Stale = append(state.Stale, Stale{Page: f.Page, Field: f.Field})
			report("decision", "stale", f, at+": the page hasn't the field")
		case collapseSpace(*base) != collapseSpace(*f.Was):
			state.Stale = append(state.Stale, Stale{Page: f.Page, Field: f.Field})
			report("decision", "stale", f, at+": the field's value has changed since it was written")
		}
	}
	return problems
}

// isMarkAfter says whether request id is after request q: q is in its
// after, or in the after of a request in its after, and so on.
func isMarkAfter(b Books, id, q string) bool {
	return isAfterBy(id, q, func(x string) []string {
		if r := b.Requests[x]; r != nil {
			return r.After
		}
		return nil
	})
}

// isAfterBy says whether q is among the ids after(id) leads to.
func isAfterBy(id, q string, after func(string) []string) bool {
	seen := map[string]bool{}
	todo := []string{id}
	for len(todo) > 0 {
		x := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[x] {
			continue
		}
		seen[x] = true
		a := after(x)
		if slices.Contains(a, q) {
			return true
		}
		todo = append(todo, a...)
	}
	return false
}

// markFrontBase returns the value that front entry f of request id is
// written over: the text of the entry for the field of the latest request
// it is after that changes it, or else the field's value in the page's
// text; nil when the field isn't there.
func markFrontBase(b Books, id string, f FrontChange, text string) *string {
	var earlier []string
	for _, q := range sortedKeys(b.Requests) {
		if _, ok := b.Requests[q].frontChange(f.Page, f.Field); ok && q != id && isMarkAfter(b, id, q) {
			earlier = append(earlier, q)
		}
	}
	for _, q := range earlier {
		if slices.ContainsFunc(earlier, func(x string) bool { return isMarkAfter(b, x, q) }) {
			continue
		}
		e, _ := b.Requests[q].frontChange(f.Page, f.Field)
		return e.Text
	}
	return frontValueOf(text, f.Field)
}
