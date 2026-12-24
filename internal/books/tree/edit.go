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
	OpMovePage   = "move-page"
	OpFront      = "front"
	OpAddFile    = "add-file"
)

// MaxFileSize is the largest add-file, as anchors.MaxFileSize.
const MaxFileSize = 10 << 20

// Edit is one change to a page tree (books-edits.md, "The edit ops"). It is
// the roadmap's Edit without Nav, which phase 3 adds with NavEntry.
type Edit struct {
	Op      string         `json:"op"`                // insert | delete | move | text | attrs | add-page | remove-page | move-page | front | add-file
	Page    string         `json:"page,omitempty"`    // page id
	Book    string         `json:"book,omitempty"`    // add-page, move-page: the page's book folder
	Node    string         `json:"node,omitempty"`    // the node the edit is about
	Parent  string         `json:"parent,omitempty"`  // insert, move: the new parent; "" is the page's doc
	After   string         `json:"after,omitempty"`   // sibling id; "" = first
	Content *Node          `json:"content,omitempty"` // insert: the subtree; add-page: the doc
	Was     []*Node        `json:"was,omitempty"`     // text: the inline content before
	Now     []*Node        `json:"now,omitempty"`     // text: the inline content after
	Attrs   map[string]any `json:"attrs,omitempty"`   // attrs: the keys to set
	Base    string         `json:"base,omitempty"`    // hash of what the edit was written against
	Path    string         `json:"path,omitempty"`    // add-page, move-page, add-file
	Label   string         `json:"label,omitempty"`   // add-page
	Field   string         `json:"field,omitempty"`   // front
	Value   *string        `json:"value,omitempty"`   // front: raw YAML, nil deletes
	Data    string         `json:"data,omitempty"`    // add-file: base64
}

// RequestEdits is one open request's edits (books-edits.md, "Requests as edit lists").
type RequestEdits struct {
	ID    string
	After []string // the request's after, as the request has it
	Edits []Edit
}
