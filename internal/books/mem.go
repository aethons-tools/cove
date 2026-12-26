package books

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/metafore/status"
)

// Mem is the in-memory Store, for tests.
type Mem struct {
	asIs AsIs
	now  func() time.Time

	mu       sync.Mutex
	projects map[string]*memProject
}

type memProject struct {
	commit     string
	books      map[string]*memBook // by folder
	requests   map[string]Request  // with no findings: Findings comes from findings
	m          *status.Map
	mapYAML    []byte
	mapVersion int
	findings   []Finding
	cursors    map[string]string // by copy

	// The block model (mem_tree.go): model is ModelTree once a project is on it,
	// and then the marks fields above are the rollback, read-only.
	model    string
	nextID   int64
	revision int
	tree     *memTree
}

type memBook struct {
	book  Book
	files map[string]*memFile // by path
}

type memFile struct {
	data []byte
	revs []Revision
}

var _ Store = (*Mem)(nil)

// NewMem returns an empty store that takes a page's as-is text from asIs.
func NewMem(asIs AsIs) *Mem {
	return &Mem{asIs: asIs, now: time.Now, projects: map[string]*memProject{}}
}

// View implements Store: read reads a copy of the project, taken at once.
func (m *Mem) View(_ context.Context, project string, read func(Reader) error) error {
	return read(m.snapshot(project))
}

// snapshot is a store holding a copy of the project, taken at once.
func (m *Mem) snapshot(project string) *Mem {
	m.mu.Lock()
	defer m.mu.Unlock()
	snap := &Mem{asIs: m.asIs, now: m.now, projects: map[string]*memProject{}}
	if p := m.projects[project]; p != nil {
		snap.projects[project] = p.clone()
	}
	return snap
}

// clone is a copy of p that no later write to p changes.
func (p *memProject) clone() *memProject {
	c := *p
	c.books = make(map[string]*memBook, len(p.books))
	for folder, b := range p.books {
		nb := &memBook{book: b.book, files: make(map[string]*memFile, len(b.files))}
		for path, f := range b.files {
			nb.files[path] = &memFile{data: f.data, revs: slices.Clip(f.revs)}
		}
		c.books[folder] = nb
	}
	c.requests = maps.Clone(p.requests)
	c.findings = slices.Clip(p.findings)
	c.cursors = maps.Clone(p.cursors)
	c.tree = p.tree.clone()
	return &c
}

