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
