package anchors

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

// The golden files are protophor's own output (testdata/gen.mjs); these
// tests check the Go code gives the same.

const fixtures = "../../../third_party/protophor/bookbuild/test"

var fixtureTrees = []string{"fixture-requests", "fixture-requests-overlay", "fixture-requests-apply", "fixture-requests-check"}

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

func TestMarkdownAnchorsMatchProtophor(t *testing.T) {
	for _, name := range markdownCases(t) {
		t.Run(name, func(t *testing.T) {
			src := readFile(t, filepath.Join("testdata/markdown", name+".md"))
			compareJSON(t, filepath.Join("testdata/markdown", name+".json"), anchorsOf(src, true))
		})
	}
}

func TestParseRequestMatchesProtophor(t *testing.T) {
	ymls, err := filepath.Glob("testdata/requests/*.yml")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range ymls {
		name := strings.TrimSuffix(filepath.Base(f), ".yml")
		t.Run(name, func(t *testing.T) {
			r, problems := ParseRequest("ME", readFile(t, f))
			got := map[string]any{"request": requestOf(r), "problems": problemsOf(problems)}
			compareJSON(t, strings.TrimSuffix(f, ".yml")+".json", got)
		})
	}
}

func TestTreesMatchProtophor(t *testing.T) {
	for _, name := range fixtureTrees {
		t.Run(name, func(t *testing.T) {
			checkTree(t, os.DirFS(filepath.Join(fixtures, name)), "testdata/golden/"+name+".json", true)
		})
	}
	t.Run("cove-metafore", func(t *testing.T) {
		checkTree(t, tarFS(t, "testdata/cove-metafore.tar.gz"), "testdata/golden/cove-metafore.json", false)
	})
}

