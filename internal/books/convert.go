package books

// convert.go: a set in protophor's format, anchors in its pages and slots in
// its requests' request.yml, converted to marks (books-requests.md, "From
// protophor's format"), as an import converts what it reads and Jam
// converted its store once.

import (
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/aethons-tools/cove/internal/books/anchors"
)

// reAnchorHash is a page's or a slot's hash in protophor's format.
var reAnchorHash = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// NeedsConversion reports whether set holds protophor's format: a page or
// a request's new page with an anchor (mf-change, mf-insert, mf-delete),
// or a request whose request.yml has slots, a removes entry with a page's
// hash, or a front entry with anchored. Marks never hold one of those, so
// a converted set needs no conversion.
func NeedsConversion(set Set) bool {
	anchored := func(f File) bool {
		if !IsPage(f.Path) || !strings.Contains(string(f.Data), ":mf-") {
			return false
		}
		found, _ := anchors.FindAnchors(string(f.Data))
		return len(found) > 0
	}
	for _, b := range set.Books {
		for _, f := range b.Files {
			if anchored(f) {
				return true
			}
		}
	}
	for _, r := range set.Requests {
		if protophorRequest(r.Config) {
			return true
		}
		for _, f := range r.Files {
			if anchored(f) {
				return true
			}
		}
	}
	return false
}

// protophorRequest reports whether a request.yml has a field only
// protophor's format has: slots, a removes entry's page hash, or a front
// entry's anchored.
func protophorRequest(config []byte) bool {
	top, _ := parseYAML(config)
	if top = deref(top); top == nil || top.Kind != yaml.MappingNode {
		return false
	}
	if get(top, "slots") != nil {
		return true
	}
	if rm := deref(get(top, "removes")); rm != nil && rm.Kind == yaml.MappingNode {
		for i := 1; i < len(rm.Content); i += 2 {
			if v, ok := str(rm.Content[i]); ok && reAnchorHash.MatchString(v) {
				return true
			}
		}
	}
	if front := deref(get(top, "front")); front != nil && front.Kind == yaml.MappingNode {
		for i := 1; i < len(front.Content); i += 2 {
			fields := deref(front.Content[i])
			if fields == nil || fields.Kind != yaml.MappingNode {
				continue
			}
			for j := 1; j < len(fields.Content); j += 2 {
				if get(fields.Content[j], "anchored") != nil {
					return true
				}
			}
		}
	}
	return false
}

// ConvertSet returns set converted from protophor's format to marks
// (anchors.Convert): each page with its anchors converted, and each
// request's request.yml and new pages, a removes entry naming the id of its
// page's revision now (anchors.RevisionID). It returns Convert's problems,
// each with its request: what didn't convert as written. A request whose
// request.yml can't be read, or whose converted fields can't be written,
// stays as it was, with a bad-request problem, for Check to report.
func ConvertSet(set Set) (Set, []anchors.Problem) {
	tree := anchors.Books{Pages: map[string]string{}, Files: map[string]string{}, Requests: map[string]*anchors.Request{}, Broken: map[string]bool{}}
	for _, b := range set.Books {
		for _, f := range b.Files {
			p := b.Folder + "/" + f.Path
			if IsPage(f.Path) {
				tree.Pages[p] = string(f.Data)
			} else {
				tree.Files[p] = string(f.Data)
			}
		}
	}
	for _, r := range set.Requests {
		parsed, _ := anchors.ParseRequest(r.ID, string(r.Config))
		if parsed == nil {
			tree.Broken[r.ID] = true
			continue
		}
		for _, f := range r.Files {
			parsed.Files[f.Path] = string(f.Data)
		}
		tree.Requests[r.ID] = parsed
	}
	m, problems := anchors.Convert(tree, func(page string) string { return anchors.RevisionID(anchors.Strip(tree.Pages[page])) })

	out := set
	out.Books = make([]BookFiles, len(set.Books))
	for i, b := range set.Books {
		files := make([]File, len(b.Files))
		for j, f := range b.Files {
			if text, ok := m.Pages[b.Folder+"/"+f.Path]; ok && IsPage(f.Path) {
				f.Data = []byte(text)
			}
			files[j] = f
		}
		out.Books[i] = BookFiles{Book: b.Book, Files: files}
	}
	out.Requests = make([]Request, len(set.Requests))
	for i, r := range set.Requests {
		out.Requests[i] = r
		bad := func(why string) {
			problems = append(problems, anchors.Problem{Level: "error", Code: "bad-request", Req: r.ID,
				Message: r.ID + "'s " + anchors.RequestYML + " " + why + ": it stays as it was"})
		}
		mr := m.Requests[r.ID]
		if mr == nil {
			bad("can't be read")
			continue
		}
		yml, err := anchors.WriteMarkRequest(mr)
		if err != nil {
			bad("can't be converted (" + err.Error() + ")")
			continue
		}
		files := make([]File, len(r.Files))
		for j, f := range r.Files {
			files[j] = File{Path: f.Path, Data: []byte(mr.Files[f.Path])}
		}
		out.Requests[i].Config, out.Requests[i].Files = []byte(yml), files
	}
	return out, problems
}
