### Task 5: `MarksToTree`: books, as-is pages, nav, files, links, and the round-trip check

**Files:**
- Create: `internal/books/marks_to_tree.go`, `internal/books/marks_to_tree_test.go`

**Interfaces:**
- Consumes:
  - From `anchors`: `StripMarks`
  - From `books`: `MarkTree(set)` (`check.go:440`), `BookPages`, `NavFiles`, `IsNav`, `PageLabel`, `ParseBookConfig`, `BookTitle`
  - From `tree` (phase 1): `FromMarkdown`, `ResolveLinks`, `PagesResolver`, `RelativeLinks`, `RoundTrip`, `MarkdownOptions`, `HeadingText`, `Counter`, used the way phase 1's contract note 3 describes (`FromMarkdown(…, nil)` over every page, then `ResolveLinks`). This task writes no link resolution, slugging, or normalisation of its own.
- Produces:

```go
// TreeSet is a project's books as MarksToTree gives them, what SwitchToTree stores.
type TreeSet struct {
	Books    []TreeBook
	Pages    []tree.Page   // sorted by book, then path
	Files    []File        // Path is "<folder>/<path in the book>"
	Requests []TreeRequest // sorted by id
}
// MarksToTree is the one-time move of a marks set onto block trees
// (books.md, "The block model"; the design's "Conversion"). set.Requests holds
// every request, open or closed. ids gives every id. Error-level problems mean
// the set mustn't be switched.
func MarksToTree(set Set, ids tree.IDs) (TreeSet, []tree.Problem)
```

  Problem codes:
  - New here, errors: `bad-book`, `bad-request`, `request-left-out`, `after-cycle`, `request-round-trip`
  - New here, infos: `excluded-page`, `nav-entry`
  - Passed through from phase 1, with `Page` set: `FromMarkdown`'s (`unsupported-markdown` and `duplicate-id` errors; `table-cells` and `link-definition` infos), and `ResolveLinks`' (`dead-link` and `link-fragment` infos)
  - `RoundTrip`'s `round-trip-tree`, `round-trip-ids` and `round-trip-text`, with their codes kept and their level raised to `error`. The spec's "Conversion" step 3 makes any difference past phase 1's normalisation a reason not to switch, so the reformat that `RoundTrip` leaves to a person (`round-trip-text`, a `decision` elsewhere) blocks the switch here.

  Each problem's `Message` starts with the page's `<folder>/<path>`, so an operator can find it.

- [ ] **Step 1: Write the failing tests.** Each builds a `Set` inline, the way `check_test.go`'s `newCheckSet` does.

