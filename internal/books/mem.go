package books

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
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
	commit   string
	books    map[string]*memBook // by folder
	requests map[string]Request
	m        *status.Map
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

// Replace implements Store.
func (m *Mem) Replace(_ context.Context, project string, set Set) (bool, error) {
	if err := Check(set); err != nil {
		return false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	old := m.projects[project]
	if old == nil {
		old = &memProject{books: map[string]*memBook{}, requests: map[string]Request{}}
	}
	at := m.now().UTC()
	p := &memProject{commit: set.Commit, books: map[string]*memBook{}, requests: map[string]Request{}}
	changed := len(old.books) != len(set.Books) || len(old.requests) != len(set.Requests) || !SameJSON(old.m, set.Map)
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
			nf := &memFile{data: bytes.Clone(f.Data)}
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
				nf.revs = append(slices.Clip(nf.revs), Revision{N: n + 1, Commit: set.Commit, At: at, Data: bytes.Clone(rev)})
			}
			nb.files[f.Path] = nf
		}
		p.books[b.Folder] = nb
	}
	for _, r := range set.Requests {
		if or, ok := old.requests[r.ID]; !ok || !SameRequest(or, r) {
			changed = true
		}
		p.requests[r.ID] = copyRequest(r)
	}
	if set.Map != nil {
		p.m = copyMap(set.Map)
	}
	m.projects[project] = p
	return changed, nil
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
	m.mu.Lock()
	defer m.mu.Unlock()
	b := m.book(project, folder)
	if b == nil {
		return nil, ErrNotFound
	}
	out := make([]File, 0, len(b.files))
	for path, f := range b.files {
		out = append(out, File{Path: path, Data: bytes.Clone(f.data)})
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
	return File{Path: path, Data: bytes.Clone(f.data)}, nil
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
		r.Data = bytes.Clone(r.Data)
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
		out = append(out, copyRequest(r))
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
	return copyRequest(r), nil
}

// Map implements Store.
func (m *Mem) Map(_ context.Context, project string) (Map, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[project]
	if p == nil || p.m == nil {
		return Map{}, ErrNotFound
	}
	return Map{Map: *copyMap(p.m), Commit: p.commit}, nil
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
	b.Config = bytes.Clone(b.Config)
	return b
}

func copyRequest(r Request) Request {
	r.Config = bytes.Clone(r.Config)
	files := make([]File, len(r.Files))
	for i, f := range r.Files {
		files[i] = File{Path: f.Path, Data: bytes.Clone(f.Data)}
	}
	sortFiles(files)
	r.Files = files
	if r.State != nil {
		var s status.Request
		copyJSON(r.State, &s)
		r.State = &s
	}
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
