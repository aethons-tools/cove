package books

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// The two models a project's books can be on (books.md, "The block model").
const (
	ModelMarks = "marks" // pages are Markdown text holding the requests' marks
	ModelTree  = "tree"  // pages are block trees and requests are edit lists
)

// ErrModel is a call for one model on a project whose books are on the other.
var ErrModel = errors.New("books: the project's books are on the other model")

// ErrInvalid is a write of a set that breaks the tree model's rules
// (ValidateTree); the error wrapping it says which.
var ErrInvalid = errors.New("books: invalid")

// NavEntry is one entry of a book's nav (books-tree.md, "Books").
type NavEntry = tree.NavEntry

// TreeBook is a book of a project on the block model: its settings and nav.
type TreeBook struct {
	Folder        string     `json:"folder"`
	Name          string     `json:"name"`
	Title         string     `json:"title"`
	Label         string     `json:"label"`
	Nav           []NavEntry `json:"nav"` // the book's tree of nav entries, by page id
	InternalAreas []string   `json:"internalAreas,omitempty"`
	Public        bool       `json:"public"`
}

// TreeRequest is a request on the block model: a list of edits written
// against a revision of the as-is pages (books-edits.md).
type TreeRequest struct {
	ID, Unit, Title, Changelog string
	After                      []string
	Base                       int // the as-is revision it's written against
	Edits                      []tree.Edit
	State                      State
	Version                    int
	Author                     string
	Standing                   bool // the standing Fixes request: stays open when it lands
	Check                      *status.Request
	Findings                   []Finding
}

// TreeReader reads a project's books on the block model (books.md, "The
// records"). Every list comes sorted: books by folder, pages and files by
// path, requests by id, and an empty one reads back as nil. On a project
// with no book set every method answers ErrNotFound, and on a marks project
// every method but Model answers ErrModel.
type TreeReader interface {
	// Model answers ModelMarks or ModelTree.
	Model(ctx context.Context, project string) (string, error)
	TreeBooks(ctx context.Context, project string) ([]TreeBook, error)
	TreePages(ctx context.Context, project, folder string) ([]tree.Page, error)
	TreePage(ctx context.Context, project, pageID string) (tree.Page, error)
	// TreePagesAt answers every page as the as-is revision had it, for a request's Base.
	TreePagesAt(ctx context.Context, project string, revision int) ([]tree.Page, error)
	AsIsRevision(ctx context.Context, project string) (int, error)
	// TreeFiles answers the book's files with paths inside the book.
	TreeFiles(ctx context.Context, project, folder string) ([]File, error)
	TreeRequests(ctx context.Context, project string) ([]TreeRequest, error)
	TreeRequest(ctx context.Context, project, id string) (TreeRequest, error)
	// TreeSpec answers the request on a unit.
	TreeSpec(ctx context.Context, project, unit string) (TreeRequest, error)
	// TreeFindings answers the project's findings, sorted by request, page and node.
	TreeFindings(ctx context.Context, project string) ([]Finding, error)
}

// TreeStore reads and writes a project's books on the block model. Each
// read sees one moment, and each write is one transaction. On a project with
// no book set every method but CreateBookSet answers ErrNotFound. On a
// marks project Model answers ModelMarks, CreateBookSet answers ErrExists
// (as on any existing set), SwitchToTree is the one write that works, and
// every other method answers ErrModel.
type TreeStore interface {
	TreeReader
	// ViewTree runs read on one snapshot.
	ViewTree(ctx context.Context, project string, read func(TreeReader) error) error
	// CreateBookSet makes a tree set with no books; ErrExists when the project has a set.
	CreateBookSet(ctx context.Context, project string) error
	// PutBook creates the book or replaces its settings and nav.
	PutBook(ctx context.Context, project string, b TreeBook) error
	// NextIDs answers n new node ids, never used before.
	NextIDs(ctx context.Context, project string, n int) ([]string, error)
	// CreateTreeRequest stores a draft (Version 1, not Standing, no Check or Findings).
	CreateTreeRequest(ctx context.Context, project string, r TreeRequest) (TreeRequest, error)
	// UpdateTreeRequest edits an open request written against version; changes to ID, Unit, Version, Author, Standing, Check and Findings are dropped.
	UpdateTreeRequest(ctx context.Context, project, id string, version int, edit func(*TreeRequest) error) (TreeRequest, error)
	// SetTreeRequestState moves a request to a state CanSet allows, or to Removed (a request that may be removed; ErrState otherwise): the tree form of Remove.
	SetTreeRequestState(ctx context.Context, project, id string, s State) (TreeRequest, error)
	// ApplyTree writes pages and files (files' paths are <folder>/<path>) and removes pages
	// by id, bumps the as-is revision, and sets the request Applied unless it is Standing.
	// The request must be approved or building (ErrState); pages and files are validated
	// (ErrInvalid) and nothing changes on an error.
	ApplyTree(ctx context.Context, project, id string, pages []tree.Page, removed []string, files []File) (TreeRequest, error)
	// SetTreeCheck stores the findings and each request's Check state.
	SetTreeCheck(ctx context.Context, project string, findings []Finding, states map[string]status.Request) error
	// SwitchToTree turns a marks project into a tree project in one write
	// (files' paths are <folder>/<path>); ErrModel when it is already one.
	SwitchToTree(ctx context.Context, project string, books []TreeBook, pages []tree.Page, files []File, requests []TreeRequest) error
	// PageAlias answers the id of the page that had path (without ".md") in
	// the book folder, by the aliases (books.md, "Pages without paths");
	// ErrNotFound when none had it.
	PageAlias(ctx context.Context, project, folder, path string) (string, error)
	// PageAliasByLabel answers the id of the page that had label, the
	// first id by byte when several had it; ErrNotFound when none had it.
	PageAliasByLabel(ctx context.Context, project, label string) (string, error)
}

