package jam

// books_export_public.go: the public export of a book on the block model, and
// its publication as a file on the books-export branch (books.md, "Publishing
// a public book"; roadmap decision 9). The export holds no team-only content.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"path"
	"strings"
	"sync"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// PublicBookExport is a book as it is published: team-only content removed.
// Its pages are named by id and placed by the book's nav: they carry no path
// and no label (manual.md).
type PublicBookExport struct {
	Book  PublicBook        `json:"book"`
	Pages []PublicPage      `json:"pages"`
	Files map[string]string `json:"files"` // path in the book → base64
}

// PublicBook is a published book's settings: its nav names its pages by id.
type PublicBook struct {
	Folder string           `json:"folder"`
	Name   string           `json:"name"`
	Title  string           `json:"title"`
	Nav    []books.NavEntry `json:"nav"`
	Public bool             `json:"public"`
}

// PublicPage is a published page: its id, title, front matter, and doc.
type PublicPage struct {
	ID    string       `json:"id"`
	Title string       `json:"title"`
	Front []tree.Field `json:"front,omitempty"`
	Doc   *tree.Node   `json:"doc"`
}

// stripTeamOnly is the export of book b with its pages and files, in this
// order: it drops the internal pages (front internal: true); the internal
// nodes and internal_phrase text runs of the rest; the links to dropped pages
// (a link keeps its text, a title link goes);
// the containers that stripping left empty, up the tree; the nav entries of
// dropped pages; and every file that no kept image or link names. A kept
// relative link to a file is rewritten to be relative to the book's root, as
// an image's src is, since the export's pages have no path. Its input isn't
// changed.
func stripTeamOnly(b books.TreeBook, pages []tree.Page, files []books.File) PublicBookExport {
	dropped := map[string]bool{}
	for i := range pages {
		if pages[i].Internal() {
			dropped[pages[i].ID] = true
		}
	}
	out := PublicBookExport{Pages: []PublicPage{}, Files: map[string]string{}}
	out.Book = PublicBook{Folder: b.Folder, Name: b.Name, Title: b.Title, Public: b.Public}
	out.Book.Nav = stripNav(b.Nav, dropped)
	if out.Book.Nav == nil {
		out.Book.Nav = []books.NavEntry{}
	}
	named := map[string]bool{}
	for _, p := range pages {
		if dropped[p.ID] {
			continue
		}
		s := &stripper{dropped: dropped, from: p.Path}
		kept := PublicPage{ID: p.ID, Title: p.Title, Front: append([]tree.Field(nil), p.Front...), Doc: s.doc(p.Doc)}
		out.Pages = append(out.Pages, kept)
		for _, href := range fileRefs(kept.Doc, nil) {
			if name, ok := fileRef("", href); ok {
				named[name] = true
			}
		}
	}
	for _, f := range files {
		if named[f.Path] {
			out.Files[f.Path] = base64.StdEncoding.EncodeToString(f.Data)
		}
	}
	return out
}

// stripNav is nav without the dropped pages: an entry whose page is dropped
// loses its page and title and keeps its kept children, and an entry left
// with no page, no url and no children goes, repeated up the nav.
func stripNav(nav []books.NavEntry, dropped map[string]bool) []books.NavEntry {
	var out []books.NavEntry
	for _, e := range nav {
		kids := stripNav(e.Children, dropped)
		e.Children = kids
		if e.Page != "" && dropped[e.Page] {
			e.Page, e.Title = "", ""
		}
		if e.Page == "" && e.URL == "" && len(kids) == 0 {
			continue
		}
		out = append(out, e)
	}
	return out
}

// fileRef is the book path that href, as a page at pagePath links or embeds,
// names: ok is false for an external, page: or fragment-only reference. An
// empty pagePath reads href from the book's root.
func fileRef(pagePath, href string) (string, bool) {
	if href == "" || strings.HasPrefix(href, "#") || strings.HasPrefix(href, "/") || strings.HasPrefix(href, "page:") {
		return "", false
	}
	if i := strings.IndexAny(href, "#?"); i >= 0 {
		href = href[:i]
	}
	if href == "" {
		return "", false
	}
	if u, err := url.Parse(href); err == nil && u.Scheme != "" {
		return "", false
	}
	if d, err := url.PathUnescape(href); err == nil {
		href = d
	}
	p := path.Join(path.Dir(pagePath), href)
	if p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return "", false
	}
	return p, true
}

// rootHref is href, a link on the page at pagePath, relative to the book's
// root instead, with its query and fragment; ok is false when href names no
// file of the book, or already names it from the root.
func rootHref(pagePath, href string) (string, bool) {
	name, ok := fileRef(pagePath, href)
	if !ok {
		return "", false
	}
	p, rest := href, ""
	if i := strings.IndexAny(href, "#?"); i >= 0 {
		p, rest = href[:i], href[i:]
	}
	if d, err := url.PathUnescape(p); err == nil && d == name {
		return "", false
	}
	return (&url.URL{Path: name}).EscapedPath() + rest, true
}

