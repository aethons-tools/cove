package anchors

import (
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// RequestYML is the name of a request's file in its directory.
const RequestYML = "request.yml"

// Request is a request.yml, read (metafore-requests.md, "request.yml").
type Request struct {
	ID        string
	Title     string
	Changelog string
	Standing  bool
	// After lists the ids of the requests this one is written against.
	After []string
	// Removes lists the pages the request removes, by their path under
	// metafore/books/, each with the hash of the whole page.
	Removes []Removal
	// Slots lists the request's slots in request.yml's order (slot ids
	// that are numbers first, ascending, as JavaScript orders them).
	Slots []Slot
	// Files maps each new file in the request's directory, by its path
	// under metafore/books/, to its content.
	Files map[string]string
}

// Removal is a page a request removes and the hash of the page.
type Removal struct {
	Page string
	Hash string
}

// Slot is a request's slot: the hash of the text its anchor encloses, the
// text that replaces it, or both, as the anchor's kind needs. A field the
// slot doesn't have is nil.
type Slot struct {
	ID       string
	Anchored *string
	Text     *string
}

// Slot returns the request's slot with id.
func (r *Request) Slot(id string) (Slot, bool) {
	for _, s := range r.Slots {
		if s.ID == id {
			return s, true
		}
	}
	return Slot{}, false
}

var (
	reHash        = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	requestFields = map[string]bool{"title": true, "changelog": true, "standing": true, "after": true, "removes": true, "slots": true}
	slotFields    = map[string]bool{"anchored": true, "text": true}
)

// ParseRequest validates the text of request id's request.yml and returns
// the request (nil when the text isn't a YAML mapping) and its bad-request
// problems.
func ParseRequest(id, text string) (*Request, []Problem) {
	var problems []Problem
	bad := func(format string, args ...any) {
		problems = append(problems, Problem{Level: "error", Code: "bad-request", Req: id, Message: RequestYML + ": " + fmt.Sprintf(format, args...)})
	}
	doc, err := parseYAML(text)
	if err != nil {
		bad("isn't valid YAML: %s", err)
		return nil, problems
	}
	// A key twice is a duplicate, and so are 1 and "1", which JavaScript
	// takes as one key.
	duplicate := false
	visitMappings(doc, func(m *yaml.Node) {
		seen := map[string]bool{}
		for i := 0; i < len(m.Content); i += 2 {
			k := keyString(m.Content[i])
			if seen[k] {
				bad("duplicate key %q", k)
				duplicate = true
			}
			seen[k] = true
		}
	})
	if duplicate {
		return nil, problems
	}
	if doc == nil || doc.Kind != yaml.MappingNode {
		bad("isn't a mapping of fields")
		return nil, problems
	}
	fields := entries(doc)
	for _, f := range fields {
		if !requestFields[f.key] {
			bad("unknown field %q", f.key)
		}
	}
	get := func(name string) *yaml.Node {
		for _, f := range fields {
			if f.key == name {
				return f.value
			}
		}
		return nil
	}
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
	r := &Request{ID: id, Title: title, Changelog: changelog, Files: map[string]string{}}
	if n := get("standing"); n != nil {
		if n.Kind != yaml.ScalarNode || n.Tag != "!!bool" {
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
			bad("removes must map pages to hashes")
		} else {
			for _, e := range entries(n) {
				h, _ := stringValue(e.value)
				if !reHash.MatchString(h) {
					bad("removes: %s needs a sha256: hash", e.key)
				}
				r.Removes = append(r.Removes, Removal{Page: e.key, Hash: h})
			}
		}
	}
	if n := get("slots"); n != nil && !isNull(n) {
		if n.Kind != yaml.MappingNode {
			bad("slots must map slot ids to slots")
		} else {
			for _, e := range entries(n) {
				if e.value.Kind != yaml.MappingNode {
					bad("slot %s must be a mapping with anchored, text or both", e.key)
					continue
				}
				slot := Slot{ID: e.key}
				for _, f := range entries(e.value) {
					if !slotFields[f.key] {
						bad("slot %s: unknown field %q", e.key, f.key)
					}
				}
				for _, f := range entries(e.value) {
					v, isString := stringValue(f.value)
					if !isString && !isNull(f.value) {
						// Not text, and not empty either.
						v = "\x00" + f.value.Value
					}
					switch f.key {
					case "anchored":
						slot.Anchored = &v
					case "text":
						slot.Text = &v
					}
				}
				if slot.Anchored == nil && slot.Text == nil {
					bad("slot %s has neither anchored nor text", e.key)
				}
				if slot.Anchored != nil && !reHash.MatchString(*slot.Anchored) {
					bad("slot %s: anchored must be a sha256: hash", e.key)
				}
				if slot.Text != nil {
					if _, isString := stringValue(fieldOf(e.value, "text")); !isString {
						bad("slot %s: text must be text", e.key)
					}
				}
				r.Slots = append(r.Slots, slot)
			}
		}
	}
	return r, problems
}

// parseYAML returns the document's root node (nil when it is empty), or why
// it isn't one valid YAML document. A key twice in a mapping is invalid, as
// the yaml package protophor uses has it.
func parseYAML(text string) (*yaml.Node, error) {
	dec := yaml.NewDecoder(strings.NewReader(text))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, errors.New(strings.TrimPrefix(err.Error(), "yaml: "))
	}
	var more yaml.Node
	if err := dec.Decode(&more); err == nil {
		return nil, errors.New("Source contains multiple documents; please use YAML.parseAllDocuments()")
	}
	root := resolve(&doc)
	if root.Kind == yaml.DocumentNode {
		if len(root.Content) == 0 {
			return nil, nil
		}
		root = resolve(root.Content[0])
	}
	var dup error
	visitMappings(root, func(m *yaml.Node) {
		seen := map[string]bool{}
		for i := 0; i < len(m.Content) && dup == nil; i += 2 {
			k := m.Content[i]
			key := keyValue(k)
			if seen[key] {
				dup = fmt.Errorf("Map keys must be unique at line %d, column %d:", k.Line, k.Column)
			}
			seen[key] = true
		}
	})
	if dup != nil {
		return nil, dup
	}
	if isNull(root) {
		return nil, nil
	}
	return root, nil
}