// checkTree compares a tree loaded, analyzed and overlaid with its golden
// file, part by part.
func checkTree(t *testing.T, fsys fs.FS, golden string, full bool) {
	t.Helper()
	var want map[string]json.RawMessage
	if err := json.Unmarshal([]byte(readFile(t, golden)), &want); err != nil {
		t.Fatal(err)
	}
	b, problems, err := Load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	requests := map[string]any{}
	for id, r := range b.Requests {
		requests[id] = requestOf(r)
	}
	got := map[string]any{
		"load": map[string]any{"problems": problemsOf(problems), "broken": sortedKeys(b.Broken), "requests": requests},
	}
	pages := map[string]any{}
	for p, text := range b.Pages {
		pages[p] = anchorsOf(text, full)
	}
	got["pages"] = pages
	slots := map[string]any{}
	for id, r := range b.Requests {
		for _, s := range r.Slots {
			if s.Text != nil && !strings.HasPrefix(*s.Text, "\x00") {
				slots[id+"/"+s.ID] = anchorsOf(*s.Text, full)
			}
		}
	}
	got["slots"] = slots
	problems, states := Analyze(b)
	got["analyze"] = map[string]any{"problems": problemsOf(problems), "states": states}
	overlays := map[string]any{}
	ids := append(append([]string{"all"}, sortedKeys(b.Requests)...), sortedKeys(b.Broken)...)
	for _, id := range append(ids, "NOPE-1") {
		var o *Overlaid
		if id == "all" {
			o = OverlayAll(b)
		} else {
			o = Overlay(b, []string{id})
		}
		overlays[id] = overlaidOf(o, full)
	}
	got["overlay"] = overlays
	for _, part := range []string{"load", "pages", "slots", "analyze", "overlay"} {
		gotJSON, err := json.Marshal(got[part])
		if err != nil {
			t.Fatal(err)
		}
		compareRaw(t, part, want[part], gotJSON)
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

func digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func textOf(text string, full bool) string {
	if full {
		return text
	}
	return digest(text)
}

type anchorJSON struct {
	Req   string `json:"req"`
	ID    string `json:"id"`
	Kind  Kind   `json:"kind"`
	Form  Form   `json:"form"`
	Start int    `json:"start"`
	End   int    `json:"end"`
	Inner *struct {
		Start int `json:"start"`
		End   int `json:"end"`
	} `json:"inner"`
	Line   int   `json:"line"`
	Within []int `json:"within"`
}

func anchorsOf(text string, full bool) map[string]any {
	anchors, problems := FindAnchors(text)
	out := []anchorJSON{}
	enclosed := []string{}
	for _, a := range anchors {
		j := anchorJSON{Req: a.Req, ID: a.ID, Kind: a.Kind, Form: a.Form, Start: a.Start, End: a.End, Line: a.Line, Within: a.Within}
		if a.Inner != nil {
			j.Inner = &struct {
				Start int `json:"start"`
				End   int `json:"end"`
			}{a.Inner.Start, a.Inner.End}
		}
		out = append(out, j)
		enclosed = append(enclosed, EnclosedHash(text, anchors, a))
	}
	return map[string]any{
		"anchors":  out,
		"problems": problemsOf(problems),
		"strip":    textOf(StripSpan(text, anchors, 0, len(text)), full),
		"pageHash": PageHash(text),
		"enclosed": enclosed,
	}
}

func problemsOf(problems []Problem) []Problem {
	if problems == nil {
		return []Problem{}
	}
	return problems
}

func requestOf(r *Request) any {
	if r == nil {
		return nil
	}
	removes := [][2]string{}
	for _, rm := range r.Removes {
		removes = append(removes, [2]string{rm.Page, rm.Hash})
	}
	slots := [][2]any{}
	for _, s := range r.Slots {
		fields := map[string]any{}
		if s.Anchored != nil {
			fields["anchored"] = textOrNull(*s.Anchored)
		}
		if s.Text != nil {
			fields["text"] = textOrNull(*s.Text)
		}
		slots = append(slots, [2]any{s.ID, fields})
	}
	after := r.After
	if after == nil {
		after = []string{}
	}
	return map[string]any{
		"id": r.ID, "title": r.Title, "changelog": r.Changelog, "standing": r.Standing,
		"after": after, "removes": removes, "slots": slots, "files": sortedKeys(r.Files),
	}
}

// textOrNull is a slot field's value as the golden files have it: null for
// one that isn't text.
func textOrNull(s string) any {
	if strings.HasPrefix(s, "\x00") {
		return nil
	}
	return s
}

func overlaidOf(o *Overlaid, full bool) map[string]any {
	pages := map[string]string{}
	for p, text := range o.Pages {
		pages[p] = textOf(text, full)
	}
	marked := map[string]string{}
	for p, text := range o.Marked {
		marked[p] = textOf(text, full)
	}
	changes := map[string]any{}
	for id, c := range o.Changes {
		removed := []map[string]string{}
		for _, r := range c.Removed {
			removed = append(removed, map[string]string{"page": r.Page, "text": textOf(r.Text, full)})
		}
		changes[id] = map[string]any{"changed": c.Changed, "added": c.Added, "removed": removed}
	}
	return map[string]any{
		"pages": pages, "marked": marked, "files": sortedKeys(o.Files),
		"applied": o.Applied, "left": o.Left, "changes": changes,
	}
}

func compareJSON(t *testing.T, golden string, got any) {
	t.Helper()
	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	compareRaw(t, golden, []byte(readFile(t, golden)), gotJSON)
}

// compareRaw compares two JSON documents as values. A request.yml that
// isn't valid YAML is reported with the YAML parser's own words, which
// differ between protophor's yaml and Go's, so only the start of the
// message is compared.
func compareRaw(t *testing.T, what string, want, got []byte) {
	t.Helper()
	var w, g any
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	w, g = normalize(w), normalize(g)
	if reflect.DeepEqual(w, g) {
		return
	}
	wp, _ := json.MarshalIndent(w, "", " ")
	gp, _ := json.MarshalIndent(g, "", " ")
	t.Errorf("%s differs from protophor's:\n%s", what, firstDiff(string(wp), string(gp)))
}

const yamlError = "request.yml: isn't valid YAML: "

func normalize(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			v[k] = normalize(x)
		}
		if m, ok := v["message"].(string); ok && strings.HasPrefix(m, yamlError) && !strings.Contains(m, "Map keys must be unique") {
			v["message"] = yamlError + "…"
		}
	case []any:
		for i, x := range v {
			v[i] = normalize(x)
		}
	}
	return v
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
