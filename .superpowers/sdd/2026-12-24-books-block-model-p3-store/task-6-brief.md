### Task 6: `MarksToTree`: requests as edits

**Files:**
- Create: `internal/books/marks_match.go`, `internal/books/marks_match_test.go`, `internal/books/marks_to_tree_requests.go`, `internal/books/marks_to_tree_requests_test.go`

**Interfaces:**
- Consumes:
  - From Task 5: `MarksToTree` internals (the as-is pages, nav parsing, and the round-trip step)
  - From `tree` (phase 1): `FromMarkdown`, `ResolveLinks`, `PagesResolver`, `RelativeLinks`, `RoundTrip`, `Counter`
  - From `anchors`: `OverlayMarks(b, ids) *Overlaid` (`markoverlay.go:19`), with `Overlaid.Pages`, `.Changes`, `.Applied`, and `.Left`; `ParseMarkRequest` (via `MarkTree`); `MarkRequest.{Title, Changelog, Standing, After, Files}`
  - From `tree`: `Diff`, `Apply`, `Check`, `Hash`, `RequestEdits`
  - From Task 1: `FindingsFromProblems`, `StatusFromState`
- Produces:
  - `func matchIDs(base, goal *tree.Node, relabel map[string]string)` (unexported)
  - The requests in `TreeSet.Requests`. Every converted request, open or closed, keeps `ID`, `Unit`, `State`, `Version`, and `Author` from its `books.Request` row, and `Title`, `Changelog`, `After`, and `Standing` from its `MarkRequest` (`ParseMarkRequest`; a closed request whose config doesn't parse keeps them empty). Each open one also has `Base` = 1 (`const SwitchRevision = 1`), its `Edits`, `Check`, and `Findings`. Each closed one has no edits and a nil `Check`. `Standing` comes only from here: no phase gives `TreeCreate`, `TreeOp`, or the `fields` op a standing input, so only a converted request can be standing (the cove *Fixes* request is one).

- [ ] **Step 1: Write the failing `matchIDs` tests** in `marks_match_test.go`. Build the trees with `tree.FromMarkdown` and two `tree.Counter`s, `{}` for the base and `{N:1000}` for the goal.

```go
func TestMatchIDsSameTextKeepsEveryID(t *testing.T)   // identical pages: every goal block id == the base id at the same place
func TestMatchIDsAddedRow(t *testing.T)               // a table with one row added: the table, the other rows and the cells keep their ids; only the new row (and its cells) keep goal ids
func TestMatchIDsRewordedParagraph(t *testing.T)      // "The quick brown fox jumps." → "The quick red fox jumps.": the paragraph keeps its base id
func TestMatchIDsUnrelatedParagraph(t *testing.T)     // a paragraph replaced by one sharing under half its words keeps its goal id (an insert and a delete)
func TestMatchIDsListItemInserted(t *testing.T)       // an item inserted mid-list: the list and every other item keep their ids
func TestMatchIDsRelabelMap(t *testing.T)             // relabel maps each matched goal id to its base id, and nothing else
```

- [ ] **Step 2: Run them and see them fail.** Run `go test ./internal/books/ -run MatchIDs`. Expected: FAIL.

- [ ] **Step 3: Implement `matchIDs`.** The algorithm isn't determined by the tests alone:

```text
matchIDs(a, b): b takes a's id (relabel[b.id] = a.id). A node whose children are inline (text) stops here:
tree.Diff does the words. Otherwise, over the block children A and B:
  key(n) = n.Type + the JSON of n with every attrs.id removed.
  LCS over the keys gives exact pairs; give each pair's subtree the base ids, walking both in step.
  For each gap between exact pairs (the runs A', B'), walk B' in order. A goal node b pairs with the first
  a in A', after the last a paired in this gap, that has b's Type and either
    dice(words(a), words(b)) >= 0.5   (words: the plain text split on spaces, as a multiset), or
    is a container (list, table, table_row, blockquote, note, internal, definition_list) and is the only node
    of its Type in both A' and B'.
  Each such pair recurses matchIDs(a, b). An unpaired goal node keeps its ids (an insert);
  an unpaired base node is gone (a delete). Moves aren't looked for.
```

- [ ] **Step 4: Run them and see them pass.** Run the Step 2 command. Expected: PASS.

- [ ] **Step 5: Write the failing request tests** in `marks_to_tree_requests_test.go`. Each request's `Config` is a marks `request.yml`, as `check_test.go` writes them.

```go
func TestMarksToTreeRequestAddsOneRow(t *testing.T) {
	// COV-1 adds a table row inside an mf-ins around the row's line.
	// want COV-1.Edits == exactly one Edit{Op:"insert", Page:<page>, Parent:<the table's id>, After:<the last row's id>}
	// whose Content is a table_row. Title and Changelog come from request.yml, Base == 1, State and Version are kept,
	// and Check.Ready is true.
}
func TestMarksToTreeOpenRequestFields(t *testing.T) {
	// three open requests: COV-1 (unit wrk_1, author user:ada, Approved, version 4), COV-2 (request.yml after: [COV-1]),
	// and COV-3 (request.yml standing: true, Building).
	// each TreeRequest keeps ID, Unit, Title, Changelog, State, Version and Author from its row and request.yml;
	// COV-2.After == [COV-1]; COV-3.Standing == true and COV-1.Standing == false.
}
func TestMarksToTreeRequestRewordsWords(t *testing.T) {
	// a change (mf-del then mf-ins) of one word in a paragraph → one Edit{Op:"text", Node:<the paragraph's as-is id>}
}
func TestMarksToTreeRequestPagesAndFront(t *testing.T) {
	// a new page (request file help/new.md), removes: [help/old.md], a front change on start.md (summary), and an image file:
	// edits include add-page (Path "new.md", Label PageLabel(book label, "new.md", text), the Content doc),
	// remove-page (Page: old's id), front (Field "summary", Value the new raw YAML), and add-file (Path "help/images/x.png", Data base64).
}
func TestMarksToTreeRequestNav(t *testing.T) {
	// COV-1 adds "* [New](new.md)" to nav.md inside an mf-ins:
	// one Edit{Op:"nav", Book:"help", Nav: as-is nav + {Page:<new page id>, Title:"New"}, Base: books.NavHash(the as-is nav)}
}
func TestMarksToTreeAfterChain(t *testing.T) {
	// COV-1 adds a paragraph; COV-2 (after: [COV-1]) rewords that paragraph's text.
	// COV-2's edits are one text edit whose Node == the Content id of COV-1's insert.
	// tree.Apply(asIs, COV-1 then COV-2 edits) renders to COV-2's goal.
}
func TestMarksToTreeRequestRefusals(t *testing.T) {
	// table: an open request whose request.yml isn't a mapping → error bad-request;
	// two requests in conflict (both change one word) → error request-left-out naming "conflict" for the one OverlayMarks leaves out;
	// COV-1 after COV-2 after COV-1 → error after-cycle.
}
func TestMarksToTreeClosedRequests(t *testing.T) {
	// COV-9, Applied, unit wrk_9, version 3 → TreeRequest{ID:"COV-9", Unit:"wrk_9", State:Applied, Version:3, Title from its config}, no edits, Check nil;
	// COV-8, Applied, with standing: true in its request.yml → Standing true
}
func TestMarksToTreeCoveSnapshot(t *testing.T) {
	// coveSnapshot(t): read tree/testdata/cove-metafore.tar.gz (phase 1's copy, roadmap decision 15) into a Set (one BookFiles per folder under
	// metafore/books/, with book.yml as Config, and metafore/requests/COV-877 as a Request), then books.ConvertSet.
	// MarksToTree(set, &tree.Counter{}) gives no error problems, ≥150 pages, both books, and COV-877 with ≥1 edit
	// and every edit naming a page in the set.
	// Keep coveSnapshot a separate helper: when phase 6 removes ConvertSet, it freezes this Set as
	// testdata/cove-marks.json.gz and repoints coveSnapshot at that file.
}
```

- [ ] **Step 6: Run them and see them fail.** Run `go test ./internal/books/ -run 'MarksToTree(Request|OpenRequest|AfterChain|Closed|Cove)'`. Expected: FAIL.

- [ ] **Step 7: Implement the requests** in `marks_to_tree_requests.go`. The algorithm:

```text
marks := MarkTree(set with only the open requests); asIs := Task 5's pages as tree.Pages.
Order the open requests by their After (open ones only); a cycle → after-cycle for its members.
done := map[id][]tree.Edit; navOf := map[id]map[folder][]NavEntry
Every request, open or closed: TreeRequest{ID, Unit, State, Version, Author} from its books.Request row, and
  {Title, Changelog, After, Standing} from ParseMarkRequest(its Config) (open: After is MarkRequest.After as written).
For each open request R, in order (Broken → bad-request, skip):
  o := anchors.OverlayMarks(marks, []string{R}); R in o.Left → request-left-out (reason, With), skip.
  closure := o.Applied without R.
  base, probs := tree.Apply(asIs, the non-nav edits of closure, in o.Applied order); any probs → request-round-trip.
  baseNav := the as-is navs, each replaced by the last nav edit in closure for that book.
  touched := the union over o.Applied of o.Changes[id].Changed ∪ .Added ∪ the paths of .Removed, without nav files.
  For each touched path P in o.Pages: text := anchors.StripMarks(o.Pages[P]);
    g, probs := tree.FromMarkdown(folder, path, text, ids, nil) (probs pass through, with Request R).
    A path base has: g.ID = base's page id (phase 1's contract note 3: set p.ID before ResolveLinks) and g keeps
    base's Label. A new path keeps the id FromMarkdown gave it, and g.Label = PageLabel as in Task 5.
  goalSet := base with the goal pages put in; for each goal page g: tree.ResolveLinks(g, tree.PagesResolver(goalSet))
    (dead-link and link-fragment pass through, with Request R).
  For each goal page with a base page: matchIDs(base.Doc, g.Doc, relabel).
  Rewrite every link mark "page:X#N" in the goal pages through relabel.
  goal := base with the goal pages put in and each touched path missing from o.Pages taken out.
  edits := tree.Diff(base, goal)
         + for each book whose goal nav (parsed from o.Pages) != baseNav[book]: Edit{Op:"nav", Book, Nav, Base: NavHash(baseNav[book])}
         + for each non-.md path in R's MarkRequest.Files: Edit{Op:"add-file", Path, Data: base64}
  Request round trip: applied := tree.Apply(base, edits without nav); for each touched goal page a,
    tree.RoundTrip(text, a, tree.PagesResolver(applied), tree.MarkdownOptions{Links: tree.RelativeLinks(a, applied)});
    any problem → request-round-trip (error, Request R, Page), its Message naming RoundTrip's code and line.
  done[R] = edits.
Check: problems, states := tree.Check(asIs, the open requests in order as RequestEdits{ID, After, Edits}, nav edits taken out);
  each request: Check = &StatusFromState(states[id]), Findings = FindingsFromProblems(its problems).
Closed requests: the fields above (a bad config leaves Title, Changelog, After and Standing empty); no edits, Check nil.
```

- [ ] **Step 8: Run the tests and see them pass.** Run `go test ./internal/books/...`. Expected: PASS.

- [ ] **Step 9: Commit, and open PR 3b**

```bash
git add internal/books/marks_match.go internal/books/marks_match_test.go internal/books/marks_to_tree_requests.go internal/books/marks_to_tree_requests_test.go
git commit -m "books: MarksToTree turns each open request into edits"
```

---

## PR 3c: the switch, book settings, and the docs

