package anchors

// markrequest.go: a request's request.yml in the marks model
// (books-requests.md, "A request's fields"): the fields the book build's requests had,
// with no slots, removes holding the id of a page's revision, and front
// entries holding the field's as-is value (was) in place of its hash.

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// MarkRequest is a request.yml in the marks model, read.
type MarkRequest struct {
	ID        string
	Title     string
	Changelog string
	Standing  bool
	// After lists the ids of the requests this one is written against.
	After []string
	// Removes lists the pages the request removes, by their path
	// (folder first), each with the id of the page's revision it was
	// written against.
	Removes []PageRevision
	// Front lists the front-matter fields the request changes, in
	// request.yml's order.
	Front []FrontChange
	// Files maps each new file in the request's directory, by its path
	// (folder first), to its content.
	Files map[string]string
}

// PageRevision is a page a request removes and the id of the page's
// revision it was written against.
type PageRevision struct {
	Page     string
	Revision string
}

// FrontChange is a front-matter field a request changes: the field's as-is
// value it was written against (Was), its new value (Text), or both, each
// as YAML, as it reads after the field's key. A field the entry doesn't
// have is nil.
type FrontChange struct {
	Page  string
	Field string
	Was   *string
	Text  *string
}

var markRequestFields = map[string]bool{"title": true, "changelog": true, "standing": true, "after": true, "removes": true, "front": true}

// ParseMarkRequest validates the text of request id's request.yml in the
// marks model and returns the request (nil when the text isn't a YAML
// mapping) and its bad-request problems.
func ParseMarkRequest(id, text string) (*MarkRequest, []Problem) {
	var problems []Problem
	bad := func(format string, args ...any) {
		problems = append(problems, Problem{Level: "error", Code: "bad-request", Req: id, Message: RequestYML + ": " + fmt.Sprintf(format, args...)})
	}
	doc, err := parseYAML(text)
	if err != nil {
		bad("isn't valid YAML: %s", err)
		return nil, problems
	}
	if doc == nil || doc.Kind != yaml.MappingNode {
		bad("isn't a mapping of fields")
		return nil, problems
	}
	fields := entries(doc)
	for _, f := range fields {
		if !markRequestFields[f.key] {
			bad("unknown field %q", f.key)
		}
	}
	get := func(name string) *yaml.Node { return fieldOf(doc, name) }
	title, titleOK := stringValue(get("title"))
	changelog, changelogOK := stringValue(get("changelog"))
	if !titleOK || trimJSSpace(title) == "" {
		bad("title must be text")
	}
	if !changelogOK || trimJSSpace(changelog) == "" {
		bad("changelog must be text")
	}
	if changelogOK && strings.Contains(trimJSSpace(changelog), "\n") {
		bad("changelog must be one line")
	}
	r := &MarkRequest{ID: id, Title: title, Changelog: changelog, Files: map[string]string{}}
	if n := get("standing"); n != nil {
		if n.Kind != yaml.ScalarNode || tagOf(n) != "!!bool" {
			bad("standing must be true or false")
		} else {
			r.Standing, _ = strconv.ParseBool(strings.ToLower(n.Value))
		}
	}
	if n := get("after"); n != nil && !isNull(n) {
		ok := n.Kind == yaml.SequenceNode
		var after []string
		for _, c := range seqItems(n) {
			s, isString := stringValue(c)
			ok = ok && isString && s != ""
			after = append(after, s)
		}
		switch {
		case !ok:
			bad("after must be a list of request ids")
		case slices.Contains(after, id):
			bad("after can't name the request itself")
		}
		if n.Kind == yaml.SequenceNode {
			r.After = after
		}
	}
	if n := get("removes"); n != nil && !isNull(n) {
		if n.Kind != yaml.MappingNode {
			bad("removes must map pages to revisions")
		} else {
			for _, e := range entries(n) {
				rev := ""
				if v := resolve(e.value); v != nil && v.Kind == yaml.ScalarNode && !isNull(v) {
					rev = keyString(v)
				}
				if rev == "" {
					bad("removes: %s needs the id of the page's revision", e.key)
				}
				r.Removes = append(r.Removes, PageRevision{Page: e.key, Revision: rev})
			}
		}
	}
	if n := get("front"); n != nil && !isNull(n) {
		if n.Kind != yaml.MappingNode {
			bad("front must map pages to fields")
		} else {
			for _, p := range entries(n) {
				if p.value.Kind != yaml.MappingNode {
					bad("front: %s must map fields to entries", p.key)
					continue
				}
				for _, e := range entries(p.value) {
					r.Front = append(r.Front, frontChange(p.key, e, func(format string, args ...any) {
						bad("front: %s: %s: "+format, append([]any{p.key, e.key}, args...)...)
					}))
				}
			}
		}
	}
	return r, problems
}

// frontChange reads front entry e of page, saying what is wrong with it to
// bad.
func frontChange(page string, e entry, bad func(string, ...any)) FrontChange {
	f := FrontChange{Page: page, Field: e.key}
	if e.value.Kind != yaml.MappingNode {
		bad("must be a mapping with was, text or both")
		return f
	}
	for _, x := range entries(e.value) {
		v, isString := stringValue(x.value)
		switch x.key {
		case "was", "text":
			if !isString {
				bad("%s must be text", x.key)
			} else if !frontValueOK(v) {
				bad("%s isn't a YAML value", x.key)
			}
			if x.key == "was" {
				f.Was = &v
			} else {
				f.Text = &v
			}
		default:
			bad("unknown field %q", x.key)
		}
	}
	if f.Was == nil && f.Text == nil {
		bad("has neither was nor text")
	}
	return f
}

