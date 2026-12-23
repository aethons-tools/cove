package anchors

// ops.go: ApplyOps, which edits a request as request_edit's ops say
// (books-lifecycle.md, "Editing a request"): Jam places the anchors and
// works out their hashes, never the writer. It works on Books in memory and
// returns what changes, for the caller to store.

import (
	"encoding/base64"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
)

// MaxFileSize is the largest file add-file takes.
const MaxFileSize = 10 << 20

// Op is one of request_edit's ops: Op names it, and the other fields are
// its arguments, as books-lifecycle.md's ops table has them.
type Op struct {
	Op   string `json:"op"`
	Page string `json:"page,omitempty"`
	// Path is add-page's, remove-page's and add-file's page or file.
	Path string `json:"path,omitempty"`
	// Field is the front-matter field front sets or deletes.
	Field string `json:"field,omitempty"`
	// Find is the text change, insert and delete edit; Before puts an
	// insert before it rather than after.
	Find   string `json:"find,omitempty"`
	Before bool   `json:"before,omitempty"`
	// In has change, insert and delete edit a request's slot text, rather
	// than the page.
	In   *SlotRef `json:"in,omitempty"`
	Text *string  `json:"text,omitempty"`
	Slot string   `json:"slot,omitempty"`
	// Data is add-file's bytes, in base64.
	Data      string    `json:"data,omitempty"`
	Title     *string   `json:"title,omitempty"`
	Changelog *string   `json:"changelog,omitempty"`
	After     *[]string `json:"after,omitempty"`
}

// SlotRef names a request's slot.
type SlotRef struct {
	Request string `json:"request"`
	Slot    string `json:"slot"`
}

// Edited is what ApplyOps changes: the pages whose text changes (an anchor
// placed or dropped), by path; the request edited; and the other requests
// whose slot text changes (an anchor of this one placed or dropped in it),
// by id.
type Edited struct {
	Pages    map[string]string
	Request  *Request
	Requests map[string]*Request
}

// working is the books as the ops so far have left them.
type working struct {
	b        Books
	id       string
	pages    map[string]string
	requests map[string]*Request
}

func (w *working) request() *Request { return w.requests[w.id] }

// mutable returns request id for editing, copied the first time.
func (w *working) mutable(id string) *Request {
	r := w.requests[id]
	if r == w.b.Requests[id] {
		c := *r
		c.After = slices.Clone(r.After)
		c.Removes = slices.Clone(r.Removes)
		c.Slots = slices.Clone(r.Slots)
		c.Front = slices.Clone(r.Front)
		c.Files = make(map[string]string, len(r.Files))
		for p, f := range r.Files {
			c.Files[p] = f
		}
		w.requests[id] = &c
		r = &c
	}
	return r
}

// books returns the books as they are now.
func (w *working) books() Books {
	return Books{Pages: w.pages, Files: w.b.Files, Requests: w.requests, Broken: w.b.Broken}
}

// slotText returns the text of request req's slot, and whether it has one.
func (w *working) slotText(req, slot string) (string, bool) {
	r := w.requests[req]
	if r == nil {
		return "", false
	}
	s, ok := r.Slot(slot)
	if !ok || s.Text == nil {
		return "", false
	}
	return *s.Text, true
}

// setSlot sets request req's slot's fields, adding the slot when it has
// none.
func (w *working) setSlot(req, slot string, anchored, text *string) {
	r := w.mutable(req)
	for i, s := range r.Slots {
		if s.ID == slot {
			r.Slots[i].Anchored, r.Slots[i].Text = anchored, text
			return
		}
	}
	r.Slots = append(r.Slots, Slot{ID: slot, Anchored: anchored, Text: text})
}

// dropSlot removes request req's slot.
func (w *working) dropSlot(req, slot string) {
	r := w.mutable(req)
	r.Slots = slices.DeleteFunc(r.Slots, func(s Slot) bool { return s.ID == slot })
}

