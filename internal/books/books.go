// Package books holds the records Jam keeps for each project's books,
// requests, and map, and books.Store, which keeps them
// (the architecture book's books.md, "The records").
//
// This is the marks model's store: a project's books and requests as marks
// in its pages' text, which the conversion to the block model (MarksToTree,
// BooksSwitch) reads, and nothing writes but Replace, which tests and the
// conversion's fixtures seed it with. A project has zero or more books, zero
// or more requests, and at most one map; SetMap, which both models share,
// changes the map. A file gets a revision only when its as-is text, or an
// image's or attachment's bytes, changes. The block model's records are
// TreeStore's.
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

// ErrVersion is an edit written against a request's or the map's version
// that isn't the one now: the writer reads it again and redoes the edit.
var ErrVersion = errors.New("books: written against an older version")

// ErrState is a move between two of a request's states that CanMove
// doesn't allow, or an edit to a request in a state that takes none.
var ErrState = errors.New("books: the request can't make that move")

// ErrExists is a new request with the id of one the project has (applied
// and removed requests too).
var ErrExists = errors.New("books: the request exists")

// State is a request's lifecycle state (books-lifecycle.md, "The states").
type State string

// The states a request moves through.
const (
	Draft    State = "draft"    // being written
	Proposed State = "proposed" // ready for review and approval
	Approved State = "approved" // agreed, not yet built
	Building State = "building" // approved, and a unit of its build is in progress
	Applied  State = "applied"  // its text is the as-is text; final
	Removed  State = "removed"  // dropped, its marks taken out; final
)

// CanSet reports whether SetTreeRequestState, or an UpdateTreeRequest edit,
// may move a request from one state to another: a move CanMove allows to a
// state that is open. Only landing or removing a request makes it final.
func CanSet(from, to State) bool { return CanMove(from, to) && to.Open() }

// Open reports whether a request in state s is open: not applied or
// removed.
func (s State) Open() bool { return s != Applied && s != Removed }

// moves are the moves books-lifecycle.md's table lists, by the state they
// leave.
var moves = map[State][]State{
	Draft:    {Proposed, Removed},
	Proposed: {Approved, Removed},
	Approved: {Proposed, Building, Applied, Removed},
	Building: {Applied, Removed},
}

// CanMove reports whether a request may move from one state to another.
func CanMove(from, to State) bool {
	for _, s := range moves[from] {
		if s == to {
			return true
		}
	}
	return false
}

// AsIs is a page's as-is text: its text with every request's marks taken
// out (anchors.StripMarks). A store takes it as a dependency.
type AsIs func(page string) string

// Book is one book of a project: a folder of the books.
type Book struct {
	Name   string // book.yml's name, such as "jam"
	Folder string // its folder, such as "help"
	Config []byte // book.yml
	Label  string // book.yml's label, such as "arch/"; "" when it has none
}

// File is one file of a book (a page, a nav.md, an image, or an
// attachment), or one new file of a request.
type File struct {
	Path string // in the book, or, for a request, with its folder first
	Data []byte // a page's text holds the open requests' marks
}

// Revision is one version of a file's as-is text, or of an image's or
// attachment's bytes.
type Revision struct {
	N       int       // from 1, in the order they were made
	Request string    // the request that made it; "" when Replace did
	Commit  string    // the merge commit that landed the request, or the commit Replace took it from
	At      time.Time // when it was made
	Data    []byte
}

// Request is one request: one of a project's requests. A request
// is a work item's spec (specs.md): Unit is the item's unit.
type Request struct {
	ID       string          // its directory's name, such as "COV-1000"
	Unit     string          // the id of the unit it is the spec of; "" until Jam places it on one (a request Replace set)
	Config   []byte          // request.yml
	Files    []File          // its new files, by their paths, folder first
	State    State           // its lifecycle state; Replace sets a request as Approved
	Version  int             // from 1; each edit raises it
	Author   string          // who created it, such as "user:ada" or "session:j.editor"; "" for a request Replace set
	Check    *status.Request // its Check state, as status.Requests holds it; nil when it has none
	Findings []Finding       // the Check findings about it (Finding.Request is its id)
}

// Map is the project's map.
type Map struct {
	Map     status.Map // the YAML, parsed
	YAML    []byte     // map.yml as written, comments and all
	Version int        // from 1; each change to the map raises it
	Commit  string     // the commit of the project's last Replace
}

// BookFiles is a book and its files, as a Set holds them.
type BookFiles struct {
	Book
	Files []File
}

// Set is a project's whole set of books, requests, and map, as Replace takes it
// carries them.
type Set struct {
	Commit   string // the commit it was taken from
	Books    []BookFiles
	Requests []Request   // each one's ID, Config, Files, and Check; the store sets the rest
	Map      *status.Map // nil: the project has no map
	MapYAML  []byte      // map.yml as written, when Map isn't nil
}

