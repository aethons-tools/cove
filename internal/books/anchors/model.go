package anchors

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

// Books is a repository's books and requests: the pages, by their path
// under metafore/books/; the books' other files (images, attachments,
// book.yml), by path; the requests, by id; and the ids of the request
// directories with no request.yml that could be read.
type Books struct {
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
func Load(fsys fs.FS) (Books, []Problem, error) {
	b := Books{Pages: map[string]string{}, Files: map[string]string{}, Requests: map[string]*Request{}, Broken: map[string]bool{}}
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

// State is a request's state (metafore-requests.md, "The module"): the
// requests it is in conflict with, its stale slots and pages, the open
// requests in its after, its slots with no anchor, the requests whose slot
// text holds its anchors outside its after, its count of format errors, and
// whether Apply may take it.
type State struct {
	Conflicts  []string `json:"conflicts"`
	Stale      []Stale  `json:"stale"`
	BlockedBy  []string `json:"blockedBy"`
	Unanchored []string `json:"unanchored"`
	NotAfter   []string `json:"notAfter"`
	Errors     int      `json:"errors"`
	Ready      bool     `json:"ready"`
}

// Stale is a slot, or a page the request removes, whose hash no longer
// matches: Actual is empty for a removed page that isn't there.
type Stale struct {
	Slot     string `json:"slot,omitempty"`
	Page     string `json:"page,omitempty"`
	Anchored string `json:"anchored"`
	Actual   string `json:"actual"`
}

// placed is an anchor with the place it was found in, and that place's
// text and anchors.
type placed struct {
	Anchor
	place   Place
	text    string
	anchors []Anchor
}

type analysis struct {
	anchors  []placed
	problems []Problem
	states   map[string]*State
}

// Analyze works out the findings about b's anchors and requests, and each
// request's Check state, by its id, as protophor's model.js analyze does
// (books-requests.md, "Check in Go").
func Analyze(b Books) ([]Problem, map[string]*State) {
	res := analyze(b)
	return res.problems, res.states
}

// analyze is Analyze, with the anchors it found.
func analyze(b Books) analysis {
	var res analysis
	scan := func(place Place, text string) {
		found, problems := FindAnchors(text)
		base := len(res.anchors)
		for _, a := range found {
			within := make([]int, len(a.Within))
			for i, w := range a.Within {
				within[i] = base + w
			}
			a.Within = within
			res.anchors = append(res.anchors, placed{Anchor: a, place: place, text: text, anchors: found})
		}
		for _, p := range problems {
			pl := place
			p.Place = &pl
			res.problems = append(res.problems, p)
		}
	}
	for _, page := range sortedKeys(b.Pages) {
		scan(Place{Page: page}, b.Pages[page])
	}
	ids := sortedKeys(b.Requests)
	for _, id := range ids {
		for _, s := range b.Requests[id].Slots {
			if s.Text != nil {
				scan(Place{Req: id, Slot: s.ID}, *s.Text)
			}
		}
	}

	res.states = map[string]*State{}
	for _, id := range ids {
		res.states[id] = &State{Conflicts: []string{}, Stale: []Stale{}, BlockedBy: []string{}, Unanchored: []string{}, NotAfter: []string{}}
	}
	report := func(level, code string, a placed, message string) {
		pl := a.place
		res.problems = append(res.problems, Problem{Level: level, Code: code, Req: a.Req, Slot: a.ID, Place: &pl, Line: a.Line, Message: message})
	}

	first := map[[2]string]placed{}
	for _, a := range res.anchors {
		r := b.Requests[a.Req]
		if r == nil {
			if !b.Broken[a.Req] {
				report("error", "no-request", a, "an anchor of "+a.Req+", which has no request")
			}
			continue
		}
		key := [2]string{a.Req, a.ID}
		if _, ok := first[key]; ok {
			report("error", "duplicate-slot", a, a.Req+" has two anchors with slot id "+a.ID)
		} else {
			first[key] = a
		}
		if _, ok := r.Slot(a.ID); !ok {
			report("error", "unknown-slot", a, a.Req+" has no slot "+a.ID)
		}
		state := res.states[a.Req]
		for _, i := range a.Within {
			outer := res.anchors[i]
			if outer.Req == a.Req {
				report("error", "self-nested", a, "an anchor of "+a.Req+" inside its own slot "+outer.ID)
			} else if !slices.Contains(state.Conflicts, outer.Req) {
				state.Conflicts = append(state.Conflicts, outer.Req)
				report("decision", "conflict", a, a.Req+" is in conflict: its anchor is inside "+outer.Req+"'s slot "+outer.ID)
			}
		}
		holder := a.place.Req
		if holder == a.Req {
			report("error", "self-nested", a, "an anchor of "+a.Req+" in its own slot "+a.place.Slot+"'s text")
		} else if holder != "" && !slices.Contains(r.After, holder) && !slices.Contains(state.NotAfter, holder) {
			state.NotAfter = append(state.NotAfter, holder)
			report("decision", "not-after", a, a.Req+" has an anchor in "+holder+"'s slot text but isn't after "+holder)
		}
	}

	for _, id := range ids {
		r := b.Requests[id]
		state := res.states[id]
		for _, s := range r.Slots {
			a, ok := first[[2]string{id, s.ID}]
			if !ok {
				state.Unanchored = append(state.Unanchored, s.ID)
				res.problems = append(res.problems, Problem{Level: "decision", Code: "unanchored", Req: id, Slot: s.ID, Message: id + "'s slot " + s.ID + " has no anchor"})
				continue
			}
			if mismatch := slotMismatch(a.Kind, s); mismatch != "" {
				article := "a"
				if a.Kind == Insert {
					article = "an"
				}
				report("error", "slot-mismatch", a, id+"'s slot "+s.ID+" is for "+article+" "+string(a.Kind)+", so it "+mismatch)
				continue
			}
			if s.Anchored == nil || *s.Anchored == "" {
				continue
			}
			if actual := EnclosedHash(a.text, a.anchors, a.Anchor); actual != *s.Anchored {
				state.Stale = append(state.Stale, Stale{Slot: s.ID, Anchored: *s.Anchored, Actual: actual})
				report("decision", "stale", a, id+"'s slot "+s.ID+": the text its anchor encloses has changed")
			}
		}
		for _, rm := range r.Removes {
			text, ok := b.Pages[rm.Page]
			actual := ""
			if ok {
				actual = PageHash(text)
			}
			if ok && actual == rm.Hash {
				continue
			}
			state.Stale = append(state.Stale, Stale{Page: rm.Page, Anchored: rm.Hash, Actual: actual})
			message := id + " removes " + rm.Page + ", which has changed"
			if !ok {
				message = id + " removes " + rm.Page + ", which isn't there"
			}
			res.problems = append(res.problems, Problem{Level: "decision", Code: "stale", Req: id, Place: &Place{Page: rm.Page}, Message: message})
		}
		for _, a := range r.After {
			if b.Requests[a] != nil || b.Broken[a] {
				state.BlockedBy = append(state.BlockedBy, a)
			}
		}
		if goesRound(id, func(x string) []string {
			if r := b.Requests[x]; r != nil {
				return r.After
			}
			return nil
		}) {
			res.problems = append(res.problems, Problem{Level: "decision", Code: "after-cycle", Req: id, Message: id + "'s after leads back to " + id + ", so it and the requests on the way block each other for good"})
		}
	}

	for _, p := range res.problems {
		if s := res.states[p.Req]; p.Level == "error" && s != nil {
			s.Errors++
		}
	}
	for _, s := range res.states {
		sort.Strings(s.Conflicts)
		sort.Strings(s.NotAfter)
		s.Ready = s.Errors == 0 && len(s.Conflicts) == 0 && len(s.Stale) == 0 && len(s.BlockedBy) == 0 &&
			len(s.Unanchored) == 0 && len(s.NotAfter) == 0
	}
	return res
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
