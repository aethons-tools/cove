package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/cli"
)

// writeCopy writes files under root/dir and a manifest listing them all.
func writeCopy(t *testing.T, root, dir string, files map[string]string) {
	t.Helper()
	m := books.Manifest{Header: books.ManifestHeader("jam", filepath.Base(dir))}
	for p, body := range files {
		writeCopyFile(t, filepath.Join(root, dir, p), body)
		m.Lines = append(m.Lines, books.ManifestLine{Path: p, Hash: books.FileHash([]byte(body)), Revision: 4, Request: "COV-1000"})
	}
	b, err := m.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	writeCopyFile(t, filepath.Join(root, dir, books.ManifestFile), string(b))
}

func writeCopyFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fixtureRepo is a checkout with two books' copies and files outside them.
func fixtureRepo(t *testing.T) string {
	root := t.TempDir()
	writeCopy(t, root, "metafore/books/help", map[string]string{
		"book.yml":              "name: help\n",
		"nav.md":                "- [Start](start/signing-in.md)\n",
		"start/signing-in.md":   "# Signing in\n",
		"images/books-edit.png": "\x89PNG",
	})
	writeCopy(t, root, "metafore/books/architecture", map[string]string{"OVERVIEW.md": "# Overview\n"})
	writeCopyFile(t, filepath.Join(root, "README.md"), "not in a copy\n")
	writeCopyFile(t, filepath.Join(root, ".git/HEAD"), "ref: refs/heads/main\n")
	return root
}

func runVerify(t *testing.T, root string) (int, string, string) {
	t.Chdir(root)
	var out, errb bytes.Buffer
	code := cmdBooksVerify(nil, cli.Globals{}, &out, &errb)
	return code, out.String(), errb.String()
}

func TestBooksVerifyPasses(t *testing.T) {
	code, out, errs := runVerify(t, fixtureRepo(t))
	if code != 0 || errs != "" {
		t.Fatalf("code %d, stderr %q", code, errs)
	}
	if !strings.Contains(out, "2 copies match") {
		t.Errorf("stdout = %q", out)
	}
}

func TestBooksVerifyNoCopies(t *testing.T) {
	root := t.TempDir()
	writeCopyFile(t, filepath.Join(root, "README.md"), "x\n")
	if code, _, errs := runVerify(t, root); code != 0 || errs != "" {
		t.Fatalf("code %d, stderr %q", code, errs)
	}
}

func TestBooksVerifyFails(t *testing.T) {
	help := "metafore/books/help/"
	for name, tc := range map[string]struct {
		change func(t *testing.T, root string)
		want   []string
	}{
		"file with no line": {
			change: func(t *testing.T, root string) {
				writeCopyFile(t, filepath.Join(root, help, "start/new.md"), "# New\n")
			},
			want: []string{help + "start/new.md: has no line in the manifest"},
		},
		"line's file missing": {
			change: func(t *testing.T, root string) { _ = os.Remove(filepath.Join(root, help, "nav.md")) },
			want:   []string{help + "nav.md: in the manifest, but missing"},
		},
		"hash differs": {
			change: func(t *testing.T, root string) {
				writeCopyFile(t, filepath.Join(root, help, "start/signing-in.md"), "# Signing in, edited by hand\n")
			},
			want: []string{help + "start/signing-in.md: hash " + books.FileHash([]byte("# Signing in, edited by hand\n")) +
				" isn't its line's " + books.FileHash([]byte("# Signing in\n"))},
		},
		"bad manifest": {
			change: func(t *testing.T, root string) {
				writeCopyFile(t, filepath.Join(root, "metafore/books/architecture/.manifest"), "OVERVIEW.md sha256:00 1 -\n")
			},
			want: []string{"metafore/books/architecture/.manifest: line 1: "},
		},
		"several differences, one a line": {
			change: func(t *testing.T, root string) {
				writeCopyFile(t, filepath.Join(root, help, "a.md"), "a\n")
				_ = os.Remove(filepath.Join(root, "metafore/books/architecture/OVERVIEW.md"))
			},
			want: []string{
				"metafore/books/architecture/OVERVIEW.md: in the manifest, but missing",
				help + "a.md: has no line in the manifest",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := fixtureRepo(t)
			tc.change(t, root)
			code, out, errs := runVerify(t, root)
			if code != 1 {
				t.Fatalf("code %d, want 1; stdout %q", code, out)
			}
			got := strings.Split(strings.TrimSuffix(errs, "\n"), "\n")
			if len(got) != len(tc.want) {
				t.Fatalf("stderr =\n%s\nwant %d lines", errs, len(tc.want))
			}
			for i, w := range tc.want {
				if !strings.HasPrefix(got[i], w) {
					t.Errorf("line %d = %q, want prefix %q", i, got[i], w)
				}
			}
		})
	}
}

