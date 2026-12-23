package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing/fstest"

	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// book_import (metafore/books/architecture/usage/jam/books.md, "The
// import"): reads a checkout's metafore/ and its HEAD commit and posts them
// to Jam as one bundle (POST /squawks/books/import). Jam never reads a
// repository itself; the session carries the files.

// bookBundle is the import's bundle, as Jam's books.Bundle reads it: a
// file's bytes are base64 in JSON.
type bookBundle struct {
	Commit   string                   `json:"commit"`
	Books    map[string]bookBundleDir `json:"books"`
	Requests map[string]bookBundleDir `json:"requests"`
	Map      string                   `json:"map,omitempty"`
}

type bookBundleDir struct {
	Files map[string][]byte `json:"files"`
}

// bookFileRe is a book's file the import carries besides its book.yml: a
// page or nav.md, or an image or attachment in a folder of that name, as
// protophor's catalog takes them.
var bookFileRe = regexp.MustCompile(`(^|/)(images|attachments)/|\.md$`)

// buildBookBundle reads metafore/ as the HEAD commit of dir's checkout
// (dir is its root or a folder in it) holds it, never the working tree,
// so a file git ignores or that isn't committed is never sent. It refuses
// a checkout whose metafore/ has changes HEAD doesn't hold, since the
// bundle is imported as HEAD's.
func buildBookBundle(ctx context.Context, dir string) (bookBundle, error) {
	b := bookBundle{Books: map[string]bookBundleDir{}, Requests: map[string]bookBundleDir{}}
	// The checkout's root, for a dir in a folder of it: git status reads
	// metafore relative to the folder, ls-tree --full-tree from the root.
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return b, fmt.Errorf("finding %s's checkout: %w", dir, err)
	}
	dir = strings.TrimSpace(top)
	head, err := git(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return b, fmt.Errorf("reading %s's HEAD: %w", dir, err)
	}
	b.Commit = strings.TrimSpace(head)
	dirty, err := git(ctx, dir, "status", "--porcelain", "--untracked-files=all", "--", "metafore")
	if err != nil {
		return b, fmt.Errorf("reading %s's status: %w", dir, err)
	}
	if strings.TrimSpace(dirty) != "" {
		return b, fmt.Errorf("metafore/ has changes HEAD doesn't hold; commit or stash them first:\n%s", dirty)
	}
	tree, err := headBlobs(ctx, dir, b.Commit)
	if err != nil {
		return b, err
	}
	if len(tree) == 0 {
		return b, fmt.Errorf("%s's HEAD has no metafore/ folder", dir)
	}
	// keep sorts a blob into the bundle: a book's book.yml or book file, a
	// request's file, or map.yml.
	keep := map[string]func([]byte){}
	for p := range tree {
		parts := strings.Split(p, "/")
		if slices.ContainsFunc(parts, func(s string) bool { return strings.HasPrefix(s, ".") }) {
			continue
		}
		switch {
		case p == "map.yml":
			keep[p] = func(data []byte) { b.Map = string(data) }
		case len(parts) >= 3 && parts[0] == "books":
			f, rel := parts[1], strings.Join(parts[2:], "/")
			if _, ok := tree["books/"+f+"/book.yml"]; !ok {
				continue // not a book
			}
			if rel != "book.yml" && !bookFileRe.MatchString(rel) {
				continue
			}
			keep[p] = func(data []byte) { bundleFile(b.Books, f, rel, data) }
		case len(parts) >= 3 && parts[0] == "requests":
			id, rel := parts[1], strings.Join(parts[2:], "/")
			keep[p] = func(data []byte) { bundleFile(b.Requests, id, rel, data) }
		}
	}
	oids := make([]string, 0, len(keep))
	paths := make([]string, 0, len(keep))
	for p := range keep {
		oids, paths = append(oids, tree[p]), append(paths, p)
	}
	blobs, err := catBlobs(ctx, dir, oids)
	if err != nil {
		return b, err
	}
	for i, p := range paths {
		keep[p](blobs[i])
	}
	return b, nil
}

// bundleFile puts data at rel in m's folder f.
func bundleFile(m map[string]bookBundleDir, f, rel string, data []byte) {
	d, ok := m[f]
	if !ok {
		d = bookBundleDir{Files: map[string][]byte{}}
		m[f] = d
	}
	d.Files[rel] = data
}