// textOf returns the text at where: a page, or a request's slot text.
func (w *working) textOf(where Place) string {
	if where.Req == "" {
		return w.pages[where.Page]
	}
	text, _ := w.slotText(where.Req, where.Slot)
	return text
}

// setText sets the text at where.
func (w *working) setText(where Place, text string) {
	if where.Req == "" {
		w.pages[where.Page] = text
		return
	}
	r := w.mutable(where.Req)
	for i, s := range r.Slots {
		if s.ID == where.Slot {
			t := text
			r.Slots[i].Text = &t
		}
	}
}

// nextSlot returns the id of a new slot in the request: NextSlot's, or one
// more than the highest number id of its anchors already in the books, so
// that a stray anchor's id isn't given out again.
func (w *working) nextSlot() string {
	most, _ := strconv.Atoi(NextSlot(w.request()))
	scan := func(text string) {
		if !strings.Contains(text, w.id) {
			return
		}
		anchors, _ := FindAnchors(text)
		for _, a := range anchors {
			if n, err := strconv.Atoi(a.ID); err == nil && a.Req == w.id && isDigits(a.ID) {
				most = max(most, n+1)
			}
		}
	}
	for _, text := range w.pages {
		scan(text)
	}
	for _, r := range w.requests {
		for _, s := range r.Slots {
			if s.Text != nil {
				scan(*s.Text)
			}
		}
	}
	return strconv.Itoa(most)
}

// anchorOf returns where request req's anchor for slot is, and whether it
// has one.
func (w *working) anchorOf(req, slot string) (Place, Anchor, bool) {
	find := func(where Place, text string) (Anchor, bool) {
		if !strings.Contains(text, req) {
			return Anchor{}, false
		}
		anchors, _ := FindAnchors(text)
		for _, a := range anchors {
			if a.Req == req && a.ID == slot {
				return a, true
			}
		}
		return Anchor{}, false
	}
	for _, p := range sortedKeys(w.pages) {
		if a, ok := find(Place{Page: p}, w.pages[p]); ok {
			return Place{Page: p}, a, true
		}
	}
	for _, id := range sortedKeys(w.requests) {
		for _, s := range w.requests[id].Slots {
			if s.Text == nil {
				continue
			}
			where := Place{Req: id, Slot: s.ID}
			if a, ok := find(where, *s.Text); ok {
				return where, a, true
			}
		}
	}
	return Place{}, Anchor{}, false
}

// ApplyOps applies ops to request id in b, in order: all of them, or none.
// It refuses an op the request, the books or the format don't allow, naming
// the op and the reason, and an edit that would add a format error.
//
// change, insert and delete find their text in the page as it is stored,
// anchors and all, or with in, in that request's slot text; it must occur
// there once. An insert whose text ends with a line break is blocks, which
// go after the top-level block that holds the end of find (before the one
// that holds its start, with before); any other insert goes in at that
// point, in the line. On one of the request's new pages, they edit its text
// as it is, with no anchor.
func ApplyOps(b Books, id string, ops []Op) (Edited, error) {
	if b.Requests[id] == nil {
		return Edited{}, refusal("request_edit", id, missing(b, id))
	}
	w := &working{b: b, id: id, pages: make(map[string]string, len(b.Pages)), requests: make(map[string]*Request, len(b.Requests))}
	for p, text := range b.Pages {
		w.pages[p] = text
	}
	for r, req := range b.Requests {
		w.requests[r] = req
	}
	for i, op := range ops {
		if why := w.apply(op); why != "" {
			return Edited{}, refusal("request_edit", id, fmt.Sprintf("op %d (%s): %s", i+1, op.Op, why))
		}
	}
	r := w.request()
	if _, err := WriteRequest(r); err != nil {
		return Edited{}, err
	}
	// The format errors the ops made: those in the texts they changed,
	// which are all an edit can make.
	before := Books{Pages: map[string]string{}, Requests: b.Requests, Broken: b.Broken}
	now := Books{Pages: map[string]string{}, Requests: w.requests, Broken: b.Broken}
	for p, text := range w.pages {
		if b.Pages[p] != text {
			before.Pages[p], now.Pages[p] = b.Pages[p], text
		}
	}
	had := errorMessages(before)
	var added []string
	for _, m := range errorMessages(now) {
		if !slices.Contains(had, m) {
			added = append(added, m)
		}
	}
	if len(added) > 0 {
		return Edited{}, refusal("request_edit", id, "it makes format errors: "+strings.Join(added, ", "))
	}
	out := Edited{Pages: map[string]string{}, Request: r, Requests: map[string]*Request{}}
	for p, text := range w.pages {
		if b.Pages[p] != text {
			out.Pages[p] = text
		}
	}
	for q, req := range w.requests {
		if q != id && req != b.Requests[q] {
			out.Requests[q] = req
		}
	}
	return out, nil
}