func TestBooksVerifyRefusesArguments(t *testing.T) {
	var out, errb bytes.Buffer
	if code := cmdBooksVerify([]string{"somewhere"}, cli.Globals{}, &out, &errb); code != 2 {
		t.Errorf("code %d, want 2", code)
	}
}

// A copy nested in another copy's folder is its own: the outer manifest
// doesn't list its files.
func TestBooksVerifyNestedCopy(t *testing.T) {
	root := fixtureRepo(t)
	writeCopy(t, root, "metafore/books/help/inner", map[string]string{"x.md": "x\n"})
	if code, _, errs := runVerify(t, root); code != 0 {
		t.Fatalf("code %d, stderr %q", code, errs)
	}
}

// An outer line for a file in a nested copy names that copy.
func TestBooksVerifyOuterLineInNestedCopy(t *testing.T) {
	root := t.TempDir()
	writeCopy(t, root, "c", map[string]string{"a.md": "a\n", "inner/x.md": "x\n"})
	writeCopy(t, root, "c/inner", map[string]string{"x.md": "x\n"})
	code, _, errs := runVerify(t, root)
	if want := "c/inner/x.md: in the manifest, but in the copy at c/inner\n"; code != 1 || errs != want {
		t.Errorf("code %d, stderr %q; want 1, %q", code, errs, want)
	}
}

// A folder named .manifest isn't a manifest: its files are the copy's.
func TestBooksVerifyManifestFolder(t *testing.T) {
	root := t.TempDir()
	writeCopy(t, root, "c", map[string]string{"a.md": "a\n"})
	writeCopyFile(t, filepath.Join(root, "c/sub/.manifest/x"), "x\n")
	code, _, errs := runVerify(t, root)
	if want := "c/sub/.manifest/x: has no line in the manifest\n"; code != 1 || errs != want {
		t.Errorf("code %d, stderr %q; want 1, %q", code, errs, want)
	}
}

// A symlink in place of a listed file fails even when its target matches.
func TestBooksVerifySymlink(t *testing.T) {
	root := t.TempDir()
	writeCopy(t, root, "c", map[string]string{"a.md": "a\n", "b.md": "b\n"})
	outside := filepath.Join(t.TempDir(), "a.md")
	writeCopyFile(t, outside, "a\n")
	a := filepath.Join(root, "c/a.md")
	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, a); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "nowhere"), filepath.Join(root, "c/dangling.md")); err != nil {
		t.Fatal(err)
	}
	code, _, errs := runVerify(t, root)
	want := "c/a.md: isn't a regular file\nc/dangling.md: has no line in the manifest\n"
	if code != 1 || errs != want {
		t.Errorf("code %d, stderr %q; want 1, %q", code, errs, want)
	}
}

// An unreadable manifest is a difference; the other copies are still checked.
func TestBooksVerifyUnreadableManifest(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-0 file")
	}
	root := t.TempDir()
	writeCopy(t, root, "a", map[string]string{"x.md": "x\n"})
	writeCopy(t, root, "b", map[string]string{"y.md": "y\n"})
	writeCopyFile(t, filepath.Join(root, "b/z.md"), "z\n")
	if err := os.Chmod(filepath.Join(root, "a", books.ManifestFile), 0); err != nil {
		t.Fatal(err)
	}
	code, _, errs := runVerify(t, root)
	got := strings.Split(strings.TrimSuffix(errs, "\n"), "\n")
	if code != 1 || len(got) != 2 || !strings.HasPrefix(got[0], "a/.manifest: ") || got[1] != "b/z.md: has no line in the manifest" {
		t.Errorf("code %d, stderr %q", code, errs)
	}
}

