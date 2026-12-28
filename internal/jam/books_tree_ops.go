package jam

// books_tree_ops.go: request_edit's ops on the block model. An agent writes
// Markdown (a whole page, or a find-text change, insert or delete) and the
// server resolves it to tree edits by node id: it parses the new page, keeps
// the ids the page's {#n…} tags name, and leaves Tree.Diff to make the edit
// list (books-lifecycle.md, "Editing a request"; books-edits.md, "Diffing
// trees"; books-tree.md, "The Markdown form").

import (
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// TreeOp is one of request_edit's ops on the block model; its fields are the ops of request_edit's description, with node and book for the block model.
type TreeOp struct {
	Op        string    `json:"op"`                  // page, change, insert, delete, drop, front, add-page, remove-page, add-file, fields
	Page      string    `json:"page,omitempty"`      // a page id
	Path      string    `json:"path,omitempty"`      // add-file: "<folder>/<path>"
	Field     string    `json:"field,omitempty"`     // front
	Find      string    `json:"find,omitempty"`      // change, insert, delete: the text, in the page's Markdown without its id tags
	Before    bool      `json:"before,omitempty"`    // insert: put the text before find
	In        string    `json:"in,omitempty"`        // refused on trees (422): edit the goal instead
	Node      string    `json:"node,omitempty"`      // drop: the node whose edits go
	Book      string    `json:"book,omitempty"`      // add-page: the page's book folder; drop: the book whose nav edit goes (decision 7)
	Text      *string   `json:"text,omitempty"`      // page, change, insert, add-page, front
	Data      string    `json:"data,omitempty"`      // add-file: base64
	Title     *string   `json:"title,omitempty"`     // fields
	Changelog *string   `json:"changelog,omitempty"` // fields
	After     *[]string `json:"after,omitempty"`     // fields
}

// treeWork is what a tree edit works on: the goal pages, the request's own edits, its fields, and its file edits.
type treeWork struct {
	Base, Goal       tree.Pages
	Edits            []tree.Edit // the request's node edits before the ops (nav edits taken out)
	Files            []tree.Edit // add-file edits, by path, the latest kept
	Nav              []tree.Edit // nav edits, one per book, the latest kept (decision 7); a save keeps them as they are
	Title, Changelog string
	After            []string
	Settled          map[string]bool // page ids resent whole: their stale edits are settled

	// touched is whether an op has changed Goal since Edits was last made to
	// match it; a drop then makes Edits from Diff(Base, Goal) first.
	touched bool
}

// ready makes Goal a map the ops may replace pages in: Apply(Base, Edits) when
// there is none, else a shallow copy (the ops replace a page, never change one in place).
func (w *treeWork) ready() {
	if w.Goal == nil {
		w.Goal, _ = tree.Apply(w.Base, w.Edits)
	} else {
		w.Goal = maps.Clone(w.Goal)
	}
	if w.Settled == nil {
		w.Settled = map[string]bool{}
	}
}

// opRefusal wraps err, a refusal of the n-th op or edit, with which it was.
func opRefusal(kind string, n int, op string, err error) error {
	if be, ok := err.(*BookRequestError); ok {
		cp := *be
		cp.Msg = fmt.Sprintf("%s %d (%s): %s", kind, n, op, be.Msg)
		return &cp
	}
	return err
}

func unprocessable(format string, args ...any) *BookRequestError {
	return refuseRequest(http.StatusUnprocessableEntity, format, args...)
}

// applyTreeOps applies each op in order to w; a refusal is a *BookRequestError
// 422 "op N (<op>): <why>" (books-lifecycle.md, "Editing a request"). Every
// page an op changes passes tree.Validate, and its ids are settled
// (decision 9): an id naming no block is a 422.
func applyTreeOps(s TreeSnap, w *treeWork, ops []TreeOp, ids tree.IDs) error {
	w.ready()
	for i, op := range ops {
		if err := applyTreeOp(s, w, op, ids); err != nil {
			return opRefusal("op", i+1, op.Op, err)
		}
	}
	return nil
}

func applyTreeOp(s TreeSnap, w *treeWork, op TreeOp, ids tree.IDs) error {
	if op.In != "" {
		return unprocessable("in isn't used on the block model: edit the goal pages, which hold %s's changes", op.In)
	}
	switch op.Op {
	case "page":
		return treePageOp(s, w, op, ids)
	case "change", "insert", "delete":
		return treeFindOp(s, w, op, ids)
	case "drop":
		return treeDropOp(w, op)
	case "front":
		return treeFrontOp(s, w, op)
	case "add-page":
		return treeAddPageOp(s, w, op, ids)
	case "remove-page":
		p, err := opPage(s, w, op)
		if err != nil {
			return err
		}
		delete(w.Goal, p.ID)
		w.touched = true
		return nil
	case "move-page":
		return errMovePage
	case "add-file":
		e := tree.Edit{Op: tree.OpAddFile, Path: op.Path, Data: op.Data}
		if err := checkAddFile(s, e); err != nil {
			return err
		}
		w.Files = putFile(w.Files, e)
		return nil
	case "fields":
		if op.Title == nil && op.Changelog == nil && op.After == nil {
			return unprocessable("it needs title, changelog or after")
		}
		if op.Title != nil {
			w.Title = *op.Title
		}
		if op.Changelog != nil {
			w.Changelog = *op.Changelog
		}
		if op.After != nil {
			w.After = slices.Clone(*op.After)
		}
		return nil
	}
	return unprocessable("unknown op %q", op.Op)
}

// errMovePage refuses move-page: a page has no path, and its place is its book's nav.
var errMovePage = unprocessable("move-page is gone: a page's place is its book's nav, so a move is a nav edit")

// opPage is the page op.Page names in the goal.
func opPage(s TreeSnap, w *treeWork, op TreeOp) (*tree.Page, error) {
	if op.Page == "" {
		return nil, unprocessable("it needs page")
	}
	p, ok := s.FindPage(w.Goal, op.Page)
	if !ok {
		return nil, unprocessable("no page %s", op.Page)
	}
	return p, nil
}

// bookOf splits "<folder>/<path>" into its book and the path under it.
func bookOf(s TreeSnap, p string) (books.TreeBook, string, error) {
	folder, rel, _ := strings.Cut(p, "/")
	i := slices.IndexFunc(s.Books, func(b books.TreeBook) bool { return b.Folder == folder })
	if i < 0 || rel == "" {
		return books.TreeBook{}, "", unprocessable("%s isn't in a book: write <book folder>/<path>", p)
	}
	if path.Clean(rel) != rel || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "../") {
		return books.TreeBook{}, "", unprocessable("%s isn't a plain path", p)
	}
	return s.Books[i], rel, nil
}