// fileRefs appends to refs the src of each image and the href of each link
// under n: in a stripped doc, each is relative to the book's root.
func fileRefs(n *tree.Node, refs []string) []string {
	if n == nil {
		return refs
	}
	switch n.Type {
	case tree.TypeImage:
		refs = append(refs, n.AttrString("src"))
	case tree.TypeTitleLink:
		refs = append(refs, n.AttrString("href"))
	}
	for _, m := range n.Marks {
		if m.Type == tree.MarkLink {
			refs = append(refs, attrString(m.Attrs, "href"))
		}
	}
	for _, c := range n.Content {
		refs = fileRefs(c, refs)
	}
	return refs
}

// stripper strips one page's doc; from is the page's path in its book, which
// its relative links to files are rewritten from.
type stripper struct {
	dropped map[string]bool
	from    string
}

func (s *stripper) doc(d *tree.Node) *tree.Node {
	if d == nil {
		return nil
	}
	n, _ := s.node(d)
	if n == nil {
		n = &tree.Node{Type: d.Type, Attrs: d.Attrs}
	}
	return n
}

// droppedHref reports whether href is page:<id>[#…] for a dropped page.
func (s *stripper) droppedHref(href string) bool {
	id, ok := strings.CutPrefix(href, "page:")
	if !ok {
		return false
	}
	id, _, _ = strings.Cut(id, "#")
	return s.dropped[id]
}

// node answers n stripped, or nil when it goes; changed reports whether
// stripping removed anything under n.
func (s *stripper) node(n *tree.Node) (out *tree.Node, changed bool) {
	switch n.Type {
	case tree.TypeInternal:
		return nil, true
	case tree.TypeTitleLink:
		if s.droppedHref(n.AttrString("href")) {
			return nil, true
		}
		if h, ok := rootHref(s.from, n.AttrString("href")); ok {
			return &tree.Node{Type: n.Type, Attrs: withAttr(n.Attrs, "href", h)}, true
		}
		return n, false
	case tree.TypeImage:
		return n, false
	case tree.TypeText:
		return s.text(n)
	}
	c := &tree.Node{Type: n.Type, Attrs: n.Attrs, Text: n.Text}
	res := make([]*tree.Node, len(n.Content))
	for i, k := range n.Content {
		kn, kc := s.node(k)
		changed = changed || kc
		res[i] = kn
		if kn != nil {
			c.Content = append(c.Content, kn)
		}
	}
	if !changed {
		return n, false
	}
	switch n.Type {
	case tree.TypeDoc, tree.TypeTableCell, tree.TypeTableHeader:
		return c, true // a cell is emptied, never removed
	case tree.TypeTableRow:
		for _, k := range c.Content {
			if len(k.Content) > 0 {
				return c, true
			}
		}
		return nil, true
	case tree.TypeTable:
		for _, r := range c.Content {
			if len(r.Content) > 0 && r.Content[0].Type == tree.TypeTableCell {
				return c, true
			}
		}
		return nil, true
	case tree.TypeDefinitionList:
		return definitions(n, res), true
	}
	if len(n.Content) > 0 && len(c.Content) == 0 {
		return nil, true
	}
	return c, true
}

// definitions is the definition list n with the kids that survived stripping
// (res, parallel to n's, nil for one that went), without any entry (its terms,
// then its descriptions) left with no term or no description.
func definitions(n *tree.Node, res []*tree.Node) *tree.Node {
	var out, group []*tree.Node
	terms, descs := 0, 0
	flush := func() {
		if terms > 0 && descs > 0 {
			out = append(out, group...)
		}
		group, terms, descs = nil, 0, 0
	}
	prev := ""
	for i, k := range n.Content {
		if k.Type == tree.TypeDefinitionTerm && prev == tree.TypeDefinitionDescription {
			flush()
		}
		prev = k.Type
		if res[i] == nil {
			continue
		}
		group = append(group, res[i])
		if k.Type == tree.TypeDefinitionTerm {
			terms++
		} else {
			descs++
		}
	}
	flush()
	if len(out) == 0 {
		return nil
	}
	return &tree.Node{Type: n.Type, Attrs: n.Attrs, Content: out}
}

// text answers a text run: gone with an internal_phrase mark, else without
// its links to dropped pages (it keeps its own text), and its links to files
// relative to the book's root.
func (s *stripper) text(n *tree.Node) (*tree.Node, bool) {
	var marks []tree.Mark
	changed := false
	for _, m := range n.Marks {
		switch {
		case m.Type == tree.MarkInternalPhrase:
			return nil, true
		case m.Type == tree.MarkLink && s.droppedHref(attrString(m.Attrs, "href")):
			changed = true
		case m.Type == tree.MarkLink:
			if h, ok := rootHref(s.from, attrString(m.Attrs, "href")); ok {
				m = tree.Mark{Type: m.Type, Attrs: withAttr(m.Attrs, "href", h)}
				changed = true
			}
			marks = append(marks, m)
		default:
			marks = append(marks, m)
		}
	}
	if !changed {
		return n, false
	}
	return &tree.Node{Type: n.Type, Text: n.Text, Marks: marks}, true
}