```go
func TestMarksToTreeBooks(t *testing.T) {
	// help (book.yml name: jam, title: Jam manual, nav: [nav.md, projects/nav.md], internal_areas: [ops]) and
	// architecture (label arch/). The navs are nav.md "* [Start](start.md)\n* Concepts\n  * [Run](usage/run.md)\n"
	// and projects/nav.md "* [Change](../change.md)\n* [Site](https://example.com)\n* [Gone](nope.md)\n".
	// want TreeBook{Folder:"help", Name:"jam", Title:"Jam manual", Label:"", InternalAreas:["ops"], Public:false,
	//   Nav: [{Page:<id of help/start.md>, Title:"Start"}, {Title:"Concepts", Children:[{Page:<run>, Title:"Run"}]},
	//         {Page:<change>, Title:"Change"}, {URL:"https://example.com", Title:"Site"}]}
	// (the nav files' entries joined in book.yml's order). An info nav-entry names "Gone".
	// The nav files and book.yml are neither pages nor files.
}
func TestMarksToTreePages(t *testing.T) {
	// A page with front matter (id: run-it, summary: "x", read_when: [a, b]) and request marks (an mf-ins, an mf-del):
	// Page.Path "usage/run.md", Book "help", Label PageLabel("arch/", path, asIs) = "arch/run-it",
	// Front keeps all three keys in order with raw YAML values, Title = the H1, the ID starts with "p",
	// and every block has a unique "n…" id. No page id or node id repeats across the set.
	// No error problems. tree.RoundTrip(StripMarks(text), page, PagesResolver(set), {Links: RelativeLinks(page, set)}) is empty.
}
func TestMarksToTreeLinks(t *testing.T) {
	// a.md has "# Intro" and links "[x](b.md#second-part)", "[y](#intro)", "[z](b.md#nowhere)"; b.md has "## Second part".
	// The link marks' hrefs are "page:<b>#<id of b's Second part heading>", "page:<a>#<a's Intro heading>",
	// and "page:<b>" with attrs.fragment "nowhere" (one info link-fragment, its Message starting "help/a.md").
	// The round trip passes for a.md: ToMarkdown writes all three links back as they were.
	// c.md links "[w](./b.md)": the href is "page:<b>", and c.md fails the round trip with one error round-trip-text,
	// since ToMarkdown writes "b.md" and phase 1's normalisation (a closed list) doesn't fold "./". Cove's books have none.
}
func TestMarksToTreeFiles(t *testing.T) {
	// help/images/a.png → TreeSet.Files {Path:"help/images/a.png", Data:same}. With book.yml exclude: [drafts/],
	// drafts/x.md is a file, not a page, and gives an info excluded-page.
}
func TestMarksToTreeRoundTripFailureIsAnError(t *testing.T) {
	// Arrange a page FromMarkdown can't render back (phase 1 lists what it normalises; pick a construct
	// its round-trip test excludes, or stub through an unexported var roundTrip = tree.RoundTrip).
	// want one problem, level error, code round-trip-text (or round-trip-tree), Page = its id, and a Message
	// starting "help/<path>" and naming the first differing line.
}
func TestMarksToTreeBadBook(t *testing.T) {
	// A book.yml with no title gives an error bad-book naming "help/book.yml".
}
```

- [ ] **Step 2: Run the tests and see them fail.** Run `go test ./internal/books/ -run MarksToTree`. Expected: FAIL (undefined `books.MarksToTree`).

- [ ] **Step 3: Implement it.** The order isn't determined by the signature, so here it is:

```text
1. Books: for each set.Books b, ParseBookConfig(b.Folder+"/book.yml", b.Config) (any finding → bad-book),
   TreeBook{Folder, Name: cfg.Name, Title: BookTitle(b.Book), Label: b.Label, InternalAreas: book.yml internal_areas}.
2. Pages, pass 1: for each b, for each file f with BookPages(b.Book)(f.Path), in folder then path order:
   text := anchors.StripMarks(f.Data); p, probs := tree.FromMarkdown(folder, path, text, ids, nil).
   FromMarkdown gives the page its id first, then its blocks (phase 1, "Ids"). p.Label = PageLabel(b.Label, path, text).
   Collect the pages into pages (tree.Pages) and pass probs through.
3. Pages, pass 2: resolver := tree.PagesResolver(pages); for each p, tree.ResolveLinks(p, resolver).
   Pass its dead-link and link-fragment problems through. An unmatched fragment stays in attrs.fragment.
4. Nav: parse each NavFiles(b) file with tree.FromMarkdown(folder, navPath, data, &tree.Counter{}, nil) (a scratch
   counter: the nav page's own ids are thrown away), then tree.ResolveLinks(navPage, resolver). The first
   bullet_list's list_items become NavEntry{Title: tree.HeadingText of the item's paragraph, Page: the page id of its
   "page:" link, or URL: its absolute link, Children: from the nested list}. A link left as a relative href (a
   dead-link) drops the entry with an info nav-entry.
5. Files: every other file of b except book.yml, the nav files and ".manifest" → File{folder/path, data};
   an excluded .md also gives excluded-page.
6. Round trip, per page: tree.RoundTrip(text, p, resolver, tree.MarkdownOptions{Links: tree.RelativeLinks(p, pages)}).
   Each problem it gives is kept with its code, raised to level error, with the page's <folder>/<path> in front of
   its Message.
```

- [ ] **Step 4: Run the tests and see them pass.** Run `go test ./internal/books/ -run MarksToTree`. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/books/marks_to_tree.go internal/books/marks_to_tree_test.go
git commit -m "books: MarksToTree moves a marks set's pages, books and nav onto trees"
```