// checkAddFile refuses an add-file edit that has no book, is a page, or isn't base64 under the size limit.
func checkAddFile(s TreeSnap, e tree.Edit) error {
	if _, _, err := bookOf(s, e.Path); err != nil {
		return err
	}
	if strings.HasSuffix(e.Path, ".md") {
		return unprocessable("a page goes in with add-page")
	}
	if base64.StdEncoding.DecodedLen(len(e.Data)) > tree.MaxFileSize+2 {
		return unprocessable("the file is over 10 MiB")
	}
	data, err := base64.StdEncoding.DecodeString(e.Data)
	if err != nil {
		return unprocessable("data isn't base64")
	}
	if len(data) > tree.MaxFileSize {
		return unprocessable("the file is over 10 MiB")
	}
	return nil
}

// putFile is files with e in place of the add-file on e's path, or after them.
func putFile(files []tree.Edit, e tree.Edit) []tree.Edit {
	for i := range files {
		if files[i].Path == e.Path {
			files[i] = e
			return files
		}
	}
	return append(files, e)
}

// markdownOf is p as an agent reads it: with id tags, and links by page id.
func markdownOf(p *tree.Page) string {
	return tree.ToMarkdown(p, tree.MarkdownOptions{IDs: true})
}

// recordedIDs is tree.IDs that remembers what it gave out, so a fresh id and
// a tag an agent wrote can be told apart.
type recordedIDs struct {
	tree.IDs
	issued map[string]bool
}