// errorMessages returns the format errors in b, each with its place.
func errorMessages(b Books) []string {
	var out []string
	for _, p := range analyze(b).problems {
		if p.Level != "error" {
			continue
		}
		where := ""
		if p.Place != nil {
			where = p.Place.Page
			if p.Place.Req != "" {
				where = p.Place.Req + " slot " + p.Place.Slot
			}
		}
		out = append(out, strings.TrimSpace(where+" "+p.Message))
	}
	return out
}

// apply applies one op, or says why it can't.
func (w *working) apply(op Op) string {
	switch op.Op {
	case "change", "insert", "delete":
		return w.edit(op)
	case "slot":
		return w.slot(op)
	case "drop":
		return w.drop(op)
	case "reanchor":
		return w.reanchor(op)
	case "add-page":
		return w.addPage(op)
	case "remove-page":
		return w.removePage(op)
	case "add-file":
		return w.addFile(op)
	case "fields":
		return w.fields(op)
	case "page":
		return w.page(op)
	case "front":
		return w.front(op)
	}
	return fmt.Sprintf("there's no op %q", op.Op)
}

// reasons returns a refusal's reasons as one, or err's message.
func reasons(err error) string {
	if r, ok := err.(*Refusal); ok {
		return strings.Join(r.Reasons, "; ")
	}
	return err.Error()
}

// edit is change, insert and delete.
func (w *working) edit(op Op) string {
	if op.Find == "" {
		return "it needs find"
	}
	if op.Op != "delete" && op.Text == nil {
		return "it needs text"
	}
	if op.Op == "delete" && op.Text != nil {
		return "a delete takes no text"
	}
	r := w.request()
	var where Place
	switch {
	case op.In != nil:
		if op.Page != "" {
			return "it takes a page or in, not both"
		}
		if !slices.Contains(r.After, op.In.Request) {
			return fmt.Sprintf("%s isn't in %s's after: add it with {op: fields, after} first", op.In.Request, w.id)
		}
		if _, ok := w.slotText(op.In.Request, op.In.Slot); !ok {
			return fmt.Sprintf("%s has no slot %s with text", op.In.Request, op.In.Slot)
		}
		where = Place{Req: op.In.Request, Slot: op.In.Slot}
	case op.Page == "":
		return "it needs a page or in"
	default:
		if why := w.pageFor(op.Page); why != "" {
			return why
		}
		if text, ok := r.Files[op.Page]; ok {
			return w.editNew(op, text)
		}
		where = Place{Page: op.Page}
	}
	text := w.textOf(where)
	start, why := findOnce(text, op.Find)
	if why != "" {
		return why
	}
	end := start + len(op.Find)
	slot := w.nextSlot()
	p := Placement{Req: w.id, Slot: slot, Kind: Kind(op.Op), Start: start, End: end}
	block := false
	if op.Op == "insert" {
		p.Start, p.End = end, end
		if op.Before {
			p.Start, p.End = start, start
		}
		if strings.HasSuffix(*op.Text, "\n") {
			p.Start, block = blockPoint(text, start, end, op.Before), true
		}
	}
	placed, err := placeAnchor(text, p, block)
	if err != nil {
		if why := reasons(err); why != "it's in the front matter" {
			return why
		}
		return "it's in the front matter: change a field with {op: front, page, field, text}"
	}
	w.setText(where, placed.Text)
	var anchored *string
	if placed.Anchored != "" {
		anchored = &placed.Anchored
	}
	var slotText *string
	if op.Text != nil {
		t := *op.Text
		slotText = &t
	}
	w.setSlot(w.id, slot, anchored, slotText)
	return ""
}

