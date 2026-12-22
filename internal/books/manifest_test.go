package books

import (
	"reflect"
	"strings"
	"testing"
)

func TestManifestRoundTrip(t *testing.T) {
	m := Manifest{
		Header: ManifestHeader("jam", "help"),
		Lines: []ManifestLine{
			{Path: "start/signing-in.md", Hash: FileHash([]byte("b")), Revision: 3},
			{Path: "concepts/books.md", Hash: FileHash([]byte("a")), Revision: 12, Request: "COV-1000"},
		},
	}
	b, err := m.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	want := "# Written by Jam's book_export for project jam, book help. Don't edit.\n" +
		"concepts/books.md " + FileHash([]byte("a")) + " 12 COV-1000\n" +
		"start/signing-in.md " + FileHash([]byte("b")) + " 3 -\n"
	if string(b) != want {
		t.Fatalf("Marshal =\n%s\nwant\n%s", b, want)
	}
	got, err := ParseManifest(b)
	if err != nil {
		t.Fatal(err)
	}
	if got.Header != m.Header || len(got.Lines) != 2 || got.Lines[0].Path != "concepts/books.md" ||
		!reflect.DeepEqual(got.Lines[1], ManifestLine{Path: "start/signing-in.md", Hash: FileHash([]byte("b")), Revision: 3}) {
		t.Errorf("ParseManifest = %+v", got)
	}
	if byPath := got.ByPath(); len(byPath) != 2 || byPath["concepts/books.md"].Request != "COV-1000" {
		t.Errorf("ByPath = %+v", byPath)
	}
}

// A path that starts with "#" is a file's line, not a comment.
func TestManifestRoundTripHashPath(t *testing.T) {
	m := Manifest{Lines: []ManifestLine{
		{Path: "#notes.md", Hash: FileHash([]byte("n")), Revision: 4, Request: "COV-1000"},
		{Path: "a.md", Hash: FileHash([]byte("a")), Revision: 1},
	}}
	b, err := m.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseManifest(b)
	if err != nil {
		t.Fatal(err)
	}
	if got.Header != "" || !reflect.DeepEqual(got.Lines, m.Lines) {
		t.Errorf("ParseManifest(%q) = %+v", b, got)
	}
}

func TestFileHash(t *testing.T) {
	if got := FileHash([]byte("abc")); got != "sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("FileHash = %s", got)
	}
}

func TestParseManifestRejects(t *testing.T) {
	h := FileHash(nil)
	for name, text := range map[string]string{
		"too few fields":  "a.md " + h + " 1\n",
		"too many fields": "a.md " + h + " 1 - x\n",
		"bad hash prefix": "a.md md5:00 1 -\n",
		"short hash":      "a.md sha256:abcd 1 -\n",
		"upper-case hash": "a.md sha256:" + strings.ToUpper(strings.TrimPrefix(h, "sha256:")) + " 1 -\n",
		"bad revision":    "a.md " + h + " x -\n",
		"zero revision":   "a.md " + h + " 0 -\n",
		"absolute path":   "/a.md " + h + " 1 -\n",
		"dotdot path":     "../a.md " + h + " 1 -\n",
		"backslash path":  `a\\b.md ` + h + " 1 -\n",
		"unclean path":    "a//b.md " + h + " 1 -\n",
		"the manifest":    ".manifest " + h + " 1 -\n",
		"duplicate path":  "a.md " + h + " 1 -\na.md " + h + " 2 -\n",
	} {
		if _, err := ParseManifest([]byte(text)); err == nil {
			t.Errorf("%s: ParseManifest(%q) = nil error", name, text)
		}
	}
}

func TestMarshalRejectsUnwritablePath(t *testing.T) {
	for _, p := range []string{"has space.md", "", "../a.md", ".manifest", "#"} {
		m := Manifest{Lines: []ManifestLine{{Path: p, Hash: FileHash(nil), Revision: 1}}}
		if _, err := m.Marshal(); err == nil {
			t.Errorf("Marshal with path %q = nil error", p)
		}
	}
}

func TestMarshalRejectsHeaderLineBreak(t *testing.T) {
	for _, h := range []string{ManifestHeader("jam\na.md", "help"), ManifestHeader("jam", "help\r")} {
		m := Manifest{Header: h, Lines: []ManifestLine{{Path: "a.md", Hash: FileHash(nil), Revision: 1}}}
		if b, err := m.Marshal(); err == nil {
			t.Errorf("Marshal with header %q = %q, nil error", h, b)
		}
	}
}
