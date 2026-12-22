package books

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// ManifestFile is the manifest's name, at the root of a book's generated copy.
const ManifestFile = ".manifest"

// A Manifest lists each file of a book's generated copy (books-copy.md, "The manifest").
type Manifest struct {
	Header string // the comment line that opens the file, without its "# "
	Lines  []ManifestLine
}

// A ManifestLine is one file of the copy.
type ManifestLine struct {
	Path     string // slash-separated, relative to the copy's root
	Hash     string // "sha256:" and the hex SHA-256 of the file's bytes
	Revision int64  // the store revision the file was exported from
	Request  string // the request that exported it; "" (written "-") for a whole export
}

// ManifestHeader is the header book_export writes for a project's book.
func ManifestHeader(project, book string) string {
	return fmt.Sprintf("Written by Jam's book_export for project %s, book %s. Don't edit.", project, book)
}

// FileHash is a file's hash as its manifest line has it.
func FileHash(b []byte) string {
	return "sha256:" + Hash(b)
}

// ByPath is the manifest's lines by path.
func (m Manifest) ByPath() map[string]ManifestLine {
	byPath := make(map[string]ManifestLine, len(m.Lines))
	for _, l := range m.Lines {
		byPath[l.Path] = l
	}
	return byPath
}

// ParseManifest reads a .manifest. Blank lines and comments ("#" alone, or
// "# " and text) are skipped; the first comment is the header. A path has no
// spaces, so "#notes.md …" is a file's line, not a comment.
func ParseManifest(b []byte) (Manifest, error) {
	var m Manifest
	seen := map[string]bool{}
	for i, text := range strings.Split(string(b), "\n") {
		text = strings.TrimSuffix(text, "\r")
		if strings.TrimSpace(text) == "" {
			continue
		}
		if c, ok := strings.CutPrefix(text, "# "); ok || text == "#" {
			if m.Header == "" {
				m.Header = strings.TrimSpace(c)
			}
			continue
		}
		l, err := parseManifestLine(text)
		if err != nil {
			return Manifest{}, fmt.Errorf("line %d: %w", i+1, err)
		}
		if seen[l.Path] {
			return Manifest{}, fmt.Errorf("line %d: %s has a second line", i+1, l.Path)
		}
		seen[l.Path] = true
		m.Lines = append(m.Lines, l)
	}
	return m, nil
}

func parseManifestLine(text string) (ManifestLine, error) {
	f := strings.Fields(text)
	if len(f) != 4 {
		return ManifestLine{}, fmt.Errorf("want path, hash, revision and request, got %d fields", len(f))
	}
	l := ManifestLine{Path: f[0], Hash: f[1], Request: f[3]}
	if err := checkManifestPath(l.Path); err != nil {
		return ManifestLine{}, err
	}
	if !validHash(l.Hash) {
		return ManifestLine{}, fmt.Errorf("%s: hash %q isn't sha256: and 64 lower-case hex digits", l.Path, l.Hash)
	}
	rev, err := strconv.ParseInt(f[2], 10, 64)
	if err != nil || rev < 1 {
		return ManifestLine{}, fmt.Errorf("%s: revision %q isn't a positive number", l.Path, f[2])
	}
	l.Revision = rev
	if l.Request == "-" {
		l.Request = ""
	}
	return l, nil
}

func validHash(h string) bool {
	hx, ok := strings.CutPrefix(h, "sha256:")
	if !ok || len(hx) != 2*sha256.Size {
		return false
	}
	for _, c := range hx {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

// checkManifestPath refuses a path a line can't hold: one a store can't hold
// (CleanPath), one with white space, "#" (a comment line), or the manifest
// itself.
func checkManifestPath(p string) error {
	if !CleanPath(p) || strings.ContainsAny(p, " \t\r\n") {
		return fmt.Errorf("path %q isn't a clean relative path without spaces", p)
	}
	if p == "#" {
		return fmt.Errorf("path %q would read as a comment", p)
	}
	if p == ManifestFile {
		return fmt.Errorf("the manifest can't list itself")
	}
	return nil
}

// Marshal writes the manifest: the header comment, then a line per file
// sorted by path.
func (m Manifest) Marshal() ([]byte, error) {
	lines := slices.Clone(m.Lines)
	slices.SortFunc(lines, func(a, b ManifestLine) int { return strings.Compare(a.Path, b.Path) })
	if strings.ContainsAny(m.Header, "\r\n") {
		return nil, fmt.Errorf("header %q has a line break", m.Header)
	}
	var buf bytes.Buffer
	if m.Header != "" {
		fmt.Fprintf(&buf, "# %s\n", m.Header)
	}
	for i, l := range lines {
		if err := checkManifestPath(l.Path); err != nil {
			return nil, err
		}
		if i > 0 && lines[i-1].Path == l.Path {
			return nil, fmt.Errorf("%s has two lines", l.Path)
		}
		if !validHash(l.Hash) || l.Revision < 1 {
			return nil, fmt.Errorf("%s: bad hash %q or revision %d", l.Path, l.Hash, l.Revision)
		}
		req := l.Request
		if req == "" {
			req = "-"
		}
		if strings.ContainsAny(req, " \t\r\n") {
			return nil, fmt.Errorf("%s: request %q has white space", l.Path, req)
		}
		fmt.Fprintf(&buf, "%s %s %d %s\n", l.Path, l.Hash, l.Revision, req)
	}
	return buf.Bytes(), nil
}