// pageFor says why op may not edit page, or "".
func (w *working) pageFor(page string) string {
	r := w.request()
	if _, ok := r.Files[page]; ok {
		return ""
	}
	if _, ok := w.pages[page]; !ok {
		return fmt.Sprintf("there's no page %s", page)
	}
	for _, rm := range r.Removes {
		if rm.Page == page {
			return fmt.Sprintf("%s removes %s", w.id, page)
		}
	}
	return ""
}

// findOnce returns where find is in text, or says why not: it must occur
// there once.
func findOnce(text, find string) (int, string) {
	at := strings.Index(text, find)
	if at < 0 {
		return 0, "find isn't in the text"
	}
	n := 0
	for i := at; i >= 0 && i < len(text); {
		n++
		j := strings.Index(text[i+1:], find)
		if j < 0 {
			break
		}
		i += 1 + j
	}
	if n > 1 {
		return 0, fmt.Sprintf("find is in the text %d times: give more of it", n)
	}
	return at, ""
}

// blockPoint returns where blocks go for an insert around start..end in
// text: after the top-level block that holds end, or, with before, before
// the one that holds start.
func blockPoint(text string, start, end int, before bool) int {
	for _, n := range parse(text).children {
		if n.kind == kindYAML {
			continue
		}
		if before && n.start <= start && start <= n.end {
			return lineStart(text, n.start)
		}
		if !before && n.start <= end && end <= n.end {
			return min(len(text), lineEndNL(text, n.end))
		}
	}
	if before {
		return start
	}
	return end
}

// editNew makes op's edit to one of the request's new pages, whose text is
// text, as it is.
func (w *working) editNew(op Op, text string) string {
	start, why := findOnce(text, op.Find)
	if why != "" {
		return why
	}
	end := start + len(op.Find)
	switch op.Op {
	case "change":
		text = text[:start] + *op.Text + text[end:]
	case "insert":
		at := end
		if op.Before {
			at = start
		}
		if strings.HasSuffix(*op.Text, "\n") {
			at = blockPoint(text, start, end, op.Before)
			text = placeLeaf(text, parse(text), at, strings.TrimRight(*op.Text, "\n"))
		} else {
			text = text[:at] + *op.Text + text[at:]
		}
	case "delete":
		var touched []*node
		for _, n := range parse(text).children {
			if n.kind != kindYAML && n.start < end && n.end > start {
				touched = append(touched, n)
			}
		}
		if len(touched) == 0 {
			return "find holds no block, only blank lines"
		}
		text = splice(text, []edit{blockEdit(text, lineStart(text, touched[0].start), touched[len(touched)-1].end, "", true)})
	}
	w.mutable(w.id).Files[op.Page] = text
	return ""
}

func (w *working) slot(op Op) string {
	if op.Text == nil {
		return "it needs text"
	}
	if _, ok := w.request().Slot(op.Slot); !ok {
		return fmt.Sprintf("%s has no slot %s", w.id, op.Slot)
	}
	_, a, ok := w.anchorOf(w.id, op.Slot)
	if ok && a.Kind == Delete {
		return fmt.Sprintf("slot %s is a delete's, which has no text", op.Slot)
	}
	s, _ := w.request().Slot(op.Slot)
	t := *op.Text
	w.setSlot(w.id, op.Slot, s.Anchored, &t)
	return ""
}

