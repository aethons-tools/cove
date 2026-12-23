// Package books holds the records Jam keeps for each project's books,
// requests, and map, and books.Store, which keeps them
// (metafore/books/architecture/usage/jam/books.md, "The records").
//
// A project has zero or more books, zero or more requests, and at most one
// map. An import replaces the whole set at once (Store.Replace); the write
// methods change one request, the map, or the Check result, each in one
// step. A file gets a revision only when its as-is text, or an image's or
// attachment's bytes, changes.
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

	"github.com/aethons-tools/cove/internal/books/anchors"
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

// ErrAsIs is a page write that would change the page's as-is text, which
// only Apply and an import may.
var ErrAsIs = errors.New("books: the write changes the as-is text")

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

// CanSet reports whether SetRequestState, or an UpdateRequest edit, may
// move a request from one state to another: a move CanMove allows to a
// state that is open. Only Apply and Remove make a request final.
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
	Data []byte // a page's text holds the open requests' marks
}

// Revision is one version of a file's as-is text, or of an image's or
// attachment's bytes.
type Revision struct {
	N       int       // from 1, in the order they were made
	Request string    // the request whose Apply made it; "" for an import
	Commit  string    // the merge commit that landed the request, or the commit it was imported from
	At      time.Time // when it was made
	Data    []byte
}

// Request is one request: a directory under metafore/requests/. A request
// is a work item's spec (specs.md): Unit is the item's unit.
type Request struct {
	ID       string          // its directory's name, such as "COV-1000"
	Unit     string          // the id of the unit it is the spec of; "" until Jam places it on one (an imported request)
	Config   []byte          // request.yml
	Files    []File          // its new files, by their paths under metafore/books/
	State    State           // its lifecycle state; an import brings a request in as Approved
	Version  int             // from 1; each UpdateRequest raises it
	Author   string          // who created it, such as "user:ada" or "session:j.editor"; "" for an imported request
	Check    *status.Request // its Check state, as status.Requests holds it; nil when it has none
	Findings []Finding       // the Check findings about it (Finding.Request is its id)
}

// RequestEdit is what an UpdateRequest's edit changes: the request's
// fields, new files, and state, the text of pages whose anchors it places or
// moves, and the request.yml of other requests whose slot text it places or
// moves them in. It starts as the request is now, with no pages or other
// requests.
type RequestEdit struct {
	Config   []byte          // request.yml
	Files    []File          // its new files
	State    State           // a change must be one CanMove allows
	Pages    []File          // pages to write, by their paths under metafore/books/; each must keep its as-is text
	Requests []RequestConfig // other open requests' request.yml to write; each raises that request's version

	// read is the store's text of a file, by its path under
	// metafore/books/, and readRequest a request, as the edit's transaction
	// sees them.
	read        func(path string) ([]byte, error)
	readRequest func(id string) (Request, error)
}

// RequestConfig is a request's new request.yml, and its new files, which a
// write that edits another request's text writes with it.
type RequestConfig struct {
	ID     string
	Config []byte
	Files  []File // its new files, which replace its own; nil: they stay
}

// NewRequestEdit is an edit of r that reads a book file's text with read,
// and a request with readRequest. A store gives it to UpdateRequest's edit.
func NewRequestEdit(r Request, read func(path string) ([]byte, error), readRequest func(id string) (Request, error)) *RequestEdit {
	files := make([]File, len(r.Files))
	for i, f := range r.Files {
		files[i] = File{Path: f.Path, Data: bytes.Clone(f.Data)}
	}
	return &RequestEdit{Config: bytes.Clone(r.Config), Files: files, State: r.State, read: read, readRequest: readRequest}
}

// Read is a book file's text now, by its path under metafore/books/, as
// the edit's transaction sees it, before the edit's own Pages (ErrNotFound
// for a file the project doesn't have).
func (e *RequestEdit) Read(path string) ([]byte, error) { return e.read(path) }

// ReadRequest is a request now, by its id, as the edit's transaction sees
// it (its ID, Config, State, and Version; ErrNotFound for one the project
// doesn't have).
func (e *RequestEdit) ReadRequest(id string) (Request, error) { return e.readRequest(id) }

// Write is one file an Apply writes, by its path under metafore/books/:
// its new text or bytes, or, with Remove, its removal.
type Write struct {
	Path   string
	Data   []byte
	Remove bool
}