// PageAlias is a page's old path in its book, without ".md", and its old
// label (book_page_aliases). Only the migration that fills the table makes
// them, from the pages as they were then; nothing adds to them.
type PageAlias struct {
	Folder, Path, Label, Page string
}

// ParseTreeID reads a node or page id: "n" or "p" and a base 36 number in lowercase digits.
func ParseTreeID(id string) (int64, bool) {
	if len(id) < 2 || (id[0] != 'n' && id[0] != 'p') {
		return 0, false
	}
	for _, c := range id[1:] {
		if (c < '0' || c > '9') && (c < 'a' || c > 'z') {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(id[1:], 36, 64)
	return n, err == nil
}

// MaxTreeID is the largest id the pages and requests use: page ids, node
// ids in each doc, and the ids in each edit.
func MaxTreeID(pages []tree.Page, requests []TreeRequest) int64 {
	var m int64
	see := func(id string) {
		if n, ok := ParseTreeID(id); ok {
			m = max(m, n)
		}
	}
	var walk func(n *tree.Node)
	walk = func(n *tree.Node) {
		if n == nil {
			return
		}
		see(n.ID())
		for _, c := range n.Content {
			walk(c)
		}
	}
	for _, p := range pages {
		see(p.ID)
		walk(p.Doc)
	}
	for _, r := range requests {
		for _, e := range r.Edits {
			for _, id := range []string{e.Page, e.Node, e.Parent, e.After} {
				see(id)
			}
			walk(e.Content)
			for _, n := range e.Was {
				walk(n)
			}
			for _, n := range e.Now {
				walk(n)
			}
		}
	}
	return m
}

// ValidateTree checks a set the way a store takes it: the books' folders,
// names and labels, the pages' ids and paths and their node ids, the nav's
// pages, the files' paths (<folder>/<path>) and the requests' ids. It wraps
// ErrInvalid, or ErrExists for two requests on one unit.
func ValidateTree(books []TreeBook, pages []tree.Page, files []File, requests []TreeRequest) error {
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, a...)...)
	}
	folders := map[string]bool{}
	for _, b := range books {
		switch {
		case !CleanName(b.Folder):
			return bad("book folder %q isn't one name", b.Folder)
		case b.Name == "":
			return bad("book %s has no name", b.Folder)
		case !label.MatchString(b.Label):
			return bad("book %s: label %q isn't a prefix ending in /", b.Folder, b.Label)
		case folders[b.Folder]:
			return bad("book folder %s twice", b.Folder)
		}
		folders[b.Folder] = true
	}
	pageBook := map[string]string{}
	paths := map[[2]string]bool{}
	nodes := map[string]bool{}
	for _, p := range pages {
		if n, ok := ParseTreeID(p.ID); !ok || p.ID[0] != 'p' || n < 1 {
			return bad("page id %q isn't p followed by a base 36 number", p.ID)
		}
		if _, dup := pageBook[p.ID]; dup {
			return bad("page id %s twice", p.ID)
		}
		if !folders[p.Book] {
			return bad("page %s is in no book (%q)", p.ID, p.Book)
		}
		if !CleanPath(p.Path) {
			return bad("page %s has the path %q", p.ID, p.Path)
		}
		at := [2]string{p.Book, p.Path}
		if paths[at] {
			return bad("two pages at %s/%s", p.Book, p.Path)
		}
		paths[at] = true
		pageBook[p.ID] = p.Book
		var dup string
		var walk func(n *tree.Node)
		walk = func(n *tree.Node) {
			if n == nil || dup != "" {
				return
			}
			if id := n.ID(); id != "" {
				if nodes[id] {
					dup = id
				}
				nodes[id] = true
			}
			for _, c := range n.Content {
				walk(c)
			}
		}
		walk(p.Doc)
		if dup != "" {
			return bad("node id %s twice (page %s)", dup, p.ID)
		}
	}
	for _, b := range books {
		var check func(es []NavEntry) error
		check = func(es []NavEntry) error {
			for _, e := range es {
				if e.Page != "" {
					if got, ok := pageBook[e.Page]; !ok || got != b.Folder {
						return bad("book %s's nav names %s, which isn't a page of the book", b.Folder, e.Page)
					}
				}
				if err := check(e.Children); err != nil {
					return err
				}
			}
			return nil
		}
		if err := check(b.Nav); err != nil {
			return err
		}
		if err := tree.CheckNavIDs(b.Nav); err != nil {
			return bad("book %s: %v", b.Folder, err)
		}
	}
	seenFile := map[string]bool{}
	for _, f := range files {
		folder, rest := splitFolder(f.Path)
		if !CleanPath(f.Path) || !folders[folder] || !CleanPath(rest) {
			return bad("file path %q isn't <folder>/<path> of a book", f.Path)
		}
		if seenFile[f.Path] {
			return bad("file %s twice", f.Path)
		}
		seenFile[f.Path] = true
	}
	ids, units := map[string]bool{}, map[string]string{}
	for _, r := range requests {
		if r.ID == "" || ids[r.ID] {
			return bad("request id %q twice or empty", r.ID)
		}
		ids[r.ID] = true
		if r.Unit != "" {
			if other, ok := units[r.Unit]; ok {
				return fmt.Errorf("%w: requests %s and %s are on unit %s", ErrExists, other, r.ID, r.Unit)
			}
			units[r.Unit] = r.ID
		}
	}
	return nil
}

