package tree

// LinkResolver looks pages and headings up for FromMarkdown and ResolveLinks
// (books-tree.md, "Links in Markdown").
type LinkResolver interface {
	Page(book, path string) (pageID string, ok bool) // a relative .md target, resolved from the linking page
	Heading(pageID, slug string) (nodeID string, ok bool)
}
