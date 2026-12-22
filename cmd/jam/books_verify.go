package main

import (
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/cli"
)

// cmdBooksVerify checks each book copy in a checkout against its .manifest
// (books-copy.md, "jam books verify"): it prints each difference, one a line,
// and exits 1; it exits 0 when every copy matches. It reads only the checkout,
// from the current directory, the repository's root.
func cmdBooksVerify(args []string, _ cli.Globals, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("books verify", flag.ContinueOnError)
	pos, code, ok := cli.ParseFlags(fs, args, stdout, stderr)
	if !ok {
		return code
	}
	if len(pos) > 0 {
		fmt.Fprintln(stderr, "jam books verify: takes no arguments; run it from the repository's root")
		return 2
	}
	const root = "."
	copies, err := findCopies(root)
	if err != nil {
		fmt.Fprintln(stderr, "jam books verify:", err)
		return 1
	}
	var diffs []string
	for _, dir := range copies {
		d, err := verifyCopy(root, dir)
		if err != nil {
			fmt.Fprintln(stderr, "jam books verify:", err)
			return 1
		}
		diffs = append(diffs, d...)
	}
	if len(diffs) > 0 {
		for _, d := range diffs {
			fmt.Fprintln(stderr, d)
		}
		return 1
	}
	fmt.Fprintf(stdout, "jam books verify: %d copies match their manifests\n", len(copies))
	return 0
}

// findCopies are the slash-separated folders, relative to root, that hold a
// .manifest, sorted. It skips .git.
func findCopies(root string) ([]string, error) {
	var dirs []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Name() == books.ManifestFile {
			rel, err := filepath.Rel(root, filepath.Dir(p))
			if err != nil {
				return err
			}
			dirs = append(dirs, filepath.ToSlash(rel))
		}
		return nil
	})
	slices.Sort(dirs)
	return dirs, err
}

// verifyCopy compares the copy in dir (relative to root) with its manifest and
// answers the differences, sorted by path. A folder in the copy with its own
// .manifest is another copy, checked on its own.
func verifyCopy(root, dir string) ([]string, error) {
	base := filepath.Join(root, filepath.FromSlash(dir))
	shown := func(p string) string { return path.Join(dir, p) }
	b, err := os.ReadFile(filepath.Join(base, books.ManifestFile))
	if err != nil {
		return nil, err
	}
	m, err := books.ParseManifest(b)
	if err != nil {
		return []string{fmt.Sprintf("%s: %v", shown(books.ManifestFile), err)}, nil
	}
	type diff struct{ path, msg string }
	var diffs []diff
	onDisk := map[string]bool{}
	err = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p == base {
				return nil
			}
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			if _, err := os.Lstat(filepath.Join(p, books.ManifestFile)); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(base, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == books.ManifestFile {
			return nil
		}
		onDisk[rel] = true
		line, ok := m.Line(rel)
		if !ok {
			diffs = append(diffs, diff{rel, "has no line in the manifest"})
			return nil
		}
		body, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if h := books.FileHash(body); h != line.Hash {
			diffs = append(diffs, diff{rel, fmt.Sprintf("hash %s isn't its line's %s", h, line.Hash)})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, l := range m.Lines {
		if !onDisk[l.Path] {
			diffs = append(diffs, diff{l.Path, "in the manifest, but missing"})
		}
	}
	slices.SortFunc(diffs, func(a, b diff) int { return strings.Compare(a.path, b.path) })
	out := make([]string, len(diffs))
	for i, d := range diffs {
		out[i] = fmt.Sprintf("%s: %s", shown(d.path), d.msg)
	}
	return out, nil
}
