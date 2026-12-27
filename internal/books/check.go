package books

import (
	"fmt"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// Finding is one problem Check found in a book.yml, a map.yml, or a
// request: its level, code, file, line, and message, with the request it is
// about.
type Finding struct {
	Level   string `json:"level"`
	Code    string `json:"code,omitempty"`
	Request string `json:"request,omitempty"` // the request's id; "" for the map or a book
	File    string `json:"file"`
	Line    int    `json:"line"`
	Page    string `json:"page,omitempty"` // a page id (the block model)
	Node    string `json:"node,omitempty"` // a node id (the block model)
	Message string `json:"message"`
}

// MapFile is the map's file name, as its findings name it.
const MapFile = "map.yml"

// BookConfig is what a book.yml says that Jam keeps.
type BookConfig struct {
	Name  string
	Title string
	Label string   // "" when it has none
	Nav   []string // its nav files; nil when it names none
}

// label is a book.yml's label: empty, or a prefix ending in / with nothing a
// district's glob reads as a pattern (the book catalog's rule).
var label = regexp.MustCompile(`^(?:[^\s*?[\\]+/)?$`)

// ParseBookConfig reads a book.yml, as the book catalog reads it: it
// needs a name and a title, and its label, when it has one (a null one is
// none), must be one. file names it in the findings.
func ParseBookConfig(file string, yml []byte) (BookConfig, []Finding) {
	var fs []Finding
	bad := func(code, msg string) {
		fs = append(fs, Finding{Level: "error", Code: code, File: file, Line: 1, Message: msg})
	}
	top, err := parseYAML(yml)
	if err != nil {
		bad("", "book.yml isn't valid YAML: "+err.msg)
		return BookConfig{}, fs
	}
	if top != nil && top.Kind != yaml.MappingNode {
		bad("", "book.yml is not a mapping")
		return BookConfig{}, fs
	}
	var c BookConfig
	for _, f := range []struct {
		key string
		to  *string
	}{{"name", &c.Name}, {"title", &c.Title}} {
		s, ok := str(get(top, f.key))
		if !ok {
			bad("", "book.yml has no "+f.key)
		}
		*f.to = s
	}
	if n := deref(get(top, "label")); n != nil && n.Tag != "!!null" {
		s, ok := str(n)
		if !ok || !label.MatchString(s) {
			bad("bad-label", `book.yml's label is not a prefix of labels, ending in / with no space, *, ?, [ or \, such as arch/`)
			s = ""
		}
		c.Label = s
	}
	if nav, ok := strs(get(top, "nav")); ok && len(nav) > 0 {
		c.Nav = nav
	}
	return c, fs
}

// ParseMap reads a map.yml and checks it, as the book build's map reader
// did: it returns the map, with height 1 by default, or
// nil and the bad-map findings.
func ParseMap(yml []byte) (*status.Map, []Finding) {
	var fs []Finding
	problem := func(n *yaml.Node, msg string) {
		line := 1
		if n != nil && n.Line > 0 {
			line = n.Line
		}
		fs = append(fs, Finding{Level: "error", Code: "bad-map", File: MapFile, Line: line, Message: msg})
	}
	top, perr := parseYAML(yml)
	if perr != nil {
		fs = append(fs, Finding{Level: "error", Code: "bad-map", File: MapFile, Line: perr.line, Message: "map.yml isn't valid YAML: " + perr.msg})
		return nil, fs
	}
	if top == nil || top.Kind != yaml.MappingNode {
		problem(top, "map.yml is not a mapping")
		return nil, fs
	}
	m := &status.Map{Districts: []status.District{}, Links: [][]string{}}
	title, ok := str(get(top, "title"))
	if !ok {
		problem(top, "map.yml has no title")
	}
	m.Title = title
	ds := get(top, "districts")
	if ds == nil || ds.Kind != yaml.SequenceNode {
		problem(or(ds, top), "map.yml has no list of districts")
		ds = nil
	}
	ids := map[string]bool{}
	for i, d := range seq(ds) {
		if d.Kind != yaml.MappingNode {
			problem(d, fmt.Sprintf("district %d is not a mapping", i+1))
			continue
		}
		id, idOK := str(get(d, "id"))
		name := id
		if !idOK || id == "" {
			name = strconv.Itoa(i + 1)
		}
		switch {
		case !idOK || id == "":
			problem(d, "district "+name+" has no id")
		case id == status.Unplaced:
			problem(d, "district _unplaced: the id is the view's own lot")
		case ids[id]:
			problem(d, "two districts with id "+id)
		default:
			ids[id] = true
		}
		dn, ok := str(get(d, "name"))
		if !ok || dn == "" {
			problem(d, "district "+name+" has no name")
		}
		pair := func(f string) []float64 {
			n := deref(get(d, f))
			if n != nil && n.Kind == yaml.SequenceNode && len(n.Content) == 2 {
				x, okx := num(n.Content[0])
				y, oky := num(n.Content[1])
				if okx && oky {
					return []float64{x, y}
				}
			}
			problem(d, "district "+name+"'s "+f+" is not two numbers")
			return nil
		}
		district := status.District{ID: id, Name: dn, At: pair("at"), Size: pair("size"), Height: 1, Teams: []string{}, Pages: []string{}}
		if n := get(d, "height"); n != nil {
			h, ok := num(n)
			if !ok {
				problem(d, "district "+name+"'s height is not a number")
			}
			district.Height = h
		}
		if n := deref(get(d, "outside")); n != nil {
			if n.Tag != "!!bool" {
				problem(d, "district "+name+"'s outside is not true or false")
			}
			district.Outside = n.Value == "true"
		}
		for _, f := range []struct {
			key string
			to  *[]string
		}{{"teams", &district.Teams}, {"pages", &district.Pages}} {
			n := get(d, f.key)
			if n == nil {
				continue
			}
			l, ok := strs(n)
			if !ok {
				problem(d, "district "+name+"'s "+f.key+" is not a list of strings")
				continue
			}
			*f.to = l
		}
		for _, g := range district.Pages {
			if why := badGlob(g); why != "" {
				problem(d, "district "+name+"'s page glob "+g+": "+why)
			}
		}
		m.Districts = append(m.Districts, district)
	}
	if ln := get(top, "links"); ln != nil {
		if ln.Kind != yaml.SequenceNode {
			problem(ln, "map.yml's links is not a list")
		}
		for i, l := range seq(ln) {
			pair, ok := strs(l)
			if !ok || len(pair) != 2 {
				problem(l, fmt.Sprintf("link %d is not two district ids", i+1))
				continue
			}
			for _, id := range pair {
				if !ids[id] {
					problem(l, "link "+pair[0]+" – "+pair[1]+" names "+id+", which is no district")
				}
			}
			m.Links = append(m.Links, pair)
		}
	}
	if len(fs) > 0 {
		return nil, fs
	}
	return m, nil
}

// badGlob says why glob is malformed, as the map's glob compile does:
// what path.Match rejects with ErrBadPattern, and a range from high to low,
// which path.Match takes but which matches nothing. "" means it is fine.
func badGlob(glob string) string {
	cs := []rune(glob)
	i := 0
	// esc reads one class character; ok is false where a class wants one.
	esc := func() (rune, bool) {
		if i >= len(cs) {
			return 0, false
		}
		c := cs[i]
		i++
		if c == '\\' {
			if i >= len(cs) {
				return 0, false
			}
			i++
			return cs[i-1], true
		}
		return c, c != '-' && c != ']'
	}
	for i < len(cs) {
		c := cs[i]
		i++
		switch c {
		case '\\':
			if i >= len(cs) {
				return `it ends in \`
			}
			i++
		case '[':
			if i < len(cs) && cs[i] == '^' {
				i++
			}
			for ranges := 0; ; ranges++ {
				if i >= len(cs) {
					return "a [ has no ]"
				}
				if cs[i] == ']' && ranges > 0 {
					i++
					break
				}
				lo, ok := esc()
				if !ok {
					return "a class has a bad character"
				}
				if i < len(cs) && cs[i] == '-' {
					i++
					hi, ok := esc()
					if !ok {
						return "a class has a bad range"
					}
					if hi < lo {
						return fmt.Sprintf("the range %c-%c runs backwards", lo, hi)
					}
				}
			}
		}
	}
	return ""
}

// yamlError is a YAML syntax error: its line (1 when it names none) and
// its first line of text.
type yamlError struct {
	line int
	msg  string
}

var yamlLine = regexp.MustCompile(`^yaml: line (\d+): `)

// parseYAML parses one YAML document and returns its top node, nil for an
// empty document.
func parseYAML(b []byte) (*yaml.Node, *yamlError) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		msg, _, _ := strings.Cut(err.Error(), "\n")
		e := &yamlError{line: 1, msg: strings.TrimPrefix(msg, "yaml: ")}
		if m := yamlLine.FindStringSubmatch(msg); m != nil {
			e.line, _ = strconv.Atoi(m[1])
			e.msg = strings.TrimPrefix(msg, m[0])
		}
		return nil, e
	}
	if len(doc.Content) == 0 {
		return nil, nil
	}
	return deref(doc.Content[0]), nil
}

func deref(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

// get is a mapping's value for key, an alias as it stands (map.yml's
// districts and links must be lists, not aliases of one); nil when n isn't a
// mapping or has none.
func get(n *yaml.Node, key string) *yaml.Node {
	n = deref(n)
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

func seq(n *yaml.Node) []*yaml.Node {
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}
	out := make([]*yaml.Node, len(n.Content))
	for i, c := range n.Content {
		out[i] = deref(c)
	}
	return out
}

func or(a, b *yaml.Node) *yaml.Node {
	if a != nil {
		return a
	}
	return b
}

func str(n *yaml.Node) (string, bool) {
	n = deref(n)
	if n == nil || n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
		return "", false
	}
	return n.Value, true
}

func strs(n *yaml.Node) ([]string, bool) {
	n = deref(n)
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil, false
	}
	out := []string{}
	for _, c := range seq(n) {
		s, ok := str(c)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// num is a finite number, as Number.isFinite takes one.
func num(n *yaml.Node) (float64, bool) {
	n = deref(n)
	if n == nil || n.Kind != yaml.ScalarNode || (n.Tag != "!!int" && n.Tag != "!!float") {
		return 0, false
	}
	var f float64
	if err := n.Decode(&f); err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, false
	}
	return f, true
}

// MarkTree is set's books and open requests as the marks model reads them
// (anchors.Books): every file of every book by its path
// (folder first), and each request read from its request.yml, with its
// new files; Broken when its request.yml can't be read. It returns the
// requests' bad-request problems.
func MarkTree(set Set) (anchors.Books, []anchors.Problem) {
	tree := anchors.Books{Pages: map[string]string{}, Files: map[string]string{}, Requests: map[string]*anchors.MarkRequest{}, Broken: map[string]bool{}}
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
	var problems []anchors.Problem
	for _, r := range set.Requests {
		parsed, found := anchors.ParseMarkRequest(r.ID, string(r.Config))
		problems = append(problems, found...)
		if parsed == nil {
			tree.Broken[r.ID] = true
			continue
		}
		for _, f := range r.Files {
			parsed.Files[f.Path] = string(f.Data)
		}
		tree.Requests[r.ID] = parsed
	}
	return tree, problems
}

// excludes is a book's exclude folders, from its book.yml, without their
// trailing slashes.
func excludes(b Book) []string {
	var y struct {
		Exclude []string `yaml:"exclude"`
	}
	_ = yaml.Unmarshal(b.Config, &y)
	out := make([]string, len(y.Exclude))
	for i, e := range y.Exclude {
		out[i] = strings.TrimRight(e, "/")
	}
	return out
}

// inFolders reports whether p, a path in a book, is in one of folders.
func inFolders(p string, folders []string) bool {
	return slices.ContainsFunc(folders, func(f string) bool { return strings.HasPrefix(p, f+"/") })
}

// LabelledPage is a page the map's districts are checked against: its file
// (a marks page's path, folder first) or its id (a tree page's), and its label.
type LabelledPage struct{ File, Page, Label string }

// MapFindings is the map's own findings for either model (books-map.md,
// "The findings"): its bad-map findings, each district that covers no page,
// and each page no district covers. mapYAML, when set, is parsed and
// replaces m; with neither there are none. A finding on a page names its
// File, or its Page id when it has no file.
func MapFindings(mapYAML []byte, m *status.Map, pages []LabelledPage) []Finding {
	var fs []Finding
	if len(mapYAML) > 0 {
		var bad []Finding
		m, bad = ParseMap(mapYAML)
		fs = append(fs, bad...)
	}
	if m == nil {
		return fs
	}
	covers := func(d status.District, label string) bool {
		return slices.ContainsFunc(d.Pages, func(g string) bool {
			ok, _ := path.Match(g, label)
			return ok
		})
	}
	lines := districtLines(mapYAML)
	for i, d := range m.Districts {
		if !slices.ContainsFunc(pages, func(p LabelledPage) bool { return covers(d, p.Label) }) {
			line := 1
			if i < len(lines) {
				line = lines[i]
			}
			fs = append(fs, Finding{Level: "info", Code: "map-empty-district", File: MapFile, Line: line, Message: "district " + d.ID + " covers no page"})
		}
	}
	for _, p := range pages {
		if !slices.ContainsFunc(m.Districts, func(d status.District) bool { return covers(d, p.Label) }) {
			fs = append(fs, Finding{Level: "info", Code: "map-uncovered-page", File: p.File, Page: p.Page, Line: 1, Message: "no district covers " + p.Label})
		}
	}
	return fs
}

// districtLines is the line of each district in map.yml.
func districtLines(yml []byte) []int {
	top, _ := parseYAML(yml)
	var out []int
	for _, d := range seq(deref(get(top, "districts"))) {
		out = append(out, d.Line)
	}
	return out
}