// Replace implements Store.
func (m *Mem) Replace(_ context.Context, project string, set Set) (bool, error) {
	if err := Validate(set); err != nil {
		return false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.projects[project].refuseTree(); err != nil {
		return false, err
	}
	return m.replace(project, set), nil
}

// ReplaceChecked implements Store.
func (m *Mem) ReplaceChecked(_ context.Context, project string, set Set, findings []Finding, states map[string]status.Request) (bool, error) {
	if err := Validate(set); err != nil {
		return false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.projects[project].refuseTree(); err != nil {
		return false, err
	}
	changed := m.replace(project, set)
	m.projects[project].setCheck(findings, states)
	return changed, nil
}

// replace is Replace, with m.mu held and set valid.
func (m *Mem) replace(project string, set Set) bool {
	old := m.projects[project]
	if old == nil {
		old = &memProject{books: map[string]*memBook{}, requests: map[string]Request{}}
	}
	at := m.now().UTC()
	p := &memProject{model: ModelMarks, commit: set.Commit, books: map[string]*memBook{}, requests: map[string]Request{}, mapVersion: old.mapVersion, findings: old.findings, cursors: old.cursors}
	if set.Map == nil {
		set.MapYAML = nil
	}
	mapChanged := !SameJSON(old.m, set.Map) || !bytes.Equal(old.mapYAML, set.MapYAML)
	changed := len(old.books) != len(set.Books) || len(old.requests) != len(set.Requests) || mapChanged
	for _, b := range set.Books {
		ob := old.books[b.Folder]
		nb := &memBook{book: copyBook(b.Book), files: map[string]*memFile{}}
		if ob == nil || !SameBook(ob.book, b.Book) || len(ob.files) != len(b.Files) {
			changed = true
		}
		for _, f := range b.Files {
			var of *memFile
			if ob != nil {
				of = ob.files[f.Path]
			}
			nf := &memFile{data: cloneBytes(f.Data)}
			if of != nil {
				nf.revs = of.revs
				if !bytes.Equal(of.data, f.Data) {
					changed = true
				}
			} else {
				changed = true
			}
			rev := RevisionData(m.asIs, f.Path, f.Data)
			if n := len(nf.revs); n == 0 || !bytes.Equal(nf.revs[n-1].Data, rev) {
				nf.revs = append(slices.Clip(nf.revs), Revision{N: n + 1, Commit: set.Commit, At: at, Data: cloneBytes(rev)})
			}
			nb.files[f.Path] = nf
		}
		p.books[b.Folder] = nb
	}
	for _, r := range set.Requests {
		r = Imported(r)
		r.Unit = old.requests[r.ID].Unit
		if or, ok := old.requests[r.ID]; !ok || !SameRequest(or, r) {
			changed = true
		}
		p.requests[r.ID] = copyRequest(r)
	}
	if set.Map != nil {
		p.m = copyMap(set.Map)
		p.mapYAML = cloneBytes(set.MapYAML)
	}
	if mapChanged {
		p.mapVersion++
	}
	m.projects[project] = p
	return changed
}

// Commit implements Store.
func (m *Mem) Commit(_ context.Context, project string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[project]
	if p == nil {
		return "", ErrNotFound
	}
	return p.commit, nil
}

// Books implements Store.
func (m *Mem) Books(_ context.Context, project string) ([]Book, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[project]
	if p == nil {
		return nil, nil
	}
	out := make([]Book, 0, len(p.books))
	for _, b := range p.books {
		out = append(out, copyBook(b.book))
	}
	slices.SortFunc(out, func(a, b Book) int { return cmp.Compare(a.Folder, b.Folder) })
	return out, nil
}

// Files implements Store.
func (m *Mem) Files(_ context.Context, project, folder string) ([]File, error) {
	return m.files(project, folder, func(string) bool { return true })
}

// Pages implements Store.
func (m *Mem) Pages(_ context.Context, project, folder string) ([]File, error) {
	return m.files(project, folder, IsPage)
}

// files lists a book's files, each with its data when withData(path).
func (m *Mem) files(project, folder string, withData func(path string) bool) ([]File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b := m.book(project, folder)
	if b == nil {
		return nil, ErrNotFound
	}
	out := make([]File, 0, len(b.files))
	for path, f := range b.files {
		nf := File{Path: path}
		if withData(path) {
			nf.Data = cloneBytes(f.data)
		}
		out = append(out, nf)
	}
	sortFiles(out)
	return out, nil
}

// File implements Store.
func (m *Mem) File(_ context.Context, project, folder, path string) (File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := m.file(project, folder, path)
	if f == nil {
		return File{}, ErrNotFound
	}
	return File{Path: path, Data: cloneBytes(f.data)}, nil
}

// Revisions implements Store.
func (m *Mem) Revisions(_ context.Context, project, folder, path string) ([]Revision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := m.file(project, folder, path)
	if f == nil {
		return nil, ErrNotFound
	}
	out := make([]Revision, len(f.revs))
	for i, r := range f.revs {
		r.Data = cloneBytes(r.Data)
		out[i] = r
	}
	return out, nil
}

// Requests implements Store.
func (m *Mem) Requests(_ context.Context, project string) ([]Request, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[project]
	if p == nil {
		return nil, nil
	}
	out := make([]Request, 0, len(p.requests))
	for _, r := range p.requests {
		out = append(out, p.request(r))
	}
	slices.SortFunc(out, func(a, b Request) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

// Request implements Store.
func (m *Mem) Request(_ context.Context, project, id string) (Request, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[project]
	if p == nil {
		return Request{}, ErrNotFound
	}
	r, ok := p.requests[id]
	if !ok {
		return Request{}, ErrNotFound
	}
	return p.request(r), nil
}

// Spec implements Store.
func (m *Mem) Spec(_ context.Context, project, unit string) (Request, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.projects[project]; p != nil && unit != "" {
		if r, ok := p.spec(unit); ok {
			return p.request(r), nil
		}
	}
	return Request{}, ErrNotFound
}

// spec is the request on unit.
func (p *memProject) spec(unit string) (Request, bool) {
	for _, r := range p.requests {
		if r.Unit == unit {
			return r, true
		}
	}
	return Request{}, false
}

// Map implements Store.
func (m *Mem) Map(_ context.Context, project string) (Map, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[project]
	if p == nil || p.m == nil {
		return Map{}, ErrNotFound
	}
	return Map{Map: *copyMap(p.m), YAML: cloneBytes(p.mapYAML), Version: p.mapVersion, Commit: p.commit}, nil
}

// MapVersion implements Store.
func (m *Mem) MapVersion(_ context.Context, project string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[project]
	if p == nil {
		return 0, ErrNotFound
	}
	return p.mapVersion, nil
}

// Findings implements Store.
func (m *Mem) Findings(_ context.Context, project string) ([]Finding, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[project]
	if p == nil {
		return nil, nil
	}
	return slices.Clone(p.findings), nil
}

// CopyCursor implements Store.
func (m *Mem) CopyCursor(_ context.Context, project, copy string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[project]
	if p == nil {
		return "", ErrNotFound
	}
	return p.cursors[copy], nil
}

// SetCopyCursor implements Store.
func (m *Mem) SetCopyCursor(_ context.Context, project, copy, commit string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[project]
	if p == nil {
		return ErrNotFound
	}
	if err := p.refuseTree(); err != nil {
		return err
	}
	if p.cursors == nil {
		p.cursors = map[string]string{}
	}
	p.cursors[copy] = commit
	return nil
}

// CreateRequest implements Store.
func (m *Mem) CreateRequest(_ context.Context, project string, r Request) (Request, error) {
	if err := CheckRequest(r); err != nil {
		return Request{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[project]
	if p == nil {
		return Request{}, ErrNotFound
	}
	if err := p.refuseTree(); err != nil {
		return Request{}, err
	}
	if _, ok := p.requests[r.ID]; ok {
		return Request{}, ErrExists
	}
	if _, ok := p.spec(r.Unit); ok && r.Unit != "" {
		return Request{}, ErrExists
	}
	nr := Request{ID: r.ID, Unit: r.Unit, Config: r.Config, Files: r.Files, State: Draft, Version: 1, Author: r.Author}
	p.requests[r.ID] = copyRequest(nr)
	return p.request(nr), nil
}

// UpdateRequest implements Store.
func (m *Mem) UpdateRequest(_ context.Context, project, id string, version int, edit func(*RequestEdit) error) (Request, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, r, err := m.request(project, id)
	if err != nil {
		return Request{}, err
	}
	if !r.State.Open() {
		return Request{}, ErrState
	}
	if r.Version != version {
		return Request{}, ErrVersion
	}
	e := NewRequestEdit(r, func(path string) ([]byte, error) {
		f := p.file(path)
		if f == nil {
			return nil, ErrNotFound
		}
		return cloneBytes(f.data), nil
	}, func(id string) (Request, error) {
		r, ok := p.requests[id]
		if !ok {
			return Request{}, ErrNotFound
		}
		return copyRequest(r), nil
	})
	if err := edit(e); err != nil {
		return Request{}, err
	}
	if e.State != r.State && !CanSet(r.State, e.State) {
		return Request{}, ErrState
	}
	if err := CheckRequest(Request{ID: id, Files: e.Files}); err != nil {
		return Request{}, err
	}
	if err := checkOthers(p, id, e.Requests); err != nil {
		return Request{}, err
	}
	if err := m.writePages(p, e.Pages); err != nil {
		return Request{}, err
	}
	writeOthers(p, e.Requests)
	r.Config, r.Files, r.State, r.Version = e.Config, e.Files, e.State, r.Version+1
	p.requests[id] = copyRequest(r)
	return p.request(r), nil
}

// SetRequestState implements Store.
func (m *Mem) SetRequestState(_ context.Context, project, id string, state State) (Request, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, r, err := m.request(project, id)
	if err != nil {
		return Request{}, err
	}
	if !CanSet(r.State, state) {
		return Request{}, ErrState
	}
	r.State = state
	p.requests[id] = r
	return p.request(r), nil
}

// Apply implements Store.
func (m *Mem) Apply(_ context.Context, project, id string, files []Write, commit string) (Request, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, r, err := m.request(project, id)
	if err != nil {
		return Request{}, err
	}
	if !CanMove(r.State, Applied) {
		return Request{}, ErrState
	}
	if err := CheckWrites(files); err != nil {
		return Request{}, err
	}
	for _, w := range files {
		folder, _, _ := SplitPath(w.Path)
		if p.books[folder] == nil {
			return Request{}, fmt.Errorf("books: %s: %w", w.Path, ErrNotFound)
		}
	}
	at := m.now().UTC()
	for _, w := range files {
		folder, path, _ := SplitPath(w.Path)
		b := p.books[folder]
		if w.Remove {
			delete(b.files, path)
			continue
		}
		f := b.files[path]
		if f == nil {
			f = &memFile{}
			b.files[path] = f
		}
		f.data = cloneBytes(w.Data)
		rev := RevisionData(m.asIs, path, w.Data)
		if n := len(f.revs); n == 0 || !bytes.Equal(f.revs[n-1].Data, rev) {
			f.revs = append(slices.Clip(f.revs), Revision{N: n + 1, Request: id, Commit: commit, At: at, Data: cloneBytes(rev)})
		}
	}
	r.State = Applied
	p.requests[id] = r
	return p.request(r), nil
}

// Remove implements Store.
func (m *Mem) Remove(_ context.Context, project, id string, pages []File, requests []RequestConfig) (Request, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, r, err := m.request(project, id)
	if err != nil {
		return Request{}, err
	}
	if !CanMove(r.State, Removed) {
		return Request{}, ErrState
	}
	if err := checkOthers(p, id, requests); err != nil {
		return Request{}, err
	}
	if err := m.writePages(p, pages); err != nil {
		return Request{}, err
	}
	writeOthers(p, requests)
	r.State = Removed
	p.requests[id] = r
	return p.request(r), nil
}

// Convert implements Store.
func (m *Mem) Convert(_ context.Context, project string, pages []File, requests []Request, findings []Finding, states map[string]status.Request) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[project]
	if p == nil {
		return ErrNotFound
	}
	if err := p.refuseTree(); err != nil {
		return err
	}
	for _, rq := range requests {
		if _, ok := p.requests[rq.ID]; !ok {
			return fmt.Errorf("books: request %s: %w", rq.ID, ErrNotFound)
		}
		if err := CheckRequest(Request{ID: rq.ID, Files: rq.Files}); err != nil {
			return err
		}
	}
	if err := CheckPages(pages); err != nil {
		return err
	}
	for _, pg := range pages {
		f := p.file(pg.Path)
		if f == nil {
			return fmt.Errorf("books: %s: %w", pg.Path, ErrNotFound)
		}
		if !SameConverted(f.revs[len(f.revs)-1].Data, RevisionData(m.asIs, pg.Path, pg.Data)) {
			return fmt.Errorf("books: %s: %w", pg.Path, ErrAsIs)
		}
	}
	at := m.now().UTC()
	for _, pg := range pages {
		f := p.file(pg.Path)
		f.data = cloneBytes(pg.Data)
		rev := RevisionData(m.asIs, pg.Path, pg.Data)
		if n := len(f.revs); !SameAsIs(f.revs[n-1].Data, rev) {
			f.revs = append(slices.Clip(f.revs), Revision{N: n + 1, At: at, Data: cloneBytes(rev)})
		}
	}
	for _, rq := range requests {
		r := p.requests[rq.ID]
		r.Config, r.Files = rq.Config, rq.Files
		p.requests[rq.ID] = copyRequest(r)
	}
	p.setCheck(findings, states)
	return nil
}

// SetMap implements Store.
func (m *Mem) SetMap(_ context.Context, project string, yaml []byte, version int) (Map, error) {
	parsed, err := ParseValidMap(yaml)
	if err != nil {
		return Map{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[project]
	if p == nil {
		return Map{}, ErrNotFound
	}
	if p.mapVersion != version {
		return Map{}, ErrVersion
	}
	p.m, p.mapYAML = parsed, cloneBytes(yaml)
	p.mapVersion++
	return Map{Map: *copyMap(p.m), YAML: cloneBytes(p.mapYAML), Version: p.mapVersion, Commit: p.commit}, nil
}

// SetCheck implements Store.
func (m *Mem) SetCheck(_ context.Context, project string, findings []Finding, states map[string]status.Request) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[project]
	if p == nil {
		return ErrNotFound
	}
	if err := p.refuseTree(); err != nil {
		return err
	}
	p.setCheck(findings, states)
	return nil
}

// setCheck is SetCheck on p, with Mem.mu held.
func (p *memProject) setCheck(findings []Finding, states map[string]status.Request) {
	p.findings = slices.Clone(findings)
	for id, r := range p.requests {
		r.Check = nil
		if st, ok := states[id]; ok {
			r.Check = &st
		}
		p.requests[id] = copyRequest(r)
	}
}

// request is a project's request, ErrNotFound when either is missing.
func (m *Mem) request(project, id string) (*memProject, Request, error) {
	p := m.projects[project]
	if p == nil {
		return nil, Request{}, ErrNotFound
	}
	if err := p.refuseTree(); err != nil {
		return nil, Request{}, err
	}
	r, ok := p.requests[id]
	if !ok {
		return nil, Request{}, ErrNotFound
	}
	return p, r, nil
}

// checkOthers reports a write of other requests that isn't one: a request
// given twice, the request written itself, or one p doesn't have or that
// isn't open.
func checkOthers(p *memProject, self string, others []RequestConfig) error {
	if err := CheckOthers(self, others); err != nil {
		return err
	}
	for _, o := range others {
		r, ok := p.requests[o.ID]
		if !ok {
			return fmt.Errorf("books: request %s: %w", o.ID, ErrNotFound)
		}
		if !r.State.Open() {
			return fmt.Errorf("books: request %s: %w", o.ID, ErrState)
		}
	}
	return nil
}

// writeOthers writes other requests' request.yml, and new files when
// given, raising their versions.
func writeOthers(p *memProject, others []RequestConfig) {
	for _, o := range others {
		r := p.requests[o.ID]
		r.Config, r.Version = cloneBytes(o.Config), r.Version+1
		if o.Files != nil {
			r.Files = o.Files
		}
		p.requests[o.ID] = copyRequest(r)
	}
}

// writePages writes pages into p's books, each keeping its as-is text, or
// nothing when one doesn't.
func (m *Mem) writePages(p *memProject, pages []File) error {
	if err := CheckPages(pages); err != nil {
		return err
	}
	for _, pg := range pages {
		f := p.file(pg.Path)
		if f == nil {
			return fmt.Errorf("books: %s: %w", pg.Path, ErrNotFound)
		}
		if !SameAsIs(f.revs[len(f.revs)-1].Data, RevisionData(m.asIs, pg.Path, pg.Data)) {
			return fmt.Errorf("books: %s: %w", pg.Path, ErrAsIs)
		}
	}
	for _, pg := range pages {
		p.file(pg.Path).data = cloneBytes(pg.Data)
	}
	return nil
}

// request is r with its findings, copied.
func (p *memProject) request(r Request) Request {
	r = copyRequest(r)
	r.Findings = FindingsOf(p.findings, r.ID)
	return r
}

// file is a book file by its path under metafore/books/.
func (p *memProject) file(path string) *memFile {
	folder, path, ok := SplitPath(path)
	if !ok || p.books[folder] == nil {
		return nil
	}
	return p.books[folder].files[path]
}

func (m *Mem) book(project, folder string) *memBook {
	p := m.projects[project]
	if p == nil {
		return nil
	}
	return p.books[folder]
}

func (m *Mem) file(project, folder, path string) *memFile {
	b := m.book(project, folder)
	if b == nil {
		return nil
	}
	return b.files[path]
}

func sortFiles(files []File) {
	slices.SortFunc(files, func(a, b File) int { return cmp.Compare(a.Path, b.Path) })
}

func copyBook(b Book) Book {
	b.Config = cloneBytes(b.Config)
	return b
}

func copyRequest(r Request) Request {
	r.Config = cloneBytes(r.Config)
	files := make([]File, len(r.Files))
	for i, f := range r.Files {
		files[i] = File{Path: f.Path, Data: cloneBytes(f.Data)}
	}
	sortFiles(files)
	r.Files = files
	if r.Check != nil {
		var s status.Request
		copyJSON(r.Check, &s)
		r.Check = &s
	}
	r.Findings = nil
	return r
}

func copyMap(m *status.Map) *status.Map {
	var out status.Map
	copyJSON(m, &out)
	return &out
}

// copyJSON deep-copies in to out through JSON, as a store on Postgres reads
// a record back.
func copyJSON(in, out any) {
	j, err := json.Marshal(in)
	if err != nil {
		panic(err)
	}
	if err := json.Unmarshal(j, out); err != nil {
		panic(err)
	}
}

// cloneBytes copies b, nil when it is empty, as a store on Postgres reads
// an empty bytea column back.
func cloneBytes(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	return bytes.Clone(b)
}
