package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/jam"
)

// book_export (metafore/books/architecture/usage/jam/books-copy.md, "The
// export"): asks Jam for the files of the books with a generated copy in a
// checkout's repository (GET /squawks/books/export) and writes them into the
// checkout: a request's changes, or each copy whole. Jam never writes a
// repository itself; the session commits what the tool wrote.

// maxBooksExportBytes bounds Jam's answer: a whole export carries every
// file of the repo's copies, base64 in JSON.
const maxBooksExportBytes = 128 << 20

type bookExportIn struct {
	Dir     string `json:"dir" jsonschema:"the repository's root in your studio, a checkout of a repository with a copy of one of your project's books"`
	Item    string `json:"item,omitempty" jsonschema:"optional: the work item whose spec to export (its tracker key, such as COV-1000, or its wrk_ id), approved or building and ready; without it or request, each copy is written whole, as Jam has it now"`
	Request string `json:"request,omitempty" jsonschema:"optional: another name for item, kept until the next release: a request's id, such as COV-1000"`
}

type bookExportOut struct {
	Repo    string           `json:"repo"`
	Request string           `json:"request,omitempty"`
	Copies  []bookExportCopy `json:"copies"`
}

// bookExportCopy is what the tool did to one copy, by paths in the
// checkout.
type bookExportCopy struct {
	Book    string   `json:"book"`
	Written []string `json:"written"`
	Removed []string `json:"removed,omitempty"`
}

// bookExport asks Jam for in's export and writes it into in.Dir.
func (c *messagingClient) bookExport(ctx context.Context, in bookExportIn) (bookExportOut, error) {
	if in.Dir == "" {
		return bookExportOut{}, errors.New("dir is required")
	}
	switch {
	case in.Item != "" && in.Request != "" && in.Item != in.Request:
		return bookExportOut{}, errors.New("give item or request, not both")
	case in.Item != "":
		in.Request = in.Item
	}
	if in.Request != "" && !bookRequestRe.MatchString(in.Request) {
		return bookExportOut{}, fmt.Errorf("%q is not a work item (such as COV-1000, or a wrk_ id)", in.Request)
	}
	origin, err := git(ctx, in.Dir, "remote", "get-url", "origin")
	if err != nil {
		return bookExportOut{}, fmt.Errorf("reading %s's origin: %w", in.Dir, err)
	}
	repo, err := repoOfRemote(strings.TrimSpace(origin))
	if err != nil {
		return bookExportOut{}, err
	}
	q := url.Values{"repo": {repo}}
	setIf(q, "request", in.Request)
	body, status, err := c.doStatusCap(ctx, http.MethodGet, "/squawks/books/export?"+q.Encode(), nil, maxBooksExportBytes+1)
	switch {
	case err != nil:
		return bookExportOut{}, errors.New("book_export: request to Jam failed")
	case status != http.StatusOK:
		return bookExportOut{}, booksRefusal("book_export", status, body)
	case len(body) > maxBooksExportBytes:
		return bookExportOut{}, fmt.Errorf("Jam's answer is over %d MiB", maxBooksExportBytes>>20)
	}
	var exp jam.BookExport
	if err := json.Unmarshal(body, &exp); err != nil {
		return bookExportOut{}, errors.New("book_export: decoding Jam's answer")
	}
	return writeBookExport(in.Dir, exp)
}

// repoOfRemote is owner/name of a GitHub remote URL: https://host/owner/name,
// ssh://git@host/owner/name, or git@host:owner/name, with or without .git.
func repoOfRemote(remote string) (string, error) {
	p := remote
	if u, err := url.Parse(remote); err == nil && u.Scheme != "" && u.Host != "" {
		p = u.Path
	} else if _, after, ok := strings.Cut(remote, ":"); ok && !strings.Contains(remote, "://") {
		p = after
	}
	segs := strings.Split(strings.Trim(strings.TrimSuffix(p, ".git"), "/"), "/")
	if len(segs) < 2 || segs[len(segs)-2] == "" || segs[len(segs)-1] == "" {
		return "", fmt.Errorf("origin %q isn't a GitHub repository's URL", remote)
	}
	return segs[len(segs)-2] + "/" + segs[len(segs)-1], nil
}

// writeBookExport writes exp into the checkout at dir: each copy's files
// under its path, its removed files deleted, and its manifest's lines
// rewritten. A whole export makes each copy exactly what Jam sent: a file in
// it Jam didn't send is deleted, and the manifest lists only what it sent.
func writeBookExport(dir string, exp jam.BookExport) (bookExportOut, error) {
	out := bookExportOut{Repo: exp.Repo, Request: exp.Request, Copies: []bookExportCopy{}}
	for _, c := range exp.Copies {
		if err := checkExportCopy(c); err != nil {
			return out, err
		}
	}
	for _, c := range exp.Copies {
		done, err := writeExportCopy(dir, exp.Request, c)
		if err != nil {
			return out, fmt.Errorf("book %s: %w", c.Book, err)
		}
		out.Copies = append(out.Copies, done)
	}
	return out, nil
}

