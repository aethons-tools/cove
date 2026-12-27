package anchors

import (
	"path"
	"strings"
)

// ResolveLink is the book-relative path ("<folder>/<path>") that a link's
// path names from page, another such path; ok is false when it leaves the
// books.
func ResolveLink(page, p string) (string, bool) {
	target := path.Join(path.Dir(page), p)
	if target == ".." || strings.HasPrefix(target, "../") || target == "." {
		return "", false
	}
	return target, true
}
