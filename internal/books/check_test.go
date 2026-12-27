package books_test

import (
	"os"
	"reflect"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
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
				if g.Level != "error" || g.Code != "bad-map" || g.File != "map.yml" || g.Message != w.msg || (w.line != 0 && g.Line != w.line) {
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

// MapFindings keys the coverage findings by page id for trees, with no file.
func TestMapFindingsByPageID(t *testing.T) {
	yml := []byte("title: T\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 1], pages: ['arch/*']}\n")
	fs := books.MapFindings(yml, nil, []books.LabelledPage{{Page: "p1", Label: "help/start"}})
	got := map[string]books.Finding{}
	for _, f := range fs {
		got[f.Code] = f
	}
	if f, ok := got["map-uncovered-page"]; !ok || f.Page != "p1" || f.File != "" {
		t.Errorf("map-uncovered-page = %+v in %+v", f, fs)
	}
	if _, ok := got["map-empty-district"]; !ok || len(fs) != 2 {
		t.Errorf("findings = %+v; want an empty district and an uncovered page", fs)
	}
}
