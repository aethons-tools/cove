package anchors

// protophor.go: books in protophor's format, as Load reads them for
// Convert: anchors in the pages, and slots in each request's request.yml.

import (
	"errors"
	"io/fs"
	"path"
	"slices"
	"sort"
	"strings"
)

// Where a repository keeps its books and requests.
const (
	BooksDir    = "metafore/books"
	RequestsDir = "metafore/requests"
)

// ProtophorBooks is a repository's books and requests in protophor's
// format: the pages, by their path under metafore/books/; the books' other files (images, attachments,
// book.yml), by path; the requests, by id; and the ids of the request
// directories with no request.yml that could be read.
type ProtophorBooks struct {
	Pages    map[string]string
	Files    map[string]string
	Requests map[string]*Request
	Broken   map[string]bool
}

// Load reads the books and requests from a repository's tree: every file
// under metafore/books/ (a .md file is a page), and each directory under metafore/requests/
// with its request.yml and new files. Dot files and folders are left out.
// It returns ParseRequest's problems, and one for a directory with no
// request.yml.
func Load(fsys fs.FS) (ProtophorBooks, []Problem, error) {
	b := ProtophorBooks{Pages: map[string]string{}, Files: map[string]string{}, Requests: map[string]*Request{}, Broken: map[string]bool{}}
	pages, err := files(fsys, BooksDir)
	if err != nil {
		return b, nil, err
	}
	for _, p := range pages {
		text, err := fs.ReadFile(fsys, path.Join(BooksDir, p))
		if err != nil {
			return b, nil, err
		}
		if strings.HasSuffix(p, ".md") {
			b.Pages[p] = string(text)
		} else {
			b.Files[p] = string(text)
		}
	}
	var problems []Problem
	dirs, err := fs.ReadDir(fsys, RequestsDir)
	if err != nil && !isNotExist(err) {
		return b, nil, err
	}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		id := d.Name()
		all, err := files(fsys, path.Join(RequestsDir, id))
		if err != nil {
			return b, nil, err
		}
		if !slices.Contains(all, RequestYML) {
			problems = append(problems, Problem{Level: "error", Code: "bad-request", Req: id, Message: RequestsDir + "/" + id + " has no " + RequestYML})
			b.Broken[id] = true
			continue
		}
		text, err := fs.ReadFile(fsys, path.Join(RequestsDir, id, RequestYML))
		if err != nil {
			return b, nil, err
		}
		r, found := ParseRequest(id, string(text))
		problems = append(problems, found...)
		if r == nil {
			b.Broken[id] = true
			continue
		}
		for _, p := range all {
			if p == RequestYML {
				continue
			}
			content, err := fs.ReadFile(fsys, path.Join(RequestsDir, id, p))
			if err != nil {
				return b, nil, err
			}
			r.Files[p] = string(content)
		}
		b.Requests[id] = r
	}
	return b, problems, nil
}

// files returns the paths of the regular files under dir, sorted, leaving
// out dot files and folders, and symlinks, as model.js's files does; none
// when there is no dir.
func files(fsys fs.FS, dir string) ([]string, error) {
	var out []string
	err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == dir && isNotExist(err) {
				return fs.SkipAll
			}
			return err
		}
		if p != dir && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			out = append(out, strings.TrimPrefix(p, dir+"/"))
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

func isNotExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }

// isAfter says whether request id is after request q: q is in its after,
// or in the after of a request in its after, and so on.
func isAfter(b ProtophorBooks, id, q string) bool {
	seen := map[string]bool{}
	todo := []string{id}
	for len(todo) > 0 {
		x := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		r := b.Requests[x]
		if seen[x] || r == nil {
			continue
		}
		seen[x] = true
		if slices.Contains(r.After, q) {
			return true
		}
		todo = append(todo, r.After...)
	}
	return false
}

// frontBase returns the value that front entry f of request id is written
// over: the text of the entry for the field of the latest request it is
// after (isAfter) that changes it, or else the field's value in the page's
// text; nil when the field isn't there.
func frontBase(b ProtophorBooks, id string, f FrontEntry, text string) *string {
	var earlier []string
	for _, q := range sortedKeys(b.Requests) {
		if _, ok := b.Requests[q].FrontEntry(f.Page, f.Field); ok && q != id && isAfter(b, id, q) {
			earlier = append(earlier, q)
		}
	}
	for _, q := range earlier {
		if slices.ContainsFunc(earlier, func(x string) bool { return isAfter(b, x, q) }) {
			continue
		}
		e, _ := b.Requests[q].FrontEntry(f.Page, f.Field)
		return e.Text
	}
	return frontValueOf(text, f.Field)
}

// goesRound reports whether id is among the ids before(id) leads to.
func goesRound(id string, before func(string) []string) bool {
	seen := map[string]bool{}
	todo := append([]string(nil), before(id)...)
	for len(todo) > 0 {
		b := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if b == id {
			return true
		}
		if seen[b] {
			continue
		}
		seen[b] = true
		todo = append(todo, before(b)...)
	}
	return false
}

// slotMismatch says what a slot lacks or has too many of for its anchor's
// kind: a change has anchored and text, a delete anchored only, an insert
// text only; "" when it fits.
func slotMismatch(kind Kind, s Slot) string {
	want := map[Kind][2]bool{Change: {true, true}, Delete: {true, false}, Insert: {false, true}}[kind]
	has := [2]bool{s.Anchored != nil, s.Text != nil}
	for i, field := range []string{"anchored", "text"} {
		if want[i] && !has[i] {
			return "needs " + field
		}
		if !want[i] && has[i] {
			return "can't have " + field
		}
	}
	return ""
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
