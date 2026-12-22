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

// cmdBooks is `jam books`: its one subcommand is verify.
func cmdBooks(args []string, g cli.Globals, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "jam books: expected verify")
		return 2
	}
	if args[0] != "verify" {
		fmt.Fprintf(stderr, "jam books: unknown subcommand %q (want verify)\n", args[0])
		return 2
	}
	return cmdBooksVerify(args[1:], g, stdout, stderr)
}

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
	copies, diffs := findCopies(root)
	seen := map[string]bool{}
	for _, d := range diffs {
		seen[d] = true
	}
	for _, dir := range copies {
		// A folder findCopies couldn't read is its copy's difference too.
		for _, d := range verifyCopy(root, dir, copies) {
			if !seen[d] {
				seen[d] = true
				diffs = append(diffs, d)
			}
		}
	}
	if len(diffs) > 0 {
		for _, d := range diffs {
			fmt.Fprintln(stderr, d)
		}
		return 1
	}
	noun := "copies match their manifests"
	if len(copies) == 1 {
		noun = "copy matches its manifest"
	}
	fmt.Fprintf(stdout, "jam books verify: %d %s\n", len(copies), noun)
	return 0
}

// findCopies are the slash-separated folders, relative to root, that hold a
// .manifest file, sorted, and the differences it found looking: a .manifest
// that isn't a regular file (or a folder), and each folder it couldn't read.
// It skips .git.
func findCopies(root string) ([]string, []string) {
	var dirs, diffs []string
	shown := func(p string) string {
		if rel, err := filepath.Rel(root, p); err == nil {
			p = rel
		}
		return filepath.ToSlash(p)
	}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			diffs = append(diffs, fmt.Sprintf("%s: %v", shown(p), err))
			if d != nil && d.IsDir() && p != root {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.Name() != books.ManifestFile || d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			diffs = append(diffs, fmt.Sprintf("%s: isn't a regular file", shown(p)))
			return nil
		}
		dirs = append(dirs, shown(filepath.Dir(p)))
		return nil
	})
	if err != nil {
		diffs = append(diffs, fmt.Sprintf("%s: %v", root, err))
	}
	slices.Sort(dirs)
	return dirs, diffs
}

// verifyCopy compares the copy in dir (relative to root) with its manifest and
// answers the differences, sorted by path. Anything it can't read is a
// difference too. A folder in the copy that is one of copies is another copy,
// checked on its own.
func verifyCopy(root, dir string, copies []string) []string {
	base := filepath.Join(root, filepath.FromSlash(dir))
	shown := func(p string) string { return path.Join(dir, p) }
	b, err := os.ReadFile(filepath.Join(base, books.ManifestFile))
	if err != nil {
		return []string{fmt.Sprintf("%s: %v", shown(books.ManifestFile), err)}
	}
	m, err := books.ParseManifest(b)
	if err != nil {
		return []string{fmt.Sprintf("%s: %v", shown(books.ManifestFile), err)}
	}
	lines := m.ByPath()
	type diff struct{ path, msg string }
	var diffs []diff
	var nested []string // the folders, relative to the copy, of copies inside it
	onDisk := map[string]bool{}
	var unread []string // the folders, relative to the copy, it couldn't read
	err = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		rel := "."
		if r, rerr := filepath.Rel(base, p); rerr == nil {
			rel = filepath.ToSlash(r)
		}
		if err != nil {
			onDisk[rel] = true // reported here, not again as missing
			diffs = append(diffs, diff{rel, err.Error()})
			if d != nil && d.IsDir() {
				unread = append(unread, rel)
			}
			if d != nil && d.IsDir() && rel != "." {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if rel == "." {
				return nil
			}
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			if slices.Contains(copies, path.Join(dir, rel)) {
				nested = append(nested, rel)
				return filepath.SkipDir
			}
			return nil
		}
		if rel == books.ManifestFile {
			return nil
		}
		onDisk[rel] = true
		line, ok := lines[rel]
		if !ok {
			diffs = append(diffs, diff{rel, "has no line in the manifest"})
			return nil
		}
		if !d.Type().IsRegular() {
			diffs = append(diffs, diff{rel, "isn't a regular file"})
			return nil
		}
		body, err := os.ReadFile(p)
		if err != nil {
			diffs = append(diffs, diff{rel, err.Error()})
			return nil
		}
		if h := books.FileHash(body); h != line.Hash {
			diffs = append(diffs, diff{rel, fmt.Sprintf("hash %s isn't its line's %s", h, line.Hash)})
		}
		return nil
	})
	if err != nil {
		diffs = append(diffs, diff{".", err.Error()})
	}
	for _, l := range m.Lines {
		if onDisk[l.Path] || slices.ContainsFunc(unread, func(u string) bool { return u == "." || strings.HasPrefix(l.Path, u+"/") }) {
			continue
		}
		if i := slices.IndexFunc(nested, func(n string) bool { return strings.HasPrefix(l.Path, n+"/") }); i >= 0 {
			diffs = append(diffs, diff{l.Path, fmt.Sprintf("in the manifest, but in the copy at %s", shown(nested[i]))})
			continue
		}
		diffs = append(diffs, diff{l.Path, "in the manifest, but missing"})
	}
	slices.SortFunc(diffs, func(a, b diff) int { return strings.Compare(a.path, b.path) })
	out := make([]string, len(diffs))
	for i, d := range diffs {
		out[i] = fmt.Sprintf("%s: %s", shown(d.path), d.msg)
	}
	return out
}
