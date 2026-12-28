package books

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// memTree is a project's books on the block model (books.md, "The records").
// Everything in it goes in and comes out through copyJSON, as a store on
// Postgres reads a record back, and a stored value is never changed in place.
type memTree struct {
	books    map[string]TreeBook
	pages    map[string]tree.Page
	history  map[string][]pageRev // by page id, oldest first
	files    map[string][]byte    // by "folder/path"
	requests map[string]TreeRequest
	findings []Finding // the project's, joined; a request's come from here
}

// pageRev is a page as the as-is revision had it; a nil page is a removal.
type pageRev struct {
	revision int
	page     *tree.Page
}

var _ TreeStore = (*Mem)(nil)
var _ FileLinksMigrator = (*Mem)(nil)

func newMemTree() *memTree {
	return &memTree{books: map[string]TreeBook{}, pages: map[string]tree.Page{}, history: map[string][]pageRev{},
		files: map[string][]byte{}, requests: map[string]TreeRequest{}}
}

// clone is a copy of t that no later write to t changes.
func (t *memTree) clone() *memTree {
	if t == nil {
		return nil
	}
	c := *t
	c.books, c.pages, c.files, c.requests = maps.Clone(t.books), maps.Clone(t.pages), maps.Clone(t.files), maps.Clone(t.requests)
	c.history = make(map[string][]pageRev, len(t.history))
	for id, h := range t.history {
		c.history[id] = slices.Clip(h)
	}
	c.findings = slices.Clip(t.findings)
	return &c
}

// refuseTree is ErrModel when the project's books are on the block model: the
// marks writes' answer. It takes a nil project, which has no model yet.
func (p *memProject) refuseTree() error {
	if p != nil && p.model == ModelTree {
		return ErrModel
	}
	return nil
}

// treeProject is the project, ErrNotFound with no book set and ErrModel on marks.
func (m *Mem) treeProject(project string) (*memProject, error) {
	p := m.projects[project]
	switch {
	case p == nil:
		return nil, ErrNotFound
	case p.model != ModelTree:
		return nil, ErrModel
	}
	return p, nil
}

// treeRead runs read on the project's tree, with m.mu held.
func treeRead[T any](m *Mem, project string, read func(p *memProject) (T, error)) (T, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.treeProject(project)
	if err != nil {
		var zero T
		return zero, err
	}
	return read(p)
}

// ViewTree implements TreeStore: read reads a copy of the project, taken at once.
func (m *Mem) ViewTree(_ context.Context, project string, read func(TreeReader) error) error {
	return read(m.snapshot(project))
}

// Model implements TreeReader.
func (m *Mem) Model(_ context.Context, project string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[project]
	if p == nil {
		return "", ErrNotFound
	}
	if p.model == ModelTree {
		return ModelTree, nil
	}
	return ModelMarks, nil
}

// TreeBooks implements TreeReader.
func (m *Mem) TreeBooks(_ context.Context, project string) ([]TreeBook, error) {
	return treeRead(m, project, func(p *memProject) ([]TreeBook, error) {
		var out []TreeBook
		for _, b := range p.tree.books {
			out = append(out, copyTree(b))
		}
		slices.SortFunc(out, func(a, b TreeBook) int { return cmp.Compare(a.Folder, b.Folder) })
		return out, nil
	})
}

// TreePages implements TreeReader.
func (m *Mem) TreePages(_ context.Context, project, folder string) ([]tree.Page, error) {
	return treeRead(m, project, func(p *memProject) ([]tree.Page, error) {
		if _, ok := p.tree.books[folder]; !ok {
			return nil, ErrNotFound
		}
		var out []tree.Page
		for _, pg := range p.tree.pages {
			if pg.Book == folder {
				out = append(out, copyTree(pg))
			}
		}
		slices.SortFunc(out, func(a, b tree.Page) int { return cmp.Compare(a.Path, b.Path) })
		return out, nil
	})
}

// TreePage implements TreeReader.
func (m *Mem) TreePage(_ context.Context, project, pageID string) (tree.Page, error) {
	return treeRead(m, project, func(p *memProject) (tree.Page, error) {
		pg, ok := p.tree.pages[pageID]
		if !ok {
			return tree.Page{}, ErrNotFound
		}
		return copyTree(pg), nil
	})
}

// TreePagesAt implements TreeReader.
func (m *Mem) TreePagesAt(_ context.Context, project string, revision int) ([]tree.Page, error) {
	return treeRead(m, project, func(p *memProject) ([]tree.Page, error) {
		if revision < 1 || revision > p.revision {
			return nil, ErrNotFound
		}
		var out []tree.Page
		for _, h := range p.tree.history {
			var at *tree.Page
			for _, r := range h {
				if r.revision <= revision {
					at = r.page
				}
			}
			if at != nil {
				out = append(out, copyTree(*at))
			}
		}
		slices.SortFunc(out, func(a, b tree.Page) int { return cmp.Compare(a.ID, b.ID) })
		return out, nil
	})
}

