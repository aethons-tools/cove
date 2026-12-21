// Package books holds the records Jam keeps for each project's books,
// requests, and map, and books.Store, which keeps them
// (metafore/books/architecture/usage/jam/books.md, "The records").
//
// A project has zero or more books, zero or more requests, and at most one
// map. An import replaces the whole set at once (Store.Replace); a file gets
// a revision only when its as-is text, or an image's or attachment's bytes,
// changes.
package books

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/metafore/status"
)

// ErrNotFound is a book, file, request, or map the project doesn't have.
var ErrNotFound = errors.New("books: not found")

// AsIs is a page's as-is text: its text with every request anchor stripped,
// as protophor's strip strips them. A store takes it as a dependency.
type AsIs func(page string) string

// Book is one book of a project: a folder under metafore/books/.
type Book struct {
	Name   string // book.yml's name, such as "jam"
	Folder string // its folder under metafore/books/, such as "help"
	Config []byte // book.yml
	Label  string // book.yml's label, such as "arch/"; "" when it has none
}

// File is one file of a book (a page, a nav.md, an image, or an
// attachment), or one new file of a request.
type File struct {
	Path string // in the book, or, for a request, under metafore/books/
	Data []byte // as imported: a page's text holds the open requests' anchors
}

// Revision is one version of a file's as-is text, or of an image's or
// attachment's bytes.
type Revision struct {
	N      int       // from 1, in the order they were made
	Commit string    // the commit it was imported from
	At     time.Time // when it was imported
	Data   []byte
}

// Request is one request: a directory under metafore/requests/.
type Request struct {
	ID     string          // its directory's name, such as "COV-1000"
	Config []byte          // request.yml
	Files  []File          // its new files, by their paths under metafore/books/
	State  *status.Request // its Check state, as status.Requests holds it; nil when the import carried none
}

// Map is the project's map.yml, parsed, with the commit it was imported
// from.
type Map struct {
	Map    status.Map
	Commit string
}

// BookFiles is a book and its files, as a Set holds them.
type BookFiles struct {
	Book
	Files []File
}

// Set is a project's whole set of books, requests, and map, as one import
// carries them.
type Set struct {
	Commit   string // the commit it was imported from
	Books    []BookFiles
	Requests []Request
	Map      *status.Map // nil: the project has no map
}

// Store keeps each project's books, requests, and map. A project is its id.
// Lists come sorted: books by folder, files by path, requests by id, and
// revisions oldest first.
type Store interface {
	// Replace replaces the project's whole set with set, in one step: a
	// book, file, or request set doesn't hold is gone (a file's revisions
	// with it), and a file whose as-is text or bytes differ from its latest
	// revision gets a new one, recorded with set.Commit. changed reports
	// whether any record changed besides the commit; importing the same
	// tree twice changes nothing.
	Replace(ctx context.Context, project string, set Set) (changed bool, err error)
	// Commit is the commit of the project's last import (ErrNotFound when
	// it has none).
	Commit(ctx context.Context, project string) (string, error)
	// Books lists the project's books.
	Books(ctx context.Context, project string) ([]Book, error)
	// Files lists a book's files, by its folder (ErrNotFound for a book the
	// project doesn't have).
	Files(ctx context.Context, project, folder string) ([]File, error)
	// File is one file of a book, by its folder and path.
	File(ctx context.Context, project, folder, path string) (File, error)
	// Revisions lists a file's revisions (ErrNotFound for a file the
	// project doesn't have).
	Revisions(ctx context.Context, project, folder, path string) ([]Revision, error)
	// Requests lists the project's requests.
	Requests(ctx context.Context, project string) ([]Request, error)
	// Request is one request, by its id.
	Request(ctx context.Context, project, id string) (Request, error)
	// Map is the project's map (ErrNotFound when it has none).
	Map(ctx context.Context, project string) (Map, error)
}