func newRecordedIDs(ids tree.IDs) *recordedIDs {
	return &recordedIDs{IDs: ids, issued: map[string]bool{}}
}

func (r *recordedIDs) Next() string {
	id := r.IDs.Next()
	r.issued[id] = true
	return id
}

// Issued reports whether Next gave out id.
func (r *recordedIDs) Issued(id string) bool { return r.issued[id] }

// putPage puts pg in w.Goal, in place of the page of its id: its links resolve,
// its ids settle (an id naming no block is a 422), and it passes the schema.
func putPage(w *treeWork, pg *tree.Page, rec *recordedIDs) error {
	goal := maps.Clone(w.Goal)
	goal[pg.ID] = pg
	tree.ResolveLinks(pg, tree.IDLinks(goal))
	known := idSet(w.Base)
	maps.Copy(known, idSet(w.Goal))
	if err := settleIDsKnown(w.Goal, known, goal, map[string]bool{pg.ID: true}, true, rec); err != nil {
		return err
	}
	if probs := tree.Validate(pg.Doc); len(probs) > 0 {
		return unprocessable("%s isn't valid: %s", PageName(pg), problemList(probs))
	}
	w.Goal = goal
	w.touched = true
	return nil
}

func problemList(probs []tree.Problem) string {
	msgs := make([]string, len(probs))
	for i, p := range probs {
		msgs[i] = p.Message
	}
	return strings.Join(msgs, "; ")
}

// treePageOp is the page op: the whole page's Markdown, with the ids its tags name.
func treePageOp(s TreeSnap, w *treeWork, op TreeOp, ids tree.IDs) error {
	p, err := opPage(s, w, op)
	if err != nil {
		return err
	}
	if op.Text == nil {
		return unprocessable("it needs text, the whole page")
	}
	rec := newRecordedIDs(ids)
	pg, _ := tree.FromMarkdown(p.Book, p.Path, *op.Text, rec, nil)
	pg.ID, pg.Label = p.ID, p.Label
	if err := putPage(w, pg, rec); err != nil {
		return err
	}
	w.Settled[p.ID] = true
	return nil
}

// treeAddPageOp is add-page: the page's book and its Markdown, its title the
// first heading. The page goes last in its book's nav when the request lands,
// unless a nav edit places it (books-lifecycle.md, "Landing").
func treeAddPageOp(s TreeSnap, w *treeWork, op TreeOp, ids tree.IDs) error {
	b, err := addPageBook(s, op.Book, op.Path)
	if err != nil {
		return err
	}
	text := ""
	if op.Text != nil {
		text = *op.Text
	}
	rec := newRecordedIDs(ids)
	pg, _ := tree.FromMarkdown(b.Folder, "", text, rec, nil)
	if pg.ID == "" { // the id counter failed: newPageID says why
		if _, err := newPageID(ids); err != nil {
			return err
		}
		return errors.New("no page id could be allocated")
	}
	pg.Path = storedPath(pg.ID)
	pg.Label = books.PageLabel(b.Label, pg.Path, text)
	return putPage(w, pg, rec)
}

// addPageBook is the book an add-page names by its folder; an add-page
// naming a path is refused, as a page has none.
func addPageBook(s TreeSnap, folder, path string) (books.TreeBook, error) {
	if path != "" {
		return books.TreeBook{}, unprocessable("add-page takes book, not path: a page has no path, and its place is its book's nav")
	}
	if folder == "" {
		return books.TreeBook{}, unprocessable("it needs book, the folder of the page's book")
	}
	i := slices.IndexFunc(s.Books, func(b books.TreeBook) bool { return b.Folder == folder })
	if i < 0 {
		return books.TreeBook{}, unprocessable("no book %s", folder)
	}
	return s.Books[i], nil
}

// storedPath is the path Jam stores for a page it adds: its id. Nothing reads
// a page by it; it goes when the pages' paths do.
func storedPath(id string) string { return id + ".md" }

