package anchors

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestMarkdownTreesMatchTheBookBuild(t *testing.T) {
	for _, name := range markdownCases(t) {
		t.Run(name, func(t *testing.T) {
			src := readFile(t, filepath.Join("testdata/markdown", name+".md"))
			want := readFile(t, filepath.Join("testdata/markdown", name+".tree"))
			if got := dumpTree(parse(src)); got != want {
				t.Errorf("tree differs from the book build's:\n%s", firstDiff(want, got))
			}
		})
	}
}

func markdownCases(t *testing.T) []string {
	t.Helper()
	mds, err := filepath.Glob("testdata/markdown/*.md")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range mds {
		names = append(names, strings.TrimSuffix(filepath.Base(f), ".md"))
	}
	return names
}

// firstDiff shows the lines around the first line where want and got
// differ.
func firstDiff(want, got string) string {
	wl, gl := strings.Split(want, "\n"), strings.Split(got, "\n")
	i := 0
	for i < len(wl) && i < len(gl) && wl[i] == gl[i] {
		i++
	}
	from := max(0, i-3)
	var b strings.Builder
	for j := from; j < min(len(wl), i+4); j++ {
		b.WriteString("want: " + wl[j] + "\n")
	}
	for j := from; j < min(len(gl), i+4); j++ {
		b.WriteString(" got: " + gl[j] + "\n")
	}
	return b.String()
}

func readFile(t testing.TB, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func tarFS(t testing.TB, name string) fs.FS {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader([]byte(readFile(t, name))))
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