// headBlobs lists the regular files under metafore/ in commit, by their
// paths in metafore/, with their blob ids. A symlink or a submodule is left
// out.
func headBlobs(ctx context.Context, dir, commit string) (map[string]string, error) {
	out, err := git(ctx, dir, "ls-tree", "-r", "-z", "--full-tree", commit, "--", "metafore")
	if err != nil {
		return nil, fmt.Errorf("listing %s's metafore/: %w", dir, err)
	}
	tree := map[string]string{}
	for _, e := range strings.Split(out, "\x00") {
		// <mode> SP <type> SP <oid> TAB <path>
		meta, p, ok := strings.Cut(e, "\t")
		if !ok {
			continue
		}
		f := strings.Fields(meta)
		if len(f) != 3 || f[1] != "blob" || (f[0] != "100644" && f[0] != "100755") {
			continue
		}
		if rel, ok := strings.CutPrefix(p, "metafore/"); ok {
			tree[rel] = f[2]
		}
	}
	return tree, nil
}

// catBlobs reads the blobs oids names, in order, byte for byte, with one
// git cat-file --batch.
func catBlobs(ctx context.Context, dir string, oids []string) ([][]byte, error) {
	if len(oids) == 0 {
		return nil, nil
	}
	var out, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(strings.Join(oids, "\n") + "\n")
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git cat-file: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	blobs := make([][]byte, len(oids))
	r := bufio.NewReader(&out)
	for i, oid := range oids {
		// <oid> SP <type> SP <size> LF <contents> LF
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("git cat-file: reading %s: %w", oid, err)
		}
		f := strings.Fields(line)
		if len(f) != 3 || f[0] != oid || f[1] != "blob" {
			return nil, fmt.Errorf("git cat-file: %s: unexpected %q", oid, strings.TrimSpace(line))
		}
		n, err := strconv.Atoi(f[2])
		if err != nil {
			return nil, fmt.Errorf("git cat-file: %s: bad size %q", oid, f[2])
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(r, data); err != nil {
			return nil, fmt.Errorf("git cat-file: reading %s: %w", oid, err)
		}
		if _, err := r.Discard(1); err != nil {
			return nil, fmt.Errorf("git cat-file: reading %s: %w", oid, err)
		}
		if n == 0 {
			data = nil
		}
		blobs[i] = data
	}
	return blobs, nil
}

// git runs git in dir and returns its output.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	var out, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out.String(), nil
}

// convertBundle returns b with its requests converted from protophor's
// format to marks (anchors.Convert): its pages with the requests' marks,
// and each request's request.yml and new pages, with revision giving the
// id of the revision of a page a request removes. It returns Load's and
// Convert's problems. It refuses, with them, a bundle with a request whose
// request.yml can't be read or whose converted fields can't be written, so
// that a bundle is never left half in each format.
//
// The import doesn't convert yet: Jam reads protophor's format until it
// switches to marks (COV-970), which turns this on.
func convertBundle(b bookBundle, revision func(page string) string) (bookBundle, []anchors.Problem, error) {
	fsys := fstest.MapFS{}
	for f, d := range b.Books {
		for rel, data := range d.Files {
			fsys[path.Join(anchors.BooksDir, f, rel)] = &fstest.MapFile{Data: data}
		}
	}
	for id, d := range b.Requests {
		for rel, data := range d.Files {
			fsys[path.Join(anchors.RequestsDir, id, rel)] = &fstest.MapFile{Data: data}
		}
	}
	return convertTree(b, fsys, revision)
}