// AsIsRevision implements TreeReader.
func (m *Mem) AsIsRevision(_ context.Context, project string) (int, error) {
	return treeRead(m, project, func(p *memProject) (int, error) { return p.revision, nil })
}

// TreeFiles implements TreeReader.
func (m *Mem) TreeFiles(_ context.Context, project, folder string) ([]File, error) {
	return treeRead(m, project, func(p *memProject) ([]File, error) {
		if _, ok := p.tree.books[folder]; !ok {
			return nil, ErrNotFound
		}
		var out []File
		for path, data := range p.tree.files {
			if rest, ok := strings.CutPrefix(path, folder+"/"); ok {
				out = append(out, File{Path: rest, Data: cloneBytes(data)})
			}
		}
		sortFiles(out)
		return out, nil
	})
}

// TreeRequests implements TreeReader.
func (m *Mem) TreeRequests(_ context.Context, project string) ([]TreeRequest, error) {
	return treeRead(m, project, func(p *memProject) ([]TreeRequest, error) {
		var out []TreeRequest
		for _, r := range p.tree.requests {
			out = append(out, p.treeRequest(r))
		}
		slices.SortFunc(out, func(a, b TreeRequest) int { return cmp.Compare(a.ID, b.ID) })
		return out, nil
	})
}

// TreeRequest implements TreeReader.
func (m *Mem) TreeRequest(_ context.Context, project, id string) (TreeRequest, error) {
	return treeRead(m, project, func(p *memProject) (TreeRequest, error) {
		r, ok := p.tree.requests[id]
		if !ok {
			return TreeRequest{}, ErrNotFound
		}
		return p.treeRequest(r), nil
	})
}

// TreeSpec implements TreeReader.
func (m *Mem) TreeSpec(_ context.Context, project, unit string) (TreeRequest, error) {
	return treeRead(m, project, func(p *memProject) (TreeRequest, error) {
		for _, r := range p.tree.requests {
			if unit != "" && r.Unit == unit {
				return p.treeRequest(r), nil
			}
		}
		return TreeRequest{}, ErrNotFound
	})
}

// TreeFindings implements TreeReader.
func (m *Mem) TreeFindings(_ context.Context, project string) ([]Finding, error) {
	return treeRead(m, project, func(p *memProject) ([]Finding, error) {
		out := slices.Clone(p.tree.findings)
		slices.SortStableFunc(out, func(a, b Finding) int {
			return cmp.Or(cmp.Compare(a.Request, b.Request), cmp.Compare(a.Page, b.Page), cmp.Compare(a.Node, b.Node))
		})
		return out, nil
	})
}

// treeRequest is r with its findings, copied.
func (p *memProject) treeRequest(r TreeRequest) TreeRequest {
	r = copyTree(r)
	r.Findings = FindingsOf(p.tree.findings, r.ID)
	return r
}

// CreateBookSet implements TreeStore.
func (m *Mem) CreateBookSet(_ context.Context, project string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.projects[project] != nil {
		return ErrExists
	}
	m.projects[project] = &memProject{model: ModelTree, nextID: 1, tree: newMemTree(),
		books: map[string]*memBook{}, requests: map[string]Request{}}
	return nil
}

// PutBook implements TreeStore.
func (m *Mem) PutBook(_ context.Context, project string, b TreeBook) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.treeProject(project)
	if err != nil {
		return err
	}
	var pages []tree.Page
	for _, pg := range p.tree.pages {
		if pg.Book == b.Folder {
			pages = append(pages, tree.Page{ID: pg.ID, Book: pg.Book, Path: pg.Path})
		}
	}
	if err := ValidateTree([]TreeBook{b}, pages, nil, nil); err != nil {
		return err
	}
	p.tree.books[b.Folder] = copyTree(b)
	return nil
}

// NextIDs implements TreeStore.
func (m *Mem) NextIDs(_ context.Context, project string, n int) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.treeProject(project)
	if err != nil {
		return nil, err
	}
	if n < 1 || n > MaxNextIDs {
		return nil, fmt.Errorf("%w: %d ids asked for, want 1 to %d", ErrInvalid, n, MaxNextIDs)
	}
	ids := make([]string, n)
	for i := range ids {
		ids[i] = "n" + strconv.FormatInt(p.nextID, 36)
		p.nextID++
	}
	return ids, nil
}

