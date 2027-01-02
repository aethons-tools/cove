package tree

import (
	"reflect"
	"strings"
	"testing"
)

func TestWithNavIDs(t *testing.T) {
	nav := []NavEntry{{Page: "p1"}, {ID: "n7", Title: "Usage", Children: []NavEntry{{Page: "p2"}, {URL: "https://x.test"}}}}
	got, ok := WithNavIDs(nav, &Counter{N: 9})
	want := []NavEntry{{ID: "na", Page: "p1"}, {ID: "n7", Title: "Usage", Children: []NavEntry{{ID: "nb", Page: "p2"}, {ID: "nc", URL: "https://x.test"}}}}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("WithNavIDs = %+v, %v; want %+v", got, ok, want)
	}
	if nav[0].ID != "" || nav[1].Children[0].ID != "" {
		t.Errorf("WithNavIDs changed its input: %+v", nav)
	}
	if NavMissingIDs(got) || !NavMissingIDs(nav) {
		t.Errorf("NavMissingIDs: %v for the filled nav, %v for the input", NavMissingIDs(got), NavMissingIDs(nav))
	}
	if _, ok := WithNavIDs(nav, noIDs{}); ok {
		t.Error("WithNavIDs with ids that give none is ok")
	}
}

type noIDs struct{}

func (noIDs) Next() string { return "" }

func TestCheckNavIDs(t *testing.T) {
	for _, c := range []struct {
		name string
		nav  []NavEntry
		want string
	}{
		{"none", []NavEntry{{Page: "p1"}, {Title: "x"}}, ""},
		{"distinct", []NavEntry{{ID: "n1", Page: "p1"}, {ID: "n2", Children: []NavEntry{{ID: "n3"}}}}, ""},
		{"twice", []NavEntry{{ID: "n1", Page: "p1"}, {Title: "x", Children: []NavEntry{{ID: "n1", Page: "p2"}}}}, "two entries the id n1"},
		{"malformed", []NavEntry{{ID: "x1", Page: "p1"}}, `"x1" isn't an id`},
	} {
		err := CheckNavIDs(c.nav)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: CheckNavIDs = %v; want %q", c.name, err, c.want)
		}
	}
}

func TestCheckNavEntries(t *testing.T) {
	for _, c := range []struct {
		name string
		nav  []NavEntry
		bad  bool
	}{
		{"page, url and heading", []NavEntry{{Page: "p1"}, {URL: "https://x.test"}, {Title: "Usage", Children: []NavEntry{{Page: "p2"}}}}, false},
		{"empty", []NavEntry{{Page: "p1"}, {}}, true},
		{"empty with children", []NavEntry{{Children: []NavEntry{{Page: "p1"}}}}, true},
		{"empty child", []NavEntry{{Page: "p1", Children: []NavEntry{{ID: "n2"}}}}, true},
	} {
		if err := CheckNavEntries(c.nav); (err != nil) != c.bad {
			t.Errorf("%s: CheckNavEntries = %v; want refused %v", c.name, err, c.bad)
		}
	}
}

func TestCarryNavIDs(t *testing.T) {
	from := []NavEntry{{ID: "n1", Page: "p1"}, {ID: "n2", Title: "Usage", Children: []NavEntry{{ID: "n3", Page: "p2"}}}, {ID: "n4", URL: "u", Title: "U"}}
	nav := []NavEntry{{Title: "Usage", Children: []NavEntry{{Page: "p1"}, {Page: "p9"}}}, {Page: "p2"}, {ID: "n5", URL: "u", Title: "U"}, {URL: "u", Title: "U"}}
	got := CarryNavIDs(from, nav)
	want := []NavEntry{{ID: "n2", Title: "Usage", Children: []NavEntry{{ID: "n1", Page: "p1"}, {Page: "p9"}}}, {ID: "n3", Page: "p2"}, {ID: "n5", URL: "u", Title: "U"}, {ID: "n4", URL: "u", Title: "U"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CarryNavIDs = %+v; want %+v", got, want)
	}
	// An id the nav already uses isn't carried to another entry.
	got = CarryNavIDs(from, []NavEntry{{ID: "n1", Page: "p2"}, {Page: "p1"}})
	if got[1].ID != "" {
		t.Errorf("carried a used id: %+v", got)
	}
}

func TestCheckNavIDsKnown(t *testing.T) {
	known := map[string]bool{}
	AddNavIDs(known, []NavEntry{{ID: "n1"}, {ID: "n2", Children: []NavEntry{{ID: "n3"}}}})
	if len(known) != 3 {
		t.Fatalf("AddNavIDs = %v", known)
	}
	if err := CheckNavIDsKnown([]NavEntry{{ID: "n3"}, {Children: []NavEntry{{ID: "n1"}, {}}}}, known); err != nil {
		t.Errorf("known ids: %v", err)
	}
	if err := CheckNavIDsKnown([]NavEntry{{ID: "n1"}, {Children: []NavEntry{{ID: "n9"}}}}, known); err == nil || !strings.Contains(err.Error(), "n9") {
		t.Errorf("an unknown id: %v; want it named", err)
	}
	if err := CheckNavIDsKnown([]NavEntry{{ID: "n1"}, {ID: "n1"}}, known); err == nil || !strings.Contains(err.Error(), "two entries") {
		t.Errorf("a known id twice: %v", err)
	}
}