// Map is the project's map.
type Map struct {
	Map     status.Map // the YAML, parsed
	YAML    []byte     // map.yml as written, comments and all
	Version int        // from 1; each change to the map raises it
	Commit  string     // the commit of the project's last import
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
	Requests []Request   // each one's ID, Config, Files, and Check; the store sets the rest
	Map      *status.Map // nil: the project has no map
	MapYAML  []byte      // map.yml as written, when Map isn't nil
}

// Reader reads each project's books, requests, and map. A project is its
// id. Lists come sorted: books by folder, files by path, requests by id,
// and revisions oldest first. Each read is of one moment: no write lands
// halfway through it.
type Reader interface {
	// Commit is the commit of the project's last import (ErrNotFound when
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
	// Findings is the last SetCheck's findings, about the requests, the
	// map, and the books.
	Findings(ctx context.Context, project string) ([]Finding, error)
	// CopyCursor is the last commit Jam read of a generated copy's
	// manifest on its repository's default branch, by the copy's key
	// (books-lifecycle.md, "Applying"): "" when it has read none. An
	// import leaves it alone.
	CopyCursor(ctx context.Context, project, copy string) (string, error)
}

// Store keeps each project's books, requests, and map, as Reader reads
// them. Each write is one transaction: it all happens, or none of it. The
// write methods other than Replace and ReplaceChecked need the project to
// have been imported (ErrNotFound otherwise), and a request by id
// (ErrNotFound for one it doesn't have).
type Store interface {
	Reader
	// View runs read on a Reader of project as it is at one moment: each
	// of read's reads sees the same records, whatever writes land
	// meanwhile, so a caller that reads in several steps never mixes two
	// imports. read must not write through the store; View returns its
	// error.
	View(ctx context.Context, project string, read func(Reader) error) error
	// Replace replaces the project's whole set with set, in one step: a
	// book, file, or request set doesn't hold is gone (a file's revisions
	// with it), and a file whose as-is text or bytes differ from its latest
	// revision gets a new one, recorded with set.Commit. Each request set
	// holds is Approved, at version 1, with no author, on the unit the
	// request of its id was on (Request.Unit); a map that changes
	// (or goes) raises the map's version. changed reports whether any
	// record changed besides the commit; importing the same tree twice
	// changes nothing. It leaves the Check findings alone.
	Replace(ctx context.Context, project string, set Set) (changed bool, err error)
	// ReplaceChecked is Replace, then SetCheck with findings and states,
	// in one step: when either fails, neither is stored.
	ReplaceChecked(ctx context.Context, project string, set Set, findings []Finding, states map[string]status.Request) (changed bool, err error)
	// CreateRequest adds r's ID, Unit, Config, Files, and Author as a new
	// request: Draft, at version 1, with no Check state (ErrExists when
	// the project has a request with r.ID, or one on r.Unit).
	CreateRequest(ctx context.Context, project string, r Request) (Request, error)
	// UpdateRequest edits an open request written against version: edit
	// changes a RequestEdit of it, and, when edit returns nil, the store
	// writes the result and raises the version. The store holds a lock
	// while edit runs, so edit may read files only through the
	// RequestEdit's Read, never through the store. A version that isn't the
	// request's now is ErrVersion, a state move CanSet doesn't allow is
	// ErrState, and a page write that changes a page's as-is text, or names
	// a file the project doesn't have, is an error (ErrAsIs, ErrNotFound);
	// so is a write of another request that isn't open (ErrState) or that
	// the project doesn't have (ErrNotFound). Each changes nothing.
	UpdateRequest(ctx context.Context, project, id string, version int, edit func(*RequestEdit) error) (Request, error)
	// SetRequestState moves a request to state (ErrState when CanSet
	// doesn't allow it: only Apply and Remove make a request final).
	SetRequestState(ctx context.Context, project, id string, state State) (Request, error)
	// Apply writes files into the books, and moves the request, Approved
	// or Building, to Applied. A written file whose as-is text or bytes
	// change gets a revision recorded with the request's id and commit
	// ("" when nothing merged); a new file gets its first, and a removed
	// file goes with its revisions. A path in a book the project doesn't
	// have is ErrNotFound.
	Apply(ctx context.Context, project, id string, files []Write, commit string) (Request, error)
	// Remove writes pages, the request's marks taken out, and other open
	// requests' request.yml and new pages, its marks taken out of them
	// (raising their versions), and moves the open request to Removed. Each
	// page must keep its as-is text (ErrAsIs); each other request must be
	// open (ErrState).
	Remove(ctx context.Context, project, id string, pages []File, requests []RequestConfig) (Request, error)
	// SetMap replaces the map with yaml, written against version: the
	// map's version now, or, when the project has no map, the version it
	// last had (0 for none). It raises the version. A version that isn't
	// the one now is ErrVersion; yaml ParseMap finds an error in is an
	// error.
	SetMap(ctx context.Context, project string, yaml []byte, version int) (Map, error)
	// SetCheck stores a Check of the whole set: findings, and each
	// request's state by its id. A request states doesn't hold has none.
	SetCheck(ctx context.Context, project string, findings []Finding, states map[string]status.Request) error
	// SetCopyCursor records commit as the last commit read of copy's
	// manifest.
	SetCopyCursor(ctx context.Context, project, copy, commit string) error
	// Convert writes the one-time conversion of the project's books from
	// protophor's format to marks (books-requests.md, "From protophor's
	// format"), then SetCheck with findings and states, in one step: pages
	// (ErrNotFound for one the project doesn't have), each keeping its as-is
	// text but for the escapes the conversion puts in (SameConverted;
	// ErrAsIs), a page whose as-is text changes so getting a revision with
	// no request or commit, and each of
	// requests' Config and Files, which replace the request's own, its
	// state, version, and author kept (ErrNotFound for a request the project
	// doesn't have).
	Convert(ctx context.Context, project string, pages []File, requests []Request, findings []Finding, states map[string]status.Request) error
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

// SameAsIs reports whether two revisions' data are the same as-is text,
// but for the blank lines between blocks (anchors.CollapseBlank): settling
// a block mark adds and drops the blank lines around its lines
// (anchors.RemoveMarks), which a page write may change without changing
// the page. Blank lines in fenced code count. Two such texts have one
// revision id (anchors.RevisionID).
func SameAsIs(a, b []byte) bool {
	return bytes.Equal(a, b) || anchors.CollapseBlank(string(a)) == anchors.CollapseBlank(string(b))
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

// CheckRequest reports what makes a new request, or an edited one's files,
// one a store can't hold.
func CheckRequest(r Request) error {
	if !CleanName(r.ID) {
		return fmt.Errorf("books: request id %q isn't one", r.ID)
	}
	if err := checkCleanFiles(r.Files); err != nil {
		return fmt.Errorf("books: request %q: %w", r.ID, err)
	}
	return nil
}

// CheckPages reports a page write that isn't a clean path to a file in a
// book's folder (its book.yml isn't one), or that is given twice.
func CheckPages(pages []File) error {
	if err := checkCleanFiles(pages); err != nil {
		return fmt.Errorf("books: %w", err)
	}
	for _, p := range pages {
		if _, path, ok := SplitPath(p.Path); !ok || path == BookConfigFile {
			return fmt.Errorf("books: %q isn't a path to a book file under metafore/books/", p.Path)
		}
	}
	return nil
}

// CheckOthers reports a write of other requests' request.yml that isn't
// one: a request given twice, or self, the request the write is of.
func CheckOthers(self string, others []RequestConfig) error {
	seen := map[string]bool{}
	for _, o := range others {
		if o.ID == self {
			return fmt.Errorf("books: request %s is written as another request", self)
		}
		if seen[o.ID] {
			return fmt.Errorf("books: request %s given twice", o.ID)
		}
		seen[o.ID] = true
	}
	return nil
}

// CheckWrites reports an Apply's write as CheckPages does.
func CheckWrites(writes []Write) error {
	files := make([]File, len(writes))
	for i, w := range writes {
		files[i] = File{Path: w.Path}
	}
	return CheckPages(files)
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

// checkCleanFiles is checkFiles, and an error for a path that isn't clean.
func checkCleanFiles(files []File) error {
	if err := checkFiles(files); err != nil {
		return err
	}
	for _, f := range files {
		if !CleanPath(f.Path) {
			return fmt.Errorf("file path %q isn't a clean relative path", f.Path)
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

// SplitPath splits a path under metafore/books/ into its book's folder and
// its path in the book; ok is false when it has no folder.
func SplitPath(p string) (folder, path string, ok bool) {
	folder, path, ok = strings.Cut(p, "/")
	return folder, path, ok && folder != "" && path != ""
}

// Imported is r as an import stores it: Approved, at version 1, with no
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