// CreateTreeRequest implements TreeStore.
func (m *Mem) CreateTreeRequest(_ context.Context, project string, r TreeRequest) (TreeRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.treeProject(project)
	if err != nil {
		return TreeRequest{}, err
	}
	if err := ValidateTree(nil, nil, nil, []TreeRequest{r}); err != nil {
		return TreeRequest{}, err
	}
	if _, ok := p.tree.requests[r.ID]; ok {
		return TreeRequest{}, ErrExists
	}
	if r.Unit != "" && p.hasUnit(r.Unit) {
		return TreeRequest{}, ErrExists
	}
	r.State, r.Version, r.Standing, r.Check, r.Findings = Draft, 1, false, nil, nil
	p.tree.requests[r.ID] = copyTree(r)
	return p.treeRequest(r), nil
}

// hasUnit reports whether a tree request is on unit.
func (p *memProject) hasUnit(unit string) bool {
	for _, r := range p.tree.requests {
		if r.Unit == unit {
			return true
		}
	}
	return false
}

// UpdateTreeRequest implements TreeStore.
func (m *Mem) UpdateTreeRequest(_ context.Context, project, id string, version int, edit func(*TreeRequest) error) (TreeRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.treeProject(project)
	if err != nil {
		return TreeRequest{}, err
	}
	r, ok := p.tree.requests[id]
	switch {
	case !ok:
		return TreeRequest{}, ErrNotFound
	case !r.State.Open():
		return TreeRequest{}, ErrState
	case r.Version != version:
		return TreeRequest{}, ErrVersion
	}
	e := copyTree(r)
	if err := edit(&e); err != nil {
		return TreeRequest{}, err
	}
	if e.State != r.State && !CanSet(r.State, e.State) {
		return TreeRequest{}, ErrState
	}
	// What the store owns stays as it was.
	e.ID, e.Unit, e.Version, e.Author, e.Standing, e.Check, e.Findings = r.ID, r.Unit, r.Version+1, r.Author, r.Standing, r.Check, nil
	p.tree.requests[id] = copyTree(e)
	return p.treeRequest(e), nil
}

// SetTreeRequestState implements TreeStore.
func (m *Mem) SetTreeRequestState(_ context.Context, project, id string, s State) (TreeRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.treeProject(project)
	if err != nil {
		return TreeRequest{}, err
	}
	r, ok := p.tree.requests[id]
	switch {
	case !ok:
		return TreeRequest{}, ErrNotFound
	case !CanSet(r.State, s) && !(s == Removed && CanMove(r.State, s)):
		return TreeRequest{}, ErrState
	}
	r.State = s
	p.tree.requests[id] = r
	return p.treeRequest(r), nil
}

// ApplyTree implements TreeStore.
func (m *Mem) ApplyTree(_ context.Context, project, id string, pages []tree.Page, removed []string, files []File) (TreeRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.treeProject(project)
	if err != nil {
		return TreeRequest{}, err
	}
	r, ok := p.tree.requests[id]
	switch {
	case !ok:
		return TreeRequest{}, ErrNotFound
	case !CanMove(r.State, Applied):
		return TreeRequest{}, ErrState
	}
	if err := CheckLanding(p.tree.bookList(), p.tree.pageList(), pages, removed, files); err != nil {
		return TreeRequest{}, err
	}
	p.revision++
	for _, id := range removed {
		if _, ok := p.tree.pages[id]; ok {
			delete(p.tree.pages, id)
			p.tree.history[id] = append(p.tree.history[id], pageRev{revision: p.revision})
		}
	}
	for _, pg := range pages {
		pg = copyTree(pg)
		p.tree.pages[pg.ID] = pg
		p.tree.history[pg.ID] = append(p.tree.history[pg.ID], pageRev{revision: p.revision, page: &pg})
	}
	for _, f := range files {
		p.tree.files[f.Path] = cloneBytes(f.Data)
	}
	if !r.Standing {
		r.State = Applied
		p.tree.requests[id] = r
	}
	return p.treeRequest(r), nil
}

// SetTreeCheck implements TreeStore.
func (m *Mem) SetTreeCheck(_ context.Context, project string, findings []Finding, states map[string]status.Request) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.treeProject(project)
	if err != nil {
		return err
	}
	p.tree.setCheck(findings, states)
	return nil
}

// bookList and pageList are the books and pages, unordered, for CheckLanding.
func (t *memTree) bookList() []TreeBook  { return slices.Collect(maps.Values(t.books)) }
func (t *memTree) pageList() []tree.Page { return slices.Collect(maps.Values(t.pages)) }

// setCheck stores the findings and each request's Check state.
func (t *memTree) setCheck(findings []Finding, states map[string]status.Request) {
	t.findings = slices.Clone(findings)
	for id, r := range t.requests {
		r.Check = nil
		if st, ok := states[id]; ok {
			r.Check = &st
		}
		t.requests[id] = copyTree(r)
	}
}