// treeFrontOp is front: set the field to text (raw YAML), or delete it when text is null.
func treeFrontOp(s TreeSnap, w *treeWork, op TreeOp) error {
	p, err := opPage(s, w, op)
	if err != nil {
		return err
	}
	if op.Field == "" {
		return unprocessable("it needs field")
	}
	np := *p
	np.Front = slices.Clone(p.Front)
	i := slices.IndexFunc(np.Front, func(f tree.Field) bool { return f.Key == op.Field })
	switch {
	case op.Text == nil && i >= 0:
		np.Front = slices.Delete(np.Front, i, i+1)
	case op.Text == nil:
	default:
		f := tree.Field{Key: op.Field, Value: *op.Text}
		if err := tree.ValidFront(f); err != nil {
			return unprocessable("%v", err)
		}
		if i >= 0 {
			np.Front[i] = f
		} else {
			np.Front = append(np.Front, f)
		}
	}
	w.Goal[p.ID] = &np
	w.touched = true
	return nil
}

// treeDropOp is drop: take the request's edits on a node, or its nav edit on a
// book, out (books-lifecycle.md, "Editing a request"). A drop that finds
// nothing changes nothing.
func treeDropOp(w *treeWork, op TreeOp) error {
	if op.Node == "" && op.Book == "" {
		return unprocessable("drop takes node or book on the block model")
	}
	if op.Book != "" {
		w.Nav = slices.DeleteFunc(slices.Clone(w.Nav), func(e tree.Edit) bool { return e.Book == op.Book })
	}
	if op.Node == "" {
		return nil
	}
	if w.touched {
		w.Edits = tree.Diff(w.Base, w.Goal)
	}
	w.Edits = dropEdits(w.Edits, op.Node)
	w.Goal, _ = tree.Apply(w.Base, w.Edits)
	w.touched = false
	return nil
}

// dropEdits is edits without those about node: edits on it, on a page it names,
// and, for an insert or an added page it takes out, edits on what that added.
func dropEdits(edits []tree.Edit, node string) []tree.Edit {
	set := map[string]bool{node: true}
	about := func(e tree.Edit) bool {
		return (e.Node != "" && set[e.Node]) || (e.Page != "" && set[e.Page]) || (e.Parent != "" && set[e.Parent]) ||
			(e.Op == tree.OpInsert && e.Content != nil && set[e.Content.ID()])
	}
	for grew := true; grew; {
		grew = false
		for _, e := range edits {
			if !about(e) || e.Content == nil {
				continue
			}
			for _, id := range contentIDs(e.Content) {
				if !set[id] {
					set[id] = true
					grew = true
				}
			}
		}
	}
	var out []tree.Edit
	for _, e := range edits {
		if !about(e) {
			out = append(out, e)
		}
	}
	return out
}

