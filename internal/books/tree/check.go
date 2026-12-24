package tree

import (
	"encoding/base64"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// State is one open request's Check state (books-edits.md, "Check"). Ready
// holds when nothing below is set and Errors is 0.
type State struct {
	Ready     bool
	Conflicts []string // request ids
	Stale     []Problem
	BlockedBy []string
	NotAfter  []string
	DeadLinks []Problem
	Errors    int
}

// Check examines the open requests against base and returns every problem,
// sorted by request, page, node and code, and each request's state
// (books-edits.md, "Check"). A request is blocked by the open requests in its
// after, an edit that no longer applies is stale, an edit on something an
// open request it isn't after inserts is not-after, and a malformed edit is
// a bad-edit error. It changes neither argument.
func Check(base Pages, requests []RequestEdits) ([]Problem, map[string]State) {
	byID := map[string]RequestEdits{}
	for _, r := range requests {
		byID[r.ID] = r
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	all := []Problem{}
	states := map[string]State{}
	made := map[string]map[string]string{}
	touched := map[string]touch{}
	for _, id := range ids {
		made[id] = insertedAt(byID[id])
		touched[id] = touches(byID[id], base)
	}
	for _, id := range ids {
		r := byID[id]
		st := State{Conflicts: []string{}, Stale: []Problem{}, BlockedBy: []string{}, NotAfter: []string{}, DeadLinks: []Problem{}}
		var probs []Problem
		for _, a := range r.After {
			if _, open := byID[a]; open && !slices.Contains(st.BlockedBy, a) {
				st.BlockedBy = append(st.BlockedBy, a)
			}
		}
		sort.Strings(st.BlockedBy)
		if isAfter(byID, id, id) {
			probs = append(probs, Problem{
				Level: "decision", Code: "after-cycle", Request: id,
				Message: "request " + id + " is after itself, through its after",
			})
		}

		bad, malformed := badEdits(r, base)
		probs = append(probs, bad...)
		// The same new id inserted by two requests neither of which is after the other.
		for _, q := range ids {
			if q == id || isAfter(byID, id, q) || isAfter(byID, q, id) {
				continue
			}
			for _, nid := range sortedKeys(made[id]) {
				if _, both := made[q][nid]; both {
					probs = append(probs, Problem{
						Level: "error", Code: "bad-edit", Page: made[id][nid], Node: nid, Request: id,
						Message: fmt.Sprintf("%s is inserted by request %s too", nid, q),
					})
				}
			}
		}

		// Edits on the same thing, by requests neither of which is after the other.
		for _, q := range ids {
			if q == id || isAfter(byID, id, q) || isAfter(byID, q, id) {
				continue
			}
			cs := clashes(touched[id], touched[q])
			if len(cs) == 0 {
				continue
			}
			st.Conflicts = append(st.Conflicts, q)
			for _, c := range cs {
				probs = append(probs, Problem{
					Level: "decision", Code: "conflict", Page: c.page, Node: c.node, Field: c.field, Request: id,
					Message: fmt.Sprintf("%s is in conflict with %s: %s", id, q, c.why),
				})
			}
		}

		goal, _ := afterGoal(base, requests, id)
		for i, e := range r.Edits {
			if malformed[i] {
				continue
			}
			p := applyOne(goal, e)
			if p == nil {
				continue
			}
			p.Request = id
			if p.Code != "stale" {
				probs = append(probs, *p)
				continue
			}
			if qs, miss := notAfter(goal, byID, made, id, e); len(qs) > 0 {
				for _, q := range qs {
					if !slices.Contains(st.NotAfter, q) {
						st.NotAfter = append(st.NotAfter, q)
					}
				}
				np := Problem{
					Level: "decision", Code: "not-after", Page: e.Page, Node: e.Node, Request: id,
					Message: fmt.Sprintf("%s of %s needs %s, which request %s adds; add it to this request's after", e.Op, subject(e), miss, strings.Join(qs, ", ")),
				}
				if miss != e.Page {
					np.Node = miss
				}
				probs = append(probs, np)
				continue
			}
			probs = append(probs, *p)
			st.Stale = append(st.Stale, *p)
		}
		sort.Strings(st.NotAfter)

		// Content checks run on the edits that applied or went stale, not the malformed ones.
		ok := RequestEdits{ID: id, After: r.After}
		for i, e := range r.Edits {
			if !malformed[i] {
				ok.Edits = append(ok.Edits, e)
			}
		}
		st.DeadLinks = append(st.DeadLinks, deadLinks(ok, base, goal)...)
		probs = append(probs, st.DeadLinks...)
		probs = append(probs, noAlt(ok, goal)...)
		probs = append(probs, badFront(ok)...)

		for _, p := range probs {
			if p.Level == "error" {
				st.Errors++
			}
		}
		st.Ready = st.Errors == 0 && len(st.Conflicts) == 0 && len(st.Stale) == 0 &&
			len(st.BlockedBy) == 0 && len(st.NotAfter) == 0 && len(st.DeadLinks) == 0
		states[id] = st
		all = append(all, probs...)
	}
	sort.SliceStable(all, func(i, j int) bool {
		a, b := all[i], all[j]
		switch {
		case a.Request != b.Request:
			return a.Request < b.Request
		case a.Page != b.Page:
			return a.Page < b.Page
		case a.Node != b.Node:
			return a.Node < b.Node
		}
		return a.Code < b.Code
	})
	return all, states
}

// notAfter reports which open requests the stale edit e waits on: those it
// isn't after that insert something e refers to and the goal lacks. It also
// returns the missing id.
func notAfter(goal Pages, byID map[string]RequestEdits, made map[string]map[string]string, id string, e Edit) (qs []string, miss string) {
	for _, ref := range []string{e.Page, e.Node, e.Parent, e.After} {
		if ref == "" {
			continue
		}
		if _, ok := findNode(goal, ref); ok || goal[ref] != nil {
			continue
		}
		for q := range byID {
			if _, ok := made[q][ref]; ok && q != id && !isAfter(byID, id, q) {
				qs = append(qs, q)
				miss = ref
			}
		}
		if len(qs) > 0 {
			sort.Strings(qs)
			return qs, miss
		}
	}
	return nil, ""
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// isAfter reports whether request q is in id's after, directly or through
// other open requests. A request in an after cycle is after itself.
func isAfter(requests map[string]RequestEdits, id, q string) bool {
	seen := map[string]bool{}
	todo := slices.Clone(requests[id].After)
	for len(todo) > 0 {
		cur := todo[0]
		todo = todo[1:]
		if cur == q {
			return true
		}
		if seen[cur] {
			continue
		}
		seen[cur] = true
		if r, ok := requests[cur]; ok {
			todo = append(todo, r.After...)
		}
	}
	return false
}

// inserted returns the node and page ids r creates.
func inserted(r RequestEdits) map[string]bool {
	out := map[string]bool{}
	for id := range insertedAt(r) {
		out[id] = true
	}
	return out
}

// insertedAt maps each node and page id r creates to the page it is on.
func insertedAt(r RequestEdits) map[string]string {
	out := map[string]string{}
	for _, e := range r.Edits {
		switch e.Op {
		case OpInsert:
			if e.Content != nil {
				for _, id := range blockIDs(e.Content) {
					out[id] = e.Page
				}
			}
		case OpAddPage:
			if e.Page != "" {
				out[e.Page] = e.Page
			}
			if e.Content != nil {
				for _, id := range blockIDs(e.Content) {
					out[id] = e.Page
				}
			}
		}
	}
	return out
}

// validate returns a bad-edit problem, with Request set, for each malformed
// edit of r (books-edits.md, "Applying edits"): what Apply refuses however
// the tree is, and an add-page without a .md path or an add-file that is
// not base64 or is over MaxFileSize.
func validate(r RequestEdits, base Pages) []Problem {
	probs, _ := badEdits(r, base)
	return probs
}

// badEdits is validate, and the indexes of the edits it rejected.
func badEdits(r RequestEdits, base Pages) ([]Problem, map[int]bool) {
	var probs []Problem
	rejected := map[int]bool{}
	ps := clonePages(base)
	for i, e := range r.Edits {
		p := validateOne(ps, e)
		if p == nil {
			continue
		}
		p.Request = r.ID
		probs = append(probs, *p)
		rejected[i] = true
	}
	return probs, rejected
}

func validateOne(ps Pages, e Edit) *Problem {
	fail := func(why string) *Problem { p := badEdit(e, why); return &p }
	switch e.Op {
	case OpAddFile:
		if e.Path == "" {
			return fail("no path")
		}
		data, err := base64.StdEncoding.DecodeString(e.Data)
		if err != nil {
			return fail("data is not base64")
		}
		if len(data) > MaxFileSize {
			return fail("the file is over the size limit")
		}
		return nil
	case OpAddPage:
		if !strings.HasSuffix(e.Path, ".md") {
			return fail("a page's path ends in .md")
		}
	}
	p := applyOne(ps, e)
	if p != nil && p.Code == "bad-edit" {
		return p
	}
	if p != nil && (e.Op == OpInsert || e.Op == OpAddPage) && e.Content != nil {
		// Stale for a missing page or parent: still a bad edit when its content can't be added.
		if why := checkContent(ps, e.Content); why != "" {
			return fail(why)
		}
	}
	return nil
}
