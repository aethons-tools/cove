package books

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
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

	// The block model (mem_tree.go): model is ModelTree once a project is on it,
	// and then the marks fields above are the rollback, read-only.
	model    string
	nextID   int64
	revision int
	tree     *memTree
	aliases  []PageAlias // FillPageAliases's; never changed in place
	// pageRelative: the tree's file links are still read from their page's
	// folder, as Jam stored them before COV-1080 (MarkFileLinksPageRelative).
	pageRelative bool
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

// SeedRequest stores r as a marks project holds it, with the State, Version,
// Author, Unit and Check r has (Replace makes every request approved,
// at version 1, on no unit), for tests of what the conversion reads from a
// project that was in use. The project needs a set (ErrNotFound otherwise)
// and a request of r's id must not be in it (ErrExists).
func (m *Mem) SeedRequest(project string, r Request) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[project]
	if p == nil {
		return ErrNotFound
	}
	if err := p.refuseTree(); err != nil {
		return err
	}
	if _, ok := p.requests[r.ID]; ok {
		return ErrExists
	}
	if r.State == "" {
		r.State = Draft
	}
	if r.Version == 0 {
		r.Version = 1
	}
	p.requests[r.ID] = copyRequest(r)
	return nil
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

// replace is Replace, with m.mu held and set valid.
func (m *Mem) replace(project string, set Set) bool {
	old := m.projects[project]
	if old == nil {
		old = &memProject{books: map[string]*memBook{}, requests: map[string]Request{}}
	}
	at := m.now().UTC()
	p := &memProject{model: ModelMarks, commit: set.Commit, books: map[string]*memBook{}, requests: map[string]Request{}, mapVersion: old.mapVersion, findings: old.findings}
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

// request is r with its findings, copied.
func (p *memProject) request(r Request) Request {
	r = copyRequest(r)
	r.Findings = FindingsOf(p.findings, r.ID)
	return r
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
