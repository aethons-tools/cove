package anchors

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// Load keeps only regular files, as model.js's files does: a symlink under
// metafore/books/, dangling or not, is left out rather than failing Load.
func TestLoadLeavesOutSymlinks(t *testing.T) {
	root := t.TempDir()
	books := filepath.Join(root, filepath.FromSlash(BooksDir))
	if err := os.MkdirAll(filepath.Join(books, "guide"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(books, "p.md"), []byte("# P\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"gone.md": "nowhere.md", "q.md": "p.md", "linked": "guide"} {
		if err := os.Symlink(target, filepath.Join(books, link)); err != nil {
			t.Fatal(err)
		}
	}
	b, _, err := Load(os.DirFS(root))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if want := map[string]string{"p.md": "# P\n"}; !reflect.DeepEqual(b.Pages, want) || len(b.Files) != 0 {
		t.Errorf("pages %v, files %v; want pages %v", b.Pages, b.Files, want)
	}
}

// A standing request in after blocks only while it holds text: emptied, as
// Apply leaves it, it doesn't, nor does an after cycle through it
// (books-requests.md, "After"). A request that isn't standing blocks
// however empty it is.
func TestAfterAnEmptiedStandingRequest(t *testing.T) {
	text := "new"
	page := "# P\n\n::mf-insert{req=fixes id=1}\n"
	for _, c := range []struct {
		name    string
		page    string
		fixes   Request // its ID, Title and Changelog filled in
		blocked []string
	}{
		{name: "emptied", page: "# P\n", fixes: Request{Standing: true}, blocked: []string{}},
		{name: "holding a slot", page: page, fixes: Request{Standing: true, Slots: []Slot{{ID: "1", Text: &text}}}, blocked: []string{"fixes"}},
		{name: "holding a removal", page: "# P\n", fixes: Request{Standing: true, Removes: []Removal{{Page: "p.md", Hash: PageHash("# P\n")}}}, blocked: []string{"fixes"}},
		{name: "holding a front entry", page: "# P\n", fixes: Request{Standing: true, Front: []FrontEntry{{Page: "p.md", Field: "summary", Text: &text}}}, blocked: []string{"fixes"}},
		{name: "holding a file", page: "# P\n", fixes: Request{Standing: true, Files: map[string]string{"img/a.png": "png"}}, blocked: []string{"fixes"}},
		{name: "empty, not standing", page: "# P\n", fixes: Request{}, blocked: []string{"fixes"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, cycle := range []bool{false, true} {
				fixes := c.fixes
				fixes.ID, fixes.Title, fixes.Changelog = "fixes", "Fixes", "Fixes."
				if cycle {
					fixes.After = []string{"COV-1"}
				}
				b := Books{
					Pages: map[string]string{"p.md": c.page},
					Requests: map[string]*Request{
						"fixes": &fixes,
						"COV-1": {ID: "COV-1", Title: "One", Changelog: "One.", After: []string{"fixes"}},
					},
				}
				problems, states := Analyze(b)
				s := states["COV-1"]
				if !reflect.DeepEqual(s.BlockedBy, c.blocked) || s.Ready != (len(c.blocked) == 0) {
					t.Errorf("cycle %v: COV-1 blocked by %v, ready %v; want blocked by %v", cycle, s.BlockedBy, s.Ready, c.blocked)
				}
				var cycles []string
				for _, p := range problems {
					if p.Code == "after-cycle" {
						cycles = append(cycles, p.Req)
					}
				}
				var want []string
				if cycle && len(c.blocked) > 0 {
					want = []string{"fixes", "COV-1"}
				}
				if !sameSet(cycles, want) {
					t.Errorf("cycle %v: after-cycle on %v; want %v", cycle, cycles, want)
				}
			}
		})
	}
}

func sameSet(a, b []string) bool {
	a, b = slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b))
	return slices.Equal(a, b)
}
