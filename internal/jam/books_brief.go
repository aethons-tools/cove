package jam

// books_brief.go: the implementer's brief on a project on the block model:
// the changes of the specs a work item builds (specs.md, "The brief").

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
)

// maxBriefChanges is the most change lines one spec's section lists.
const maxBriefChanges = 50

// SpecBrief is the brief section for u: each open tree spec from u up its
// lineage, nearest first. It is "" on a marks project or when no spec is
// open on the lineage.
func (s *BookRequests) SpecBrief(ctx context.Context, u UnitState) (string, error) {
	if s.Trees == nil || s.Units == nil || s.Store == nil {
		return "", nil
	}
	p, ok := s.Store.GetProject(string(u.Project))
	if !ok {
		return "", nil
	}
	model, err := s.model(ctx, p)
	if err != nil {
		return "", err
	}
	if model != books.ModelTree {
		return "", nil
	}
	snap, err := s.readTreeSnap(ctx, p)
	if err != nil {
		return "", err
	}
	var out []string
	for _, a := range lineage(s.Units, u) {
		for _, id := range snap.AllOpen() {
			rq := snap.Requests[id]
			if rq.Unit != string(a.ID) || rq.Standing {
				continue
			}
			out = append(out, briefSection(snap, rq, a, a.ID == u.ID))
		}
	}
	return strings.Join(out, "\n\n"), nil
}

// briefSection is the section for rq, the spec of unit a.
func briefSection(snap TreeSnap, rq books.TreeRequest, a UnitState, own bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## The spec: %s (%s)\n\n", rq.ID, rq.State)
	whose := "This work item's spec"
	if !own {
		key := string(a.ID)
		if a.Ref != nil {
			key = a.Ref.Key
		}
		whose = "The spec of " + key + ", a work item over this one"
	}
	fmt.Fprintf(&b, "%s, %q. It changes the books like this:\n\n", whose, rq.Title)
	base, goal, _ := snap.Goal(rq.ID)
	title := func(id string) string {
		if p := goal[id]; p != nil && p.Title != "" {
			return p.Title
		}
		if p := base[id]; p != nil && p.Title != "" {
			return p.Title
		}
		return id
	}
	changes := snap.Changes(rq.ID)
	var pages []string // ids, in the order of their first change
	for i, c := range changes {
		if i < maxBriefChanges {
			if c.Page == "" {
				fmt.Fprintf(&b, "- %s\n", c.Line)
			} else {
				fmt.Fprintf(&b, "- %s: %s\n", title(c.Page), c.Line)
			}
		}
		if p := goal[c.Page]; c.Page != "" && p != nil && !slices.Contains(pages, p.ID) {
			pages = append(pages, p.ID)
		}
	}
	if len(changes) > maxBriefChanges {
		fmt.Fprintf(&b, "- … and %d more: spec_read(%s) lists them all\n", len(changes)-maxBriefChanges, rq.ID)
	}
	b.WriteString("\nRead the pages as they will be, with the changes marked: ")
	for i, id := range pages {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "`book_read(%s, specs: [%s], ids: true)`", id, rq.ID)
		if t := goal[id].Title; t != "" {
			fmt.Fprintf(&b, " (%s)", t)
		}
	}
	if len(pages) == 0 {
		fmt.Fprintf(&b, "`book_read(<page>, specs: [%s], ids: true)`", rq.ID)
	}
	fmt.Fprintf(&b, ". `spec_read(%s)` has the whole spec. Build what it says; the books take its changes when %s is done.", rq.ID, rq.ID)
	return b.String()
}
