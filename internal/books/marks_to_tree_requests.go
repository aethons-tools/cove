package books

import (
	"encoding/base64"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// SwitchRevision is the as-is revision a converted request is written against.
const SwitchRevision = 1

// requestsToTree turns each request of set into a TreeRequest (the design's
// "Conversion", step 2): the open ones as edits against the as-is pages in
// out, the closed ones as their fields alone. out holds the as-is books and
// pages MarksToTree made, and files their files, to which it adds the files
// of the pages the requests add. Each open request is applied by anchors.OverlayMarks
// with the requests in its after; its goal pages are matched to the pages
// before it (matchIDs) and diffed.
func requestsToTree(set Set, out TreeSet, files *oldFiles, ids tree.IDs) ([]TreeRequest, []tree.Problem) {
	var problems []tree.Problem
	asIs := tree.Pages{}
	for i := range out.Pages {
		asIs[out.Pages[i].ID] = &out.Pages[i]
	}
	asIsNav := map[string][]NavEntry{}
	for _, b := range out.Books {
		asIsNav[b.Folder] = b.Nav
	}
	navFiles := map[string][]string{}
	isPage := map[string]func(string) bool{}
	for _, b := range set.Books {
		navFiles[b.Folder] = NavFiles(b.Book)
		isPage[b.Folder] = BookPages(b.Book)
	}

	var open []Request
	for _, r := range set.Requests {
		if r.State.Open() {
			open = append(open, r)
		}
	}
	openSet := set
	openSet.Requests = open
	marks, markProblems := MarkTree(openSet)
	for _, p := range markProblems {
		problems = append(problems, tree.Problem{Level: "error", Code: "bad-request", Request: p.Req, Message: p.Message})
	}

	// Order the open requests by their after.
	order, cycle := openOrder(marks)
	for _, id := range cycle {
		problems = append(problems, tree.Problem{Level: "error", Code: "after-cycle", Request: id,
			Message: fmt.Sprintf("%s is part of a cycle of after entries", id)})
	}

	done := map[string][]tree.Edit{}
	failed := map[string]bool{}
	for _, id := range cycle {
		failed[id] = true
	}
	for _, id := range sortedKeys(marks.Broken) {
		failed[id] = true
	}
	var checked []tree.RequestEdits
	for _, id := range order {
		edits, found, ok := requestEdits(id, marks, asIs, asIsNav, done, failed, set.Books, navFiles, isPage, files, ids)
		for i := range found {
			found[i].Request = id
		}
		problems = append(problems, found...)
		if !ok {
			failed[id] = true
			continue
		}
		done[id] = edits
		checked = append(checked, tree.RequestEdits{ID: id, After: marks.Requests[id].After, Edits: withoutNav(edits)})
	}

	checkProblems, states := tree.Check(asIs, checked)
	problems = append(problems, checkProblems...)

	var out2 []TreeRequest
	for _, r := range set.Requests {
		tr := TreeRequest{ID: r.ID, Unit: r.Unit, State: r.State, Version: r.Version, Author: r.Author}
		if mr, _ := anchors.ParseMarkRequest(r.ID, string(r.Config)); mr != nil {
			tr.Title, tr.Changelog, tr.After, tr.Standing = mr.Title, mr.Changelog, mr.After, mr.Standing
		}
		if r.State.Open() {
			tr.Base = SwitchRevision
			tr.Edits = done[r.ID]
			if st, ok := states[r.ID]; ok {
				s := StatusFromState(st)
				tr.Check = &s
			}
		}
		out2 = append(out2, tr)
	}
	sort.SliceStable(out2, func(i, j int) bool { return out2[i].ID < out2[j].ID })
	for i := range out2 {
		var own []tree.Problem
		for _, p := range problems {
			if p.Request == out2[i].ID {
				own = append(own, p)
			}
		}
		out2[i].Findings = FindingsFromProblems(own)
	}
	return out2, problems
}

// openOrder lists the open requests that can be converted so each follows the
// open requests in its after, else by id, and the requests in a cycle of
// after entries (which aren't listed). A request after one in a cycle is
// listed last.
func openOrder(marks anchors.Books) (order, cycle []string) {
	var ids []string
	for id := range marks.Requests {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	waits := func(id string) []string {
		var w []string
		for _, a := range marks.Requests[id].After {
			if marks.Requests[a] != nil {
				w = append(w, a)
			}
		}
		return w
	}
	listed := map[string]bool{}
	for more := true; more; {
		more = false
		for _, id := range ids {
			if listed[id] {
				continue
			}
			ready := true
			for _, a := range waits(id) {
				ready = ready && listed[a]
			}
			if ready {
				listed[id] = true
				order = append(order, id)
				more = true
			}
		}
	}
	// What is left is in a cycle, or after one. A member reaches itself.
	reaches := func(from, to string) bool {
		seen := map[string]bool{}
		var walk func(id string) bool
		walk = func(id string) bool {
			for _, a := range waits(id) {
				if a == to {
					return true
				}
				if !seen[a] {
					seen[a] = true
					if walk(a) {
						return true
					}
				}
			}
			return false
		}
		return walk(from)
	}
	for _, id := range ids {
		switch {
		case listed[id]:
		case reaches(id, id):
			cycle = append(cycle, id)
		default:
			order = append(order, id)
		}
	}
	return order, cycle
}

// requestEdits is request id's edits against the pages that stand when it
// lands (the as-is pages with the edits of the requests in its after
// applied). ok is false when the request can't be converted.
func requestEdits(id string, marks anchors.Books, asIs tree.Pages, asIsNav map[string][]NavEntry, done map[string][]tree.Edit,
	failed map[string]bool, books []BookFiles, navFiles map[string][]string, isPage map[string]func(string) bool,
	files *oldFiles, ids tree.IDs) (edits []tree.Edit, problems []tree.Problem, ok bool) {
	fail := func(code, format string, args ...any) ([]tree.Edit, []tree.Problem, bool) {
		return nil, append(problems, tree.Problem{Level: "error", Code: code, Request: id, Message: fmt.Sprintf(format, args...)}), false
	}
	o := anchors.OverlayMarks(marks, []string{id})
	for _, l := range o.Left {
		if l.Req == id {
			with := ""
			if len(l.With) > 0 {
				with = " (" + strings.Join(l.With, ", ") + ")"
			}
			return fail("request-left-out", "%s can't be applied: %s%s", id, l.Reason, with)
		}
	}
	var closure []string
	for _, a := range o.Applied {
		if a == id {
			continue
		}
		if failed[a] {
			return fail("request-left-out", "%s is after %s, which didn't convert", id, a)
		}
		closure = append(closure, a)
	}

	// base: the pages as they stand when id lands.
	var before []tree.Edit
	baseNav := map[string][]NavEntry{}
	for f, n := range asIsNav {
		baseNav[f] = n
	}
	for _, a := range closure {
		for _, e := range done[a] {
			if e.Op == tree.OpNav {
				baseNav[e.Book] = e.Nav
			} else {
				before = append(before, e)
			}
		}
	}
	base, probs := tree.Apply(asIs, before)
	if len(probs) > 0 {
		return fail("request-round-trip", "the requests before %s don't apply: %s", id, probs[0].Message)
	}

	isNavFile := func(folder, p string) bool { return IsNav(p) || slices.Contains(navFiles[folder], p) }
	byPath := map[[2]string]*tree.Page{}
	for _, p := range base {
		byPath[[2]string{p.Book, files.paths[p.ID]}] = p
	}
	touched := map[string]bool{}
	for _, a := range o.Applied {
		c := o.Changes[a]
		touched2 := append(slices.Clone(c.Changed), c.Added...)
		for _, r := range c.Removed {
			touched2 = append(touched2, r.Page)
		}
		for _, t := range touched2 {
			folder, rest := splitFolder(t)
			if !isNavFile(folder, rest) && (isPage[folder] == nil || isPage[folder](rest)) {
				touched[t] = true
			}
		}
	}
	paths := make([]string, 0, len(touched))
	for p := range touched {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	// The goal pages.
	goal := tree.Pages{}
	for k, p := range base {
		goal[k] = p
	}
	type goalPage struct {
		page *tree.Page
		text string
		had  *tree.Page // the base page, nil when new
	}
	var goals []goalPage
	for _, p := range paths {
		folder, rest := splitFolder(p)
		had := byPath[[2]string{folder, rest}]
		raw, present := o.Pages[p]
		if !present {
			if had != nil {
				delete(goal, had.ID)
			}
			continue
		}
		text := anchors.StripMarks(raw)
		g, found := tree.FromMarkdownFile(folder, rest, text, ids)
		if had != nil {
			g.ID = had.ID
		} else {
			files.add(g.ID, folder, rest, text)
		}
		problems = append(problems, files.prefixed(g, found)...)
		goal[g.ID] = g
		goals = append(goals, goalPage{g, text, had})
	}
	resolver := tree.PagesResolver(goal, files.paths)
	for _, g := range goals {
		problems = append(problems, files.prefixed(g.page, tree.ResolveFileLinks(g.page, files.paths[g.page.ID], resolver))...)
	}
	relabel := map[string]string{}
	for _, g := range goals {
		if g.had != nil {
			matchIDs(g.had.Doc, g.page.Doc, relabel)
		}
	}
	for _, g := range goals {
		relink(g.page.Doc, relabel)
	}

	edits = tree.Diff(base, goal)

	// Nav.
	var folders []string
	for f := range navFiles {
		folders = append(folders, f)
	}
	sort.Strings(folders)
	goalResolver := tree.PagesResolver(goal, files.paths)
	for _, folder := range folders {
		var nav []NavEntry
		seen := false
		for _, navPath := range navFiles[folder] {
			raw, ok := o.Pages[folder+"/"+navPath]
			if !ok {
				continue
			}
			seen = true
			entries, _ := navEntries(folder, navPath, anchors.StripMarks(raw), goalResolver, goal)
			nav = append(nav, entries...)
		}
		if seen && NavHash(nav) != NavHash(baseNav[folder]) {
			edits = append(edits, tree.Edit{Op: tree.OpNav, Book: folder, Nav: nav, Base: NavHash(baseNav[folder])})
		}
	}

	// Files.
	if r := marks.Requests[id]; r != nil {
		var names []string
		for p := range r.Files {
			if !IsPage(p) {
				names = append(names, p)
			}
		}
		sort.Strings(names)
		for _, p := range names {
			edits = append(edits, tree.Edit{Op: tree.OpAddFile, Path: p, Data: base64.StdEncoding.EncodeToString([]byte(r.Files[p]))})
		}
	}

	// The request's round trip.
	applied, probs := tree.Apply(base, withoutNav(edits))
	if len(probs) > 0 {
		return nil, append(problems, requestRoundTrip(id, probs[0])), false
	}
	resolved := tree.PagesResolver(applied, files.paths)
	for _, g := range goals {
		if a := applied[g.page.ID]; a != nil {
			bad := files.roundTripErrors(a, g.text, resolved, applied)
			if len(bad) > 0 {
				return nil, append(problems, requestRoundTrip(id, bad[0])), false
			}
		}
	}
	return edits, problems, true
}

// requestRoundTrip wraps a problem from request id's round trip as a
// request-round-trip error naming the request and the page, with the
// original code in the message.
func requestRoundTrip(id string, p tree.Problem) tree.Problem {
	return tree.Problem{Level: "error", Code: "request-round-trip", Request: id, Page: p.Page, Node: p.Node,
		Message: fmt.Sprintf("%s: %s", p.Code, p.Message)}
}

// relink rewrites the node ids in n's page links through relabel.
func relink(n *tree.Node, relabel map[string]string) {
	fix := func(attrs map[string]any) {
		href, _ := attrs["href"].(string)
		rest, ok := strings.CutPrefix(href, "page:")
		if !ok {
			return
		}
		page, node, has := strings.Cut(rest, "#")
		if to, found := relabel[node]; has && found {
			attrs["href"] = "page:" + page + "#" + to
		}
	}
	if n.Type == tree.TypeTitleLink && n.Attrs != nil {
		fix(n.Attrs)
	}
	for _, m := range n.Marks {
		if m.Type == tree.MarkLink && m.Attrs != nil {
			fix(m.Attrs)
		}
	}
	for _, c := range n.Content {
		relink(c, relabel)
	}
}

// withoutNav is edits without the nav edits, which tree.Apply and tree.Check don't know.
func withoutNav(edits []tree.Edit) []tree.Edit {
	var out []tree.Edit
	for _, e := range edits {
		if e.Op != tree.OpNav {
			out = append(out, e)
		}
	}
	return out
}