// Reader reads each project's books, requests, and map. A project is its
// id. Lists come sorted: books by folder, files by path, requests by id,
// and revisions oldest first. Each read is of one moment: no write lands
// halfway through it.
type Reader interface {
	// Commit is the commit of the project's last Replace (ErrNotFound when
	// it has none).
	Commit(ctx context.Context, project string) (string, error)
	// Books lists the project's books.
	Books(ctx context.Context, project string) ([]Book, error)
	// Files lists a book's files, by its folder (ErrNotFound for a book the
	// project doesn't have).
	Files(ctx context.Context, project, folder string) ([]File, error)
	// Pages lists a book's files as Files does, with only its pages' data
	// (IsPage): an image's or attachment's Data is nil, so a caller that
	// lists or overlays pages doesn't read their bytes.
	Pages(ctx context.Context, project, folder string) ([]File, error)
	// File is one file of a book, by its folder and path.
	File(ctx context.Context, project, folder, path string) (File, error)
	// Revisions lists a file's revisions (ErrNotFound for a file the
	// project doesn't have).
	Revisions(ctx context.Context, project, folder, path string) ([]Revision, error)
	// Requests lists the project's requests.
	Requests(ctx context.Context, project string) ([]Request, error)
	// Request is one request, by its id.
	Request(ctx context.Context, project, id string) (Request, error)
	// Spec is the request that is unit's spec, by the unit's id
	// (Request.Unit; ErrNotFound when the project has none on it).
	Spec(ctx context.Context, project, unit string) (Request, error)
	// Map is the project's map (ErrNotFound when it has none).
	Map(ctx context.Context, project string) (Map, error)
	// MapVersion is the map's version, or, when the project has no map,
	// the version it last had (0 for none): what SetMap is written against.
	MapVersion(ctx context.Context, project string) (int, error)
	// Findings is the findings the set holds, about the requests, the map,
	// and the books.
	Findings(ctx context.Context, project string) ([]Finding, error)
}

// Store keeps each project's books, requests, and map, as Reader reads
// them. Each write is one transaction: it all happens, or none of it. The
// write methods other than Replace need the project to
// have been set by Replace (ErrNotFound otherwise), and a request by id
// (ErrNotFound for one it doesn't have).
type Store interface {
	Reader
	// View runs read on a Reader of project as it is at one moment: each
	// of read's reads sees the same records, whatever writes land
	// meanwhile, so a caller that reads in several steps never mixes two
	// Replaces. read must not write through the store; View returns its
	// error.
	View(ctx context.Context, project string, read func(Reader) error) error
	// Replace replaces the project's whole set with set, in one step: a
	// book, file, or request set doesn't hold is gone (a file's revisions
	// with it), and a file whose as-is text or bytes differ from its latest
	// revision gets a new one, recorded with set.Commit. Each request set
	// holds is Approved, at version 1, with no author, on the unit the
	// request of its id was on (Request.Unit); a map that changes
	// (or goes) raises the map's version. changed reports whether any
	// record changed besides the commit; replacing with the same set twice
	// changes nothing. It leaves the Check findings alone.
	Replace(ctx context.Context, project string, set Set) (changed bool, err error)
	// SetMap replaces the map with yaml, written against version: the
	// map's version now, or, when the project has no map, the version it
	// last had (0 for none). It raises the version. A version that isn't
	// the one now is ErrVersion; yaml ParseMap finds an error in is an
	// error.
	SetMap(ctx context.Context, project string, yaml []byte, version int) (Map, error)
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

// Validate reports what makes set one a store can't hold: no commit, a book
// with no folder or name, a folder, a path in one book, or a request id
// given twice, or a file or request with no path or id.
func Validate(set Set) error {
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

// ParseValidMap is yaml parsed, or an error naming ParseMap's first error,
// as SetMap takes it.
func ParseValidMap(yaml []byte) (*status.Map, error) {
	m, findings := ParseMap(yaml)
	for _, f := range findings {
		if f.Level == "error" {
			return nil, fmt.Errorf("books: the map isn't valid: %s", f.Message)
		}
	}
	if m == nil {
		return nil, errors.New("books: the map isn't valid")
	}
	return m, nil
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

// Imported is r as Replace stores it: Approved, at version 1, with no
// author or findings.
func Imported(r Request) Request {
	r.State, r.Version, r.Author, r.Findings = Approved, 1, "", nil
	return r
}

// FindingsOf is the findings about request id.
func FindingsOf(findings []Finding, id string) []Finding {
	var out []Finding
	for _, f := range findings {
		if f.Request == id {
			out = append(out, f)
		}
	}
	return out
}

// SameBook reports whether two books' records are the same.
func SameBook(a, b Book) bool {
	return a.Name == b.Name && a.Folder == b.Folder && a.Label == b.Label && bytes.Equal(a.Config, b.Config)
}

// SameRequest reports whether two requests' records are the same, their
// files in any order, findings aside.
func SameRequest(a, b Request) bool {
	if a.ID != b.ID || a.Unit != b.Unit || !bytes.Equal(a.Config, b.Config) || len(a.Files) != len(b.Files) || !SameJSON(a.Check, b.Check) ||
		a.State != b.State || a.Version != b.Version || a.Author != b.Author {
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
