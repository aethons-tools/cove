package tree

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the web fixture")

// webFixture is where the web app's tests read the page of every node, from
// this package's directory.
const webFixture = "../../../web/app/src/books/tree/testdata/every-node.json"

// selfLinks resolves every-node.md to the page being converted (the first id
// of a fresh counter) and finds no heading.
type selfLinks struct{}

func (selfLinks) Page(book, path string) (string, bool) { return "p1", path == "every-node.md" }
func (selfLinks) Heading(string, string) (string, bool) { return "", false }

// TestWebFixture keeps web/app/src/books/tree/testdata/every-node.json the
// JSON FromMarkdown makes of testdata/every-node.md, ids from a fresh counter.
func TestWebFixture(t *testing.T) {
	src, err := os.ReadFile("testdata/every-node.md")
	if err != nil {
		t.Fatal(err)
	}
	pg, probs := FromMarkdown("help", "every-node.md", string(src), &Counter{}, selfLinks{})
	if pg == nil {
		t.Fatalf("FromMarkdown: %v", probs)
	}
	for _, p := range probs {
		if p.Level == "error" {
			t.Errorf("problem: %+v", p)
		}
	}
	pg.Label = "help/every-node"
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(pg); err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.MkdirAll(filepath.Dir(webFixture), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(webFixture, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(webFixture)
	if err != nil {
		t.Fatalf("%v: run go test ./internal/books/tree -run TestWebFixture -update", err)
	}
	if !bytes.Equal(got, buf.Bytes()) {
		t.Error("every-node.json is out of date: run go test ./internal/books/tree -run TestWebFixture -update")
	}
}
