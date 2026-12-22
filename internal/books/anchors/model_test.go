package anchors

import (
	"os"
	"path/filepath"
	"reflect"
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
// Apply leaves it, it doesn't (books-requests.md, "After").
func TestAfterAnEmptiedStandingRequest(t *testing.T) {
	text := "new"
	page := "# P\n\n::mf-insert{req=fixes id=1}\n"
	for _, c := range []struct {
		name    string
		page    string
		slots   []Slot
		blocked []string
	}{
		{name: "emptied", page: "# P\n", blocked: []string{}},
		{name: "holding a slot", page: page, slots: []Slot{{ID: "1", Text: &text}}, blocked: []string{"fixes"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := Books{
				Pages: map[string]string{"p.md": c.page},
				Requests: map[string]*Request{
					"fixes": {ID: "fixes", Title: "Fixes", Changelog: "Fixes.", Standing: true, Slots: c.slots},
					"COV-1": {ID: "COV-1", Title: "One", Changelog: "One.", After: []string{"fixes"}},
				},
			}
			_, states := Analyze(b)
			s := states["COV-1"]
			if !reflect.DeepEqual(s.BlockedBy, c.blocked) || s.Ready != (len(c.blocked) == 0) {
				t.Errorf("COV-1 blocked by %v, ready %v; want blocked by %v", s.BlockedBy, s.Ready, c.blocked)
			}
		})
	}
}
