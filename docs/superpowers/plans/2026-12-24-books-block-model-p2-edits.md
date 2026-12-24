# Books block model, phase 2: edits — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** In `internal/books/tree`, a request becomes a list of edits to page trees: diff two trees by id into edits (word-level inside text), apply and rebase edits, mark a goal tree for rendering, summarise edits as one-line changes, and check a project's open requests, all as pure functions.

**Architecture:** Everything is a pure function over `tree.Pages` (phase 1's `Page`/`Node`). `Apply` is the single place an edit changes a tree; `Diff` emits edits by applying each to a working copy as it goes, so every edit it emits is one `Apply` accepts. `Rebase`, `Goal`, `MarkPages`, `Changes` and `Check` are built on `Apply` plus a word-level diff (`WordDiff`, from the bounded LCS copied from `internal/books/anchors/diff.go`).

**Tech Stack:** Go 1.26, standard library (`crypto/sha256`, `encoding/json`, `encoding/base64`, `unicode`), `gopkg.in/yaml.v3` (already a dependency), plain `testing` table tests.

**Spec:** `docs/superpowers/specs/2026-12-23-books-block-model-design.md` (the design) and `docs/superpowers/plans/2026-12-24-books-block-model.md` (the roadmap: decisions, Global Constraints, Shared Contract). Read both; this plan only adds phase 2's decisions.

## Global Constraints

- Every task's requirements include the roadmap's Global Constraints and Shared Contract. The Shared Contract's names are fixed; this plan adds names (listed under "Additions to the Shared Contract"). The roadmap's contract already names `MarkPages`, `Edit.Book`, `RequestEdits.After` and `Problem.Field`.
- Test-first and hermetic. Plain `testing` table tests, no testify. Helpers take `t` and report with `t.Errorf`/`t.Fatalf`.
- Pure functions: no I/O, no clock, no globals that change. No function mutates its `Pages`/`[]Edit` arguments (each task has a test for this).
- New Go code has plain-English doc comments citing the owner doc by section: `books-edits.md, "<section>"` (the page Task 5 creates).
- Nothing outside `internal/books/tree` changes in this phase. Nothing calls these functions yet, so no project's behaviour changes.
- Run tests with `go test ./internal/books/tree/`. The package must also pass `go vet ./internal/books/tree/`.
- Commits end with `Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>`; PR bodies end with `🤖 Generated with [Claude Code](https://claude.com/claude-code)`.
- Docs are Jam data: the phase has one Jam request on its work item. PR 2a's docs step creates it (`request_create`), PRs 2a, 2b and 2c each add their part with `request_edit`, and only PR 2c proposes it and writes it into the repository with `book_export(dir, request)`. Don't propose or export it earlier: once an exported request's build PR merges, merge following applies it, and an applied request takes no more edits (and `request_create` refuses a second request on the same unit). PRs 2a and 2b commit no `metafore/` files.

## Review Focus

1. **A pasted block carries a copied id.** ProseMirror copies `attrs.id` on paste, so the editor's goal can hold one id twice. Expected: the copy that stays where the base had it keeps the id, the others get fresh ids, and the change list says "added", not "moved". Pinned in Task 4 (`TestAssignIDsDuplicateKeepsTheOneInPlace`).
2. **One word changes in a long paragraph, or one word becomes bold.** Expected: one `text` edit, and its word diff marks only that word, never the whole paragraph. Pinned in Task 2 (`TestWordDiff` rows "one word", "bold one word", "punctuation") and Task 4 (`TestDiffOneWordIsOneTextEdit`).
3. **Two open requests add rows at the same place in the same table.** Expected: no conflict; both land; the order is deterministic (after-order, then request id). Pinned in Task 10 (`TestCheckConflicts` row "inserts after the same sibling") and Task 5 (`TestRebaseInsertAfterAGoneSibling`).
4. **A request removes a page or block that another open request's new text links to.** Expected: a conflict now, not a dead link after one of them lands. Pinned in Task 10 (`TestCheckConflicts` row "removes a link's target").
5. **An agent sends a malformed edit** (unknown op, missing node, `insert` reusing an existing id, block nodes in `now`). Expected: `Apply` and `Check` report `bad-edit` or `stale`, never panic, and never change their input. Pinned in Task 3 (`TestApplyMalformedEdits`) and Task 9 (`TestCheckBadEdits`).

## File structure

All in `internal/books/tree/` (the package phase 1 creates).

| File | Responsibility |
| --- | --- |
| `edit.go` | `Edit`, op constants, `RequestEdits`, `MaxFileSize` |
| `hash.go` | `Hash`, `PageHash`, unexported `hashRuns`, `hashAttrs`, `hashText` |
| `walk.go` | `PlainText`, unexported `clonePages`, `locate`, `isInline`, `textblock`, `blockIDs` |
| `lcs.go` | unexported `lcs` and `maxLCSCells`, copied from `internal/books/anchors/diff.go:420-492` |
| `words.go` | `Segment`, `WordDiff`, unexported `tokens`, `changedSpans`, `overlaps`, `mergeRuns` |
| `apply.go` | `Apply`, unexported `applyOne`, `stale` |
| `diff.go` | `AssignIDs`, `Diff` |
| `rebase.go` | `Rebase` |
| `mark.go` | `Goal`, `Overlay`, `MarkPages`, mark constants, unexported `markRuns`, `afterOrder` |
| `changes.go` | `Changes`, unexported `noun`, `quote`, `under` |
| `check.go` | `Check`, `State`, unexported `validate`, `isAfter` (it reuses `mark.go`'s `afterOrder`) |
| `check_conflicts.go` | unexported `touches`, `conflicts` |
| `check_content.go` | `ValidFront`, unexported `deadLinks`, `noAlt`, `badFront` |
| the file holding `ToMarkdown` (phase 1) | marks rendering for `MarkdownOptions.Marks` |
| `nodes_test.go` | test builders and `seqIDs`, shared by every test file |

Each `x.go` gets an `x_test.go`.

## Additions to the Shared Contract

```go
// edit.go
const (
	OpInsert = "insert"; OpDelete = "delete"; OpMove = "move"; OpText = "text"; OpAttrs = "attrs"
	OpAddPage = "add-page"; OpRemovePage = "remove-page"; OpMovePage = "move-page"; OpFront = "front"; OpAddFile = "add-file"
)
// Edit is the roadmap's Edit less its Nav field: Nav's type, NavEntry, is phase 3's, and phase 3 adds
// both (as phase 1's MarkdownOptions leaves out Marks for this phase). Edit gains one field:
//   Book string `json:"book,omitempty"` // add-page, move-page: the page's book folder
// RequestEdits gains one field:
//   After []string // the request's after, as the request has it
// Problem gains one field:
//   Field string `json:"field,omitempty"` // a front edit's field: set on its stale, bad-front and conflict problems
const MaxFileSize = 10 << 20 // the largest add-file, as anchors.MaxFileSize

func PageHash(p *Page) string
func PlainText(n *Node) string
type Segment struct {
	Op   string  // "=" | "-" | "+"
	Runs []*Node // inline nodes
}
func WordDiff(was, now []*Node) []Segment
func AssignIDs(goal, base Pages, ids IDs)
func Goal(base Pages, requests []RequestEdits, id string) (Pages, []Problem)
func ValidFront(f Field) error

// mark.go: the overlay's attributes and marks
const (
	AttrChange = "change"; AttrReq = "req"
	ChangeNew = "new"; ChangeOld = "old"; ChangeChanged = "changed"; ChangeMoved = "moved"
	MarkIns = "ins"; MarkDel = "del" // inline marks, each with attrs.req
)
// Overlay gains one field:
//   Problems []Problem // the stale edits MarkPages skipped, each with its Request
// MarkPages, not Mark: phase 1's type Mark is in the same package (Contract note 11).
func MarkPages(base Pages, requests []RequestEdits) *Overlay
```

Problem codes this phase produces: `stale`, `not-after`, `after-cycle`, `conflict`, `dead-link` (level `decision`); `bad-edit`, `no-alt`, `bad-front` (level `error`).

### Each edit's `Base`

`Base` is set by `Diff` (and must be set by any writer of edits) as follows. `Apply` refuses an edit whose `Base` doesn't match, as `stale`.

| Op | `Base` | Other preconditions in `Apply` |
| --- | --- | --- |
| `text` | `hashRuns(Was)`; `Apply` also needs the node's current runs to equal `Was` | node exists and is a textblock |
| `attrs` | `hashAttrs(node.Attrs, keys of e.Attrs)`: the old values of just the keys it sets | node exists |
| `delete` | `Hash(node)`: the whole subtree | node exists |
| `front` | `hashText(old value)`, or `""` when the page hasn't the field | page exists |
| `remove-page` | `PageHash(page)` | page exists |
| `insert`, `move` | `""` | `Parent` exists on `Page` (`""` is the page's doc); `After` is `""` or a child of `Parent`; `insert`: no id in `Content` is in use; `move`: `Node` exists on some page and isn't `Parent` or an ancestor of it |
| `add-page` | `""` | no page with that id, and none at `Book`+`Path` |
| `move-page` | `""` | page exists; no other page at `Book`+`Path` |
| `add-file` | `""` | none (`Apply` passes it through; files aren't in `Pages`) |

---

## PR 2a — edits: hash, word diff, apply, diff, rebase

### Task 1: Edit types, hashes, and tree helpers

**Files:**
- Create: `internal/books/tree/edit.go`, `internal/books/tree/hash.go`, `internal/books/tree/walk.go`
- Create: `internal/books/tree/nodes_test.go`, `internal/books/tree/hash_test.go`, `internal/books/tree/walk_test.go`

**Interfaces:**
- Consumes (phase 1): `Node`, `Mark`, `Field`, `Page`, `Pages`, `IDs`, `Problem`, `FromMarkdown`, `LinkResolver`, `HeadingText`, `(*Node).ID`.
- Produces: `Edit` (with `Book`, and without `Nav`: phase 3 adds it with `NavEntry`, so this task declares neither), op constants, `RequestEdits` (with `After`), `MaxFileSize`, `Hash(n *Node) string`, `PageHash(p *Page) string`, `PlainText(n *Node) string`; unexported `hashRuns(runs []*Node) string`, `hashAttrs(attrs map[string]any, keys []string) string`, `hashText(s string) string`, `clonePages(ps Pages) Pages`, `cloneNode(n *Node) *Node`, `locate(p *Page, id string) (node, parent *Node, index int, ok bool)` (parent of a doc child is `p.Doc`), `findNode(ps Pages, id string) (pageID string, ok bool)`, `isInline(n *Node) bool`, `textblock(n *Node) bool`, `blockIDs(n *Node) []string` (preorder, the node's own id first).
- Produces (tests): the builders below, used by every later task.

`Pages` is phase 1's (`tree.go`); don't redeclare it. `Overlay` is declared in Task 6 and `MarkdownOptions.Marks` is added in Task 7; phase 1 declares neither. If phase 1's tests already declare a helper of the same name as one below, use phase 1's and drop this one.

- [ ] **Step 1: Write the builders in `nodes_test.go`**

Signatures (each sets `attrs.id` on block nodes; text nodes have none):

```go
func txt(s string, marks ...Mark) *Node              // {type: text}
func em() Mark; func strong() Mark; func code() Mark; func link(href string) Mark
func doc(blocks ...*Node) *Node
func para(id string, runs ...*Node) *Node
func ps(id, s string) *Node                          // para(id, txt(s))
func heading(id string, level int, s string) *Node   // attrs.level
func bullets(id string, items ...*Node) *Node        // bullet_list
func item(id string, blocks ...*Node) *Node          // list_item
func table(id string, rows ...*Node) *Node
func row(id string, cells ...*Node) *Node            // table_row
func header(id, s string) *Node                      // table_header with content txt(s): the first row's cells
func cell(id, s string) *Node                        // table_cell with content txt(s): cells of the later rows
func codeBlock(id, lang, src string) *Node           // attrs.language, content txt(src)
func image(id, src, alt string) *Node
func diagram(id, alt, src string) *Node              // attrs.alt, content txt(src)
func titleLink(href string) *Node                    // {type: title_link, attrs.href}: inline, no id
func pg(id, path string, d *Node, front ...Field) *Page // Book "arch", Label "arch/"+path without .md, Title = strings.TrimSpace(HeadingText(h)) of the first top-level level-1 heading h, as phase 1's FromMarkdown sets it
func pagesOf(ps ...*Page) Pages
func samePages(t *testing.T, got, want Pages)         // compares json.Marshal per page; reports the first differing page id and both JSONs
type seqIDs struct{ n int }                           // Next() = "n" + strconv.FormatInt(int64(10000+n), 36); n++
```

- [ ] **Step 2: Write the failing tests**

```go
func TestBuildersMatchFromMarkdown(t *testing.T)
// FromMarkdown("arch", "t.md", "# T\n\nHello *you*\n\n- a\n\n| A |\n| - |\n| b |\n\n![Alt](x.png)\n\n```go\nx\n```\n", &seqIDs{}, nil) (nil: links stay as written)
// with every attrs.id removed equals, ids removed:
// doc(heading("",1,"T"), para("", txt("Hello "), txt("you", em())), bullets("", item("", ps("","a"))),
//     table("", row("", header("","A")), row("", cell("","b"))), image("","x.png","Alt"), codeBlock("","go","x"))
// and FromMarkdown of "See [](x.md) now\n" with PagesResolver(pagesOf(pg("p9", "x.md", doc(heading("n90", 1, "X"))))) gives
// para("", txt("See "), titleLink("page:p9"), txt(" now")).

func TestHash(t *testing.T)
// rows: same node twice → equal; Attrs nil vs map{} → equal; attrs.level int 2 vs float64 2 → equal;
// text differs by one rune → differ; a child's id differs → differ. len(Hash(x)) == 16, hex.

func TestPageHash(t *testing.T)
// changes with Doc, with a Front value, with Path; equal for clones.

func TestPlainText(t *testing.T)
// para(txt("a "), txt("b", strong())) → "a b"; table of two rows → cells' text joined by " ";
// image → its alt; hard_break → " "; para(txt("See "), titleLink("page:p2"), txt(" now")) → "See  now" (a title_link gives "").

func TestTextblockCoversFromMarkdown(t *testing.T)
// walk every node of FromMarkdown over every page of testdata/cove-metafore.tar.gz
// (read with archive/tar + compress/gzip; pages are the *.md files under metafore/books/<book>/);
// every node whose children are all inline has textblock(n) == true, no textblock has a block child, and no
// block node has a child that is neither isInline nor carries an attrs.id (so an inline type missing from
// isInline, such as title_link, fails here). The snapshot holds title links, table_header and table_cell nodes.

func TestLocate(t *testing.T)
// finds a doc child (parent = p.Doc, index), a nested table cell (parent = its row), reports ok=false for a missing id.

func TestClonePagesIsDeep(t *testing.T)
// mutating the clone's node text, attrs, marks, front leaves the original's JSON unchanged.
```

- [ ] **Step 3: Run to verify they fail**

Run: `go test ./internal/books/tree/ -run 'Builders|Hash|PlainText|Textblock|Locate|Clone'`
Expected: FAIL (undefined: `Hash`, `PageHash`, …).

- [ ] **Step 4: Implement**

- `Hash`: the first 16 hex digits of SHA-256 over `json.Marshal(n)` (map keys sort, so it is canonical). `PageHash`: the same over `json.Marshal` of `{Book, Path, Front, Doc}`. `hashRuns`: over the marshalled slice. `hashAttrs`: over the marshalled map restricted to `keys` (a missing key marshals as `null`). `hashText`: over the string.
- `isInline`: type is `text`, `hard_break`, `footnote_ref`, `inline_html` or `title_link` (phase 1's inline nodes). `textblock`: the types whose content is inline: `heading`, `paragraph`, `definition_term`, `table_header`, `table_cell`, `code_block`, `diagram`. `TestTextblockCoversFromMarkdown` fails if phase 1 gives any other type inline content.
- `PlainText`: text nodes' text concatenated, `hard_break` gives `" "`, an image its alt, `footnote_ref`, `inline_html` and `title_link` give `""` (`PlainText` has no pages to look a title up in), a block's children joined by `" "`.

- [ ] **Step 5: Run to verify they pass**

Run: `go test ./internal/books/tree/`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/books/tree/
git commit -m "books/tree: edit types, hashes, and tree helpers

Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>"
```

### Task 2: Word-level diff

**Files:**
- Create: `internal/books/tree/lcs.go`, `internal/books/tree/words.go`
- Test: `internal/books/tree/lcs_test.go`, `internal/books/tree/words_test.go`

**Interfaces:**
- Consumes: `Node`, `Mark` (phase 1).
- Produces: `Segment`, `WordDiff(was, now []*Node) []Segment`; unexported `lcs(a, b []string) [][2]int`, `type span struct{ lo, hi int }` (unit offsets into `was`), `changedSpans(was, now []*Node) []span`, `overlaps(a, b span) bool`, `mergeRuns(was, mine, theirs []*Node) ([]*Node, bool)`.

- [ ] **Step 1: Copy the LCS tests**

Copy `TestLCS`, `lcsFull`, `TestLCSIsTheFullTables`, `TestLCSOfLongListsThatShareTheirEndsIsCheap` and `TestLCSOfLongListsThatDifferIsBounded` from `internal/books/anchors/diff_test.go:196-314` into `lcs_test.go` unchanged (the anchors package goes in phase 6).

- [ ] **Step 2: Write the failing word tests**

```go
func TestWordDiff(t *testing.T)
// Table of {name, was, now []*Node, want []Segment}; Runs compared by json.Marshal.
// "same"         : [txt("a b")] → [txt("a b")]                     → [{=,[txt("a b")]}]
// "one word"     : [txt("the red fox")] → [txt("the blue fox")]     → [{=,"the "},{-,"red"},{+,"blue"},{=," fox"}]
// "bold one word": [txt("the red fox")] → [txt("the "),txt("red",strong()),txt(" fox")]
//                                                                   → [{=,"the "},{-,"red"},{+,txt("red",strong())},{=," fox"}]
// "punctuation"  : "Hello, world." → "Hello; world."                → [{=,"Hello"},{-,","},{+,";"},{=," world."}]
// "insert word"  : "a c" → "a b c"                                  → [{=,"a "},{+,"b "},{=,"c"}]
// "hard break"   : [txt("a"),{hard_break},txt("b")] → [txt("a b")]  → the break is one unit: {-,[hard_break]},{+,[txt(" ")]}
// "title link"   : [txt("See "),titleLink("page:p2"),txt(" now")] → [txt("See "),titleLink("page:p2"),txt(" here")]
//                                                                   → the title_link is one unit in "=": [{=,[txt("See "),titleLink("page:p2"),txt(" ")]},{-,"now"},{+,"here"}]
// "cjk"          : "日本語です" → "日本語でした"                     → each Han/Hiragana/Katakana rune is its own token
// "empty"        : nil → [txt("x")]                                 → [{+,[txt("x")]}]

func TestChangedSpans(t *testing.T)
// "the red fox"→"the blue fox" → [{4,7}]; "a c"→"a b c" → [{2,2}] (an insertion is an empty span); same → nil.
// Offsets are units: runes of text, 1 per non-text inline node.

func TestOverlaps(t *testing.T)
// {1,3}/{2,4} true; {1,3}/{3,5} false (touching); {2,2}/{1,3} true (insertion inside);
// {3,3}/{3,3} true (two insertions at one place); {1,1}/{1,3} true (insertion at the start of a replaced span);
// {3,3}/{1,3} true (at its end); {0,1}/{2,3} false.

func TestMergeRuns(t *testing.T)
// was "a b c d", mine "A b c d", theirs "a b c D" → "A b c D", true
// was "a b c", mine "a B c", theirs "a X c" → false (same word)
// was "a c", mine "a b c", theirs "a x c" → false (two insertions at unit 2)
// marks survive: theirs makes "d" strong → the merged run carries strong on "d".
```

- [ ] **Step 3: Run to verify they fail**

Run: `go test ./internal/books/tree/ -run 'LCS|WordDiff|ChangedSpans|Overlaps|MergeRuns'`
Expected: FAIL (undefined: `lcs`, `WordDiff`, …).

- [ ] **Step 4: Implement**

Copy `lcs` and `maxLCSCells` from `internal/books/anchors/diff.go:420-492` with their doc comments. Then:

- `tokens(runs []*Node)`: split each text node's text into tokens, each carrying the node's marks: a maximal run of letters, digits, `_` and `'` (`unicode.IsLetter`/`IsDigit`), except that each rune in `unicode.Han`, `Hiragana` or `Katakana` is its own token; a maximal run of whitespace; or any other single rune. A non-text inline node (`hard_break`, `footnote_ref`, `inline_html`, `title_link`) is one token. A token's key is its text plus `json.Marshal` of its marks (or of the whole node, for a non-text one).
- `WordDiff`: `lcs` over the keys; walk the pairs, emitting `-` for unpaired `was` tokens and `+` for unpaired `now` tokens, `-` before `+` within a gap; join adjacent tokens with the same op and equal marks into one text node. A table bigger than `maxLCSCells` falls back as `lcs` does (the middle replaces whole).
- `changedSpans`: the unit ranges in `was` of each gap between pairs (empty for a pure insertion).
- `overlaps(a, b)`: `a.lo < b.hi && b.lo < a.hi`, or one is empty and lies within the other's closed range `[lo, hi]`.
- `mergeRuns`: `changedSpans(was, mine)` and `(was, theirs)`; if any pair overlaps, `false`; else rebuild from `was`'s tokens, taking each changed span's replacement from whichever side changed it.

- [ ] **Step 5: Run to verify they pass**

Run: `go test ./internal/books/tree/`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/books/tree/lcs.go internal/books/tree/lcs_test.go internal/books/tree/words.go internal/books/tree/words_test.go
git commit -m "books/tree: word-level diff of inline runs

Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>"
```

### Task 3: Apply

**Files:**
- Create: `internal/books/tree/apply.go`
- Test: `internal/books/tree/apply_test.go`

**Interfaces:**
- Consumes: Task 1's helpers and hashes; `HeadingText` (phase 1).
- Produces: `Apply(base Pages, edits []Edit) (Pages, []Problem)`; unexported `applyOne(ps Pages, e Edit) *Problem` (mutates `ps`; nil when applied), `stale(e Edit, why string) Problem`, `badEdit(e Edit, why string) Problem`.

- [ ] **Step 1: Write the failing tests**

```go
func TestApply(t *testing.T)
// One base: pg("p1","a.md", doc(heading("n1",1,"A"), ps("n2","one two"), table("n3", row("n4", header("n5","x"))),
//            para("n6", txt("See "), titleLink("page:p1"), txt(" now")))),
//       and pg("p2","two.md", doc(heading("n20",1,"Two")))
// Table of {name, edits, want Pages}:
// "insert row"   : {insert, Page p1, Parent n3, After n4, Content row("n7", cell("n8","y"))}
// "text in cell" : {text, p1, n5, Was [txt("x")], Now [txt("y")], Base hashRuns(Was)} → the cell's own text changes
// "title link"   : {text, p1, n6, Was [txt("See "), titleLink("page:p1"), txt(" now")], Now [txt("See "), titleLink("page:p1"), txt(" here")]} → applies; no bad-edit
// "insert first" : {insert, Page p1, Parent "", After "", Content ps("n7","zero")} → before n1
// "delete"       : {delete, p1, n2, Base Hash(n2)}
// "move"         : {move, p1, n2, Parent "", After n3}
// "move to page" : {move, Page p2, Node n2, Parent "", After ""} → n2 leaves p1, first on p2 (before n20)
// "text"         : {text, p1, n2, Was [txt("one two")], Now [txt("one three")], Base hashRuns(Was)}
// "attrs"        : {attrs, p1, n1, Attrs {level: 2}, Base hashAttrs(n1.Attrs, [level])}
// "front set"    : {front, p1, Field summary, Value "S", Base ""} → Front gains summary at the end
// "front change" : existing field keeps its position
// "front delete" : Value nil
// "add page"     : {add-page, Page p9, Book arch, Path b.md, Label arch/b, Content doc(heading("n9",1,"B"))} → Title "B"
// "remove page"  : {remove-page, p1, Base PageHash(p1)}
// "move page"    : {move-page, p1, Book arch, Path c/a.md} → Path changes, Label and ID don't
// "title follows": text edit on n1 to "AA" → Page.Title "AA"; to [txt("A"), {hard_break}, txt("B")] → Title "AB" (HeadingText, not PlainText)
// "add-file"     : passes through: pages unchanged, no problem
// Each row: got Pages equals want (samePages; p2 is unchanged except in "move to page"); problems empty.

func TestApplyStale(t *testing.T)
// Each edit doesn't apply, gives one Problem{Level "decision", Code "stale", Page, Node}, and the later edits still apply:
// text whose Was isn't the node's runs; delete whose Base isn't Hash(node); attrs whose key changed;
// insert whose Parent or After is gone; move of a gone node; remove-page whose page changed;
// front whose field changed since (its Problem also has Field set); add-page or move-page onto a taken path; any edit on a gone page.

func TestApplyMalformedEdits(t *testing.T)
// Level "error", Code "bad-edit", no panic: Op "frob"; insert with nil Content; insert whose Content
// reuses id n2; insert whose Content has a block without an id; text with a paragraph in Now; text on a
// non-textblock (n3); attrs setting "id"; move of n3 under its own descendant n5; add-page whose Content isn't a doc.

func TestApplyLeavesBaseAlone(t *testing.T)
// json.Marshal of base before and after Apply(base, every edit from TestApply) is identical.
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/books/tree/ -run Apply`
Expected: FAIL (undefined: `Apply`).

- [ ] **Step 3: Implement `Apply` in `apply.go`**

`Apply` clones `base` once and runs `applyOne` per edit in order, collecting problems. `applyOne` checks the preconditions in "Each edit's `Base`" above in this order: well-formed (else `bad-edit`), target present, `Base` matches (else `stale`), then changes the tree. A new field from `front` goes after the page's last field. After any edit on a page's level-1 heading (text, delete, insert of one), set `Title` to `strings.TrimSpace(HeadingText(h))` (phase 1's rule, so a converted page's title doesn't change form) of the doc's first top-level level-1 heading `h`, or `""` when there is none. Messages: `stale` is `"<op> of <node or page> no longer applies: <why>"`, with why one of `the node is gone`, `its parent is gone`, `the block it follows is gone`, `its text has changed`, `the node has changed`, `its attribute <key> has changed`, `the field has changed`, `the page has changed`, `the page is gone`, `<book>/<path> is taken`.

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/books/tree/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/books/tree/apply.go internal/books/tree/apply_test.go
git commit -m "books/tree: apply edits to pages

Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>"
```

### Task 4: AssignIDs and Diff

**Files:**
- Create: `internal/books/tree/diff.go`
- Test: `internal/books/tree/diff_test.go`

**Interfaces:**
- Consumes: `Apply`/`applyOne` (Task 3), `lcs` (Task 2), Task 1's helpers.
- Produces: `AssignIDs(goal, base Pages, ids IDs)` (mutates `goal` only), `Diff(base, goal Pages) []Edit`. Precondition of `Diff`: every block in `goal` has an id, used once (call `AssignIDs` first).

- [ ] **Step 1: Write the failing tests**

```go
func TestAssignIDsFillsMissing(t *testing.T)
// a goal paragraph with no attrs.id gets seqIDs' next id; existing ids unchanged.

func TestAssignIDsDuplicateKeepsTheOneInPlace(t *testing.T)
// base: doc(ps("n1","a"), ps("n2","b")); goal: doc(ps("n1","a"), ps("n2","b"), ps("n2","b")) (a paste)
// → the second n2 gets a fresh id; Diff then gives exactly one insert, no move.
// goal with the copy first: doc(ps("n2","b"), ps("n1","a"), ps("n2","b")) → the copy whose parent and
// previous sibling match base's keeps n2 (the last one); the first gets a fresh id.
// A duplicate across two pages: the one on base's page keeps it.

func TestDiff(t *testing.T)
// Table of {name, base, goal, want []Edit} (edits compared by json.Marshal, Base included):
// "nothing"           : base == goal → nil
// "add row"           : one insert {Parent n3, After n4, Content row(...)}
// "one word"          : one text edit (TestDiffOneWordIsOneTextEdit pins this on a 200-word paragraph)
// "delete subtree"    : deleting a table gives one delete of the table, none of its rows
// "move item"         : reorder [a b c] → [c a b] gives one move (of c, After "") — the LCS keeps a, b
// "move out of delete": a list deleted whose item moves to the doc gives move then delete, in that order
// "wrap"              : a new blockquote around an existing paragraph: insert of the empty blockquote, then move of the paragraph into it
// "new with new child": a new list with new items is one insert carrying the items
// "attrs"             : heading level 1→2 gives {attrs, Attrs {level: 2}}; a removed attr gives {key: nil}
// "text and attrs"    : both changed gives attrs then text
// "cross page"        : a paragraph moved from p1 to p2 gives {move, Page p2, Node, Parent "", After …}
// "add page"          : add-page, then one front edit per field in order
// "remove page"       : remove-page with Base PageHash
// "rename page"       : Path changed gives move-page; Label stays
// "front"             : changed, added, removed fields give front edits in goal order; an order-only change gives none

func TestDiffApplyRoundTrip(t *testing.T)
// For every row of TestDiff: Apply(base, Diff(base, goal)) equals goal and gives no problems.

func TestDiffOnCovesBooks(t *testing.T)
// For each page of the snapshot (as in TestTextblockCoversFromMarkdown): Diff(p, p) is nil; and for each of
// four mutations — delete the 3rd block, reword the first paragraph's first word, add a row to the first table,
// move the last list item first — Diff gives exactly 1 edit and Apply(base, edits) equals goal.
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/books/tree/ -run 'AssignIDs|Diff'`
Expected: FAIL (undefined: `Diff`).

- [ ] **Step 3: Implement `AssignIDs` and `Diff`**

`AssignIDs`: walk `goal` in page-id order, preorder. A block with no id gets `ids.Next()`. For an id used more than once, the keeper is the occurrence on base's page whose parent id and previous-sibling id match base's; else the one whose parent matches; else the first; the rest get fresh ids.

`Diff` keeps a working copy `w := clonePages(base)` and appends each edit only after `applyOne(w, e)` accepts it, taking `Base` from `w` at that moment. The order is not determined by the signature:

```
for each page id in goal, sorted by (Book, Path):
    if not in base: add-page (Content = the goal doc), then a front edit per field
    else: move-page if Book/Path changed; front edits for fields whose value differs, then removed ones
    walk the goal doc in preorder; for node N with goal parent P and goal previous sibling S:
        if N's id is not in w:
            if P is new in this walk: skip (N is inside P's insert)
            else insert {Parent P, After S, Content: N with every descendant whose id is in w removed}
        else:
            if N's parent in w isn't P, or N isn't in the lcs of P's children common to w and goal: move {Parent P, After S}
            if attrs differ (ignoring id): attrs {changed keys; removed keys as nil}
            if textblock and runs differ: text {Was: w's runs, Now: goal's}
for each page in base not in goal: remove-page
for each page, walk w's doc in preorder: a block not in goal whose parent is in goal (or is the doc): delete
```

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/books/tree/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/books/tree/diff.go internal/books/tree/diff_test.go
git commit -m "books/tree: diff pages by id into edits

Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>"
```

### Task 5: Rebase, and the owner page

**Files:**
- Create: `internal/books/tree/rebase.go`
- Test: `internal/books/tree/rebase_test.go`
- Docs (Jam request): new page `architecture/usage/jam/books-edits.md`; rows in `architecture/usage/jam/INDEX.md`, `architecture/INDEX.md`, `architecture/nav.md`; one line in `architecture/usage/jam/books-requests.md`

**Interfaces:**
- Consumes: `applyOne`, `stale` (Task 3), `mergeRuns` (Task 2), hashes (Task 1).
- Produces: `Rebase(edits []Edit, oldBase, newBase Pages) ([]Edit, []Problem)`. `oldBase` is the pages the edits were written against (the as-is plus the request's after); `newBase` is the new as-is plus the after. It returns every edit that still has an effect: each clean one rewritten against `newBase` (fresh `Base`, `Was`, `After`), each stale one unchanged, and one `stale` Problem (no `Request`; the caller sets it) per stale edit. Edits whose effect `newBase` already has are dropped.

- [ ] **Step 1: Write the failing tests**

```go
func TestRebase(t *testing.T)
// Table of {name, edits (written against old), new Pages, want []Edit, wantStale []string (node ids)}:
// "untouched"               : another node changed → edits unchanged
// "text, other words"       : old "a b c d"; mine "A b c d"; new "a b c D" → {Was "a b c D", Now "A b c D", Base hashRuns(new)}
// "text, same words"        : new "a X c d" while mine changes "b" too → stale n
// "text, attrs moved"       : new changes heading level only → text unchanged
// "delete, subtree changed" : new edits a cell inside the table I delete → stale
// "delete, already gone"    : new has no node → dropped, no problem
// "attrs, other key"        : on a code_block I set language; new changed only its text → unchanged
// "attrs, same key"         : new changed level to 3, I set 2 → stale; new already 2 → dropped
// "insert, parent gone"     : stale
// "front, field changed"    : stale; already the value → dropped
// "remove page, changed"    : stale
// "move page, path taken"   : stale

func TestRebaseInsertAfterAGoneSibling(t *testing.T)
// old rows [r1 r2 r3], my insert After r2; new deleted r2 → After r1 (the nearest earlier sibling in old still under the parent in new);
// new deleted r1 and r2 → After "". Two requests' inserts after r2 both rebase without problems.

func TestRebaseChains(t *testing.T)
// a later edit in the list that relies on an earlier one (insert n7, then insert n8 After n7) rebases both.

func TestRebaseLeavesInputsAlone(t *testing.T)
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/books/tree/ -run Rebase`
Expected: FAIL (undefined: `Rebase`).

- [ ] **Step 3: Implement `Rebase`**

Keep two working copies, `o := clonePages(oldBase)` and `w := clonePages(newBase)`, and for each edit in order: if `applyOne(clone of w, e)` accepts it as it is, keep it; else per op: `text` → `mergeRuns(e.Was, current runs, e.Now)`; `insert`/`move` with a gone `After` → the nearest earlier sibling of `After` under `Parent` in `o` that is a child of `Parent` in `w`, else `""`; `delete`/`remove-page`/`attrs`/`front` whose target already has the edit's outcome → drop; anything else → stale, kept unchanged. Apply each kept, rewritten edit to `w`, and the original to `o`.

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/books/tree/`
Expected: PASS.

- [ ] **Step 5: Docs — open the phase's Jam request and write the first part of `books-edits.md`**

Use the docs-author skill and the protophor skill. `request_create(unit: <phase 2 work item>, title: "Books block model: edits", changelog: "Requests on the block model are lists of edits")`, then `request_edit` with:
- `add-page architecture/usage/jam/books-edits.md`, tier `leaf`, front matter `summary` / `read_when` / `owns` / `prereqs` / `updated: <today>`; `owns`: "a request's edits on the block model (the ops, `Base`, `Apply`, `Diff`, `Rebase`), the word diff, the marked goal, the change list's wording, and Check over trees. Does NOT own the node model (phase 1's page), the store, or the lifecycle (books-lifecycle.md)". Sections this PR writes: **The edits** (the op table from the spec, with `Book` and the JSON field names), **Each edit's base** (the `Base` table above, and that `Apply` refuses a mismatched edit as `stale` and a malformed one as `bad-edit`), **Diffing by id** (ids, `AssignIDs`' duplicate rule, that saving never matches by content), **The word diff** (the token rule), **Rebasing** (what applies cleanly: different words, a gone sibling, an outcome already there; the rest is `stale` and kept).
- Rows: `architecture/usage/jam/INDEX.md` after `books-requests` and `architecture/INDEX.md` after `usage/jam/books-requests.md`, read_when: "You are changing how a request's edits on the block model are written, applied, diffed, rebased, marked, listed, or checked (`internal/books/tree`), or you need what an edit, a `stale` edit, or a change line means." `architecture/nav.md`: `* [](usage/jam/books-edits.md)` after `books-requests.md`.
- `books-requests.md`, under the H1's first paragraph: "On a project on the block model, a request is a list of edits instead: see [](books-edits.md)."

Leave the request in draft: don't propose or export it here. PR 2c does both, once the page is whole (see Global Constraints). Check `request_read` shows no `error` finding.

- [ ] **Step 6: Commit**

```bash
git add internal/books/tree/rebase.go internal/books/tree/rebase_test.go
git commit -m "books/tree: rebase edits onto a new as-is

Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>"
```

---

## PR 2b — reading: goal, marks, change list

### Task 6: Goal and MarkPages

**Files:**
- Create: `internal/books/tree/mark.go`
- Test: `internal/books/tree/mark_test.go`

**Interfaces:**
- Consumes: `Apply`, `applyOne`, `WordDiff` (Tasks 2–3).
- Produces: `Goal(base Pages, requests []RequestEdits, id string) (Pages, []Problem)`: the pages with the requests in id's after closure applied in after order (`afterOrder`, declared here in `mark.go`; Task 9's `check.go` reuses it and doesn't declare it again), then id's own; problems are id's own stale and bad edits, with `Request` set. `MarkPages(base Pages, requests []RequestEdits) *Overlay` (the roadmap's `Mark`, renamed; see Contract note 11): requests in the order given (the caller's after order). `Overlay{Pages, Problems}`. The constants in "Additions to the Shared Contract". Unexported `afterOrder(ids []string, before func(string) []string) (sorted, cycle []string)` (copied from `internal/books/anchors/overlay.go:76`).

- [ ] **Step 1: Write the failing tests**

```go
func TestGoal(t *testing.T)
// B after A; A inserts n7; B rewords n7 → Goal(base, [A,B], "B") has n7 reworded; Goal(.., "A") lacks B's edit;
// a request C not in B's after isn't applied; B's stale edit comes back as Problem{Request: "B", Code: "stale"};
// an after cycle (A after B, B after A): Goal(.., "A") applies only A's own edits.

func TestMarkPages(t *testing.T)
// Table over one request R1 on base doc(heading n1, ps n2 "the red fox", table n3 (row n4), ps n5 "gone"):
// "insert"  : the inserted row carries attrs {change: "new", req: "R1"}
// "delete"  : n5 stays in place with {change: "old", req: "R1"}
// "move"    : n2 at its new place with {change: "moved", req: "R1"}; no copy at the old place
// "text"    : n2 has {change: "changed", req: "R1"} and content
//             [txt("the "), txt("red", Mark{del,{req:R1}}), txt("blue", Mark{ins,{req:R1}}), txt(" fox")]
// "attrs"   : n1 has {change: "changed"} and its new level
// "add page": the page's doc has {change: "new"}; "remove page": the page stays, doc {change: "old"}
// No block id appears twice in any overlay page.

func TestMarkPagesTwoRequestsOnOneParagraph(t *testing.T)
// R1 "the red fox" → "the blue fox"; R2 (after R1) "the blue fox" → "the blue cat":
// content [txt("the "), del R1 "red", ins R1 "blue", txt(" "), del R2 "fox", ins R2 "cat"]
// R2 deleting text R1 inserted: the run carries both ins R1 and del R2.

func TestMarkPagesSkipsStale(t *testing.T)
// a stale edit doesn't show; Overlay.Problems has it with Request set.

func TestMarkPagesLeavesBaseAlone(t *testing.T)
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/books/tree/ -run 'Goal|MarkPages'`
Expected: FAIL (undefined: `Goal`, `MarkPages`).

- [ ] **Step 3: Implement `Goal` and `MarkPages`**

`MarkPages` keeps the plain goal `g` and the marked copy `m`, both clones of `base`. For each request, for each edit: `applyOne(g, e)`; if it fails, record the problem and skip; else mirror it on `m`: insert (the clone of the content, root marked `new`), delete (mark the node `old`, keep it), move (move it, mark `moved`), text (`markRuns`), attrs (set them, mark `changed`), add-page/remove-page (mark the doc), move-page/front (apply as is). A node's `change` is set by the first request that marks it, except that `old` replaces any earlier value. `markRuns` is not determined by its signature:

```
markRuns(marked []*Node, was, now []*Node, req string) []*Node
  // marked's plain units (those without a del mark) spell was
  units: walk marked as units (a rune of text, or one non-text inline node), each with its marks
  for seg in WordDiff(was, now):
    "=": take n = units(seg) plain units from marked, passing del-marked units through as they are
    "-": take n plain units the same way, adding Mark{del, {req}} to each plain unit taken
    "+": emit seg.Runs with Mark{ins, {req}} added
  emit the rest of marked (del-marked units only)
  join adjacent units with equal marks into text nodes
```

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/books/tree/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/books/tree/mark.go internal/books/tree/mark_test.go
git commit -m "books/tree: a request's goal and the marked overlay

Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>"
```

### Task 7: Marks in `ToMarkdown`

**Files:**
- Modify: the file holding `ToMarkdown` (phase 1)
- Test: its `_test.go`

**Interfaces:**
- Consumes: `ToMarkdown`, `MarkdownOptions` (phase 1), `Overlay` and the constants (Task 6).
- Modifies: adds the field `Marks *Overlay` to phase 1's `MarkdownOptions` (phase 1's struct has only `IDs` and `Links`).
- Produces: `ToMarkdown(p, MarkdownOptions{Marks: ov})` renders `ov.Pages[p.ID]` with its changes as text; with `Marks` nil, a page carrying overlay attrs renders as its plain goal (`old` blocks and `del` runs left out, `ins` runs as plain text).

- [ ] **Step 1: Write the failing test**

```go
func TestToMarkdownMarks(t *testing.T)
// Over the overlay from TestMarkPages's rows, exact output:
// new block      → ":::mf-ins{req=R1}\n<block>\n:::"
// old block      → ":::mf-del{req=R1}\n<block>\n:::"
// moved block    → ":::mf-move{req=R1}\n<block>\n:::"
// attrs-only     → ":::mf-attrs{req=R1}\n<block>\n:::"
// inline         → "the :mf-del[red]{req=R1}:mf-ins[blue]{req=R1} fox"
// table row      → the row line prefixed "<!-- mf-ins req=R1 --> " (a container can't wrap a row)
// new page       → first line "<!-- mf-ins-page req=R1 -->"; removed page → "<!-- mf-del-page req=R1 -->"
// with IDs too   → the id tag stays where phase 1's ToMarkdown puts it (a textblock's at the end of its text,
//                  a container's after its marker), inside the wrapper
// Marks nil on the same overlay page → equals ToMarkdown of Goal's page.
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/books/tree/ -run ToMarkdownMarks`
Expected: FAIL (marks not rendered).

- [ ] **Step 3: Add `Marks *Overlay` to `MarkdownOptions`, and implement the wrappers in `ToMarkdown`'s block and inline writers**

`mf-ins` and `mf-del` are today's marks (`internal/books/anchors/marks.go:42`), so agents read the syntax `book_read` shows today for added and removed text and blocks. `mf-move`, `mf-attrs` and the `mf-ins-page`/`mf-del-page` and row comments are new; `anchors.FindMarks` doesn't read them, and nothing needs it to, since tree requests are never stored as marks. The attrs-only wrapper is `mf-attrs`, not `mf-change`: protophor's old `mf-change` meant delete-then-insert, and reusing the name with another meaning would mislead.

- [ ] **Step 4: Run to verify it passes**

Run: `go test ./internal/books/tree/`
Expected: PASS (phase 1's round-trip tests included).

- [ ] **Step 5: Commit**

```bash
git add internal/books/tree/
git commit -m "books/tree: render a request's marks in Markdown

Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>"
```

### Task 8: Changes, and the owner page

**Files:**
- Create: `internal/books/tree/changes.go`
- Test: `internal/books/tree/changes_test.go`
- Docs (Jam request, still in draft): `architecture/usage/jam/books-edits.md`

**Interfaces:**
- Consumes: `Apply`, `PlainText`, `locate`, `findNode`.
- Produces: `Changes(base Pages, edits []Edit) []Change`.

- [ ] **Step 1: Write the failing tests**

```go
func TestChanges(t *testing.T)
// Base page "Status page": doc(heading n1 1 "Status page", heading n2 2 "Statuses", table n3 (row n4 (header n13 "State"), row n14 (cell n15 "Done")),
// ps n5 "Old text here", heading n6 2 "Zoom", ps n7 "…", heading n8 2 "Setup", codeBlock n9 "sh" "x", bullets n10 (item n11 "First", item n12 "Second"))
// Table of {name, edits, want []Change{Page, Node, Kind, Line}} — exact lines:
// insert row n16 "Blocked"  → {added,   `added row "Blocked" to the table under Statuses`}
// delete n5                 → {removed, `removed paragraph "Old text here" under Statuses`}
// text n7                   → {changed, `reworded a paragraph under Zoom`}
// text n2 → "Status values" → {changed, `reworded heading "Status values"`}           (only the title before it)
// text n15 → "Finished"     → {changed, `reworded cell "Finished" in the table under Statuses`}
// text n9                   → {changed, `changed a code block under Setup`}
// attrs n6 level 3          → {changed, `changed heading "Zoom" to level 3`}
// attrs n9 language go      → {changed, `changed a code block under Setup: language go`}
// move n12 first            → {moved,   `moved item "Second" in the list under Setup`}
// move n5 to page "Other"   → {moved,   `moved paragraph "Old text here" to Other`}
// add-page + 2 front edits  → one {new-page, `new page Telling agents what they need to know`}
// remove-page               → {removed-page, `removed page Status page`}
// move-page                 → {renamed-page, `moved page to arch/usage/new.md`}
// front set summary         → {front, `set summary to New summary`}; front nil → {front, `removed read_when`}
// insert of a table with rows + a text edit inside it → one line (added table "…")
// attrs + text on n2        → one line (the text's)
// a 60-rune quote           → cut at the last space before rune 40, then "…"
// empty paragraph inserted  → `added a paragraph under Statuses`
// Lines come in the order of each group's first edit.

func TestChangesOfStaleEdits(t *testing.T)
// an edit on a node gone from base still gives a line from the edit's own data, without "under".
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/books/tree/ -run Changes`
Expected: FAIL (undefined: `Changes`).

- [ ] **Step 3: Implement `Changes`**

`Changes` computes `goal, _ := Apply(base, edits)` and groups edits: edits on one node are one line (precedence added > removed > moved > changed); edits on or under a node an insert in the list adds fold into that insert's line; every edit on a page an `add-page` adds folds into its `new-page` line. Wording rules (the exact copy):

- **Noun** by type: heading, paragraph, list, item (`list_item`), table, row, cell (`table_cell`, `table_header`), code block, diagram, image, note, team-only block (`internal`), quote (`blockquote`), definition list, term, description, rule (`horizontal_rule`), HTML block, footnote. A textblock that is the first child of an item or description takes its parent's noun and node. A cell (`table_header`, `table_cell`) is itself a textblock, so its edits name the cell.
- **Quote**: `PlainText` of the node's first non-empty textblock (an image: its alt), whitespace collapsed, cut to at most 40 runes at the last space with `…` added. Written `"<quote>"`.
- **Verb**: insert `added`, delete `removed`, move `moved`, attrs `changed`, text `reworded`, except text on a code block, diagram or HTML block is `changed`.
- **Shape**: `<verb> <noun> "<quote>"`; with no quote, or for a text edit on a paragraph, description, code block, diagram or HTML block, `<verb> a|an <noun>` with no quote.
- **Container**, for a row, cell, item, term or description: ` to|from|in the table|list|definition list` (`to` for added, `from` for removed, `in` otherwise).
- **Under**: ` under <text>` of the nearest heading before the node in document order (goal; base for removed), left out when there is none or it is the page's first level-1 heading. A move to another page says ` to <that page's title>` instead.
- **Attrs suffix**: heading level → ` to level N` (no colon); any other → `: <key> <value>`, keys in sorted order, `, ` between.
- **Pages and front**: `new page <title>`, `removed page <title>`, `moved page to <book>/<path>`, `set <field> to <first line of value, cut as a quote, unquoted>`, `removed <field>`.

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/books/tree/`
Expected: PASS.

- [ ] **Step 5: Docs — add to the phase's request**

`request_edit` on `architecture/usage/jam/books-edits.md`, adding sections **The marked goal** (`Goal`, `MarkPages`, the `change`/`req` attributes and their four values, the `ins`/`del` marks, how two requests on one paragraph show, the `mf-` text form `book_read` will show) and **The change list** (the grouping rule and the wording rules from Step 3, with the example lines from `TestChanges`). Leave the request in draft; PR 2c proposes and exports it.

- [ ] **Step 6: Commit**

```bash
git add internal/books/tree/changes.go internal/books/tree/changes_test.go
git commit -m "books/tree: a request's change list

Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>"
```

---

## PR 2c — Check over trees

### Task 9: Check — after, stale, not-after, bad edits

**Files:**
- Create: `internal/books/tree/check.go`
- Test: `internal/books/tree/check_test.go`

**Interfaces:**
- Consumes: `Goal`, `afterOrder` (Task 6), `applyOne`, `badEdit` (Task 3).
- Produces: `Check(base Pages, requests []RequestEdits) ([]Problem, map[string]State)` (this task fills `BlockedBy`, `Stale`, `NotAfter`, `Errors`, `Ready`; Tasks 10–11 add the rest); unexported `validate(r RequestEdits, base Pages) []Problem`, `isAfter(requests map[string]RequestEdits, id, q string) bool` (transitive), `inserted(r RequestEdits) map[string]bool` (the node and page ids a request creates).

- [ ] **Step 1: Write the failing tests**

```go
func TestCheckClean(t *testing.T)
// two requests on different nodes → no problems; both State{Ready: true}, empty (non-nil) slices.

func TestCheckAfter(t *testing.T)
// B after A, both open → B.BlockedBy ["A"], B not ready, no problem (after-blocked isn't a finding);
// B after X where X isn't open → nothing; A after B and B after A → one Problem{decision, after-cycle, Request} each.

func TestCheckStaleAndNotAfter(t *testing.T)
// A rewords n2 with a Was that isn't n2's runs → A.Stale has Problem{decision, stale, Page p1, Node n2}, not ready.
// A inserts n7; B rewords n7 without A in after → B.NotAfter ["A"] and Problem{decision, not-after, Node n7}, not stale.
// With A in B's after → B ready but for BlockedBy.

func TestCheckBadEdits(t *testing.T)
// Problem{error, bad-edit} and Errors counted: unknown op; text whose Now holds a block; insert whose Content
// reuses an id in base; two requests inserting the same new id (both); add-file with invalid base64; add-file
// over MaxFileSize; attrs with no keys; front with an empty Field; add-page without .md. No panic on any.

func TestCheckProblemsSorted(t *testing.T)
// problems come sorted by Request, Page, Node, Code.
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/books/tree/ -run Check`
Expected: FAIL (undefined: `Check`).

- [ ] **Step 3: Implement**

For each request `r` (by id): `BlockedBy` = `r.After` ∩ open ids, sorted; `after-cycle` when `isAfter(r, r)`; `validate` gives `bad-edit`s; then apply its edits with `applyOne` over `Goal` of its after closure without its own edits, and turn each stale problem whose missing node or page is in `inserted(q)` of an open `q` with `!isAfter(r, q)` into `not-after` (adding `q` to `NotAfter`), the rest into `Stale`. `Errors` = its error-level problems. `Ready` = no errors and empty `Conflicts`, `Stale`, `BlockedBy`, `NotAfter`, `DeadLinks`.

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/books/tree/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/books/tree/check.go internal/books/tree/check_test.go
git commit -m "books/tree: Check's after, stale, not-after, and bad edits

Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>"
```

### Task 10: Check — conflicts

**Files:**
- Create: `internal/books/tree/check_conflicts.go`
- Test: `internal/books/tree/check_conflicts_test.go`
- Modify: `internal/books/tree/check.go` (call `conflicts`)

**Interfaces:**
- Consumes: `changedSpans`, `overlaps` (Task 2), `isAfter`, `blockIDs`.
- Produces: unexported `type touch struct{…}` (per request: text spans by node, deleted ids with their base subtrees, attrs keys and values by node, moves by node, front values by page+field, page paths, file data by path, link targets), `touches(r RequestEdits, base Pages) touch`, `conflicts(a, b touch) []string` (the node or page ids they clash on). `Check` fills `State.Conflicts` for both sides of every clashing pair where neither is after the other, with one `Problem{decision, conflict, Request, Page, Node, Message: "<r> is in conflict with <q>: <why>"}` per side.

- [ ] **Step 1: Write the failing test**

```go
func TestCheckConflicts(t *testing.T)
// Table of {name, editsA, editsB, wantConflict bool}:
// "text, other words"                 : false
// "text, same words"                  : true
// "text, insertions at one place"     : true
// "delete vs text inside"             : A deletes table n3, B rewords cell n5 (a table_cell, its own textblock) → true
// "delete vs insert under"            : A deletes n3, B inserts a row under n3 → true
// "delete vs move into"               : true
// "both delete one node"              : false
// "delete vs delete of a descendant"  : false
// "attrs, same key, other values"     : true; same value → false; other keys → false
// "move vs move"                      : different place → true; same → false
// "inserts after the same sibling"    : false
// "front, same field"                 : different values → true (its conflict Problem has Field set); same → false
// "remove page vs any edit on it"     : true
// "two pages onto one path"           : add-page/add-page or move-page/add-page at one Book+Path → true
// "add-file, one path, other data"    : true
// "removes a link's target"           : A removes page p2 (or deletes node n9); B inserts a paragraph linking "page:p2" ("page:p1#n9") → true
// "B after A"                         : any of the true rows with B.After [A] → false
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/books/tree/ -run CheckConflicts`
Expected: FAIL.

- [ ] **Step 3: Implement `touches` and `conflicts`** per the table: the rows are the rules.

- [ ] **Step 4: Run to verify it passes**

Run: `go test ./internal/books/tree/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/books/tree/check.go internal/books/tree/check_conflicts.go internal/books/tree/check_conflicts_test.go
git commit -m "books/tree: Check's conflicts, by node

Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>"
```

### Task 11: Check — dead links, alt text, front matter, and the owner page

**Files:**
- Create: `internal/books/tree/check_content.go`
- Test: `internal/books/tree/check_content_test.go`
- Modify: `internal/books/tree/check.go` (call them)
- Docs (Jam request): `architecture/usage/jam/books-edits.md`. Modify (by `book_export`, the phase's only export): `metafore/books/architecture/usage/jam/books-edits.md` (new), `metafore/books/architecture/usage/jam/INDEX.md`, `metafore/books/architecture/INDEX.md`, `metafore/books/architecture/nav.md`, `metafore/books/architecture/usage/jam/books-requests.md`, and the `.manifest` lines `book_export` rewrites

**Interfaces:**
- Consumes: `Goal`, `findNode`, `locate`, `PlainText`.
- Produces: `ValidFront(f Field) error`; unexported `deadLinks(r RequestEdits, base, goal Pages) []Problem`, `noAlt(r RequestEdits, goal Pages) []Problem` (an `image` or a `diagram` the request adds, or whose alt it sets, with a blank `alt`), `badFront(r RequestEdits) []Problem`. `Check` puts dead links in `State.DeadLinks`.

- [ ] **Step 1: Write the failing tests**

```go
func TestCheckDeadLinks(t *testing.T)
// Problem{decision, dead-link, Request, Page (linking page), Node (linking block)}; in State.DeadLinks; not ready:
// inserted paragraph linking "page:p404" → dead; linking "page:p1#n404" → dead; linking "page:p1#n2" → fine;
// a text edit adding a link to a gone page → dead; a link already in Was → not this request's;
// r removes page p2 that an as-is page links to → dead on r, Message names the linking page's title;
// r deletes heading n9 that an as-is link "page:p1#n9" targets → dead; links to URLs ("https://…") → never.
// A link in a new page to another page the same request adds → fine.
// The same rows hold for a title_link node (attrs.href "page:p404" inserted → dead; r removes p2 that an as-is
// title_link targets → dead).

func TestCheckNoAlt(t *testing.T)
// Problem{error, no-alt}: an inserted image, or an inserted diagram (diagram("n9", "", "graph TD")), with alt "" or "  ";
// an add-page doc holding one; attrs setting an image's or a diagram's alt to "".
// An as-is image or diagram without alt isn't the request's.

func TestValidFront(t *testing.T)
// ok: {summary, "One line"}, {owns, "- a\n- b"} (a dedented block list, as phase 1 stores it), {internal, "true"}, {x, ""}
// error: {"", "v"}; {"has space", "v"}; {"k:", "v"}; {summary, "a: b: c"}; {summary, "[unclosed"};
//        {summary, "a\n---\nb"} (two documents); {internal, "yes please"}; {normative, "1"}.

func TestCheckBadFront(t *testing.T)
// a front edit with an invalid field → Problem{error, bad-front, Request, Page, Field}; a nil Value (delete) is always valid.
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/books/tree/ -run 'DeadLinks|NoAlt|ValidFront|BadFront'`
Expected: FAIL.

- [ ] **Step 3: Implement**

- `deadLinks`: in `goal` (`Goal` for `r`), each `link` mark's `href`, and each `title_link` node's `attrs.href`, that starts `page:`, parsed as `page:<page id>[#<node id>]`, whose page isn't in `goal` or node isn't on that page, counts when the link is new in `r` (in an insert's content, an add-page doc, or a text edit's `Now` with no link or `title_link` of that `href` in `Was`) or its target is something `r` removes (a remove-page, or a delete of the node or an ancestor).
- `ValidFront`: key matches `^[A-Za-z0-9_][A-Za-z0-9_.-]*$`; the value decodes with `yaml.v3` as one document (a `yaml.Decoder` gives one node, then `io.EOF`); `internal` and `normative` decode as `bool`. Errors say which rule failed.

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/books/tree/ && go vet ./internal/books/tree/`
Expected: PASS, no vet output.

- [ ] **Step 5: Docs — finish the phase's request**

`request_edit` on `architecture/usage/jam/books-edits.md`, adding **Check over trees**: what each code means (the table: `stale`, `not-after`, `after-cycle`, `conflict`, `dead-link` at `decision`; `bad-edit`, `no-alt`, `bad-front` at `error`), the conflict rules (the rows of `TestCheckConflicts`, as prose), the front-matter rules from `ValidFront`, a request's State fields and when it is `ready`, and that `error` will block approval and `decision` will block landing once phase 4 wires it. Update the page's `summary` and `updated`. The request now holds the whole phase's docs (PRs 2a, 2b and 2c). Propose it; once approved, `book_export(dir: /home/agent/workspace/cove, request: <id>)`, check that the diff holds only `books-edits.md`, the two `INDEX.md` rows, `architecture/nav.md`, `books-requests.md` and the `.manifest` lines, and run the docs-audit skill on the result. This is the phase's only export.

- [ ] **Step 6: Commit**

```bash
git add internal/books/tree/ metafore/
git commit -m "books/tree: Check's dead links, alt text, and front matter

Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>"
```

---

## Contract notes

1. **`RequestEdits.After`: resolved.** In the roadmap's contract; phases 3 and 4 fill it from `TreeRequest.After`.
2. **`Edit.Book`: resolved.** In the roadmap's contract (`add-page`, `move-page`, and phase 3's op `nav`).
3. **`MarkdownOptions.Marks`: resolved.** The roadmap marks it as phase 2's: Task 6 declares `Overlay{Pages, Problems}` and Task 7 adds the field.
4. **`attrs.change` `moved`: resolved.** In the roadmap's contract; phase 5 Task 2 styles `.change-moved` and its Task 14 docs list four values.
5. **Each op's `Base`: resolved.** Phase 4 rebuilds stored edits with `Diff` and fills an agent's empty `Base` with `tree.FillBase`, per this plan's table.
6. **How phase 4 uses `Rebase`: resolved.** Landing doesn't call `Rebase` on the landing request: its edits are already rebased (every save and every earlier landing rebased them, and landing needs Check ready), so phase 4 `Apply`s them to the as-is pages. After a landing, and after an edit to a request others are `after`, phase 4 rebases each other open request q with `Rebase(q's edits, old as-is + q's open after-chain, new as-is + q's open after-chain)`, as this task's contract says (phase 4's decision 6 and Task 10).
7. **`State` keeps the contract's shape: resolved.** Phase 3's `StatusFromState` maps `Stale` to `status.Stale{Page, Node, Field}` and `DeadLinks` to their messages.
8. **What `Check` can't see: resolved, nothing added.** Today's marks Check doesn't check files either, and a link into an excluded folder stays a relative URL (not `page:`), which `deadLinks` doesn't check.
9. **The owner page for edits is `architecture/usage/jam/books-edits.md`: resolved.** The roadmap's owner list includes it.
10. **The snapshot: resolved.** Tests read phase 1's copy, `internal/books/tree/testdata/cove-metafore.tar.gz` (roadmap decision 15).
11. **`MarkPages`, not `Mark`: resolved.** The roadmap's contract and phase 4 say `MarkPages` (a func can't share phase 1's type name `Mark`).
12. **`title_link` hrefs are links: resolved.** This plan's `deadLinks` reads them, and phase 4's `stripTeamOnly` removes a `title_link` to a dropped page (it has no text of its own, and the export never looks up a dropped page's title).
13. **Diagrams need alt text: resolved.** Phase 1's `diagram` has `attrs.alt`; `noAlt` reports a diagram the request adds without one, as it does an image.