func TestBooksVerifyOneCopy(t *testing.T) {
	root := t.TempDir()
	writeCopy(t, root, "c", map[string]string{"a.md": "a\n"})
	code, out, _ := runVerify(t, root)
	if want := "jam books verify: 1 copy matches its manifest\n"; code != 0 || out != want {
		t.Errorf("code %d, stdout %q; want 0, %q", code, out, want)
	}
}

// `jam books verify` reaches the check; `jam books` wants verify|switch|put-book|publish.
func TestBooksCommand(t *testing.T) {
	t.Chdir(fixtureRepo(t))
	env := func(string) string { return "" }
	var out, errb bytes.Buffer
	if code := run([]string{"books", "verify"}, env, &out, &errb); code != 0 || !strings.Contains(out.String(), "2 copies match") {
		t.Fatalf("jam books verify = %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
	for _, args := range [][]string{{"books"}, {"books", "check"}} {
		out.Reset()
		errb.Reset()
		if code := run(args, env, &out, &errb); code != 2 || !strings.Contains(errb.String(), "verify|switch|put-book|publish") {
			t.Errorf("jam %v = %d, stderr %q", args, code, errb.String())
		}
	}
}

// A .manifest that isn't a regular file is a difference, not a skipped copy.
func TestBooksVerifySymlinkManifest(t *testing.T) {
	root := t.TempDir()
	writeCopy(t, root, "c", map[string]string{"a.md": "a\n"})
	writeCopyFile(t, filepath.Join(root, "d/a.md"), "edited\n")
	if err := os.Symlink(filepath.Join(root, "c", books.ManifestFile), filepath.Join(root, "d", books.ManifestFile)); err != nil {
		t.Fatal(err)
	}
	code, _, errs := runVerify(t, root)
	if want := "d/.manifest: isn't a regular file\n"; code != 1 || errs != want {
		t.Errorf("code %d, stderr %q; want 1, %q", code, errs, want)
	}
}

// An unreadable folder is a difference, once; its manifest lines aren't
// missing, and the other copies are still checked.
func TestBooksVerifyUnreadableFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-0 folder")
	}
	root := t.TempDir()
	writeCopy(t, root, "a", map[string]string{"x.md": "x\n", "sub/y.md": "y\n"})
	writeCopy(t, root, "b", map[string]string{"y.md": "y\n"})
	writeCopyFile(t, filepath.Join(root, "b/z.md"), "z\n")
	writeCopyFile(t, filepath.Join(root, "other/w.md"), "w\n")
	for _, dir := range []string{"a/sub", "other"} {
		dir = filepath.Join(root, dir)
		if err := os.Chmod(dir, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(dir, 0o755) })
	}
	code, _, errs := runVerify(t, root)
	got := strings.Split(strings.TrimSuffix(errs, "\n"), "\n")
	if code != 1 || len(got) != 3 || !strings.HasPrefix(got[0], "a/sub: ") || got[1] != "b/z.md: has no line in the manifest" ||
		!strings.HasPrefix(got[2], "other: ") {
		t.Errorf("code %d, stderr %q", code, errs)
	}
}

// The differences findCopies finds print among the copies' own, sorted by
// path, not before them.
func TestBooksVerifySortsByPath(t *testing.T) {
	root := t.TempDir()
	writeCopy(t, root, "a", map[string]string{"x.md": "x\n"})
	writeCopyFile(t, filepath.Join(root, "a/y.md"), "y\n")
	writeCopy(t, root, "c", map[string]string{"x.md": "x\n"})
	writeCopyFile(t, filepath.Join(root, "c/y.md"), "y\n")
	writeCopyFile(t, filepath.Join(root, "b/x.md"), "x\n")
	if err := os.Symlink(filepath.Join(root, "a", books.ManifestFile), filepath.Join(root, "b", books.ManifestFile)); err != nil {
		t.Fatal(err)
	}
	code, _, errs := runVerify(t, root)
	want := "a/y.md: has no line in the manifest\n" +
		"b/.manifest: isn't a regular file\n" +
		"c/y.md: has no line in the manifest\n"
	if code != 1 || errs != want {
		t.Errorf("code %d, stderr\n%s\nwant\n%s", code, errs, want)
	}
}
