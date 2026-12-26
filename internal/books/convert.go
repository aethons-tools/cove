package books

// convert.go: a set in protophor's format, anchors in its pages and slots in
// its requests' request.yml, converted to marks (books-requests.md, "From
// protophor's format"), as an import converts what it reads and Jam
// converted its store once.

import (
	"regexp"
	"slices"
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
// stays as it was, with a bad-request problem, for Check to report. A
// request already on marks (onMarks) stays as it is, its marks with it. An
// mf-del or mf-ins directive of any other request, already in the text, is
// escaped so it stays the text it was, with a bad-mark problem: it isn't a
// mark. A caller checks that the set needs no conversion after it.
func ConvertSet(set Set) (Set, []anchors.Problem) {
	onMarks := map[string]bool{}
	for _, r := range set.Requests {
		if alreadyOnMarks(r) {
			onMarks[r.ID] = true
		}
	}
	var problems []anchors.Problem
	escape := func(text string, place anchors.Place) string {
		text, escaped := escapeMarks(text, func(req string) bool { return !onMarks[req] })
		for _, m := range escaped {
			pl := place
			problems = append(problems, anchors.Problem{Level: "decision", Code: "bad-mark", Req: m.Req, Place: &pl, Line: m.Line,
				Message: "an mf-" + string(m.Kind) + " directive of " + m.Req + " was in the text before Jam moved to marks, where it was no anchor: " +
					"it is escaped, so it reads as the text it was"})
		}
		return text
	}
	tree := anchors.ProtophorBooks{Pages: map[string]string{}, Files: map[string]string{}, Requests: map[string]*anchors.Request{}, Broken: map[string]bool{}}
	asIs := map[string]string{}
	for _, b := range set.Books {
		for _, f := range b.Files {
			p := b.Folder + "/" + f.Path
			if IsPage(f.Path) {
				tree.Pages[p] = escape(string(f.Data), anchors.Place{Page: p})
				// The revision a removes entry names is the page's as Check
				// reads it after: its escapes in.
				asIs[p] = anchors.StripMarks(anchors.Strip(tree.Pages[p]))
			} else {
				tree.Files[p] = string(f.Data)
			}
		}
	}
	for _, r := range set.Requests {
		if onMarks[r.ID] {
			continue
		}
		if marksOnlyFields(r) {
			problems = append(problems, anchors.Problem{Level: "decision", Code: "mixed-format", Req: r.ID,
				Message: r.ID + "'s " + anchors.RequestYML + " has fields only marks write, but its new pages hold protophor's anchors: " +
					"it converts as protophor's, so a removes entry's revision is read anew and a front entry's was is dropped"})
		}
		parsed, _ := anchors.ParseRequest(r.ID, string(r.Config))
		if parsed == nil {
			tree.Broken[r.ID] = true
			continue
		}
		for i, sl := range parsed.Slots {
			if sl.Text != nil {
				text := escape(*sl.Text, anchors.Place{Req: r.ID, Slot: sl.ID})
				parsed.Slots[i].Text = &text
			}
		}
		for _, f := range r.Files {
			text := string(f.Data)
			if IsPage(f.Path) {
				text = escape(text, anchors.Place{Page: f.Path, Req: r.ID})
			}
			parsed.Files[f.Path] = text
		}
		tree.Requests[r.ID] = parsed
	}
	m, converted := anchors.Convert(tree, func(page string) string { return anchors.RevisionID(asIs[page]) })
	// A page that changed only by its escapes isn't stale for the request
	// that removes it.
	original := map[string]string{}
	for _, b := range set.Books {
		for _, f := range b.Files {
			original[b.Folder+"/"+f.Path] = string(f.Data)
		}
	}
	converted = slices.DeleteFunc(converted, func(pr anchors.Problem) bool {
		r := tree.Requests[pr.Req]
		if pr.Code != "stale" || pr.Field != "" || pr.Slot != "" || pr.Place == nil || r == nil {
			return false
		}
		text, ok := original[pr.Place.Page]
		return ok && slices.ContainsFunc(r.Removes, func(rm anchors.Removal) bool {
			return rm.Page == pr.Place.Page && rm.Hash == anchors.PageHash(text)
		})
	})
	problems = append(problems, converted...)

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
		if onMarks[r.ID] {
			continue
		}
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

// escapeMarks returns text with each mf-del and mf-ins directive of a
// request take names escaped, a backslash before its first colon, so that
// it is no directive, and the marks it escaped.
func escapeMarks(text string, take func(req string) bool) (string, []anchors.Mark) {
	var escaped []anchors.Mark
	if !strings.Contains(text, ":mf-") {
		return text, nil
	}
	// Each pass escapes every such directive it finds; one that only an
	// escaped one hid is found by the next. One still there after the
	// passes stays a mark, and Store.Convert refuses the text it would lose
	// (SameConverted).
	for range 8 {
		marks, _ := anchors.FindMarks(text)
		var starts []int
		for _, m := range marks {
			if take(m.Req) {
				escaped = append(escaped, m)
				starts = append(starts, m.Start)
			}
		}
		if len(starts) == 0 {
			return text, escaped
		}
		for _, at := range slices.Backward(starts) {
			text = text[:at] + "\\" + text[at:]
		}
	}
	return text, escaped
}

// reEscape is a backslash escapeMarks put before an mf- directive.
var reEscape = regexp.MustCompile(`\\(:+mf-)`)

// SameConverted reports whether a page's as-is text after the conversion
// (converted) is its as-is text before it (rev), but for the backslashes
// escapeMarks puts before a directive, and the blank lines between blocks
// (SameAsIs): the only change a conversion makes to a page's as-is text.
// Such a backslash already in the text before reads the same.
func SameConverted(rev, converted []byte) bool {
	unescape := func(b []byte) []byte { return reEscape.ReplaceAll(b, []byte("$1")) }
	return SameAsIs(unescape(rev), unescape(converted))
}

// marksOnlyFields reports whether request r's request.yml reads as one in
// the marks model with no problem, has none of protophor's fields, and has
// a field only the marks model writes (a removes entry's revision, a front
// entry's was).
func marksOnlyFields(r Request) bool {
	if protophorRequest(r.Config) {
		return false
	}
	parsed, problems := anchors.ParseMarkRequest(r.ID, string(r.Config))
	if parsed == nil || len(problems) > 0 {
		return false
	}
	return len(parsed.Removes) > 0 || slices.ContainsFunc(parsed.Front, func(f anchors.FrontChange) bool { return f.Was != nil })
}

// alreadyOnMarks reports whether request r is written in the marks model,
// so a conversion leaves it as it is: its request.yml reads as one with no
// problem, has none of protophor's fields, and has a field only the marks
// model writes (a removes entry's revision, a front entry's was); and its
// new pages hold no anchor. A request with neither reads the same in both,
// and converts with no change.
func alreadyOnMarks(r Request) bool {
	if !marksOnlyFields(r) {
		return false
	}
	for _, f := range r.Files {
		if found, _ := anchors.FindAnchors(string(f.Data)); IsPage(f.Path) && len(found) > 0 {
			return false
		}
	}
	return true
}
