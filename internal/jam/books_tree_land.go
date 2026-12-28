package jam

// books_tree_land.go: landing a ready tree request when its unit is done
// (books-lifecycle.md, "Applying"): its edits become the as-is pages, each
// touched book's nav follows its pages, and every other open request is
// rebased onto the new books in the same lock (decisions 4 to 7).

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/ident"
)

// landedPages is what landing changes: the pages of now that are new or
// whose doc, book, path, front, label or title differ from old's, and the ids
// of old's pages that are gone. Both are in id order.
func landedPages(old, now tree.Pages) (changed []tree.Page, removed []string) {
	for _, id := range slices.Sorted(maps.Keys(now)) {
		p, o := now[id], old[id]
		if p == nil {
			continue
		}
		if o == nil || tree.PageHash(o) != tree.PageHash(p) || o.Label != p.Label || o.Title != p.Title {
			changed = append(changed, *p)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(old)) {
		if old[id] != nil && now[id] == nil {
			removed = append(removed, id)
		}
	}
	return changed, removed
}

// navDelta is the pages a landing puts in a book (appended to its nav) and takes out of it.
type navDelta struct{ add, drop []string }

// navDeltas is each book's navDelta for a landing from old to now, by book
// folder: a new page is added in the order of nodes' add-page edits, a
// removed page is dropped, and a page moved to another book is dropped from
// the one and added to the other. A move inside a book keeps its entry (nav
// is by page id).
func navDeltas(old, now tree.Pages, nodes []tree.Edit) map[string]*navDelta {
	out := map[string]*navDelta{}
	of := func(book string) *navDelta {
		if out[book] == nil {
			out[book] = &navDelta{}
		}
		return out[book]
	}
	for _, e := range nodes {
		if e.Op == tree.OpAddPage && old[e.Page] == nil && now[e.Page] != nil {
			d := of(now[e.Page].Book)
			if !slices.Contains(d.add, e.Page) {
				d.add = append(d.add, e.Page)
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(old)) {
		o, n := old[id], now[id]
		switch {
		case o == nil:
		case n == nil:
			of(o.Book).drop = append(of(o.Book).drop, id)
		case o.Book != n.Book:
			of(o.Book).drop = append(of(o.Book).drop, id)
			of(n.Book).add = append(of(n.Book).add, id)
		}
	}
	return out
}

// landNav is nav with the pages in d.drop taken out (an entry's children
// stay, in its place) and each page in d.add not already listed appended at
// the top level.
func landNav(nav []books.NavEntry, d navDelta) []books.NavEntry {
	out := dropNav(nav, d.drop)
	listed := navPages(out)
	for _, id := range d.add {
		if !slices.Contains(listed, id) {
			out = append(out, books.NavEntry{Page: id})
			listed = append(listed, id)
		}
	}
	return out
}

// sameNav reports whether a and b are one nav, entry ids and all.
func sameNav(a, b []books.NavEntry) bool {
	return books.NavHash(a) == books.NavHash(b) && slices.Equal(navIDs(a), navIDs(b))
}

// navIDs is nav's entry ids in pre-order.
func navIDs(nav []books.NavEntry) []string {
	var out []string
	for _, e := range nav {
		out = append(out, e.ID)
		out = append(out, navIDs(e.Children)...)
	}
	return out
}

func dropNav(nav []books.NavEntry, drop []string) []books.NavEntry {
	var out []books.NavEntry
	for _, n := range nav {
		kids := dropNav(n.Children, drop)
		if n.Page != "" && slices.Contains(drop, n.Page) {
			out = append(out, kids...)
			continue
		}
		n.Children = kids
		out = append(out, n)
	}
	return out
}

// notReadyReason says what keeps rq from landing, from its stored Check
// (books-lifecycle.md, "Applying"): "" when it is ready.
func notReadyReason(snap TreeSnap, rq books.TreeRequest) string {
	c := rq.Check
	if c == nil {
		return "Check hasn't run on it yet"
	}
	if c.Ready {
		return ""
	}
	var parts []string
	if len(c.Stale) > 0 {
		var where []string
		for _, st := range c.Stale {
			w := st.Page
			if p := snap.AsIs[st.Page]; p != nil {
				w = snap.PagePath(p)
			}
			if w == "" {
				w = "its nav"
			}
			switch {
			case st.Node != "":
				w += " node " + st.Node
			case st.Field != "":
				w += " field " + st.Field
			}
			where = append(where, w)
		}
		parts = append(parts, "its edits are stale: "+strings.Join(where, ", "))
	}
	if len(c.Conflicts) > 0 {
		parts = append(parts, "it conflicts with "+strings.Join(c.Conflicts, ", "))
	}
	if len(c.BlockedBy) > 0 {
		parts = append(parts, "it's blocked by "+strings.Join(c.BlockedBy, ", "))
	}
	if len(c.NotAfter) > 0 {
		parts = append(parts, "it isn't written after "+strings.Join(c.NotAfter, ", "))
	}
	if len(c.DeadLinks) > 0 {
		parts = append(parts, "it has dead links: "+strings.Join(c.DeadLinks, "; "))
	}
	if c.Errors > 0 {
		parts = append(parts, fmt.Sprintf("it has %d Check errors", c.Errors))
	}
	if len(parts) == 0 {
		return "Check doesn't give it ready"
	}
	return strings.Join(parts, "; ")
}

// landTreeSay lands request id: it applies its edits to the as-is pages,
// stores them, follows each touched book's nav, and rebases the other open
// requests onto the result. The caller holds the project's books lock and
// runs Check after. It refuses (409) a request that isn't approved or
// building, or whose Check isn't ready, or whose edits no longer apply, and
// then stores nothing. It answers what to say in the work log about what
// went wrong after the pages were stored ("" for nothing), and the folders
// of the public books whose pages or nav it changed, in order.
func (s *BookRequests) landTreeSay(ctx context.Context, p Project, id string) (string, []string, error) {
	project := string(p.ID)
	snap, err := s.readTreeSnap(ctx, p)
	if err != nil {
		return "", nil, err
	}
	rq, ok := snap.Requests[id]
	if !ok {
		stored, err := s.treeRequest(ctx, p, id)
		if err != nil {
			return "", nil, err
		}
		return "", nil, refuseRequest(http.StatusConflict, "it's %s, not approved", stored.State)
	}
	if rq.State != books.Approved && rq.State != books.Building {
		return "", nil, refuseRequest(http.StatusConflict, "it's %s, not approved", rq.State)
	}
	if why := notReadyReason(snap, rq); why != "" {
		return "", nil, &BookRequestError{Status: http.StatusConflict, Msg: why, Findings: rq.Findings}
	}

	nodes, navEdits := splitNav(rq.Edits)
	now, problems := tree.Apply(snap.AsIs, nodes)
	var stale []string
	for _, pr := range problems {
		where := pr.Page
		if pg := snap.AsIs[pr.Page]; pg != nil {
			where = snap.PagePath(pg)
		}
		if pr.Node != "" {
			where += " node " + pr.Node
		}
		stale = append(stale, where)
	}
	for _, e := range navEdits {
		if e.Base != books.NavHash(snap.bookNav(e.Book)) {
			stale = append(stale, "the nav of "+snap.bookTitle(e.Book))
		}
	}
	if len(stale) > 0 {
		return "", nil, refuseRequest(http.StatusConflict, "its edits are stale: %s", strings.Join(stale, ", "))
	}
	var files []books.File
	for _, e := range nodes {
		if e.Op != tree.OpAddFile {
			continue
		}
		data, err := base64.StdEncoding.DecodeString(e.Data)
		if err != nil {
			return "", nil, refuseRequest(http.StatusConflict, "its file %s isn't base64", e.Path)
		}
		files = append(files, books.File{Path: e.Path, Data: data})
	}
	changed, removed := landedPages(snap.AsIs, now)
	var touched []string
	touch := func(book string) {
		if i := slices.IndexFunc(snap.Books, func(b books.TreeBook) bool { return b.Folder == book }); i >= 0 &&
			snap.Books[i].Public && !slices.Contains(touched, book) {
			touched = append(touched, book)
		}
	}
	for _, pg := range changed {
		touch(pg.Book)
		if o := snap.AsIs[pg.ID]; o != nil {
			touch(o.Book)
		}
	}
	for _, id := range removed {
		touch(snap.AsIs[id].Book)
	}
	for _, e := range navEdits {
		touch(e.Book)
	}

	landed, err := s.Trees.ApplyTree(ctx, project, id, changed, removed, files)
	switch {
	case errors.Is(err, books.ErrInvalid), errors.Is(err, books.ErrState):
		return "", nil, refuseRequest(http.StatusConflict, "the books refuse it: %v", err)
	case err != nil:
		return "", nil, s.storeFailed(err, p.Name, "request "+id)
	}
	rev, err := s.Trees.AsIsRevision(ctx, project)
	if err != nil {
		return s.landedUnread(p, id, err), nil, nil
	}
	var notes []string
	if rq.Standing {
		if _, err := s.Trees.UpdateTreeRequest(ctx, project, id, landed.Version, func(e *books.TreeRequest) error {
			e.Edits, e.Base = nil, rev
			return nil
		}); err != nil {
			s.log().Error("books requests: clearing a standing request after it landed failed", "project", p.Name, "request", id, "error", err.Error())
			notes = append(notes, fmt.Sprintf("Its edits weren't cleared: %v.", err))
		}
	}

	// Each touched book's nav follows its pages.
	deltas := navDeltas(snap.AsIs, now, nodes)
	for _, e := range navEdits {
		if deltas[e.Book] == nil {
			deltas[e.Book] = &navDelta{}
		}
	}
	ids := newTreeIDs(ctx, s.Trees, project)
	next := snap
	next.AsIs, next.Revision = now, rev
	next.Books = slices.Clone(snap.Books)
	for bi, b := range next.Books {
		d := deltas[b.Folder]
		if d == nil {
			continue
		}
		nav := snap.bookNav(b.Folder)
		if ei := slices.IndexFunc(navEdits, func(e tree.Edit) bool { return e.Book == b.Folder }); ei >= 0 {
			nav = navEdits[ei].Nav
		}
		// Entries keep their ids; an entry written before the book's had
		// ids takes its old one, and a new entry gets a fresh one.
		nav, ok := tree.WithNavIDs(tree.CarryNavIDs(b.Nav, landNav(nav, *d)), ids)
		if !ok {
			s.log().Warn("books requests: allocating a landed request's nav ids failed", "project", p.Name, "request", id, "book", b.Folder, "error", fmt.Sprint(ids.Err()))
			notes = append(notes, fmt.Sprintf("Book %s's nav wasn't updated: %v; book_put fixes it.", b.Folder, ids.Err()))
			continue
		}
		if sameNav(nav, b.Nav) {
			continue
		}
		nb := b
		nb.Nav = nav
		if err := s.Trees.PutBook(ctx, project, nb); err != nil {
			s.log().Warn("books requests: storing a landed request's nav failed", "project", p.Name, "request", id, "book", b.Folder, "error", err.Error())
			notes = append(notes, fmt.Sprintf("Book %s's nav wasn't updated: %v; book_put fixes it.", b.Folder, err))
			continue
		}
		next.Books[bi] = nb
	}

	// Every other open request is rebased onto the new books (decision 6).
	next.Requests = maps.Clone(snap.Requests)
	if rq.Standing {
		q := next.Requests[id]
		q.Edits, q.Base = nil, rev
		next.Requests[id] = q
	} else {
		delete(next.Requests, id)
	}
	for _, q := range snap.AllOpen() {
		if q == id {
			continue
		}
		if err := s.rebaseOnto(ctx, project, snap, &next, q, rq, deltas); err != nil {
			s.log().Error("books requests: rebasing a request onto a landed one failed", "project", p.Name, "request", q, "landed", id, "error", err.Error())
			notes = append(notes, fmt.Sprintf("Request %s wasn't moved onto the new books: %v.", q, err))
		}
	}
	if len(notes) > 0 {
		return strings.Join(notes, " "), touched, nil
	}
	return "", touched, nil
}

// landedUnread is the note for a landing whose new revision couldn't be read.
func (s *BookRequests) landedUnread(p Project, id string, err error) string {
	s.log().Error("books requests: reading the revision after a landing failed", "project", p.Name, "request", id, "error", err.Error())
	return fmt.Sprintf("The books' revision couldn't be read after it landed (%v): its nav and the other requests weren't updated; book_put fixes the nav.", err)
}

// bookNav is book's stored nav.
func (s TreeSnap) bookNav(book string) []books.NavEntry {
	for _, b := range s.Books {
		if b.Folder == book {
			return b.Nav
		}
	}
	return nil
}

// rebaseOnto rebases open request q from old's books to next's, where
// request rq has landed, and stores the result with next's
// revision as its base; it then puts it in next, so a request written after
// q reads its after-chain already rebased. old is never changed (decision
// 6: the old base is read over the old edits, the new over the rebased).
func (s *BookRequests) rebaseOnto(ctx context.Context, project string, old TreeSnap, next *TreeSnap, q string, rq books.TreeRequest, deltas map[string]*navDelta) error {
	cur := next.Requests[q]
	nodes, nav := splitNav(cur.Edits)
	var files []tree.Edit
	nodes = slices.DeleteFunc(slices.Clone(nodes), func(e tree.Edit) bool {
		if e.Op == tree.OpAddFile {
			files = append(files, e)
			return true
		}
		return false
	})
	oldBase, _ := old.Base(q)
	newBase, _ := next.Base(q)
	rebased, _ := tree.Rebase(nodes, oldBase, newBase)

	// A nav edit written over the old nav follows the landing's pages, unless the landing set that book's nav itself.
	_, landedNav := splitNav(rq.Edits)
	nav = slices.Clone(nav)
	for i, e := range nav {
		d := deltas[e.Book]
		if d == nil || e.Base != books.NavHash(old.BaseNav(q, e.Book)) {
			continue
		}
		if slices.ContainsFunc(landedNav, func(l tree.Edit) bool { return l.Book == e.Book }) {
			continue
		}
		e.Nav = landNav(e.Nav, *d)
		e.Base = books.NavHash(next.BaseNav(q, e.Book))
		nav[i] = e
	}

	edits := slices.Concat(rebased, files, nav)
	if _, err := s.Trees.UpdateTreeRequest(ctx, project, q, cur.Version, func(e *books.TreeRequest) error {
		e.Edits, e.Base = edits, next.Revision
		return nil
	}); err != nil {
		return err
	}
	cur.Edits, cur.Base = edits, next.Revision
	next.Requests[q] = cur
	return nil
}

// applyDoneTree is applyDone for a request on the block model: under the
// project's lock it lands request id (landTreeSay), as its unit is done, and
// answers what to say in its conversation ("" for nothing): that it applied,
// or, with tell, why it didn't. A failure to read or store is logged.
func (s *BookRequests) applyDoneTree(ctx context.Context, p Project, id string, tell bool) string {
	say, touched := s.applyDoneTreeLocked(ctx, p, id, tell)
	if len(touched) == 0 {
		return say
	}
	if notes := s.publishLanded(ctx, p, touched); notes != "" {
		say += " " + notes
	}
	return say
}

// publishLanded publishes the export of each public book in folders, once the
// project's lock is let go, and answers what to say about each it couldn't
// ("" for nothing): the landing stands either way, and an operator can run
// jam books publish (books.md, "Publishing a public book").
func (s *BookRequests) publishLanded(ctx context.Context, p Project, folders []string) string {
	if s.Publish == nil {
		return ""
	}
	var notes []string
	for _, folder := range folders {
		_, err := s.Publish.Publish(ctx, p, folder)
		switch {
		case err == nil:
		case errors.Is(err, errNoPublish):
			msg := fmt.Sprintf("%s has no publish connection: the %s book's export wasn't published; give its first repos: entry a publish: connection", p.Name, folder)
			s.log().Warn("books requests: " + msg)
			notes = append(notes, msg+".")
		default:
			s.log().Warn("books requests: publishing a public book's export failed", "project", p.Name, "book", folder, "error", err.Error())
			notes = append(notes, fmt.Sprintf("The %s book's export wasn't published: %v; an operator runs jam books publish.", folder, err))
		}
	}
	return strings.Join(notes, " ")
}

// applyDoneTreeLocked is applyDoneTree's landing, under the project's lock,
// and the public books it changed.
func (s *BookRequests) applyDoneTreeLocked(ctx context.Context, p Project, id string, tell bool) (string, []string) {
	unlock, err := s.lock(ctx, p.ID)
	if err != nil {
		s.log().Warn("books requests: applying a done unit's request stopped", "project", p.Name, "request", id, "error", err.Error())
		return "", nil
	}
	defer unlock()
	rq, err := s.Trees.TreeRequest(ctx, string(p.ID), id)
	if err != nil {
		if !errors.Is(err, books.ErrNotFound) {
			s.log().Error("books requests: reading the request failed", "project", p.Name, "request", id, "error", err.Error())
		}
		return "", nil
	}
	if !rq.State.Open() {
		return "", nil
	}
	if rq.State != books.Approved && rq.State != books.Building {
		if tell {
			return fmt.Sprintf("Jam didn't apply request %s when %s was done: it's %s, not approved.", id, id, rq.State), nil
		}
		return "", nil
	}
	note, touched, err := s.landTreeSay(ctx, p, id)
	if err != nil {
		reason := err.Error()
		if _, refused := errors.AsType[*BookRequestError](err); !refused {
			s.log().Warn("books requests: applying a done unit's request failed", "project", p.Name, "request", id, "error", err.Error())
		}
		if tell {
			return fmt.Sprintf("Jam didn't apply request %s when %s was done: %s.", id, id, strings.TrimSuffix(reason, ".")), nil
		}
		return "", nil
	}
	s.recheck(ctx, p)
	say := fmt.Sprintf("Jam applied request %s, as %s is done: its changes are the books' now.", id, id)
	if note != "" {
		say += " " + note
	}
	return say, touched
}

// landDoneUnit lands request id now when its unit is done, and says so in
// its conversation (decisions 4 and 5): after an approval of a spec whose
// unit is already done, and after an edit that settles a building one.
func (s *BookRequests) landDoneUnit(ctx context.Context, p Project, rq books.TreeRequest) {
	u, ok := s.treeUnit(rq)
	if !ok || u.Status != UnitDone {
		return
	}
	if say := s.applyDoneTree(ctx, p, rq.ID, true); say != "" {
		s.post(p, rq.ID, unitFrom(u), say)
	}
}

// unitFrom is who Jam speaks as in u's conversation: the unit's tracker connection, else the unit.
func unitFrom(u UnitState) ident.ID {
	if u.Ref != nil {
		return ident.ID(u.Ref.Connection)
	}
	return ident.ID(u.ID)
}

// TreeApply lands an approved request whose Check is ready, for an
// approver: the app's Apply on the block model.
func (s *BookRequests) TreeApply(ctx context.Context, p Project, w BookWriter, id string) (books.TreeRequest, error) {
	if err := mayApprove(p, w, "apply"); err != nil {
		return books.TreeRequest{}, err
	}
	note := ""
	var touched []string
	err := s.locked(ctx, p, func() error {
		rq, err := s.treeRequest(ctx, p, id)
		if err != nil {
			return err
		}
		if rq.State != books.Approved {
			return refuseRequest(http.StatusConflict, "request %s is %s: Apply applies only an approved request", id, rq.State)
		}
		note, touched, err = s.landTreeSay(ctx, p, id)
		if re, ok := errors.AsType[*BookRequestError](err); ok {
			cp := *re
			cp.Msg = fmt.Sprintf("request %s isn't ready to apply: %s", id, re.Msg)
			return &cp
		}
		return err
	})
	if err != nil {
		return books.TreeRequest{}, err
	}
	move := fmt.Sprintf("applied request %s: its changes are the books' now", id)
	if note != "" {
		move += ". " + strings.TrimSuffix(note, ".")
	}
	if notes := s.publishLanded(ctx, p, touched); notes != "" {
		move += ". " + strings.TrimSuffix(notes, ".")
	}
	return s.changedTree(ctx, p, w, id, move)
}