// SwitchToTree implements TreeStore.
func (m *Mem) SwitchToTree(_ context.Context, project string, books []TreeBook, pages []tree.Page, files []File, requests []TreeRequest) error {
	if err := ValidateTree(books, pages, files, requests); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[project]
	switch {
	case p == nil:
		return ErrNotFound
	case p.model == ModelTree:
		return ErrModel
	}
	t := newMemTree()
	for _, b := range books {
		t.books[b.Folder] = copyTree(b)
	}
	for _, pg := range pages {
		pg = copyTree(pg)
		t.pages[pg.ID] = pg
		t.history[pg.ID] = []pageRev{{revision: 1, page: &pg}}
	}
	for _, f := range files {
		t.files[f.Path] = cloneBytes(f.Data)
	}
	for _, r := range requests {
		t.findings = append(t.findings, r.Findings...)
		r.Findings = nil
		t.requests[r.ID] = copyTree(r)
	}
	p.model, p.tree, p.revision = ModelTree, t, 1
	p.nextID = max(p.nextID, MaxTreeID(pages, requests)+1, 1)
	return nil
}

// copyTree deep-copies a stored tree record through JSON (copyJSON).
func copyTree[T any](v T) T {
	var out T
	copyJSON(v, &out)
	return out
}

// FillPageAliases fills the project's aliases from its pages as they are,
// as the migration that makes book_page_aliases fills it on Postgres, for
// tests of what reads them. It replaces any the project had.
func (m *Mem) FillPageAliases(project string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.treeProject(project)
	if err != nil {
		return err
	}
	var out []PageAlias
	for _, pg := range p.tree.pages {
		out = append(out, PageAlias{Folder: pg.Book, Path: strings.TrimSuffix(pg.Path, ".md"), Label: pg.Label, Page: pg.ID})
	}
	p.aliases = out
	return nil
}

// PageAlias implements TreeStore.
func (m *Mem) PageAlias(_ context.Context, project, folder, path string) (string, error) {
	return m.pageAlias(project, func(a PageAlias) bool { return a.Folder == folder && a.Path == path })
}

// PageAliasByLabel implements TreeStore.
func (m *Mem) PageAliasByLabel(_ context.Context, project, label string) (string, error) {
	return m.pageAlias(project, func(a PageAlias) bool { return a.Label == label })
}

// pageAlias is the first page id, by byte, of the project's aliases that match.
func (m *Mem) pageAlias(project string, match func(PageAlias) bool) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []string
	if p := m.projects[project]; p != nil {
		for _, a := range p.aliases {
			if match(a) {
				ids = append(ids, a.Page)
			}
		}
	}
	if len(ids) == 0 {
		return "", ErrNotFound
	}
	return slices.Min(ids), nil
}

// MarkFileLinksPageRelative marks the project's tree as stored before
// COV-1080, its file links read from their page's folder, as the migration
// that adds book_sets.page_relative_file_links marks every tree project on
// Postgres, for tests of MoveFileLinksToRoot.
func (m *Mem) MarkFileLinksPageRelative(project string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.treeProject(project)
	if err != nil {
		return err
	}
	p.pageRelative = true
	return nil
}

// MoveFileLinksToRoot implements FileLinksMigrator.
func (m *Mem) MoveFileLinksToRoot(context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var moved []string
	for _, id := range slices.Sorted(maps.Keys(m.projects)) {
		p := m.projects[id]
		if p.model != ModelTree || !p.pageRelative {
			continue
		}
		t := p.tree.clone()
		pages := copyTree(slices.SortedFunc(maps.Values(t.pages), func(a, b tree.Page) int { return cmp.Compare(a.ID, b.ID) }))
		var revs []PageRevision
		for _, pid := range slices.Sorted(maps.Keys(t.history)) {
			for _, h := range t.history[pid] {
				revs = append(revs, PageRevision{PageID: pid, Revision: h.revision, Page: copyTree(h.page)})
			}
		}
		slices.SortStableFunc(revs, func(a, b PageRevision) int { return cmp.Compare(a.Revision, b.Revision) })
		reqs := copyTree(slices.SortedFunc(maps.Values(t.requests), func(a, b TreeRequest) int { return cmp.Compare(a.ID, b.ID) }))
		got := FileLinksFromRoot(pages, revs, reqs)
		for _, pg := range got.Pages {
			t.pages[pg.ID] = copyTree(pg)
		}
		for _, rv := range got.Revisions {
			h := slices.Clone(t.history[rv.PageID])
			for i := range h {
				if h[i].revision == rv.Revision {
					pg := copyTree(*rv.Page)
					h[i].page = &pg
				}
			}
			t.history[rv.PageID] = h
		}
		for _, r := range got.Requests {
			t.requests[r.ID] = copyTree(r)
		}
		p.tree, p.pageRelative = t, false
		if !got.Empty() {
			moved = append(moved, id)
		}
	}
	return moved, nil
}
