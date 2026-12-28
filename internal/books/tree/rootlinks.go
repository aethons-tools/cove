package tree

import "github.com/aethons-tools/cove/internal/books/anchors"

// FileHrefFromRoot is href, a link on the page at pagePath that reads a
// relative file path from the page's folder, as a project's old Markdown
// books do, read from the book's root instead (books-tree.md, "Links"), with
// its query and fragment. ok is false for an href that names no file
// (fileHref), and leaves is true, with href kept, for a path that climbs out
// of the book.
func FileHrefFromRoot(pagePath, href string) (stored string, leaves bool) {
	p, rest, ok := fileHref(href)
	if !ok {
		return href, false
	}
	target, ok := anchors.ResolveLink(pagePath, p)
	if !ok {
		return href, true
	}
	return target + rest, false
}
