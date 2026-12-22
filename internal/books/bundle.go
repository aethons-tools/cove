package books

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/metafore/status"
)

// Bundle is what book_import posts to POST /squawks/books/import: a
// checkout's metafore/ at its HEAD commit (books.md, "The import"). A file's
// bytes are base64 in JSON.
type Bundle struct {
	Commit   string               `json:"commit"`
	Books    map[string]BundleDir `json:"books"`    // by folder under metafore/books/
	Requests map[string]BundleDir `json:"requests"` // by id, a folder under metafore/requests/
	Map      string               `json:"map,omitempty"`
	Check    *BundleCheck         `json:"check,omitempty"`
}

// BundleDir is one folder's files, by their paths in it.
type BundleDir struct {
	Files map[string][]byte `json:"files"`
}

// BundleCheck is `request check --json`'s output: its findings, which Jam
// doesn't keep, and each open request's state.
type BundleCheck struct {
	Problems json.RawMessage           `json:"problems,omitempty"`
	States   map[string]status.Request `json:"states"`
}

// The files of a book or a request that aren't a File: its config.
const (
	BookConfigFile    = "book.yml"
	RequestConfigFile = "request.yml"
)

// commitRe is a full git commit id: SHA-1, or SHA-256.
var commitRe = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// SetOf turns a bundle into the set an import stores. err is a bundle Jam
// can't read (no full commit id, a folder, id, or path that isn't a clean
// relative one); findings are what is wrong with a book.yml or the map.yml,
// or a book or request with no config. With no check, every request has
// no state.
func SetOf(b Bundle) (set Set, findings []Finding, err error) {
	if !commitRe.MatchString(b.Commit) {
		return Set{}, nil, fmt.Errorf("commit %q is not a full commit id", b.Commit)
	}
	set.Commit = b.Commit
	for _, folder := range sortedKeys(b.Books) {
		if !CleanName(folder) {
			return Set{}, nil, fmt.Errorf("book folder %q is not a folder name", folder)
		}
		file := "metafore/books/" + folder + "/" + BookConfigFile
		files, cfg, err := dirFiles(b.Books[folder], BookConfigFile)
		if err != nil {
			return Set{}, nil, fmt.Errorf("book %s: %w", folder, err)
		}
		if cfg == nil {
			findings = append(findings, Finding{Level: "error", File: file, Line: 1, Message: "the book has no book.yml"})
			continue
		}
		c, fs := ParseBookConfig(file, cfg)
		findings = append(findings, fs...)
		set.Books = append(set.Books, BookFiles{Book: Book{Name: c.Name, Folder: folder, Config: cfg, Label: c.Label}, Files: files})
	}
	for _, id := range sortedKeys(b.Requests) {
		if !CleanName(id) {
			return Set{}, nil, fmt.Errorf("request id %q is not a folder name", id)
		}
		files, cfg, err := dirFiles(b.Requests[id], RequestConfigFile)
		if err != nil {
			return Set{}, nil, fmt.Errorf("request %s: %w", id, err)
		}
		if cfg == nil {
			findings = append(findings, Finding{Level: "error", File: "metafore/requests/" + id + "/" + RequestConfigFile, Line: 1, Message: "the request has no request.yml"})
			continue
		}
		r := Request{ID: id, Config: cfg, Files: files}
		if b.Check != nil {
			if st, ok := b.Check.States[id]; ok {
				r.Check = &st
			}
		}
		set.Requests = append(set.Requests, r)
	}
	if b.Map != "" {
		m, fs := ParseMap([]byte(b.Map))
		findings = append(findings, fs...)
		set.Map = m
		set.MapYAML = []byte(b.Map)
	}
	if len(findings) > 0 {
		return Set{}, findings, nil
	}
	return set, nil, nil
}

// dirFiles splits a folder's files into its config (nil when it has none)
// and the rest, sorted by path.
func dirFiles(d BundleDir, config string) ([]File, []byte, error) {
	var cfg []byte
	files := []File{}
	for _, p := range sortedKeys(d.Files) {
		if !CleanPath(p) {
			return nil, nil, fmt.Errorf("path %q is not a clean relative path", p)
		}
		data := d.Files[p]
		if data == nil {
			data = []byte{}
		}
		if p == config {
			cfg = data
			continue
		}
		files = append(files, File{Path: p, Data: data})
	}
	return files, cfg, nil
}

// CleanName is one path segment that names a folder.
func CleanName(s string) bool {
	return CleanPath(s) && !strings.Contains(s, "/")
}

// CleanPath is a relative, /-separated path that path.Clean leaves alone and
// that stays inside its folder.
func CleanPath(p string) bool {
	return p != "" && p != "." && path.Clean(p) == p && !path.IsAbs(p) &&
		p != ".." && !strings.HasPrefix(p, "../") && !strings.Contains(p, `\`)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