// WriteMarkRequest returns the text of r's request.yml: its fields in the
// format's order, standing and after only when they aren't the defaults,
// removes and front only when they hold something, removes by page, the
// front entries by page, and each entry's was and text as a literal block,
// or in double quotes where a literal block can't hold it, as
// WriteRequest writes them. It refuses a request whose text
// ParseMarkRequest would find a problem in, or would read otherwise.
func WriteMarkRequest(r *MarkRequest) (string, error) {
	id := r.ID
	if id == "" {
		id = "request"
	}
	var pages []string
	front := map[string][]FrontChange{}
	for _, f := range r.Front {
		if _, ok := front[f.Page]; !ok {
			pages = append(pages, f.Page)
		}
		front[f.Page] = append(front[f.Page], f)
	}
	sort.Strings(pages)
	// typ is how a was or text value is written: as a literal block, or in
	// double quotes where a literal block can't hold it.
	typ := func(text string) scalarType {
		root, err := parseYAML("    text: " + yamlScalar(text, "      ", false, scalarLiteral) + "\n")
		if err != nil || root == nil || root.Kind != yaml.MappingNode {
			return scalarDouble
		}
		if back, ok := stringValue(fieldOf(root, "text")); !ok || back != text {
			return scalarDouble
		}
		return scalarLiteral
	}
	var b strings.Builder
	pair := func(key, value string) {
		b.WriteString(key + ":")
		if value != "" && value[0] != '\n' {
			b.WriteByte(' ')
		}
		b.WriteString(value)
		b.WriteByte('\n')
	}
	pair("title", yamlScalar(r.Title, "  ", false, scalarPlain))
	pair("changelog", yamlScalar(r.Changelog, "  ", false, scalarPlain))
	if r.Standing {
		pair("standing", "true")
	}
	if len(r.After) > 0 {
		b.WriteString("after:\n")
		for _, a := range r.After {
			b.WriteString("  - " + yamlScalar(a, "    ", false, scalarPlain) + "\n")
		}
	}
	if len(r.Removes) > 0 {
		removes := slices.Clone(r.Removes)
		sort.SliceStable(removes, func(i, j int) bool { return removes[i].Page < removes[j].Page })
		b.WriteString("removes:\n")
		for _, rm := range removes {
			pair("  "+yamlScalar(rm.Page, "  ", true, scalarPlain), yamlScalar(rm.Revision, "    ", false, scalarPlain))
		}
	}
	if len(r.Front) > 0 {
		b.WriteString("front:\n")
		for _, page := range pages {
			b.WriteString("  " + yamlScalar(page, "  ", true, scalarPlain) + ":\n")
			for _, f := range front[page] {
				key := "    " + yamlScalar(f.Field, "    ", true, scalarPlain)
				if f.Was == nil && f.Text == nil {
					pair(key, "{}")
					continue
				}
				b.WriteString(key + ":\n")
				if f.Was != nil {
					pair("      was", yamlScalar(*f.Was, "        ", false, typ(*f.Was)))
				}
				if f.Text != nil {
					pair("      text", yamlScalar(*f.Text, "        ", false, typ(*f.Text)))
				}
			}
		}
	}
	out := b.String()
	back, problems := ParseMarkRequest(id, out)
	if len(problems) > 0 {
		var reasons []string
		for _, p := range problems {
			reasons = append(reasons, p.Message)
		}
		return "", refused(id, reasons)
	}
	if differs := markRequestDifferences(r, back); len(differs) > 0 {
		var reasons []string
		for _, f := range differs {
			reasons = append(reasons, f+" doesn't read back as it was given")
		}
		return "", refused(id, reasons)
	}
	return out, nil
}

// markRequestDifferences returns the fields of r that back, the request
// read from what WriteMarkRequest wrote, holds otherwise.
func markRequestDifferences(r, back *MarkRequest) []string {
	var differs []string
	if back.Title != r.Title {
		differs = append(differs, "title")
	}
	if back.Changelog != r.Changelog {
		differs = append(differs, "changelog")
	}
	if back.Standing != r.Standing {
		differs = append(differs, "standing")
	}
	if !slices.Equal(back.After, r.After) && len(back.After)+len(r.After) > 0 {
		differs = append(differs, "after")
	}
	removes := map[string]string{}
	for _, rm := range back.Removes {
		removes[rm.Page] = rm.Revision
	}
	for _, rm := range r.Removes {
		if v, ok := removes[rm.Page]; !ok || v != rm.Revision {
			differs = append(differs, "removes: "+rm.Page)
		}
	}
	same := func(x, y *string) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
	for _, f := range r.Front {
		i := slices.IndexFunc(back.Front, func(g FrontChange) bool { return g.Page == f.Page && g.Field == f.Field })
		if i < 0 || !same(back.Front[i].Was, f.Was) || !same(back.Front[i].Text, f.Text) {
			differs = append(differs, "front: "+f.Page+": "+f.Field)
		}
	}
	return differs
}

// refused is WriteMarkRequest's error for request id: why it can't write it.
func refused(id string, reasons []string) error {
	return fmt.Errorf("WriteMarkRequest %s: refused: %s", id, strings.Join(reasons, "; "))
}