// checkExportCopy refuses a copy whose path, or a file's, isn't a clean
// relative one, or that names the manifest.
func checkExportCopy(c jam.BookExportCopy) error {
	if !books.CleanPath(c.Path) {
		return fmt.Errorf("Jam sent book %s's copy at %q, which isn't a clean relative path", c.Book, c.Path)
	}
	paths := make([]string, 0, len(c.Files)+len(c.Removed))
	for _, f := range c.Files {
		paths = append(paths, f.Path)
	}
	paths = append(paths, c.Removed...)
	for _, p := range paths {
		if !books.CleanPath(p) || path.Base(p) == books.ManifestFile {
			return fmt.Errorf("Jam sent book %s's file %q, which isn't a clean relative path to a file in the copy", c.Book, p)
		}
	}
	return nil
}

func writeExportCopy(dir, request string, c jam.BookExportCopy) (bookExportCopy, error) {
	root := filepath.Join(dir, filepath.FromSlash(c.Path))
	done := bookExportCopy{Book: c.Book, Written: []string{}}
	shown := func(p string) string { return path.Join(c.Path, p) }
	whole := request == ""
	m := books.Manifest{}
	if !whole {
		switch b, err := os.ReadFile(filepath.Join(root, books.ManifestFile)); {
		case err == nil:
			if m, err = books.ParseManifest(b); err != nil {
				return done, fmt.Errorf("%s: %w", shown(books.ManifestFile), err)
			}
		case !errors.Is(err, fs.ErrNotExist):
			return done, err
		}
	}
	m.Header = c.Header
	lines := map[string]books.ManifestLine{}
	if !whole {
		lines = m.ByPath()
	}
	sent := map[string]bool{}
	for _, f := range c.Files {
		sent[f.Path] = true
		lines[f.Path] = books.ManifestLine{Path: f.Path, Hash: f.Hash, Revision: f.Revision, Request: request}
	}
	// A path both sent and removed is a page replaced: the file sent wins.
	removed := slices.DeleteFunc(slices.Clone(c.Removed), func(p string) bool { return sent[p] })
	if whole {
		stray, err := strayFiles(root, sent)
		if err != nil {
			return done, err
		}
		removed = append(removed, stray...)
	}
	for _, p := range removed {
		delete(lines, p)
	}
	m.Lines = slices.Collect(maps.Values(lines))
	manifest, err := m.Marshal()
	if err != nil {
		return done, fmt.Errorf("%s: %w", shown(books.ManifestFile), err)
	}
	for _, f := range c.Files {
		p := filepath.Join(root, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return done, err
		}
		if err := os.WriteFile(p, f.Data, 0o644); err != nil {
			return done, err
		}
		done.Written = append(done.Written, shown(f.Path))
	}
	slices.Sort(removed)
	for _, p := range removed {
		switch err := os.Remove(filepath.Join(root, filepath.FromSlash(p))); {
		case err == nil:
			done.Removed = append(done.Removed, shown(p))
			pruneEmptyDirs(root, path.Dir(p))
		case !errors.Is(err, fs.ErrNotExist):
			return done, err
		}
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return done, err
	}
	if err := os.WriteFile(filepath.Join(root, books.ManifestFile), manifest, 0o644); err != nil {
		return done, err
	}
	slices.Sort(done.Written)
	return done, nil
}

// strayFiles are the files under root, by their /-separated paths in it,
// that sent doesn't hold, besides the manifest: what a whole export
// deletes. It leaves .git alone, and a folder holding its own manifest,
// another copy.
func strayFiles(root string, sent map[string]bool) ([]string, error) {
	var stray []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && p == root {
			return filepath.SkipAll
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "." {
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
		if rel != books.ManifestFile && !sent[rel] {
			stray = append(stray, rel)
		}
		return nil
	})
	return stray, err
}

// pruneEmptyDirs removes dir, a /-separated folder under root, and each
// folder above it up to root, while each is empty.
func pruneEmptyDirs(root, dir string) {
	for ; dir != "." && dir != "/" && dir != ""; dir = path.Dir(dir) {
		if os.Remove(filepath.Join(root, filepath.FromSlash(dir))) != nil {
			return // not empty, or gone
		}
	}
}

// addBookExportTool adds book_export.
func addBookExportTool(s *mcp.Server, client *messagingClient, cfgErr error) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "book_export",
		Description: "Write your project's books into a checkout, for each book with a generated copy in its repository (books.copies): with item, the files that item's spec changes, applied to Jam's text now, and the pages it removes deleted, for a pull request of the item's work; without, each copy whole. It rewrites each copy's .manifest lines. dir is the repository's root; commit what it wrote with your code. " +
			"Jam refuses a spec that isn't approved or building, or that Check doesn't give ready. Your role must be in the project's books.writers. After a rebase onto a main where another request changed the same file, run it again.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in bookExportIn) (*mcp.CallToolResult, bookExportOut, error) {
		if cfgErr != nil {
			return nil, bookExportOut{}, cfgErr
		}
		out, err := client.bookExport(ctx, in)
		return nil, out, err
	})
}