// CheckLanding refuses a landing the stores' tables would refuse: pages and
// files in no book, a bad page id, or two pages at one path afterwards. It
// takes the project's books and pages as held (ids, folders and paths are
// all it reads), and wraps ErrInvalid.
func CheckLanding(held []TreeBook, existing, pages []tree.Page, removed []string, files []File) error {
	bs := make([]TreeBook, 0, len(held))
	for _, b := range held {
		bs = append(bs, TreeBook{Folder: b.Folder, Name: b.Name, Label: b.Label}) // no nav: a page may leave it
	}
	if err := ValidateTree(bs, pages, files, nil); err != nil {
		return err
	}
	written := map[string]bool{}
	for _, pg := range pages {
		written[pg.ID] = true
	}
	for _, id := range removed {
		written[id] = true
	}
	for _, pg := range pages {
		for _, o := range existing {
			if !written[o.ID] && o.Book == pg.Book && o.Path == pg.Path {
				return fmt.Errorf("%w: two pages at %s/%s", ErrInvalid, pg.Book, pg.Path)
			}
		}
	}
	return nil
}

// splitFolder splits "<folder>/<path>" at the first slash.
func splitFolder(p string) (folder, rest string) {
	for i := 0; i < len(p); i++ {
		if p[i] == '/' {
			return p[:i], p[i+1:]
		}
	}
	return p, ""
}

// FindingsFromProblems maps a tree check's problems to findings (books-edits.md, "Check").
func FindingsFromProblems(ps []tree.Problem) []Finding {
	var fs []Finding
	for _, p := range ps {
		fs = append(fs, Finding{Level: p.Level, Code: p.Code, Request: p.Request, Page: p.Page, Node: p.Node, Message: p.Message})
	}
	return fs
}

// StatusFromState maps a tree check's state for a request to the status the
// marks Check gives: no nil lists, each stale entry's page, node and field,
// and each dead link's message.
func StatusFromState(s tree.State) status.Request {
	st := status.Request{Ready: s.Ready, Conflicts: orEmpty(s.Conflicts), Stale: make([]status.Stale, len(s.Stale)),
		BlockedBy: orEmpty(s.BlockedBy), NotAfter: orEmpty(s.NotAfter), DeadLinks: make([]string, len(s.DeadLinks)), Errors: s.Errors}
	for i, p := range s.Stale {
		st.Stale[i] = status.Stale{Page: p.Page, Node: p.Node, Field: p.Field}
	}
	for i, p := range s.DeadLinks {
		st.DeadLinks[i] = p.Message
	}
	return st
}

func orEmpty(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

// NavHash is a nav edit's Base: the first 16 hex digits of the SHA-256 of
// the nav's JSON, a nil nav as [] (books-edits.md, "The edit ops"). Entry
// ids are left out: Jam gives them, so giving one changes no nav, and a
// nav edit written before its book's entries had ids stays good.
func NavHash(nav []NavEntry) string {
	b, _ := json.Marshal(navWithoutIDs(nav)) // plain strings and slices: can't fail
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// MaxNextIDs is the most ids one NextIDs call gives.
const MaxNextIDs = 10000

// navWithoutIDs is a copy of nav with no entry ids, a nil nav as [].
func navWithoutIDs(nav []NavEntry) []NavEntry {
	out := make([]NavEntry, len(nav))
	for i, e := range nav {
		e.ID = ""
		if e.Children != nil {
			e.Children = navWithoutIDs(e.Children)
		}
		out[i] = e
	}
	return out
}