// IsPage reports whether a file is Markdown (a page or a nav.md), whose
// revisions are of its as-is text.
func IsPage(path string) bool { return strings.HasSuffix(path, ".md") }

// RevisionData is what a file's revision holds: a page's as-is text, or the
// file's bytes.
func RevisionData(asIs AsIs, path string, data []byte) []byte {
	if IsPage(path) {
		return []byte(asIs(string(data)))
	}
	return data
}

// Hash is the hex SHA-256 of data, as stores compare files and revisions by.
func Hash(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// Check reports what makes set one a store can't hold: no commit, a book
// with no folder or name, a folder, a path in one book, or a request id
// given twice, or a file or request with no path or id.
func Check(set Set) error {
	if set.Commit == "" {
		return errors.New("books: a set needs its commit")
	}
	folders := map[string]bool{}
	for _, b := range set.Books {
		if b.Folder == "" || b.Name == "" || strings.Contains(b.Folder, "/") {
			return fmt.Errorf("books: book %q (folder %q) needs a name and a folder", b.Name, b.Folder)
		}
		if folders[b.Folder] {
			return fmt.Errorf("books: book folder %q given twice", b.Folder)
		}
		folders[b.Folder] = true
		if err := checkFiles(b.Files); err != nil {
			return fmt.Errorf("books: book %q: %w", b.Folder, err)
		}
	}
	ids := map[string]bool{}
	for _, r := range set.Requests {
		if r.ID == "" || strings.Contains(r.ID, "/") {
			return fmt.Errorf("books: request id %q isn't one", r.ID)
		}
		if ids[r.ID] {
			return fmt.Errorf("books: request %q given twice", r.ID)
		}
		ids[r.ID] = true
		if err := checkFiles(r.Files); err != nil {
			return fmt.Errorf("books: request %q: %w", r.ID, err)
		}
	}
	return nil
}

func checkFiles(files []File) error {
	paths := map[string]bool{}
	for _, f := range files {
		if f.Path == "" {
			return errors.New("a file has no path")
		}
		if paths[f.Path] {
			return fmt.Errorf("file %q given twice", f.Path)
		}
		paths[f.Path] = true
	}
	return nil
}

// SameBook reports whether two books' records are the same.
func SameBook(a, b Book) bool {
	return a.Name == b.Name && a.Folder == b.Folder && a.Label == b.Label && bytes.Equal(a.Config, b.Config)
}

// SameRequest reports whether two requests' records are the same, their
// files in any order.
func SameRequest(a, b Request) bool {
	if a.ID != b.ID || !bytes.Equal(a.Config, b.Config) || len(a.Files) != len(b.Files) || !SameJSON(a.State, b.State) {
		return false
	}
	files := make(map[string][]byte, len(a.Files))
	for _, f := range a.Files {
		files[f.Path] = f.Data
	}
	for _, f := range b.Files {
		d, ok := files[f.Path]
		if !ok || !bytes.Equal(d, f.Data) {
			return false
		}
	}
	return true
}

// SameJSON reports whether a and b encode to the same JSON, so a record read
// back from JSON (where an empty list may come back nil) equals the one
// written.
func SameJSON(a, b any) bool {
	ja, err := json.Marshal(a)
	if err != nil {
		return false
	}
	jb, err := json.Marshal(b)
	if err != nil {
		return false
	}
	return bytes.Equal(normJSON(ja), normJSON(jb))
}

// normJSON makes an empty list and null the same.
func normJSON(j []byte) []byte {
	var v any
	if err := json.Unmarshal(j, &v); err != nil {
		return j
	}
	v = dropEmpty(v)
	out, _ := json.Marshal(v)
	return out
}

func dropEmpty(v any) any {
	switch t := v.(type) {
	case []any:
		if len(t) == 0 {
			return nil
		}
		for i := range t {
			t[i] = dropEmpty(t[i])
		}
	case map[string]any:
		for k := range t {
			t[k] = dropEmpty(t[k])
		}
	}
	return v
}