// convertTree is convertBundle with b's files as fsys holds them, under
// metafore/: a MapFS's reads don't fail, but another fs.FS's may.
func convertTree(b bookBundle, fsys fs.FS, revision func(page string) string) (bookBundle, []anchors.Problem, error) {
	books, problems, err := anchors.Load(fsys)
	if err != nil {
		return b, problems, fmt.Errorf("reading the bundle: %w", err)
	}
	m, converted := anchors.Convert(books, revision)
	problems = append(problems, converted...)
	var refused []string
	for _, id := range slices.Sorted(maps.Keys(books.Broken)) {
		refused = append(refused, id+"'s "+anchors.RequestYML+" can't be read")
	}
	out := bookBundle{Commit: b.Commit, Map: b.Map, Books: map[string]bookBundleDir{}, Requests: map[string]bookBundleDir{}}
	for _, id := range slices.Sorted(maps.Keys(m.Requests)) {
		r := m.Requests[id]
		yml, err := anchors.WriteMarkRequest(r)
		if err != nil {
			refused = append(refused, err.Error())
			continue
		}
		files := map[string][]byte{anchors.RequestYML: []byte(yml)}
		for rel, text := range r.Files {
			files[rel] = []byte(text)
		}
		out.Requests[id] = bookBundleDir{Files: files}
	}
	if len(refused) > 0 {
		return b, problems, fmt.Errorf("converting the requests: %s", strings.Join(refused, "; "))
	}
	for f, d := range b.Books {
		files := map[string][]byte{}
		for rel, data := range d.Files {
			if text, ok := m.Pages[f+"/"+rel]; ok {
				data = []byte(text)
			}
			files[rel] = data
		}
		out.Books[f] = bookBundleDir{Files: files}
	}
	return out, problems, nil
}

type bookImportIn struct {
	Dir   string `json:"dir" jsonschema:"the repository's root in your studio, or a folder in it, a checkout of the project's first repos: entry on its default branch"`
	Check string `json:"check,omitempty" jsonschema:"optional and ignored: Jam runs Check itself on every import"`
}

type bookImportOut struct {
	Commit   string `json:"commit"`
	Changed  bool   `json:"changed"`
	Books    int    `json:"books"`
	Requests int    `json:"requests"`
	Map      bool   `json:"map"`
}

// bookImport builds dir's bundle and posts it to Jam.
func (c *messagingClient) bookImport(ctx context.Context, in bookImportIn) (bookImportOut, error) {
	if in.Dir == "" {
		return bookImportOut{}, errors.New("dir is required")
	}
	b, err := buildBookBundle(ctx, in.Dir)
	if err != nil {
		return bookImportOut{}, err
	}
	body, err := json.Marshal(b)
	if err != nil {
		return bookImportOut{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/squawks/books/import", bytes.NewReader(body))
	if err != nil {
		return bookImportOut{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := transfers.Do(req)
	if err != nil {
		return bookImportOut{}, errors.New("book_import: request to Jam failed")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxJamResponseBytes))
	if resp.StatusCode != http.StatusOK {
		return bookImportOut{}, booksRefusal("book_import", resp.StatusCode, raw)
	}
	var out bookImportOut
	if err := json.Unmarshal(raw, &out); err != nil {
		return bookImportOut{}, errors.New("book_import: decoding Jam's answer")
	}
	return out, nil
}

// booksRefusal is Jam's refusal of tool as an error: its status, its
// reason, and its findings, one a line.
func booksRefusal(tool string, status int, raw []byte) error {
	var r struct {
		Error    string `json:"error"`
		Findings []struct {
			File    string `json:"file"`
			Line    int    `json:"line"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"findings"`
	}
	if json.Unmarshal(raw, &r) != nil || r.Error == "" {
		r.Error = strings.TrimSpace(string(raw))
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s refused (%d): %s", tool, status, r.Error)
	for _, f := range r.Findings {
		fmt.Fprintf(&sb, "\n%s:%d: %s: %s", f.File, f.Line, f.Code, f.Message)
	}
	return errors.New(sb.String())
}

// addBookImportTool adds book_import.
func addBookImportTool(s *mcp.Server, client *messagingClient, cfgErr error) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "book_import",
		Description: "Import a checkout's metafore/ (its books, requests, and map.yml) at its HEAD commit into your project's books in Jam, replacing what Jam holds. dir is the repository's root or a folder in it (the tool reads the checkout's root); HEAD must be on the default branch of the project's first repos: entry, and not older than the last import. Jam runs Check on what it imports and stores each request's Check state and findings (request_read answers them); check is ignored. Your role must be in the project's books.importers.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in bookImportIn) (*mcp.CallToolResult, bookImportOut, error) {
		if cfgErr != nil {
			return nil, bookImportOut{}, cfgErr
		}
		out, err := client.bookImport(ctx, in)
		return nil, out, err
	})
}