// withAttr is a copy of attrs with key set to v.
func withAttr(attrs map[string]any, key string, v any) map[string]any {
	out := make(map[string]any, len(attrs)+1)
	for k, x := range attrs {
		out[k] = x
	}
	out[key] = v
	return out
}

func attrString(attrs map[string]any, key string) string {
	s, _ := attrs[key].(string)
	return s
}

// ExportBranch is the branch a public book's export is published to.
const ExportBranch = "books-export"

var (
	errNotPublic = errors.New("the book isn't public")
	errNoRepo    = errors.New("the project has no repos: entry to publish to")
	errNoPublish = errors.New("the project has no publish connection: give its first repos: entry a publish: connection")
)

// ManualPublisher publishes a public book's export as the file <folder>.json
// on the branch ExportBranch, in the project's first repos: entry.
type ManualPublisher struct {
	Store  Store
	Trees  books.TreeStore
	Branch BranchFiles
	Log    *slog.Logger // nil = slog.Default()

	// mu guards locks: one lock per (project, folder), held around a
	// publish's snapshot read and upload, so two publishes of one book
	// can't finish in the wrong order and leave the older export up.
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

// bookLock is the lock of p's book folder.
func (m *ManualPublisher) bookLock(p Project, folder string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.locks == nil {
		m.locks = map[string]*sync.Mutex{}
	}
	key := string(p.ID) + "\x00" + folder
	l := m.locks[key]
	if l == nil {
		l = &sync.Mutex{}
		m.locks[key] = l
	}
	return l
}

func (m *ManualPublisher) log() *slog.Logger {
	if m.Log == nil {
		return slog.Default()
	}
	return m.Log
}

// export reads one snapshot of p's book folder: the book and the export.
func (m *ManualPublisher) export(ctx context.Context, p Project, folder string) (PublicBookExport, error) {
	project := string(p.ID)
	model, err := BooksModel(ctx, m.Trees, project)
	if err != nil {
		return PublicBookExport{}, err
	}
	switch model {
	case ModelNone:
		return PublicBookExport{}, books.ErrNotFound
	case books.ModelTree:
	default:
		return PublicBookExport{}, errNotTree
	}
	var out PublicBookExport
	err = m.Trees.ViewTree(ctx, project, func(r books.TreeReader) error {
		bs, err := r.TreeBooks(ctx, project)
		if err != nil {
			return err
		}
		var b *books.TreeBook
		for i := range bs {
			if bs[i].Folder == folder {
				b = &bs[i]
			}
		}
		if b == nil {
			return books.ErrNotFound
		}
		pages, err := r.TreePages(ctx, project, folder)
		if err != nil {
			return err
		}
		files, err := r.TreeFiles(ctx, project, folder)
		if err != nil {
			return err
		}
		out = stripTeamOnly(*b, pages, files)
		return nil
	})
	return out, err
}

// Export answers what Publish would send for any book of a project on the
// block model: its export, team-only content removed.
func (m *ManualPublisher) Export(ctx context.Context, p Project, folder string) (PublicBookExport, error) {
	return m.export(ctx, p, folder)
}

// Publish puts the export of public book folder on the branch ExportBranch as
// <folder>.json, and answers the file's name.
func (m *ManualPublisher) Publish(ctx context.Context, p Project, folder string) (string, error) {
	asset, _, err := m.publish(ctx, p, folder)
	return asset, err
}

// publish is Publish, and the number of pages it sent. It holds the book's
// lock from the snapshot read to the upload: the last publish to finish
// carries the latest snapshot.
func (m *ManualPublisher) publish(ctx context.Context, p Project, folder string) (string, int, error) {
	l := m.bookLock(p, folder)
	l.Lock()
	defer l.Unlock()
	exp, err := m.export(ctx, p, folder)
	if err != nil {
		return "", 0, err
	}
	switch {
	case !exp.Book.Public:
		return "", 0, errNotPublic
	case len(p.Repos) == 0:
		return "", 0, errNoRepo
	case p.Repos[0].Publish == "":
		return "", 0, errNoPublish
	}
	data, err := json.Marshal(exp)
	if err != nil {
		return "", 0, err
	}
	asset := folder + ".json"
	if err := m.Branch.PutBranchFile(ctx, p.Repos[0], ExportBranch, asset, data); err != nil {
		return "", 0, fmt.Errorf("publishing %s: %w", asset, err)
	}
	return asset, len(exp.Pages), nil
}