func (w *working) drop(op Op) string {
	if _, ok := w.request().Slot(op.Slot); !ok {
		return fmt.Sprintf("%s has no slot %s", w.id, op.Slot)
	}
	if where, _, ok := w.anchorOf(w.id, op.Slot); ok {
		text, err := DropAnchor(w.textOf(where), w.id, op.Slot)
		if err != nil {
			return reasons(err)
		}
		w.setText(where, text)
	}
	w.dropSlot(w.id, op.Slot)
	return ""
}

func (w *working) reanchor(op Op) string {
	s, ok := w.request().Slot(op.Slot)
	if !ok {
		return fmt.Sprintf("%s has no slot %s", w.id, op.Slot)
	}
	where, _, ok := w.anchorOf(w.id, op.Slot)
	if !ok {
		return fmt.Sprintf("slot %s has no anchor", op.Slot)
	}
	hash, err := Reanchor(w.textOf(where), w.id, op.Slot)
	if err != nil {
		return reasons(err)
	}
	w.setSlot(w.id, op.Slot, &hash, s.Text)
	return ""
}

// checkPath says why p isn't a path for a new file under metafore/books/,
// or "".
func checkPath(p string) string {
	if p == "" || path.Clean(p) != p || path.IsAbs(p) || p == "." || strings.HasPrefix(p, "../") || p == ".." || strings.Contains(p, "\\") {
		return fmt.Sprintf("%q isn't a path under %s", p, BooksDir)
	}
	for _, part := range strings.Split(p, "/") {
		if strings.HasPrefix(part, ".") {
			return fmt.Sprintf("%q has a dot file or folder in it", p)
		}
	}
	return ""
}

// newFile says why the request may not add a new file at p, or "".
func (w *working) newFile(p string) string {
	if why := checkPath(p); why != "" {
		return why
	}
	removed := false
	for _, rm := range w.request().Removes {
		removed = removed || rm.Page == p
	}
	_, page := w.pages[p]
	_, file := w.b.Files[p]
	if (page || file) && !removed {
		return fmt.Sprintf("%s is already in the books", p)
	}
	if _, ok := w.request().Files[p]; ok {
		return fmt.Sprintf("%s already adds %s", w.id, p)
	}
	// Apply's rule: no folder of p may be a file the books keep.
	for d := path.Dir(p); d != "."; d = path.Dir(d) {
		_, page := w.pages[d]
		_, file := w.b.Files[d]
		kept := !slices.ContainsFunc(w.request().Removes, func(rm Removal) bool { return rm.Page == d })
		if (page || file) && kept {
			return fmt.Sprintf("%s needs a folder where the books have a file, %s", p, d)
		}
	}
	return ""
}

func (w *working) addPage(op Op) string {
	if op.Text == nil {
		return "it needs text"
	}
	if !strings.HasSuffix(op.Path, ".md") {
		return "a page's path ends in .md"
	}
	if why := w.newFile(op.Path); why != "" {
		return why
	}
	w.mutable(w.id).Files[op.Path] = *op.Text
	return ""
}

func (w *working) removePage(op Op) string {
	r := w.request()
	if _, ok := r.Files[op.Path]; ok {
		delete(w.mutable(w.id).Files, op.Path)
		return ""
	}
	text, ok := w.pages[op.Path]
	if !ok {
		return fmt.Sprintf("there's no page %s", op.Path)
	}
	for _, rm := range r.Removes {
		if rm.Page == op.Path {
			return fmt.Sprintf("%s already removes %s", w.id, op.Path)
		}
	}
	m := w.mutable(w.id)
	m.Removes = append(m.Removes, Removal{Page: op.Path, Hash: PageHash(text)})
	slices.SortFunc(m.Removes, func(x, y Removal) int { return strings.Compare(x.Page, y.Page) })
	return ""
}

