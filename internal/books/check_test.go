package books_test

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// Cove's map.yml, as it stood in git before Jam held it, reads with no finding.
func TestParseMapCove(t *testing.T) {
	yml, err := os.ReadFile("testdata/cove-map.yml")
	if err != nil {
		t.Fatal(err)
	}
	m, fs := books.ParseMap(yml)
	if len(fs) > 0 || m == nil || m.Title != "Jam" || len(m.Districts) == 0 {
		t.Fatalf("map = %+v, findings = %+v", m, fs)
	}
}

func TestParseMapDefaults(t *testing.T) {
	m, fs := books.ParseMap([]byte("title: T\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 2]}\n  - {id: b, name: B, at: [-4.6, 7], size: [3.4, 4], height: 2, outside: true, teams: [AET], pages: ['arch/*']}\nlinks:\n  - [a, b]\n"))
	want := &status.Map{Title: "T", Districts: []status.District{
		{ID: "a", Name: "A", At: []float64{0, 0}, Size: []float64{1, 2}, Height: 1, Teams: []string{}, Pages: []string{}},
		{ID: "b", Name: "B", At: []float64{-4.6, 7}, Size: []float64{3.4, 4}, Height: 2, Outside: true, Teams: []string{"AET"}, Pages: []string{"arch/*"}},
	}, Links: [][]string{{"a", "b"}}}
	if len(fs) > 0 || !reflect.DeepEqual(m, want) {
		t.Fatalf("map = %+v, findings = %+v", m, fs)
	}
}

