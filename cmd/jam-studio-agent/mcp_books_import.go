package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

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
	Check    json.RawMessage          `json:"check,omitempty"`
}

type bookBundleDir struct {
	Files map[string][]byte `json:"files"`
}

// bookFileRe is a book's file the import carries besides its book.yml: a
// page or nav.md, or an image or attachment in a folder of that name, as
// protophor's catalog takes them.
var bookFileRe = regexp.MustCompile(`(^|/)(images|attachments)/|\.md$`)

// buildBookBundle reads dir's metafore/ and HEAD. check, when set, is a file
// holding `request check --json`'s output for the checkout. It refuses a
// checkout whose metafore/ has changes HEAD doesn't hold, since the bundle
// is imported as HEAD's.
func buildBookBundle(ctx context.Context, dir, check string) (bookBundle, error) {
	b := bookBundle{Books: map[string]bookBundleDir{}, Requests: map[string]bookBundleDir{}}
	meta := filepath.Join(dir, "metafore")
	if st, err := os.Stat(meta); err != nil || !st.IsDir() {
		return b, fmt.Errorf("%s has no metafore/ folder", dir)
	}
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
	folders, err := subdirs(filepath.Join(meta, "books"))
	if err != nil {
		return b, err
	}
	for _, f := range folders {
		root := filepath.Join(meta, "books", f)
		if _, err := os.Stat(filepath.Join(root, "book.yml")); err != nil {
			continue // not a book
		}
		files, err := readTree(root, func(p string) bool { return p == "book.yml" || bookFileRe.MatchString(p) })
		if err != nil {
			return b, err
		}
		b.Books[f] = bookBundleDir{Files: files}
	}
	ids, err := subdirs(filepath.Join(meta, "requests"))
	if err != nil {
		return b, err
	}
	for _, id := range ids {
		files, err := readTree(filepath.Join(meta, "requests", id), func(string) bool { return true })
		if err != nil {
			return b, err
		}
		b.Requests[id] = bookBundleDir{Files: files}
	}
	switch m, err := os.ReadFile(filepath.Join(meta, "map.yml")); {
	case err == nil:
		b.Map = string(m)
	case !errors.Is(err, fs.ErrNotExist):
		return b, err
	}
	if check != "" {
		raw, err := os.ReadFile(check)
		if err != nil {
			return b, fmt.Errorf("reading check: %w", err)
		}
		var c struct {
			States map[string]json.RawMessage `json:"states"`
		}
		if err := json.Unmarshal(raw, &c); err != nil || c.States == nil {
			return b, fmt.Errorf("check %s isn't request check --json's output (an object with states)", check)
		}
		b.Check = json.RawMessage(bytes.TrimSpace(raw))
	}
	return b, nil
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

// subdirs lists dir's folders, none when dir isn't there; a hidden one is
// left out.
func subdirs(dir string) ([]string, error) {
	es, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range es {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// readTree reads root's regular files that keep takes, by their /-separated
// paths in it, leaving out hidden files and folders.
func readTree(root string, keep func(string) bool) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != root && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !keep(rel) {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[rel] = data
		return nil
	})
	return files, err
}

type bookImportIn struct {
	Dir   string `json:"dir" jsonschema:"the repository's root in your studio, a checkout of the project's first repos: entry on its default branch"`
	Check string `json:"check,omitempty" jsonschema:"optional and ignored: Jam runs Check itself on every import; a file holding request check --json's output, which older Jams read"`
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
	b, err := buildBookBundle(ctx, in.Dir, in.Check)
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
		Description: "Import a checkout's metafore/ (its books, requests, and map.yml) at its HEAD commit into your project's books in Jam, replacing what Jam holds. dir is the repository's root; HEAD must be on the default branch of the project's first repos: entry, and not older than the last import. Jam runs Check on what it imports and stores each request's Check state and findings (request_read answers them); check is ignored. Your role must be in the project's books.importers.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in bookImportIn) (*mcp.CallToolResult, bookImportOut, error) {
		if cfgErr != nil {
			return nil, bookImportOut{}, cfgErr
		}
		out, err := client.bookImport(ctx, in)
		return nil, out, err
	})
}
