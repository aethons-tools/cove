package books

import (
	"context"

	"github.com/aethons-tools/cove/internal/books/tree"
)

// FileLinksMigrator is a TreeStore that moves the file links of the trees
// it stored before COV-1080 to the book's root (FileLinksFromRoot).
type FileLinksMigrator interface {
	// MoveFileLinksToRoot moves them in each project on the block model that
	// hasn't had them moved, in one write per project, which also marks the
	// project done, so a second call moves nothing. It answers the projects
	// whose stored data changed.
	MoveFileLinksToRoot(ctx context.Context) ([]string, error)
}

// PageRevision is a page as the as-is revision had it; a nil Page is its
// removal at that revision.
type PageRevision struct {
	PageID   string
	Revision int
	Page     *tree.Page
}

// FileLinksMoved is what FileLinksFromRoot changed: the pages, revisions and
// requests it rewrote, each in the order it was given.
type FileLinksMoved struct {
	Pages     []tree.Page
	Revisions []PageRevision
	Requests  []TreeRequest
}

// Empty reports whether nothing moved.
func (m FileLinksMoved) Empty() bool {
	return len(m.Pages)+len(m.Revisions)+len(m.Requests) == 0
}

// FileLinksFromRoot moves a project's stored file links from their page's
// folder to the book's root, as the pages Jam stored before COV-1080 need
// once (books.md, "File links from the book's root"), and answers what it
// changed. A page's links move from its path, and so do a revision's, from
// the path it had then. An edit's move from the path of the page it is on:
// the page's path now, the path its add-page gives, or its last path before
// it was removed; revisions come oldest first. Each edit's Base is set to
// what it is after the move, so an edit that was good stays good and a stale
// one stays stale. It changes what it is given.
func FileLinksFromRoot(pages []tree.Page, revisions []PageRevision, requests []TreeRequest) FileLinksMoved {
	var out FileLinksMoved
	r := tree.NewRootLinks()
	paths := map[string]string{}
	for i := range revisions { // oldest first, so a page's last path wins
		p := revisions[i].Page
		if p == nil {
			continue
		}
		paths[p.ID] = p.Path
		if r.Page(p) {
			out.Revisions = append(out.Revisions, revisions[i])
		}
	}
	for _, rq := range requests {
		for _, e := range rq.Edits {
			if e.Op == tree.OpAddPage && e.Path != "" {
				paths[e.Page] = e.Path
			}
		}
	}
	for i := range pages {
		paths[pages[i].ID] = pages[i].Path
		if r.Page(&pages[i]) {
			out.Pages = append(out.Pages, pages[i])
		}
	}
	changed := make([]bool, len(requests))
	for i := range requests {
		for j := range requests[i].Edits {
			e := &requests[i].Edits[j]
			if r.Edit(e, paths[e.Page]) {
				changed[i] = true
			}
		}
	}
	for i := range requests {
		for j := range requests[i].Edits {
			if r.Base(&requests[i].Edits[j]) {
				changed[i] = true
			}
		}
		if changed[i] {
			out.Requests = append(out.Requests, requests[i])
		}
	}
	return out
}