func (w *working) addFile(op Op) string {
	if strings.HasSuffix(op.Path, ".md") {
		return "a page goes in with add-page"
	}
	if why := w.newFile(op.Path); why != "" {
		return why
	}
	if base64.StdEncoding.DecodedLen(len(op.Data)) > MaxFileSize+2 {
		return "the file is over 10 MiB"
	}
	data, err := base64.StdEncoding.DecodeString(op.Data)
	if err != nil {
		return "data isn't base64"
	}
	if len(data) > MaxFileSize {
		return "the file is over 10 MiB"
	}
	w.mutable(w.id).Files[op.Path] = string(data)
	return ""
}

func (w *working) fields(op Op) string {
	if op.Title == nil && op.Changelog == nil && op.After == nil {
		return "it needs title, changelog or after"
	}
	r := w.mutable(w.id)
	if op.Title != nil {
		r.Title = *op.Title
	}
	if op.Changelog != nil {
		r.Changelog = *op.Changelog
	}
	if op.After != nil {
		for _, a := range *op.After {
			if a == w.id {
				return "after can't name the request itself"
			}
			if w.requests[a] == nil {
				return fmt.Sprintf("there's no open request %s", a)
			}
		}
		r.After = slices.Clone(*op.After)
	}
	return ""
}

// front is the front op: it sets the page's field to text, or deletes it
// when text is null or left out (books-requests.md, "Front matter").
func (w *working) front(op Op) string {
	if op.Page == "" || op.Field == "" {
		return "it needs a page and a field"
	}
	if why := w.pageFor(op.Page); why != "" {
		return why
	}
	return w.setFront(op.Page, op.Field, op.Text)
}

// setFront writes the request's front entry for page's field, as the front
// op says: its value text, or none to delete it. On one of the request's
// new pages it edits the page's front matter as it is. An entry that comes
// to change nothing goes: its text the value but for one trailing line
// break.
func (w *working) setFront(page, field string, text *string) string {
	if strings.ContainsAny(field, "\r\n") || strings.TrimSpace(field) != field {
		return fmt.Sprintf("%q isn't a field's name", field)
	}
	if text != nil && !frontValueOK(*text) {
		return fmt.Sprintf("the text for %s isn't a YAML value", field)
	}
	if file, ok := w.request().Files[page]; ok {
		if text == nil && frontValueOf(file, field) == nil {
			return fmt.Sprintf("%s hasn't the field %s", page, field)
		}
		w.mutable(w.id).Files[page] = applyFront(file, []FrontEntry{{Field: field, Text: text}})
		return ""
	}
	b := w.books()
	for _, q := range sortedKeys(w.requests) {
		if _, ok := w.requests[q].FrontEntry(page, field); q == w.id || !ok || isAfter(b, w.id, q) || isAfter(b, q, w.id) {
			continue
		}
		return fmt.Sprintf("%s changes %s in %s too, and isn't in %s's after: add %s to after first, with {op: fields, after}", q, field, page, w.id, q)
	}
	base := frontBase(b, w.id, FrontEntry{Page: page, Field: field}, w.pages[page])
	r := w.mutable(w.id)
	at := slices.IndexFunc(r.Front, func(f FrontEntry) bool { return f.Page == page && f.Field == field })
	e := FrontEntry{Page: page, Field: field, Text: text}
	switch {
	case base == nil && text == nil:
		if at < 0 {
			return fmt.Sprintf("%s hasn't the field %s", page, field)
		}
	case base != nil && text != nil && strings.TrimSuffix(*text, "\n") == strings.TrimSuffix(*base, "\n"):
	default:
		if base != nil {
			h := Hash(*base)
			e.Anchored = &h
		}
		if at >= 0 {
			r.Front[at] = e
		} else {
			r.Front = append(r.Front, e)
		}
		return ""
	}
	if at >= 0 {
		r.Front = slices.Delete(r.Front, at, at+1)
	}
	return ""
}
