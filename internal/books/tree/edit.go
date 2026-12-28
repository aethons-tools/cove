package tree

// Edit ops (books-edits.md, "The edit ops").
const (
	OpInsert     = "insert"
	OpDelete     = "delete"
	OpMove       = "move"
	OpText       = "text"
	OpAttrs      = "attrs"
	OpAddPage    = "add-page"
	OpRemovePage = "remove-page"
	// OpMovePage is gone: a page's place is its book's nav, so a move is a
	// nav edit. Only a request stored before holds one; Apply skips it.
	OpMovePage = "move-page"
	OpFront    = "front"
	OpAddFile  = "add-file"
	OpNav      = "nav"
)

// MaxFileSize is the largest add-file, as anchors.MaxFileSize.
const MaxFileSize = 10 << 20

// NavEntry is one entry of a book's nav: a page, or a link outside the
// books, with its children (books-tree.md, "Books"). Its ID ("n…") comes
// from the project's id counter, as node ids do (books.md, "The records").
type NavEntry struct {
	ID       string     `json:"id,omitempty"`
	Page     string     `json:"page,omitempty"`
	URL      string     `json:"url,omitempty"` // an entry linking outside the books
	Title    string     `json:"title,omitempty"`
	Children []NavEntry `json:"children,omitempty"`
}

// Edit is one change to a page tree (books-edits.md, "The edit ops").
type Edit struct {
	Op      string         `json:"op"`                // insert | delete | move | text | attrs | add-page | remove-page | front | add-file | nav
	Page    string         `json:"page,omitempty"`    // page id
	Book    string         `json:"book,omitempty"`    // add-page: the page's book folder; nav: the book
	Node    string         `json:"node,omitempty"`    // the node the edit is about
	Parent  string         `json:"parent,omitempty"`  // insert, move: the new parent; "" is the page's doc
	After   string         `json:"after,omitempty"`   // sibling id; "" = first
	Content *Node          `json:"content,omitempty"` // insert: the subtree; add-page: the doc
	Was     []*Node        `json:"was,omitempty"`     // text: the inline content before
	Now     []*Node        `json:"now,omitempty"`     // text: the inline content after
	Attrs   map[string]any `json:"attrs,omitempty"`   // attrs: the keys to set
	Base    string         `json:"base,omitempty"`    // hash of what the edit was written against
	Path    string         `json:"path,omitempty"`    // add-page: made by Jam, kept in storage; add-file
	Label   string         `json:"label,omitempty"`   // add-page
	Field   string         `json:"field,omitempty"`   // front
	Value   *string        `json:"value,omitempty"`   // front: raw YAML, nil deletes
	Data    string         `json:"data,omitempty"`    // add-file: base64
	Nav     []NavEntry     `json:"nav,omitempty"`     // nav: the book's whole new nav; Base = books.NavHash(old nav)
}

// RequestEdits is one open request's edits (books-edits.md, "Requests as edit lists").
type RequestEdits struct {
	ID    string
	After []string // the request's after, as the request has it
	Edits []Edit
}
