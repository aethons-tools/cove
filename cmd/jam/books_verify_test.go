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

// A copy nested in another copy's folder is its own: the outer manifest
// doesn't list its files.
func TestBooksVerifyRefusesArguments(t *testing.T) {
	var out, errb bytes.Buffer
	if code := cmdBooksVerify([]string{"somewhere"}, cli.Globals{}, &out, &errb); code != 2 {
		t.Errorf("code %d, want 2", code)
	}
}

func TestBooksVerifyNestedCopy(t *testing.T) {
	root := fixtureRepo(t)
	writeCopy(t, root, "metafore/books/help/inner", map[string]string{"x.md": "x\n"})
	if code, _, errs := runVerify(t, root); code != 0 {
		t.Fatalf("code %d, stderr %q", code, errs)
	}
}