// The cases protophor's map.test.js gives readMap.
func TestParseMapFindings(t *testing.T) {
	type f struct {
		line int
		msg  string
	}
	for _, c := range []struct {
		name, yml string
		want      []f // line 0: any
	}{
		{"duplicate id", "title: T\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 1]}\n  - {id: a, name: B, at: [2, 0], size: [1, 1]}\n",
			[]f{{4, "two districts with id a"}}},
		{"unknown link", "title: T\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 1]}\nlinks:\n  - [a, nowhere]\n",
			[]f{{5, "link a – nowhere names nowhere, which is no district"}}},
		{"missing fields", "title: T\ndistricts:\n  - {id: a, at: [0], size: [1, 1], pages: x}\n",
			[]f{{3, "district a has no name"}, {3, "district a's at is not two numbers"}, {3, "district a's pages is not a list of strings"}}},
		{"bad globs", "title: T\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 1], pages: [arch/x, \"arch/[z-a]\", \"arch/[\", \"a\\\\\", \"[]]\"]}\n",
			[]f{
				{3, "district a's page glob arch/[z-a]: the range z-a runs backwards"},
				{3, "district a's page glob arch/[: a [ has no ]"},
				{3, `district a's page glob a\: it ends in \`},
				{3, "district a's page glob []]: a class has a bad character"},
			}},
		{"districts alias", "title: T\nx: &l\n  - &d {id: a, name: A, at: [0, 0], size: [1, 1]}\ndistricts: *l\n", []f{{0, "map.yml has no list of districts"}}},
		{"links alias", "title: T\ndistricts:\n  - &d {id: a, name: A, at: [0, 0], size: [1, 1]}\nl: &l [[a, a]]\nlinks: *l\n", []f{{0, "map.yml's links is not a list"}}},
		{"unplaced", "title: T\ndistricts:\n  - {id: _unplaced, name: A, at: [0, 0], size: [1, 1]}\n", []f{{3, "district _unplaced: the id is the view's own lot"}}},
		{"not a mapping", "- a\n", []f{{1, "map.yml is not a mapping"}}},
		{"empty", "", []f{{1, "map.yml is not a mapping"}}},
		{"no title", "districts: []\n", []f{{1, "map.yml has no title"}}},
		{"bad height and outside", "title: T\ndistricts:\n  - {id: a, name: A, at: [0, .inf], size: [1, 1], height: x, outside: 1}\n",
			[]f{{3, "district a's at is not two numbers"}, {3, "district a's height is not a number"}, {3, "district a's outside is not true or false"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, fs := books.ParseMap([]byte(c.yml))
			if m != nil || len(fs) != len(c.want) {
				t.Fatalf("map = %+v, findings = %+v", m, fs)
			}
			for i, w := range c.want {
				g := fs[i]
				if g.Level != "error" || g.Code != "bad-map" || g.File != "metafore/map.yml" || g.Message != w.msg || (w.line != 0 && g.Line != w.line) {
					t.Errorf("finding %d = %+v, want %+v", i, g, w)
				}
			}
		})
	}
}

func TestParseMapBadYAML(t *testing.T) {
	m, fs := books.ParseMap([]byte("title: T\ndistricts: [\n"))
	if m != nil || len(fs) != 1 || fs[0].Code != "bad-map" || fs[0].Line < 1 {
		t.Fatalf("map = %+v, findings = %+v", m, fs)
	}
}

func TestParseBookConfig(t *testing.T) {
	c, fs := books.ParseBookConfig("metafore/books/architecture/book.yml", []byte("name: arch\ntitle: Architecture\nlabel: arch/\nnav: [nav.md, more.md]\n"))
	if len(fs) > 0 || !reflect.DeepEqual(c, books.BookConfig{Name: "arch", Title: "Architecture", Label: "arch/", Nav: []string{"nav.md", "more.md"}}) {
		t.Fatalf("config = %+v, findings = %+v", c, fs)
	}
	c, fs = books.ParseBookConfig("b.yml", []byte("name: help\ntitle: Help\n"))
	if len(fs) > 0 || c.Label != "" {
		t.Fatalf("no label: config = %+v, findings = %+v", c, fs)
	}
	// A null label is none, as protophor's catalog.js has it (yml.label ?? '').
	for _, l := range []string{"", "~", "null"} {
		c, fs := books.ParseBookConfig("b.yml", []byte("name: n\ntitle: T\nlabel: "+l+"\n"))
		if len(fs) > 0 || c.Label != "" {
			t.Errorf("label %q: config = %+v, findings = %+v", l, c, fs)
		}
	}
	for _, l := range []string{"arch", "'a b/'", "'a*/'", "'[x]/'", `'a\/'`, "7"} {
		_, fs := books.ParseBookConfig("b.yml", []byte("name: n\ntitle: T\nlabel: "+l+"\n"))
		if len(fs) != 1 || fs[0].Code != "bad-label" || fs[0].File != "b.yml" {
			t.Errorf("label %q: findings = %+v", l, fs)
		}
	}
	for _, yml := range []string{"title: T\n", "name: n\n", "[a]\n", "name: [\n"} {
		if _, fs := books.ParseBookConfig("b.yml", []byte(yml)); len(fs) == 0 {
			t.Errorf("%q: no finding", yml)
		}
	}
}

// checkSet is a small project for Check: a help book whose start page holds
// COV-1's insert, which links to the other page, and a map that covers it.
type checkSet struct {
	bookYML, start, mapYML string
	extra                  map[string]string // more help pages, by path
	requests               map[string]string // request.yml, by id
	files                  map[string][]books.File
}

func newCheckSet() *checkSet {
	return &checkSet{
		bookYML:  "name: help\ntitle: Help\nlabel: help/\n",
		start:    "# Start\n\nIntro.\n\n::mf-insert{req=COV-1 id=1}\n",
		mapYML:   "title: M\ndistricts:\n  - {id: h, name: H, at: [0, 0], size: [1, 1], pages: ['help/*']}\n",
		extra:    map[string]string{},
		requests: map[string]string{"COV-1": "title: T\nchangelog: C\nslots:\n  1:\n    text: |\n      See [Other](other.md).\n"},
		files:    map[string][]books.File{},
	}
}

func (c *checkSet) set() books.Set {
	files := []books.File{
		{Path: "nav.md", Data: []byte("* [Start](start.md)\n")},
		{Path: "other.md", Data: []byte("# Other\n")},
		{Path: "start.md", Data: []byte(c.start)},
	}
	for p, text := range c.extra {
		files = append(files, books.File{Path: p, Data: []byte(text)})
	}
	set := books.Set{Commit: "c1", Books: []books.BookFiles{{Book: books.Book{Name: "help", Folder: "help", Config: []byte(c.bookYML)}, Files: files}}}
	for id, yml := range c.requests {
		set.Requests = append(set.Requests, books.Request{ID: id, Config: []byte(yml), Files: c.files[id]})
	}
	if c.mapYML != "" {
		set.Map, _ = books.ParseMap([]byte(c.mapYML))
		set.MapYAML = []byte(c.mapYML)
	}
	return set
}

func TestCheckClean(t *testing.T) {
	fs, states := books.Check(newCheckSet().set())
	if len(fs) > 0 {
		t.Fatalf("findings = %+v", fs)
	}
	want := status.Request{Ready: true, Conflicts: []string{}, Stale: []status.Stale{}, BlockedBy: []string{}, Unanchored: []string{},
		NotAfter: []string{}, DeadLinks: []string{}}
	if !reflect.DeepEqual(states, map[string]status.Request{"COV-1": want}) {
		t.Fatalf("states = %+v", states)
	}
}

// Each finding code, from a change to the clean project: the finding, where
// it is, and what it does to the requests' states.
func TestCheckFindings(t *testing.T) {
	zero := "sha256:" + strings.Repeat("0", 64)
	intro := anchors.Hash("Intro.")
	for _, c := range []struct {
		code, level, file string
		line              int
		change            func(*checkSet)
		state             func(map[string]status.Request) bool
	}{
		{"bad-request", "error", "metafore/requests/COV-1/request.yml", 1,
			func(c *checkSet) { c.requests["COV-1"] += "bogus: 1\n" },
			func(s map[string]status.Request) bool { return s["COV-1"].Errors == 1 }},
		{"bad-anchor", "error", "metafore/books/help/start.md", 7,
			func(c *checkSet) { c.start += "\n::mf-insert{id=2}\n" }, nil},
		{"no-request", "error", "metafore/books/help/start.md", 7,
			func(c *checkSet) { c.start += "\n::mf-insert{req=COV-9 id=1}\n" }, nil},
		{"duplicate-slot", "error", "metafore/books/help/start.md", 7,
			func(c *checkSet) { c.start += "\n::mf-insert{req=COV-1 id=1}\n" },
			func(s map[string]status.Request) bool { return s["COV-1"].Errors == 1 }},
		{"unknown-slot", "error", "metafore/books/help/start.md", 7,
			func(c *checkSet) { c.start += "\n::mf-insert{req=COV-1 id=7}\n" }, nil},
		{"self-nested", "error", "metafore/requests/COV-1/request.yml", 11,
			func(c *checkSet) {
				c.requests["COV-1"] += "  2:\n    text: x\n  3:\n    text: |\n      ::mf-insert{req=COV-1 id=2}\n"
			}, nil},
		{"slot-mismatch", "error", "metafore/books/help/start.md", 5,
			func(c *checkSet) { c.requests["COV-1"] += "    anchored: " + zero + "\n" }, nil},
		{"conflict", "decision", "metafore/books/help/start.md", 6,
			func(c *checkSet) {
				c.start = "# Start\n\nIntro.\n\n:::mf-change{req=COV-2 id=1}\n::mf-insert{req=COV-1 id=1}\n:::\n"
				c.requests["COV-2"] = "title: U\nchangelog: C\nslots:\n  1:\n    anchored: " + anchors.Hash("") + "\n    text: y\n"
			},
			func(s map[string]status.Request) bool {
				return reflect.DeepEqual(s["COV-1"].Conflicts, []string{"COV-2"}) && s["COV-2"].Ready
			}},
		{"stale", "decision", "metafore/books/help/start.md", 3,
			func(c *checkSet) {
				c.start = "# Start\n\n:mf-change[Intro, changed.]{req=COV-2 id=1}\n\n::mf-insert{req=COV-1 id=1}\n"
				c.requests["COV-2"] = "title: U\nchangelog: C\nslots:\n  1:\n    anchored: " + intro + "\n    text: y\n"
			},
			func(s map[string]status.Request) bool { return len(s["COV-2"].Stale) == 1 && !s["COV-2"].Ready }},
		{"unanchored", "decision", "metafore/requests/COV-1/request.yml", 7,
			func(c *checkSet) { c.requests["COV-1"] += "  2:\n    text: x\n" },
			func(s map[string]status.Request) bool { return reflect.DeepEqual(s["COV-1"].Unanchored, []string{"2"}) }},
		{"not-after", "decision", "metafore/requests/COV-2/request.yml", 7,
			func(c *checkSet) {
				c.start = "# Start\n\nIntro.\n\n::mf-insert{req=COV-2 id=1}\n"
				c.requests["COV-2"] = "title: U\nchangelog: C\nslots:\n  1:\n    text: |\n      y\n      ::mf-insert{req=COV-1 id=1}\n"
			},
			func(s map[string]status.Request) bool {
				return reflect.DeepEqual(s["COV-1"].NotAfter, []string{"COV-2"})
			}},
		{"after-cycle", "decision", "metafore/requests/COV-1/request.yml", 7,
			func(c *checkSet) {
				c.requests["COV-1"] += "after: [COV-2]\n"
				c.requests["COV-2"] = "title: U\nchangelog: C\nafter: [COV-1]\n"
			},
			func(s map[string]status.Request) bool {
				return reflect.DeepEqual(s["COV-1"].BlockedBy, []string{"COV-2"})
			}},
		{"dead-link", "decision", "metafore/requests/COV-1/request.yml", 6,
			func(c *checkSet) {
				c.requests["COV-1"] = strings.Replace(c.requests["COV-1"], "other.md", "gone.md#top", 1)
			},
			func(s map[string]status.Request) bool {
				return reflect.DeepEqual(s["COV-1"].DeadLinks, []string{"gone.md#top"}) && !s["COV-1"].Ready
			}},
		{"bad-map", "error", "metafore/map.yml", 1,
			func(c *checkSet) { c.mapYML = "title: M\n" }, nil},
		{"bad-label", "error", "metafore/books/help/book.yml", 1,
			func(c *checkSet) { c.bookYML = "name: help\ntitle: Help\nlabel: 'a b'\n" }, nil},
		{"map-empty-district", "info", "metafore/map.yml", 4,
			func(c *checkSet) { c.mapYML += "  - {id: a, name: A, at: [2, 0], size: [1, 1], pages: ['arch/*']}\n" }, nil},
		{"map-uncovered-page", "info", "metafore/books/help/other.md", 1,
			func(c *checkSet) { c.mapYML = strings.Replace(c.mapYML, "help/*", "help/start", 1) }, nil},
	} {
		t.Run(c.code, func(t *testing.T) {
			s := newCheckSet()
			c.change(s)
			fs, states := books.Check(s.set())
			var found []books.Finding
			for _, f := range fs {
				// after-cycle is on both requests of the cycle.
				if f.Code == c.code && f.File == c.file {
					found = append(found, f)
				}
			}
			if len(found) != 1 || found[0].Level != c.level || found[0].File != c.file || found[0].Line != c.line {
				t.Fatalf("%s: found %+v\nall findings %+v", c.code, found, fs)
			}
			if c.state != nil && !c.state(states) {
				t.Errorf("states = %+v", states)
			}
			if f := found[0]; f.Level == "error" && f.Request != "" {
				if s, ok := states[f.Request]; ok && (s.Ready || s.Errors == 0) {
					t.Errorf("%s: an error leaves %s %+v", c.code, f.Request, s)
				}
			}
		})
	}
}

// A front entry's finding is at its field in request.yml, and a stale one
// names the page and the field in the request's state.
func TestCheckFrontFindings(t *testing.T) {
	zero := "sha256:" + strings.Repeat("0", 64)
	s := newCheckSet()
	s.extra["front.md"] = "---\nsummary: Old.\n---\n# Front\n"
	s.requests["COV-1"] += "front:\n  help/front.md:\n    summary:\n      anchored: " + zero + "\n      text: New.\n    owns:\n      text: x\n"
	fs, states := books.Check(s.set())
	var got []string
	for _, f := range fs {
		got = append(got, fmt.Sprintf("%s %s:%d", f.Code, f.File, f.Line))
	}
	want := []string{"stale metafore/requests/COV-1/request.yml:9"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("findings = %q, want %q", got, want)
	}
	stale := []status.Stale{{Page: "help/front.md", Field: "summary", Anchored: zero, Actual: anchors.Hash("Old.")}}
	if st := states["COV-1"]; !reflect.DeepEqual(st.Stale, stale) || st.Ready {
		t.Fatalf("state = %+v", st)
	}
}

// A link in a request's new page or slot text resolves from that page, and
// the books it must name a page in are the books with the request applied:
// its own new pages are there, and the pages it removes aren't. A link out
// of the books, into an exclude folder, or to a non-page isn't checked.
func TestCheckDeadLinks(t *testing.T) {
	s := newCheckSet()
	s.bookYML += "exclude: [drafts/]\n"
	s.extra["old.md"] = "# Old\n"
	s.requests["COV-1"] = "title: T\nchangelog: C\nremoves:\n  help/old.md: " + anchors.PageHash("# Old\n") + "\nslots:\n  1:\n    text: |\n" +
		"      See [New](sub/new.md), [Old](old.md), [out](../../x.md), [d](drafts/x.md), [img](images/x.png), [w](https://x/y.md),\n" +
		"      and `[code](nope.md)`.\n"
	s.files["COV-1"] = []books.File{{Path: "help/sub/new.md", Data: []byte("# New\n\nBack to [start](../start.md) and [gone][g].\n\n[g]: ../gone.md\n")}}
	fs, states := books.Check(s.set())
	var got []string
	for _, f := range fs {
		if f.Code == "dead-link" {
			got = append(got, fmt.Sprintf("%s:%d %s", f.File, f.Line, f.Message))
		}
	}
	want := []string{
		"metafore/requests/COV-1/help/sub/new.md:5 COV-1 links to ../gone.md, which is no page with COV-1 applied",
		"metafore/requests/COV-1/request.yml:8 COV-1 links to old.md, which is no page with COV-1 applied",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("dead links = %q\nall findings %+v", got, fs)
	}
	if st := states["COV-1"]; !reflect.DeepEqual(st.DeadLinks, []string{"old.md", "../gone.md"}) || st.Ready {
		t.Errorf("state = %+v", st)
	}
}

// A request's new nav file, a nav.md or one book.yml's nav names, is no
// page a link can name, as protophor's catalog has it.
func TestCheckDeadLinksToNewNavFiles(t *testing.T) {
	s := newCheckSet()
	s.bookYML += "nav: [nav.md, guide.md]\n"
	s.requests["COV-1"] = "title: T\nchangelog: C\nslots:\n  1:\n    text: |\n      See [nav](sub/nav.md), [guide](guide.md) and [new](sub/new.md).\n"
	s.files["COV-1"] = []books.File{
		{Path: "help/guide.md", Data: []byte("* [Start](start.md)\n")},
		{Path: "help/sub/nav.md", Data: []byte("* [New](new.md)\n")},
		{Path: "help/sub/new.md", Data: []byte("# New\n")},
	}
	_, states := books.Check(s.set())
	if st := states["COV-1"]; !reflect.DeepEqual(st.DeadLinks, []string{"sub/nav.md", "guide.md"}) || st.Ready {
		t.Errorf("state = %+v", st)
	}
}

// A link in a request's new file that isn't a page, as protophor's catalog
// has it (a nav file, or a file in an exclude folder), isn't checked:
// protophor checks links only in the pages it builds.
func TestCheckDeadLinksOnlyInNewPages(t *testing.T) {
	s := newCheckSet()
	s.bookYML += "exclude: [drafts/]\nnav: [nav.md, guide.md]\n"
	s.requests["COV-1"] = "title: T\nchangelog: C\n"
	s.files["COV-1"] = []books.File{
		{Path: "help/drafts/x.md", Data: []byte("# X\n\n[lost](../lost.md)\n")},
		{Path: "help/guide.md", Data: []byte("* [Gone](gone.md)\n")},
		{Path: "help/sub/new.md", Data: []byte("# New\n\n[gone](../gone.md)\n")},
	}
	_, states := books.Check(s.set())
	if st := states["COV-1"]; !reflect.DeepEqual(st.DeadLinks, []string{"../gone.md"}) {
		t.Errorf("state = %+v", st)
	}
}