func contentIDs(n *tree.Node) []string {
	var out []string
	var walk func(*tree.Node)
	walk = func(n *tree.Node) {
		if n == nil {
			return
		}
		if id := n.ID(); id != "" {
			out = append(out, id)
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(n)
	return out
}

// idSet is every node id in pages.
func idSet(pages tree.Pages) map[string]bool {
	out := map[string]bool{}
	for _, p := range pages {
		for _, id := range contentIDs(p.Doc) {
			out[id] = true
		}
	}
	return out
}

// settleIDs makes the ids in goal unique and present (decision 9): a block
// copied from elsewhere (a paragraph split in two, a block pasted from a page
// that wasn't sent) gets a fresh id and the occurrence where the id already
// was, in before, keeps it; an id with one occurrence is a move and stays.
// With strict, an id in a sent page that names no block of before, and that
// ids didn't just give out, is a 422 (agent Markdown: leave the tag off a new
// block). goal's blocks are changed in place.
func settleIDs(before, goal tree.Pages, sent map[string]bool, strict bool, ids tree.IDs) error {
	return settleIDsKnown(before, idSet(before), goal, sent, strict, ids)
}

// settleIDsKnown is settleIDs with known the ids that name a block: before's,
// and, for the ops, the request's base's.
func settleIDsKnown(before tree.Pages, known map[string]bool, goal tree.Pages, sent map[string]bool, strict bool, ids tree.IDs) error {
	if strict {
		issued, _ := ids.(interface{ Issued(string) bool })
		pageIDs := make([]string, 0, len(sent))
		for id := range sent {
			pageIDs = append(pageIDs, id)
		}
		sort.Strings(pageIDs)
		for _, pid := range pageIDs {
			if goal[pid] == nil {
				continue
			}
			for _, id := range contentIDs(goal[pid].Doc) {
				if !known[id] && (issued == nil || !issued.Issued(id)) {
					return unprocessable("unknown block id %s: leave the tag off a new block", id)
				}
			}
		}
	}
	tree.AssignIDs(goal, before, ids)
	return nil
}

// ---- find conveniences ----

// countOverlapping is how many times sub occurs in s, counting matches that
// overlap (aa occurs twice in aaa), unlike strings.Count. sub is not empty.
func countOverlapping(s, sub string) int {
	n := 0
	for i := strings.Index(s, sub); i >= 0; {
		n++
		j := strings.Index(s[i+1:], sub)
		if j < 0 {
			break
		}
		i += 1 + j
	}
	return n
}

// treeFindOp is change, insert and delete: find text in the page's Markdown
// (id tags left out), edit the Markdown with the tags kept, and parse it back.
func treeFindOp(s TreeSnap, w *treeWork, op TreeOp, ids tree.IDs) error {
	p, err := opPage(s, w, op)
	if err != nil {
		return err
	}
	where := PageName(p)
	if op.Find == "" {
		return unprocessable("it needs find")
	}
	md := markdownOf(p)
	plain, at := withoutTags(md)
	if k := countOverlapping(plain, op.Find); k != 1 {
		return unprocessable("find occurs %d times in %s", k, where)
	}
	i := strings.Index(plain, op.Find)
	lo, hi := at[i], at[i+len(op.Find)-1]+1
	front := frontEnd(md, p)
	if lo < front {
		return unprocessable("find touches the front matter of %s: front sets fields", where)
	}
	var next string
	switch op.Op {
	case "change":
		if op.Text == nil {
			return unprocessable("it needs text")
		}
		next = md[:lo] + *op.Text + tagsInside(md, lo, hi) + md[hi:]
	case "insert":
		if op.Text == nil {
			return unprocessable("it needs text")
		}
		next = insertAt(md, front, lo, hi, op.Before, *op.Text)
	case "delete":
		next = dropEmptied(md[:lo]+tagsInside(md, lo, hi)+md[hi:], lo, front)
	}
	rec := newRecordedIDs(ids)
	pg, probs := tree.FromMarkdown(p.Book, p.Path, next, rec, nil)
	pg.ID, pg.Label = p.ID, p.Label
	for _, pr := range probs {
		if pr.Code == "duplicate-id" {
			return unprocessable("%s: %s", where, pr.Message)
		}
	}
	if tag := newTagText(p, pg); tag != "" {
		return unprocessable("%s would hold the text %s: an id tag goes at the end of its block's text, so don't cut it off", where, tag)
	}
	return putPage(w, pg, rec)
}

// insertAt is md with text put before or after the span [lo, hi). Text ending
// in a newline is blocks: it goes before the block (after the blank line
// above) or after it (before the blank line below) that holds the span.
func insertAt(md string, front, lo, hi int, before bool, text string) string {
	if !strings.HasSuffix(text, "\n") {
		if before {
			return md[:lo] + text + md[lo:]
		}
		return md[:hi] + text + md[hi:]
	}
	blocks := strings.TrimRight(text, "\n")
	if before {
		start := front
		if j := strings.LastIndex(md[front:lo], "\n\n"); j >= 0 {
			start = front + j + 2
		}
		return md[:start] + blocks + "\n\n" + md[start:]
	}
	end := len(strings.TrimRight(md, "\n"))
	if j := strings.Index(md[hi:], "\n\n"); j >= 0 {
		end = hi + j
	}
	return md[:end] + "\n\n" + blocks + md[end:]
}

// dropEmptied removes, from md, the line holding offset at when a delete left
// it with nothing but id tags and block markers: the block was deleted, and
// goes with its tag. The blank line it leaves is squeezed.
func dropEmptied(md string, at, front int) string {
	ls := strings.LastIndex(md[:min(at, len(md))], "\n") + 1
	if ls < front {
		return md
	}
	le := len(md)
	if j := strings.Index(md[ls:], "\n"); j >= 0 {
		le = ls + j
	}
	line := md[ls:le]
	plain, _ := withoutTags(line)
	if plain == line || strings.Trim(plain, " \t>#*+-:|0123456789.)") != "" {
		return md
	}
	head, tail := md[:ls], md[min(le+1, len(md)):]
	if strings.HasSuffix(head, "\n\n") {
		tail = strings.TrimLeft(tail, "\n")
	}
	return head + tail
}

// frontEnd is the offset in md where p's body starts: after the front matter.
func frontEnd(md string, p *tree.Page) int {
	if len(p.Front) == 0 {
		return 0
	}
	off := 0
	for i, l := range strings.SplitAfter(md, "\n") {
		off += len(l)
		if i > 0 && strings.TrimRight(l, "\n") == "---" {
			return off
		}
	}
	return 0
}

// tagShapedText is the id tags written as text (not read as tags) in a page.
var tagShapedText = regexp.MustCompile(`\{#` + tree.IDPattern + `\}`)

// newTagText is a tag-shaped text that pg holds more often than old does, or "".
func newTagText(old, pg *tree.Page) string {
	count := func(p *tree.Page) map[string]int {
		m := map[string]int{}
		var walk func(*tree.Node)
		walk = func(n *tree.Node) {
			if n == nil {
				return
			}
			for _, t := range tagShapedText.FindAllString(n.Text, -1) {
				m[t]++
			}
			for _, c := range n.Content {
				walk(c)
			}
		}
		walk(p.Doc)
		return m
	}
	was, now := count(old), count(pg)
	keys := make([]string, 0, len(now))
	for k := range now {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if now[k] > was[k] {
			return k
		}
	}
	return ""
}

// ---- id tags in Markdown ----

// tagLoc is one id tag in a page's Markdown with what goes when it does: md[lo:hi]
// is the tag with the space beside it, or its whole comment.
type tagLoc struct{ lo, hi int }

var (
	tagRE       = regexp.MustCompile(`\{#` + tree.IDPattern + `\}`)
	directiveRE = regexp.MustCompile(`:{3,}[a-z_]+$`)
	// leadRE is what can stand before a tag that opens a block: container
	// markers (quote, list marker and box, description, footnote label, table row).
	leadRE   = regexp.MustCompile(`^(?:[ \t]|>|[-+*]|\d{1,9}[.)]|\[[ xX]\]|:|\[\^[^\]\s]+\]:|\|)*$`)
	fenceRE  = regexp.MustCompile("^(`{3,}|~{3,})")
	prefixRE = regexp.MustCompile(`^(?:[ \t]|>|[-+*]|\d{1,9}[.)]|\[[ xX]\]|:|\[\^[^\]\s]+\]:)*`)
)

// findTags finds the id tags in md, in the forms ToMarkdown writes them (tomd.go): a
// trailing tag at the end of a heading, paragraph, term, cell, image or code
// fence line (or before a cell's closing bar); a leading tag after a container
// marker or a row's first bar; a container directive's {#n9}; and a
// "<!-- {#n9} -->" line. A tag written as text is not one: an escaped \{#n5},
// a tag inside a code span (something follows it on its line), and anything in a code block.
func findTags(md string) []tagLoc {
	var out []tagLoc
	fence := "" // the open code fence's run
	off := 0
	for _, line := range strings.SplitAfter(md, "\n") {
		ls, l := off, strings.TrimSuffix(line, "\n")
		off += len(line)
		body := l[len(prefixRE.FindString(l)):]
		if fence != "" {
			if strings.HasPrefix(body, fence[:1]) && strings.Trim(strings.TrimSpace(body), fence[:1]) == "" && len(strings.TrimSpace(body)) >= len(fence) {
				fence = ""
			}
			continue
		}
		if m := fenceRE.FindString(body); m != "" && (m[0] != '`' || !strings.Contains(body[len(m):], "`")) {
			fence = m
		}
		for _, m := range tagRE.FindAllStringIndex(l, -1) {
			s, e := m[0], m[1]
			if s > 0 && l[s-1] == '\\' {
				continue
			}
			before, after := l[:s], l[e:]
			switch {
			case strings.HasSuffix(before, "<!-- ") && strings.HasPrefix(after, " -->"):
				lo, hi := ls+s-5, ls+e+4
				if lo == ls && after == " -->" {
					hi = ls + len(line) // the whole line, newline too
				}
				out = append(out, tagLoc{lo, hi})
			case directiveRE.MatchString(before) && after == "":
				out = append(out, tagLoc{ls + s, ls + e})
			case leadRE.MatchString(before) && (after == "" || after[0] == ' ' || after[0] == '\t'):
				hi := ls + e
				if after != "" {
					hi++
				}
				out = append(out, tagLoc{ls + s, hi})
			case (strings.HasSuffix(before, " ") || strings.HasSuffix(before, "\t")) && (after == "" || strings.HasPrefix(after, " |")):
				out = append(out, tagLoc{ls + s - 1, ls + e})
			}
		}
	}
	return out
}

// withoutTags is md without its id tags and tag-comment lines; at[i] is plain[i]'s offset in md.
func withoutTags(md string) (plain string, at []int) {
	tags := findTags(md)
	var b strings.Builder
	at = make([]int, 0, len(md))
	t := 0
	for i := 0; i < len(md); i++ {
		for t < len(tags) && i >= tags[t].hi {
			t++
		}
		if t < len(tags) && i >= tags[t].lo {
			continue
		}
		b.WriteByte(md[i])
		at = append(at, i)
	}
	return b.String(), at
}

// tagsInside is the id tags that lie wholly within md[lo:hi], as written, joined.
func tagsInside(md string, lo, hi int) string {
	var b strings.Builder
	for _, t := range findTags(md) {
		if t.lo >= lo && t.hi <= hi {
			b.WriteString(md[t.lo:t.hi])
		}
	}
	return b.String()
}

// ---- direct edits ----

// applyDirectEdits applies edits an agent or the app wrote by node id to w. A
// nav edit goes to w.Nav and an add-file edit to w.Files (by book and by
// path, the latest kept); the rest get the Base they lack (tree.FillBase),
// are applied to w.Goal, and keep the schema. A stale edit is a 409 naming
// its node; a malformed one a 422 (books-lifecycle.md, "Editing a request").
func applyDirectEdits(s TreeSnap, w *treeWork, edits []tree.Edit, ids tree.IDs) error {
	w.ready()
	for i, e := range edits {
		if err := applyDirectEdit(s, w, e, ids); err != nil {
			return opRefusal("edit", i+1, e.Op, err)
		}
	}
	return nil
}

func applyDirectEdit(s TreeSnap, w *treeWork, e tree.Edit, ids tree.IDs) error {
	switch e.Op {
	case tree.OpNav:
		return directNav(s, w, e, ids)
	case tree.OpAddFile:
		if err := checkAddFile(s, e); err != nil {
			return err
		}
		w.Files = putFile(w.Files, tree.Edit{Op: tree.OpAddFile, Path: e.Path, Data: e.Data})
		return nil
	case tree.OpAddPage:
		b, err := addPageBook(s, e.Book, e.Path)
		if err != nil {
			return err
		}
		if e.Page == "" {
			if e.Page, err = newPageID(ids); err != nil {
				return err
			}
		}
		e.Path = storedPath(e.Page)
		e.Label = books.PageLabel(b.Label, e.Path, "")
		fillContentIDs(e.Content, ids)
	case "move-page":
		return errMovePage
	case tree.OpInsert:
		fillContentIDs(e.Content, ids)
	}
	e = tree.FillBase(w.Goal, e)
	goal, probs := tree.Apply(w.Goal, []tree.Edit{e})
	if len(probs) > 0 {
		status := http.StatusConflict
		if probs[0].Code == "bad-edit" {
			status = http.StatusUnprocessableEntity
		}
		return refuseRequest(status, "%s", probs[0].Message)
	}
	// The pages the edit changed keep the schema.
	changed := []string{e.Page}
	if e.Op == tree.OpMove {
		for id, p := range goal {
			if old := w.Goal[id]; old == nil || tree.PageHash(old) != tree.PageHash(p) {
				changed = append(changed, id)
			}
		}
	}
	for _, id := range changed {
		if p := goal[id]; p != nil && p.Doc != nil {
			if vp := tree.Validate(p.Doc); len(vp) > 0 {
				return unprocessable("%s isn't valid: %s", PageName(p), problemList(vp))
			}
		}
	}
	w.Goal = goal
	w.touched = true
	return nil
}

// fillContentIDs gives every block of n that has no id one from ids.
func fillContentIDs(n *tree.Node, ids tree.IDs) {
	if n == nil {
		return
	}
	switch n.Type {
	case tree.TypeText, tree.TypeHardBreak, tree.TypeFootnoteRef, tree.TypeInlineHTML, tree.TypeTitleLink:
		return
	case tree.TypeDoc:
	default:
		if n.ID() == "" {
			if n.Attrs == nil {
				n.Attrs = map[string]any{}
			}
			n.Attrs["id"] = ids.Next()
		}
	}
	for _, c := range n.Content {
		fillContentIDs(c, ids)
	}
}

// directNav sets a book's nav edit: its Base is the hash of the nav it is
// written against (the stored nav, with the nav edits of the requests this is
// after), and it names only pages of the book in the goal. An entry with no
// id takes the id its page (or URL and title) has in that nav, as
// BookSettings.Put does, or else a fresh one; a nav giving two entries one id
// is refused.
func directNav(s TreeSnap, w *treeWork, e tree.Edit, ids tree.IDs) error {
	if !slices.ContainsFunc(s.Books, func(b books.TreeBook) bool { return b.Folder == e.Book }) {
		return unprocessable("no book %q", e.Book)
	}
	// A stale nav is a conflict before any of its ids is unknown.
	base := s.navAfter(w.After, e.Book)
	want := books.NavHash(base)
	switch {
	case e.Base == "":
		e.Base = want
	case e.Base != want:
		return refuseRequest(http.StatusConflict, "the nav of %s has changed", e.Book)
	}
	if err := tree.CheckNavIDsKnown(e.Nav, s.navIDsKnown(w, e.Book)); err != nil {
		return unprocessable("%v", err)
	}
	for _, id := range navPages(e.Nav) {
		if p := w.Goal[id]; p == nil || p.Book != e.Book {
			return unprocessable("the nav names %s, which isn't a page of %s", id, e.Book)
		}
	}
	nav, ok := tree.WithNavIDs(tree.CarryNavIDs(base, e.Nav), ids)
	if !ok {
		if er, has := ids.(interface{ Err() error }); has && er.Err() != nil {
			return er.Err()
		}
		return errors.New("no nav entry id could be allocated")
	}
	e = tree.Edit{Op: tree.OpNav, Book: e.Book, Nav: nav, Base: e.Base}
	for i := range w.Nav {
		if w.Nav[i].Book == e.Book {
			w.Nav[i] = e
			return nil
		}
	}
	w.Nav = append(w.Nav, e)
	return nil
}

// navIDsKnown is the entry ids Jam gave book's nav that a nav edit of w may
// keep: the stored nav's, those of the nav edits on it in w's after-chain,
// and those of w's own nav edit on it.
func (s TreeSnap) navIDsKnown(w *treeWork, book string) map[string]bool {
	known := map[string]bool{}
	for _, b := range s.Books {
		if b.Folder == book {
			tree.AddNavIDs(known, b.Nav)
		}
	}
	for _, rid := range s.Order(w.After) {
		_, navEdits := splitNav(s.Requests[rid].Edits)
		for _, e := range navEdits {
			if e.Book == book {
				tree.AddNavIDs(known, e.Nav)
			}
		}
	}
	for _, e := range w.Nav {
		if e.Book == book {
			tree.AddNavIDs(known, e.Nav)
		}
	}
	return known
}

// newPageID is a fresh page id, "p" + Next()[1:], or the allocation's error
// when ids couldn't give one.
func newPageID(ids tree.IDs) (string, error) {
	id := ids.Next()
	if len(id) < 2 {
		if e, ok := ids.(interface{ Err() error }); ok && e.Err() != nil {
			return "", e.Err()
		}
		return "", errors.New("no page id could be allocated")
	}
	return "p" + id[1:], nil
}