func resolve(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

func visitMappings(n *yaml.Node, fn func(*yaml.Node)) {
	if n == nil {
		return
	}
	if n.Kind == yaml.MappingNode {
		fn(n)
	}
	if n.Kind == yaml.AliasNode {
		return
	}
	for _, c := range n.Content {
		visitMappings(c, fn)
	}
}

type entry struct {
	key   string
	value *yaml.Node
}

// entries returns a mapping's entries in the order JavaScript gives an
// object's keys: those that are array indexes first, ascending, then the
// others in the order written.
func entries(m *yaml.Node) []entry {
	var out []entry
	for i := 0; i+1 < len(m.Content); i += 2 {
		out = append(out, entry{keyString(m.Content[i]), resolve(m.Content[i+1])})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, aIndex := arrayIndex(out[i].key)
		b, bIndex := arrayIndex(out[j].key)
		if aIndex && bIndex {
			return a < b
		}
		return aIndex && !bIndex
	})
	return out
}

func arrayIndex(key string) (uint64, bool) {
	n, err := strconv.ParseUint(key, 10, 32)
	if err != nil || n == math.MaxUint32 || strconv.FormatUint(n, 10) != key {
		return 0, false
	}
	return n, true
}

// keyString returns a key as JavaScript's String() writes the value the
// yaml package reads.
func keyString(k *yaml.Node) string {
	k = resolve(k)
	if k.Kind != yaml.ScalarNode {
		return "[object Object]"
	}
	switch k.Tag {
	case "!!null":
		return "null"
	case "!!bool":
		return strings.ToLower(k.Value)
	case "!!int", "!!float":
		if f, ok := number(k); ok {
			return jsNumber(f)
		}
	}
	return k.Value
}

// keyValue identifies a key by its type and value, as the yaml package
// compares keys for uniqueness.
func keyValue(k *yaml.Node) string {
	k = resolve(k)
	if k.Kind != yaml.ScalarNode {
		return fmt.Sprintf("%p", k)
	}
	switch k.Tag {
	case "!!int", "!!float":
		return "n:" + keyString(k)
	case "!!str":
		return "s:" + k.Value
	}
	return k.Tag + ":" + keyString(k)
}

func number(n *yaml.Node) (float64, bool) {
	v := strings.ReplaceAll(n.Value, "_", "")
	if n.Tag == "!!int" {
		if i, err := strconv.ParseInt(v, 0, 64); err == nil {
			return float64(i), true
		}
		if strings.HasPrefix(v, "0o") {
			if i, err := strconv.ParseInt(v[2:], 8, 64); err == nil {
				return float64(i), true
			}
		}
		if i, err := strconv.ParseInt(v, 10, 64); err == nil {
			return float64(i), true
		}
		return 0, false
	}
	switch strings.ToLower(strings.TrimLeft(v, "+")) {
	case ".inf":
		return math.Inf(1), true
	case "-.inf":
		return math.Inf(-1), true
	case ".nan":
		return math.NaN(), true
	}
	f, err := strconv.ParseFloat(v, 64)
	return f, err == nil
}

// jsNumber writes a number as JavaScript's String() does, for the numbers
// a key is likely to be.
func jsNumber(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case math.IsNaN(f):
		return "NaN"
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// stringValue returns a node's text, and whether it is text (a string,
// as the yaml package reads it).
func stringValue(n *yaml.Node) (string, bool) {
	n = resolve(n)
	if n == nil || n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
		return "", false
	}
	return n.Value, true
}

func isNull(n *yaml.Node) bool {
	n = resolve(n)
	return n == nil || (n.Kind == yaml.ScalarNode && n.Tag == "!!null")
}

func seqItems(n *yaml.Node) []*yaml.Node {
	if n.Kind != yaml.SequenceNode {
		return nil
	}
	return n.Content
}

func fieldOf(m *yaml.Node, key string) *yaml.Node {
	for _, e := range entries(m) {
		if e.key == key {
			return e.value
		}
	}
	return nil
}
