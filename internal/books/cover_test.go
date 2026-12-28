package books_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// coverMap is a map whose districts name these ids, in this order.
func coverMap(pages ...[]string) status.Map {
	var m status.Map
	for i, p := range pages {
		m.Districts = append(m.Districts, status.District{ID: string(rune('a' + i)), Pages: p})
	}
	return m
}

func TestCover(t *testing.T) {
	// A book: a heading n1 over p1 (n2) and p2 (n3), p2 over p3 (n4); p4
	// (n5) on its own; p5 in no nav.
	nav := []tree.NavEntry{
		{ID: "n1", Title: "Heading", Children: []tree.NavEntry{
			{ID: "n2", Page: "p1"},
			{ID: "n3", Page: "p2", Children: []tree.NavEntry{{ID: "n4", Page: "p3"}}},
		}},
		{ID: "n5", Page: "p4"},
	}
	pages := []string{"p1", "p2", "p3", "p4", "p5"}
	for _, c := range []struct {
		name string
		m    status.Map
		nav  []tree.NavEntry
		want map[string]string
	}{
		{"a heading covers the pages under it", coverMap([]string{"n1"}), nav,
			map[string]string{"p1": "a", "p2": "a", "p3": "a"}},
		{"a page's id covers it and the pages under it", coverMap([]string{"p2"}), nav,
			map[string]string{"p2": "a", "p3": "a"}},
		{"the nearest entry wins", coverMap([]string{"n1"}, []string{"n3"}, []string{"p3"}), nav,
			map[string]string{"p1": "a", "p2": "b", "p3": "c"}},
		{"the map's order breaks a tie", coverMap([]string{"n3"}, []string{"p2", "n1"}), nav,
			map[string]string{"p1": "b", "p2": "a", "p3": "a"}},
		{"a page's id and its entry's id are one entry", coverMap([]string{"p2"}, []string{"n3"}), nav,
			map[string]string{"p2": "a", "p3": "a"}},
		{"a page in no nav only by its id", coverMap([]string{"p5", "n9", "arch/*"}), nav,
			map[string]string{"p5": "a"}},
		{"a page moved under a heading moves into its district", coverMap([]string{"n1"}, []string{"n5"}),
			[]tree.NavEntry{{ID: "n1", Title: "Heading", Children: []tree.NavEntry{{ID: "n5", Page: "p4"}, {ID: "n2", Page: "p1"}}}},
			map[string]string{"p4": "b", "p1": "a"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := books.Cover(c.m, [][]tree.NavEntry{c.nav}, pages)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("Cover = %v, want %v", got, c.want)
			}
		})
	}
}

// A heading covers a page moved under it: the same map, before and after a
// nav change.
func TestCoverFollowsTheNav(t *testing.T) {
	m := coverMap([]string{"n1"})
	before := []tree.NavEntry{{ID: "n1", Title: "Heading"}, {ID: "n2", Page: "p1"}}
	after := []tree.NavEntry{{ID: "n1", Title: "Heading", Children: []tree.NavEntry{{ID: "n2", Page: "p1"}}}}
	if got := books.Cover(m, [][]tree.NavEntry{before}, []string{"p1"}); len(got) != 0 {
		t.Errorf("before: %v, want none", got)
	}
	if got := books.Cover(m, [][]tree.NavEntry{after}, []string{"p1"}); got["p1"] != "a" {
		t.Errorf("after: %v, want p1 in a", got)
	}
}

// The glob migration: each district's globs become the ids of the pages they
// match, in the pages' (nav) order, each with its title as a comment, after
// the ids it named already; a bare label shaped like an id (notes) is a glob,
// an unknown id that matches no label stays, globs that match nothing stay
// as a comment, and a map with no glob is left alone.
// The note on globs that matched no page goes under a comment the pages key
// has already.
func TestMapGlobsToIDsKeepsPagesComment(t *testing.T) {
	yml := "title: T\ndistricts:\n  - id: a\n    name: A\n    at: [0, 0]\n    size: [1, 1]\n    # Keep this.\n    pages:\n      - none/*\n"
	out, changed, err := books.MapGlobsToIDs([]byte(yml), nil, nil)
	if err != nil || !changed {
		t.Fatalf("MapGlobsToIDs = %v, %v", changed, err)
	}
	if want := "    # Keep this.\n    # no page matched the old globs none/*\n    pages: []\n"; !strings.Contains(string(out), want) {
		t.Errorf("out:\n%s\nwant it to hold:\n%s", out, want)
	}
}

func TestMapGlobsToIDs(t *testing.T) {
	pages := []books.GlobPage{{ID: "p3", Label: "arch/b", Title: "B"}, {ID: "p1", Label: "arch/a", Title: "A"}, {ID: "p2", Label: "help/x", Title: "X"}, {ID: "p4", Label: "notes", Title: "Notes"}}
	known := map[string]bool{"p1": true, "p2": true, "p3": true, "p4": true, "n9": true}
	yml := "# The map.\ntitle: T\ndistricts:\n  - id: a # first\n    name: A\n    at: [0, 0]\n    size: [1, 1]\n    pages:\n      - n9 # kept\n      - arch/*\n      - arch/a\n" +
		"  - {id: b, name: B, at: [0, 0], size: [1, 1], pages: ['help/*', 'none/*', notes, n77]}\n  - {id: c, name: C, at: [0, 0], size: [1, 1], pages: ['none/*']}\n  - {id: d, name: D, at: [0, 0], size: [1, 1]}\nlinks: [[a, b]]\n"
	out, changed, err := books.MapGlobsToIDs([]byte(yml), pages, known)
	if err != nil || !changed {
		t.Fatalf("MapGlobsToIDs = %v, %v", changed, err)
	}
	want := `# The map.
title: T
districts:
  - id: a # first
    name: A
    at: [0, 0]
    size: [1, 1]
    pages:
      - n9 # kept
      - p3 # B
      - p1 # A
  - id: b
    name: B
    at: [0, 0]
    size: [1, 1]
    # no page matched the old globs none/*
    pages:
      - n77
      - p2 # X
      - p4 # Notes
  - id: c
    name: C
    at: [0, 0]
    size: [1, 1]
    # no page matched the old globs none/*
    pages: []
  - {id: d, name: D, at: [0, 0], size: [1, 1]}
links: [[a, b]]
`
	if string(out) != want {
		t.Errorf("out:\n%s\nwant:\n%s", out, want)
	}
	m, fs := books.ParseMap(out)
	if len(fs) > 0 || !reflect.DeepEqual(m.Districts[0].Pages, []string{"n9", "p3", "p1"}) {
		t.Errorf("parsed = %+v, %+v", m, fs)
	}
	if out, changed, err := books.MapGlobsToIDs(out, pages, known); changed || out != nil || err != nil {
		t.Errorf("second run = %q, %v, %v; want no change", out, changed, err)
	}
}
