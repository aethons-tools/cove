package tree

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/aethons-tools/cove/internal/books/anchors"
)

// snapshotFS reads a gzipped tar into an in-memory file system. (A copy of
// anchors' tarFS: test helpers don't cross packages.)
func snapshotFS(t testing.TB) fs.FS {
	t.Helper()
	raw, err := os.ReadFile("testdata/cove-metafore.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		fsys[h.Name] = &fstest.MapFile{Data: data}
	}
	return fsys
}

// bookPages lists the page files under root/metafore/books in fsys, in
// order, as book-relative paths "book/path.md". Nav and changes pages are
// left out: nav is book data, and changes is generated.
func bookPages(t testing.TB, fsys fs.FS, root string) []string {
	t.Helper()
	var out []string
	err := fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".md") {
			return nil
		}
		if base := path.Base(p); base == "nav.md" || base == "changes.md" {
			return nil
		}
		out = append(out, strings.TrimPrefix(p, root+"/"))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

type corpusResult struct {
	pages, withFront, dead int
}

// roundTripCorpus converts every page under root, resolves links, validates
// the trees and runs RoundTrip on each. strip prepares a page's text.
func roundTripCorpus(t *testing.T, fsys fs.FS, root string, strip func(string) string) corpusResult {
	t.Helper()
	type page struct {
		src string
		p   *Page
	}
	var res corpusResult
	counter := &Counter{}
	pages := Pages{}
	var all []page
	for _, rel := range bookPages(t, fsys, root) {
		b, err := fs.ReadFile(fsys, root+"/"+rel)
		if err != nil {
			t.Fatal(err)
		}
		src := strip(string(b))
		book, rest, _ := strings.Cut(rel, "/")
		p, probs := FromMarkdown(book, rest, src, counter, nil)
		for _, pr := range probs {
			if pr.Level == "error" {
				t.Errorf("%s: %s: %s", rel, pr.Code, pr.Message)
			}
		}
		pages[p.ID] = p
		all = append(all, page{src, p})
		res.pages++
		if len(p.Front) > 0 {
			res.withFront++
		}
	}
	resolver := PagesResolver(pages)
	for _, pg := range all {
		rel := pg.p.Book + "/" + pg.p.Path
		for _, pr := range ResolveLinks(pg.p, resolver) {
			switch pr.Code {
			case "link-fragment":
				t.Errorf("%s: %s", rel, pr.Message)
			case "dead-link":
				res.dead++
			}
		}
		for _, pr := range Validate(pg.p.Doc) {
			t.Errorf("%s: %s", rel, pr.Message)
		}
		o := MarkdownOptions{Links: RelativeLinks(pg.p, pages)}
		for _, pr := range RoundTrip(pg.src, pg.p, resolver, o) {
			t.Errorf("%s: %s: %s", rel, pr.Code, pr.Message)
		}
	}
	return res
}

func TestRoundTripOverCovesBooks(t *testing.T) {
	res := roundTripCorpus(t, snapshotFS(t), "metafore/books", anchors.Strip)
	if res.pages != 195 {
		t.Errorf("pages = %d, want 195", res.pages)
	}
	if res.withFront != 195 {
		t.Errorf("pages with front matter = %d, want 195", res.withFront)
	}
	if res.dead != 0 {
		t.Errorf("dead links = %d, want 0", res.dead)
	}
}

func TestRoundTripOverLiveBooks(t *testing.T) {
	const dir = "../../../metafore/books"
	if _, err := os.Stat(dir); err != nil {
		t.Skip("no live books here")
	}
	// The pages are read as the live tree holds them, under "metafore/books".
	roundTripCorpus(t, os.DirFS("../../.."), "metafore/books", anchors.StripMarks)
}
