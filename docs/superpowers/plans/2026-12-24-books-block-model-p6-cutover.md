# Books as a block tree, phase 6: cutover and removals — implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Switch cove's books to the block model, build `/app/manual/` from Jam's help export at release, and then remove everything that served the git copy of the books and the marks model: `metafore/`, `book_export`/`book_import`, the manifest and merge following, protophor and its copy, the team site, Vale and the books gate jobs, MDXEditor, and the marks engine.

**Architecture:** Eleven pull requests, merged in order (6a–6k). 6a is operational: an operator switches cove with phase 3's switch and checks the result. 6b and 6c move the release build and the release PR off `metafore/`, onto `GET /books-export/cove/help`. 6d switches any project still on the marks model when Jam starts, so every project is on the block model before anything it relied on is removed (spec, "Removals": once the conversion has run for every project). 6e–6i then each remove one coupling to the git copy, ordered so each removal deletes the last caller of what it removes; none of them can strand a project on marks with a copy or an import, whatever release is cut between them. 6j (web) and 6k (Go) are safe for the same reason: they delete the marks model's serving code and keep only what the conversion reads.

**Tech Stack:** Go (`jam`, pgx, `books.Mem`), bash (hermetic shell tests with `ok`/`bad`/`assert_*` helpers), GitHub Actions, React 19 + Vite + Vitest (`web/app`), `jq` and `curl` in scripts.

**Spec:** `docs/superpowers/specs/2026-12-23-books-block-model-design.md` (sections "Removals", "The built-in help manual", "Readers outside Jam", "Cutover"), and the roadmap `docs/superpowers/plans/2026-12-24-books-block-model.md` (decisions 9, 11, 13; Global Constraints; Shared Contract). Read both first.

## Global Constraints

- The roadmap's Global Constraints apply to every task. In particular: test-first and hermetic (`books.Mem`, `httptest`, MSW). Plain `testing`, no testify. Postgres-only tests carry `//go:build integration`.
- Migrations: plain SQL, embedded, one transaction, a header comment naming the owner doc, no down migration. Use the next free number at the time. Phase 3 starts at `0043`, so run `ls internal/jam/migrations | tail -1` first.
- Docs go through a Jam request on the PR's work item, written with the tree tools (`request_create`, `request_edit` with `edits` or `{op: "page", page, text}` with id tags, then `request_propose`). Never write the docs as repository files. Each PR's last task names the owner pages and what they must say.
- Every shell script passes `STRICT=1 ./scripts/lint.sh` (shellcheck covers `scripts/*.sh` and `scripts/release/*.sh`).
- Generated TS types: after any change to `internal/jam/userui/apitypes.go` or `internal/jam/adminui/apitypes.go`, run `go generate ./internal/jam/userui/` and commit `web/app/src/api/types.ts` and `web/app/src/admin/api/types.ts`. `scripts/app-types-check.sh` fails the gate when they are stale.
- The gate's job name `gate` stays (`.github/workflows/gate.yml`, the branch-protection check).
- The help export URL is `${JAM_URL}/books-export/cove/help`, where `JAM_URL` is the repository variable `vars.JAM_URL` (cove's Jam base URL, no trailing slash). The endpoint is unauthenticated (roadmap decision 9).
- Commits end with `Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>`. PR bodies end with `🤖 Generated with [Claude Code](https://claude.com/claude-code)`.

## Review Focus

1. **The release cut can't reach Jam, or gets an empty or malformed export.** The release must fail, not ship a Jam without a manual. Snapshot builds (PR, main, `just build`) embed an empty manual and warn. Pinned by `scripts/manual.test.sh` (Task 3).
2. **The export carries team-only content** (a bug in phase 4's stripping, or a page added as `internal: true` after it). `manual.sh` refuses to embed it, on every build. Pinned by `scripts/manual.test.sh` "leak" cases (Task 3).
3. **A `project.yml` or a stored project still has `books.importers` or `books.copies`** (cove's own config until the operator cleans it up). The config applies with a warning and refuses nothing. The export omits the keys, and the stored JSON still loads. Pinned by `TestPlanProjectBooksRetiredKeysIgnored` and `TestProjectBooksRetiredFieldsDecode` (Task 18).
4. **The first release after the switch.** The previous release has no `help.json` asset, so the release PR body must say the help changes aren't known, not "No user-visible changes." Pinned in `scripts/release/pr-body.test.sh` (Task 6).
5. **An installation upgrades to 6d+ with projects still on the marks model, including one whose conversion fails.** Jam still starts, and every other project switches. The failing one is logged, stays read-only, and its book routes answer phase 4's "aren't on the block model yet" refusal. Pinned by `TestSwitchRemainingKeepsGoingPastAFailure` (Task 9).

---

## PR 6a: Switch cove

Operational, no code. Run by an operator, or by a session with admin access to cove's Jam, at a quiet time (no request mid-edit).

### Task 1: Dry run, switch, and verify cove

**Files:** none in the repository.

**Interfaces:**
- Consumes: phase 3's switch, `jam books switch [--project p] [--apply]` (over `POST /admin/books/{project}/switch`, which runs `(*jam.BooksSwitch).Switch(ctx, project, apply)` and answers a `TreeSwitchReport`). Without `--apply` it is a dry run that stores nothing. Also phase 3's `jam books put-book`, phase 4's tree tools (`book_pages`, `book_read`, `request_read`, `request_edit`), and `GET /books-export/{project}/{book}`.
- Produces: cove at `book_sets.model = 'tree'`, its help book `Public: true`, and a frozen `metafore/` in the repository that later PRs delete.

- [ ] **Step 1: Dry run.** Run `jam books switch --project cove`. Expected: exit 0, no `error`-level problem, and the last line ends `dry run, nothing stored`. List each `link-fragment` problem (info: a fragment link that matched no heading, kept in `attrs.fragment`; roadmap decision 7) in the PR 6a work log, with its page and node, and any `warning`-level problem with it. A request whose converted edits come out coarse is fine (spec, "Conversion" step 2). Record the report's `pages`, `requests` and `edits` counts.
- [ ] **Step 2: Freeze writes.** Post in cove's editor channel that book writes pause. Check that `request_read` on every open request shows no edit newer than the dry run (`version` unchanged). If one moved, repeat Step 1.
- [ ] **Step 3: Switch.** Run `jam books switch --project cove --apply`. Expected: exit 0, the same counts as Step 1, and a last line ending `switched`. `Model(cove)` is now `"tree"`. A 409 (exit 1) with `error` problems means a request moved since Step 1: go back to Step 1. The marks store is read-only from here on, and stays as the rollback (spec, "Cutover"; see "Rollback" below).
- [ ] **Step 4: Mark the help book public.** Run `jam books put-book --project cove --folder help --name <name> --title <title> --public`, with the name and title (and `--label`, if set) that `book_pages` shows for `help`, so nothing else changes. Run `curl -fsS "$JAM_URL/books-export/cove/help" | jq '.pages | length'`. Expected: the same page count as `metafore/books/help/**/*.md` minus `nav.md` files and minus pages with `internal: true`. Run `curl -fsS "$JAM_URL/books-export/cove/architecture" -o /dev/null -w '%{http_code}'`. Expected: `404` (not public).
- [ ] **Step 5: Verify reads and writes.**
  - `book_pages` lists both books, with the same page count as `metafore/books/<book>/` (minus `nav.md`).
  - `book_read("architecture/usage/jam/books.md", ids: true)` returns Markdown with `{#n…}` tags.
  - The status page shows each open spec's change list.
  - A throwaway request on a scratch unit, created, edited by one table row, read back (`changes` has exactly one `added` line), then removed.
  - `book_export` on cove answers phase 4's refusal for a tree project.
- [ ] **Rollback (only if Step 5 fails, or a switched-project fault shows before PR 6d ships).** Phase 3 keeps the marks rows untouched, so a manual rollback is possible. In one transaction on cove's Jam database:

  ```sql
  BEGIN;
  DELETE FROM book_tree_requests       WHERE project_id = 'cove';
  DELETE FROM book_tree_page_revisions WHERE project_id = 'cove';
  DELETE FROM book_tree_books          WHERE project_id = 'cove';  -- cascades to book_tree_pages and book_tree_files
  UPDATE book_sets SET model = 'marks', next_id = 1, tree_revision = 0, tree_findings = '[]'
   WHERE project_id = 'cove';
  COMMIT;
  ```

  Then publish a books signal for cove (restart Jam if there's no tool for it), and check that `book_pages` and the status page show the marks books again. What a rollback loses: every tree request created, every edit made, and every landing (unit done applying a tree request) since Step 3, because none of it is in the marks rows. The marks books and requests come back exactly as they were at Step 3. Before rolling back, list those requests from `request_read` in the work log so they can be rewritten. The help export answers 404 again, since cove isn't on trees, so once PR 6b is merged no release can be cut (`MANUAL_REQUIRED=1` fails it) until cove is switched again. Rollback stops being possible once PR 6d is deployed: `SwitchRemaining` switches cove back at the next start. After 6j and 6k the marks UI and serving code are gone too. Rolled back, rerun this task from Step 1 once the fault is fixed.
- [ ] **Step 6: Config follow-ups, in the config repository (jam-config, not this repository).**
  - Set repository variable `JAM_URL` on `aethons-tools/cove`.
  - Leave `books.copies` and `books.importers` in cove's `project.yml` until PR 6h ships its tolerant read, then delete them.
  - Remove cove's `docs-site:`, since chat links now resolve against the Books view (roadmap decision 13).
  - Remove `protophor@aethons-tools` from cove roles' model-spec plugins. The plugin reads `metafore/`, which no longer changes.
- [ ] **Step 7: Docs request.** On PR 6a's work item, with the tree tools:
  - `books-copy.md`: cove's copy is frozen at the switch, and nothing exports to it any more.
  - `books.md`: cove's books are on the block model.
  - `help/projects/change-a-book.md`: no step mentions `book_export`, the checkout, or the PR carrying pages.

---

## PR 6b: The manual from Jam's export

### Task 2: The embedded manual is the help export

**Files:**
- Modify: `internal/jam/appui/manual.go` (`manualBuilt`)
- Modify: `internal/jam/uiassets/uiassets.go:42-63` (doc comments; `ManualBuilt`)
- Test: `internal/jam/appui/manual_test.go`, `internal/jam/uiassets/uiassets_test.go`

**Interfaces:**
- Consumes: phase 5 Task 12's `/app/manual/` renderer: `uiassets.ManualBook() ([]byte, bool)` reads `manual/book.json`, and `appui.manualTree` serves it at `GET /app/manual/book.json` (and its files at `/app/manual/files/`), which phase 5's `ManualApp` fetches.
- Produces: the embed file `internal/jam/uiassets/manual/book.json` (phase 5's name), holding the body of `GET /books-export/cove/help` verbatim. `scripts/manual.sh` writes it (Task 3). `manualBuilt(m fs.FS) bool` and `uiassets.ManualBuilt() bool` are true only when `book.json` is present: no build writes a protophor `index.html` after this PR, so phase 5's "`index.html` or `book.json`" narrows to `book.json`. The title bar's `Manual` flag follows. `help.json` is only the release asset's name (Task 4).

- [ ] **Step 1: Write the failing tests.** In `internal/jam/appui/manual_test.go`:

```go
func TestManualBuiltFromHelpExport(t *testing.T) {
	if !manualBuilt(fstest.MapFS{"book.json": {Data: []byte(`{"pages":[]}`)}}) {
		t.Error("book.json present: want built")
	}
	if manualBuilt(fstest.MapFS{"index.html": {Data: []byte("<html>")}}) {
		t.Error("only a protophor build's index.html: want not built")
	}
}
```

  In `internal/jam/uiassets/uiassets_test.go`, pin that `ManualBook` reads the file `manual.sh` writes (swap the package's `manual` FS for the test, and restore it with `t.Cleanup`):

```go
// ManualBook reads book.json, the name scripts/manual.sh writes
// (manual.test.sh pins the script's side).
func TestManualBookReadsTheExportName(t *testing.T) {
	old := manual
	t.Cleanup(func() { manual = old })
	manual = fstest.MapFS{"book.json": {Data: []byte(`{"pages":[{"id":"p1"}]}`)}}
	if b, ok := ManualBook(); !ok || string(b) != `{"pages":[{"id":"p1"}]}` {
		t.Fatalf("ManualBook() = %q, %v", b, ok)
	}
	if !ManualBuilt() {
		t.Error("ManualBuilt() = false with book.json")
	}
	manual = fstest.MapFS{"index.html": {Data: []byte("<html>")}}
	if ManualBuilt() {
		t.Error("ManualBuilt() = true with only index.html")
	}
}
```

Rewrite the fixtures in `TestManualNotBuilt`, `TestManualCSP` and `TestManualPaths` (and `mux_test.go`'s manual fixtures) from `jam/released/index.html` to `book.json`, keeping their assertions on status codes and the CSP header. Phase 5's `TestManualFallsBackToTheStaticSite` becomes "no `book.json` → the not-built page".

- [ ] **Step 2: Run them.** `go test ./internal/jam/appui ./internal/jam/uiassets -run Manual`. Expected: FAIL on the `index.html`-only cases (phase 5 counts `index.html` as built).
- [ ] **Step 3: Implement.** `manualBuilt` stats only `book.json`. `uiassets.ManualBuilt` does the same. The comments say what `manual/` holds (the help book's export, `book.json`) and that `scripts/manual.sh` writes it.
- [ ] **Step 4: Run it.** `go test ./internal/jam/appui ./internal/jam/uiassets`. Expected: PASS.
- [ ] **Step 5: Commit.** `git commit -m "appui: the embedded manual is only the help export (book.json)"`

### Task 3: `scripts/manual.sh` fetches the export

**Files:**
- Rewrite: `scripts/manual.sh`
- Create: `scripts/manual.test.sh`
- Modify: `scripts/build.sh:38-40` (comment: no npm needed for the manual), `justfile` (add `test-manual: bash scripts/manual.test.sh`), `.github/workflows/gate.yml` (go leg: step "manual script test", `bash scripts/manual.test.sh`, after "release legs test")

**Interfaces:**
- Consumes: `GET /books-export/{project}/{book}`, which returns `{book, pages: []tree.Page, files: {path: base64}}`.
- Produces: `manual.sh` reads these environment variables:
  - `MANUAL_EXPORT_URL`: the export's URL. `file://` works, which the test uses.
  - `MANUAL_REQUIRED=1`: a missing URL, failed fetch, or invalid export exits 1.
  - `MANUAL_OUT`: the output dir. Default `$root/internal/jam/uiassets/manual`.

  It writes `$MANUAL_OUT/book.json` (the name phase 5's `uiassets.ManualBook` reads, Task 2) and keeps `.keep`. It swaps through `$out.tmp` and `$out.old` as today.

- [ ] **Step 1: Write the failing test** `scripts/manual.test.sh`, in `pr-body.test.sh`'s style (`ok`, `bad`, `assert_eq`, `assert_contains`, temp dir, `trap`). Each case runs `bash scripts/manual.sh` with `MANUAL_OUT="$WORK/out"`, where `$WORK/out/.keep` exists. Fixtures are written with heredocs:
  - `good.json`: two pages, one with a `table` and an `image`, no internal content.
  - `leak-block.json`: a node of type `internal`.
  - `leak-phrase.json`: a text node with mark `internal_phrase`.
  - `leak-page.json`: a page whose `front` has `{"key":"internal","value":"true"}`.
  - `empty.json`: `{"pages":[]}`.
  - `bad.json`: `not json`.

  Cases and assertions:
  - "fetches the export": with `MANUAL_EXPORT_URL=file://$WORK/good.json`, the exit is 0, `out/book.json` is byte-identical to `good.json`, and `out/.keep` exists.
  - "no URL, snapshot": with the URL unset and `MANUAL_REQUIRED` unset, the exit is 0, stderr contains `manual: no MANUAL_EXPORT_URL; embedding no manual`, `out/` holds only `.keep`, and a `book.json` left by an earlier run is gone.
  - "no URL, release": with `MANUAL_REQUIRED=1`, the exit is 1, stderr contains `MANUAL_EXPORT_URL`, and `out/` is unchanged.
  - "fetch fails": with a URL `file://$WORK/missing.json`, the exit is 0 with a warning and only `.keep` when not required. When required, the exit is 1 and `out/` is unchanged.
  - "bad export": `bad.json` and `empty.json` each exit 1 when required, and exit 0 with only `.keep` and a warning naming the reason when not.
  - "leak": each `leak-*.json` exits 1 **whether or not required**. Stderr contains `team-only content`, and `out/` is unchanged.
  - "wiring": `.goreleaser.yaml` still runs `bash scripts/manual.sh`, and `scripts/manual.sh` no longer mentions `npm` or `manual-books.sh`.
  - "the name the server reads": `internal/jam/uiassets/uiassets.go` contains `"book.json"` (what `ManualBook` and `ManualBuilt` stat), and a default run (no `MANUAL_OUT`) targets `internal/jam/uiassets/manual/book.json` (check with `grep -F 'internal/jam/uiassets/manual' scripts/manual.sh` and `grep -F 'book.json' scripts/manual.sh`). `TestManualBookReadsTheExportName` (Task 2) pins the Go side.
- [ ] **Step 2: Run it.** `bash scripts/manual.test.sh`. Expected: FAIL. Today's script needs npm and runs `manual-books.sh`.
- [ ] **Step 3: Rewrite `scripts/manual.sh`.** Steps in order:
  1. When `MANUAL_EXPORT_URL` is unset, write an empty manual (only `.keep`) and warn, or exit 1 if required.
  2. Fetch with `curl -fsS --retry 3 -o "$tmp/book.json"`.
  3. Validate with `jq -e '.pages | type == "array" and length > 0'`.
  4. Run the leak check (below), which exits 1 even when the manual isn't required.
  5. Copy `.keep`, then swap into place.

  The header comment says what the script embeds, where it comes from, and its variables. Leak check (the one non-obvious line):

```bash
jq -e '[.pages[] | (.front // [])[] | select(.key == "internal" and .value == "true")] + [.. | objects | select(.type == "internal" or .type == "internal_phrase")] | length == 0' "$tmp/book.json" >/dev/null
```

- [ ] **Step 4: Run it.** `bash scripts/manual.test.sh && STRICT=1 ./scripts/lint.sh`. Expected: all ok, and lint clean.
- [ ] **Step 5: Commit.** `git commit -m "scripts/manual.sh: embed the help book from Jam's export"`

### Task 4: Release wiring

**Files:**
- Modify: `.github/workflows/release.yml`:
  - l.249-252: drop `third_party/protophor/package-lock.json` from the cache paths.
  - l.271-276, "Build binaries (PR — no publish)": add env `MANUAL_EXPORT_URL: ${{ vars.JAM_URL && format('{0}/books-export/cove/help', vars.JAM_URL) || '' }}`.
  - l.287-292, "Build binaries (release)": add the same `MANUAL_EXPORT_URL`, plus `MANUAL_REQUIRED: "1"`.
  - "Publish release": delete the `sed -i 's#/jam/next/#/jam/released/#g'` line and its comment. Add `cp internal/jam/uiassets/manual/book.json dist/help.json` before `gh release create` (the embed is `book.json`; the asset is named `help.json`), and add `dist/help.json` to its asset list.
- Modify: `.github/release-filters.yml:13-14`: delete the `third_party/protophor/**` and `protophor.yml` lines.
- Test: `scripts/manual.test.sh` (wiring cases)

**Interfaces:**
- Produces: each release carries the asset `help.json`, the export it embedded. PR 6c's release PR body diffs against it.

- [ ] **Step 1: Write the failing wiring assertions** in `scripts/manual.test.sh`:
  - `release.yml`'s release goreleaser step sets `MANUAL_REQUIRED: "1"`. Find it with `sed -n '/Build binaries (release)/,/^      - /p'`.
  - Both goreleaser steps set `MANUAL_EXPORT_URL`.
  - `gh release create` lists `dist/help.json`, and the step copies it from `internal/jam/uiassets/manual/book.json`.
  - `release.yml` has no `/jam/released/` sed and no `third_party/protophor`.
  - `release-filters.yml` has no `protophor`.
- [ ] **Step 2: Run it.** `bash scripts/manual.test.sh`. Expected: FAIL on the wiring cases.
- [ ] **Step 3: Edit the workflow and filters** as listed under Files.
- [ ] **Step 4: Run it.** `bash scripts/manual.test.sh && bash scripts/jam-image.test.sh`. Expected: PASS. `jam-image.test.sh` also greps `release.yml` and must stay green.
- [ ] **Step 5: Commit.** `git commit -m "release: fetch the help export at the cut and attach it"`

### Task 5: Docs request for PR 6b

- [ ] **Step 1:** On PR 6b's work item, write a request changing:
  - `manual.md`: the built-in manual is cove's help book, exported from Jam at release. `scripts/manual.sh` fetches it, and snapshot builds embed none. The binary embeds it as `manual/book.json`, and the release attaches the same file as `help.json`.
  - `web-app.md`: `/app/manual/` renders the embedded `book.json` with the Books view's renderer, and shows the not-built page when there is none (no static-site fallback).
  - `DEVELOPMENT.md`: the release needs repository variable `JAM_URL`, and `just build` without it embeds no manual.
  - `protophor.md`: the customer build row goes from "Cove's builds of its books".

---

## PR 6c: The release PR body from Jam

### Task 6: `pr-body.sh` lists help changes from two exports

**Files:**
- Modify: `scripts/release/pr-body.sh`
- Test: `scripts/release/pr-body.test.sh`

**Interfaces:**
- Consumes: the release asset `help.json` (Task 4) and the live export.
- Produces: `pr-body.sh <base> <head> <legs-json>`, unchanged arguments. New environment:
  - `HELP_BEFORE`: path to the last release's export.
  - `HELP_AFTER`: path to Jam's current export.
  - `HELP_LINK`: the Books view's base for the help book, e.g. `$JAM_URL/app/user/p/cove/books/help`. Unset means no links.

  `MANUAL_SITE` and the git-diff of `manual/` and `metafore/books/help/` go.

- [ ] **Step 1: Rewrite the test's users-section cases.** Keep the empty-output, legs and merged cases. Delete the Antora and Markdown-manual cases (l.60-113). Fixtures are export JSON written with heredocs. Pages are keyed by `id`, with `path`, `title`, `front` and `doc`. Cases:
  - before {p1 `start.md` "Start", p2 `projects/old.md` "Old"}, after {p1 with a changed `doc`, p3 `projects/new.md` "New"}, `HELP_LINK=https://jam.test/app/user/p/cove/books/help`:
    - `assert_contains` `- changed: [Start](https://jam.test/app/user/p/cove/books/help/start)`
    - `assert_contains` `- new: [New](https://jam.test/app/user/p/cove/books/help/projects/new)`
    - `assert_contains` `- removed: Old`
    - `assert_lacks` `No user-visible changes.`
    - the lines come in path order.
  - p1 moved to `begin.md` with the same doc: `- changed: [Start](…/begin)`. A move is a change, linked at the new path.
  - Identical exports, apart from key order inside objects: `No user-visible changes.` Compare with `jq -S`.
  - `HELP_BEFORE` unset, or naming a missing file: `The help book's changes aren't known: no export from the last release.` Never `No user-visible changes.`
  - `HELP_AFTER` missing: `The help book's changes aren't known: Jam's export couldn't be read.`
  - `HELP_LINK` unset: `- new: New`, with no link.
- [ ] **Step 2: Run it.** `bash scripts/release/pr-body.test.sh`. Expected: FAIL.
- [ ] **Step 3: Implement.** Read both exports into `{id: {path, title, doc, front}}` maps with `jq`. Emit new, removed and changed lines sorted by the page's path (the after path, or the before path for a removed page). Keep the "What it rebuilds" and "Merged" sections unchanged. Update the header comment.
- [ ] **Step 4: Run it.** `bash scripts/release/pr-body.test.sh && STRICT=1 ./scripts/lint.sh`. Expected: PASS.
- [ ] **Step 5: Commit.** `git commit -m "release: the release PR lists help changes from Jam's exports"`

### Task 7: `release-pr.yml` fetches both exports

**Files:**
- Modify: `.github/workflows/release-pr.yml`:
  - Header comment: help changes come from Jam's export against the last release's `help.json`.
  - l.36,44: the comment links become "DEVELOPMENT.md (architecture book), First-time setup".
  - New step "Help exports", before "Create, update or close the release PR".
- Test: `scripts/release/pr-body.test.sh` (wiring)

- [ ] **Step 1: Write the failing wiring assertions** in `pr-body.test.sh`:
  - `release-pr.yml` runs `gh release download` with `--pattern help.json`.
  - It curls `/books-export/cove/help`.
  - It passes `HELP_BEFORE`, `HELP_AFTER` and `HELP_LINK` to `pr-body.sh`.
  - It has no `metafore/`.
- [ ] **Step 2: Run it.** Expected: FAIL.
- [ ] **Step 3: Add the step:**
  - `gh release download --pattern help.json --output "$RUNNER_TEMP/help-before.json" || true` (latest release).
  - `curl -fsS "$JAM_URL/books-export/cove/help" -o "$RUNNER_TEMP/help-after.json" || true`, with `JAM_URL: ${{ vars.JAM_URL }}`.
  - Then set `HELP_BEFORE`, `HELP_AFTER` and `HELP_LINK: ${{ vars.JAM_URL }}/app/user/p/cove/books/help` on the body step.
- [ ] **Step 4: Run it.** `bash scripts/release/pr-body.test.sh`. Expected: PASS.
- [ ] **Step 5: Commit.** `git commit -m "release-pr: help exports for the release PR body"`

### Task 8: Docs request for PR 6c

- [ ] **Step 1:** On PR 6c's work item, change `DEVELOPMENT.md`'s release section. The release PR's "What changes for users" diffs Jam's help export against the last release's `help.json`, and links into cove's Books view. The release notes keep those links as they are.

---

## PR 6d: Every project on the block model

This PR comes right after the release work and before every removal (6e–6i). Until it ships, a project other than cove that is still on marks keeps its copy, `book_export`, `book_import` and merge following; after it, every project with a book set is on the block model at the next start (or logged and read-only if its conversion fails), so the removals take nothing from a project that still uses it. Cove's manual rollback (Task 1) is possible only until this PR is deployed, so finish Task 1's Step 5 first.

### Task 9: Switch the remaining projects when Jam starts

**Files:**
- Create: `internal/jam/books_switch_all.go`
- Test: `internal/jam/books_switch_all_test.go`
- Modify: `cmd/jam/main.go`, after phase 3's `booksSwitch` is built next to `bookRequests` (right after the `ConvertBooks` call, so a project an older release left in protophor's format is converted to marks first and then switched in the same start; 6i deletes `ConvertBooks` and leaves this call): `if err := booksSwitch.SwitchRemaining(context.Background()); err != nil { log.Error(...) }`. Not fatal.

**Interfaces:**
- Consumes: `TreeStore.Model`, the projects list (`Store.ListProjects` or its equivalent in `internal/jam/store.go`), and phase 3's one-project switch: `(*BooksSwitch).Switch(ctx, project, apply bool) (TreeSwitchReport, error)`, `ErrSwitchProblems`, `books.ErrModel`, `books.ErrNotFound`.
- Produces: `func (s *BooksSwitch) SwitchRemaining(ctx context.Context) error`. For every project whose `Model` is `"marks"` and that has a book set, it calls `s.Switch(ctx, p, true)`. `books.ErrModel` means the project is already on trees (switched since the list was read): skip it quietly. `books.ErrNotFound` means no book set: skip it. `ErrSwitchProblems`, or any other error, is logged at error level with the project and the report's `Problems` (codes and pages), and the loop goes on. The method returns an error only when it can't list projects. `Switch` takes each project's books lock and publishes the `signal.SourceBooks` signal itself, so `SwitchRemaining` does neither.

- [ ] **Step 1: Write the failing tests**

```go
func TestSwitchRemainingSwitchesEveryMarksProject(t *testing.T) {
	// books.Mem with three projects: acme (marks, one page, one open request), beta (tree already), gamma (no book set)
	// BooksSwitch.SwitchRemaining → acme Model == "tree", its open request is a TreeRequest with the same ID, Unit and State;
	// beta unchanged (as-is revision same); gamma has no book set; one books signal, for acme
}

func TestSwitchRemainingKeepsGoingPastAFailure(t *testing.T) {
	// acme's page fails the round-trip check (a Markdown construct FromMarkdown reports as an error problem);
	// beta converts fine
	// SwitchRemaining returns nil; acme Model == "marks"; beta Model == "tree";
	// the log (slog test handler) has an error record naming acme and the problem code from TreeSwitchReport.Problems
	// a tree route on acme answers 409 "this project's books aren't on the block model yet"
}

func TestSwitchRemainingIsIdempotent(t *testing.T) {
	// run twice; the second run switches nothing and publishes no signal
}
```

- [ ] **Step 2: Run it.** `go test ./internal/jam -run SwitchRemaining`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement `SwitchRemaining`** in `books_switch_all.go`, as a loop over `Switch`. Don't take the books lock around it: `Switch` takes it, and a second take would wait out the context.
- [ ] **Step 4: Run it.** `go test ./internal/jam ./cmd/jam`. Expected: PASS.
- [ ] **Step 5: Commit.** `git commit -m "books: switch every remaining project to the block model at startup"`
- [ ] **Step 6: Docs request.** On PR 6d's work item, `books.md`: Jam moves any project still on the old model when it starts. A project whose conversion fails stays read-only, and an operator retries it with `jam books switch --project p --apply` once fixed. A switched project can no longer be rolled back to the old model (a rollback would be undone at the next start).

---

## PR 6e: Gate and tooling off the book files

Deletes the CI and local tooling that read `metafore/` or build it with protophor. It leaves `third_party/protophor/` and its pin checks for PR 6i, because Go tests still read its fixtures.

### Task 10: Remove the books gate jobs, the team site, Vale and the round trip

**Files:**
- Delete:
  - `.github/workflows/manual-site.yml`
  - `scripts/manual-books.sh`, `scripts/manual-books.test.sh`, `scripts/manual-browser.sh`
  - `scripts/vale.sh`, `scripts/vale.test.sh`, `.vale.ini`, `styles/`, `standards/` (its only users are Vale, the diagrams browser and the Antora extensions)
  - `scripts/books-roundtrip-check.sh`, `scripts/books-roundtrip-check.test.sh`
  - `web/app/scripts/books-roundtrip.ts`, `web/app/scripts/books-roundtrip-compare.ts`, `web/app/scripts/books-roundtrip-compare.test.ts`
  - `protophor.yml`
- Modify: `.github/workflows/gate.yml`:
  - Delete the `books` output, the `books` filter and the whole `books` job.
  - Remove `books` from `gate.needs`, and `BOOKS_LEG` from its env, echo, loop and final test.
  - Web leg: delete the steps "standards copy", "customer manual", "books prose (Vale)", "Vale wiring test", "books verify" (PR 6f removes the command, but no copy changes after 6a) and "Markdown books build test".
  - Filters: drop `standards/**`, `styles/**`, `.vale.ini` and `protophor.yml` from `rest` and `web`. Keep `metafore/**` and `go_reads` until 6f.
  - Rewrite the comment above the legs to name two legs.
- Modify: `web/app/package.json` (drop the `books-roundtrip` script)
- Modify: `justfile`:
  - Delete the recipes `manual`, `manual-site`, `books-roundtrip`, `books-roundtrip-check`, `test-books-roundtrip-check`, `books-roundtrip-write`, `vale`, `test-vale`, `manual-check`, `test-manual-books` and `standards-check`.
  - Keep `request` until 6i.
  - `manual-shot`'s comment: shoot into a temp file, then add it to the help book with a request's `add-file` edit.
- Modify: `scripts/manual-shot.sh` (same comment change)
- Modify: `.gitignore`: delete `/manual/build/`, `/.vale/` and its note, and `/.specboard/` and its note.

- [ ] **Step 1: Verify nothing else calls what goes.** Run `grep -rnE 'manual-books\.sh|manual-browser|vale\.sh|\.vale\.ini|books-roundtrip|standards/|protophor\.yml' --exclude-dir=node_modules --exclude-dir=third_party --exclude-dir=docs --exclude-dir=metafore --exclude-dir=testdata .`. Expected: hits only in the files listed above. (`testdata` is excluded because `internal/books/anchors/testdata/convert/cove-metafore.json`, a snapshot of the books that stays, quotes `standards/` paths in page text.)
- [ ] **Step 2: Delete and edit** as listed under Files.
- [ ] **Step 3: Verify.**
  - Run `STRICT=1 ./scripts/lint.sh`, `bash scripts/manual.test.sh`, `bash scripts/release/pr-body.test.sh` and `(cd web/app && npm run check)`. Expected: all pass.
  - Rerun the grep from Step 1. Expected: no hits.
  - If `actionlint` is installed, run `actionlint .github/workflows/gate.yml`. Otherwise run `python3 -c 'import yaml,sys; yaml.safe_load(open(".github/workflows/gate.yml"))'`. Expected: no output.
- [ ] **Step 4: Commit.** `git commit -m "gate: drop the books leg, Vale, the team site and the MDXEditor round trip"`
- [ ] **Step 5: Operator follow-up (outside the repository).** Delete secret `CLOUDFLARE_API_TOKEN` and variable `CLOUDFLARE_ACCOUNT_ID`, the Cloudflare Pages project `aethons-tools-jam`, and its Access policy.
- [ ] **Step 6: Docs request.** On PR 6e's work item:
  - Remove `manual-books.md`, `manual-vale.md` and `manual-mdxeditor.md` with `remove-page`, and drop their nav entries and `INDEX.md` rows. `decisions/0003-markdown-books.md` stays: it is a decision record, and records are kept as history. Add one line under its status saying the books moved into Jam (the block model spec), and drop any link from it to a removed page. (AGENTS.md cites a `markdown-books.md` "Auditing the architecture book" page that doesn't exist; Task 13's rewrite drops that line.)
  - `DEVELOPMENT.md`: the gate has two legs, go and web, and no books checks.
  - `manual.md`: no team site. Screenshots go in through `add-file`.
  - `protophor.md`: `protophor.yml` and the team site are gone.

---

## PR 6f: The git copy out of the repository

### Task 11: The credentials example test gets its own fixture

**Files:**
- Create: `internal/usersecret/testdata/credentials-example.yml` (the `minters:` + `credentials:` example, copied from `metafore/books/architecture/usage/jam/credentials.md`'s yaml fence)
- Modify: `internal/usersecret/doc_example_test.go`

- [ ] **Step 1: Write the failing test.** Replace `TestCredentialsDocExampleLoads` with `TestCredentialsExampleLoads`. It reads `testdata/credentials-example.yml`, requires both `minters:` and `credentials:`, and calls `LoadFlat` on it: `if _, err := LoadFlat(p); err != nil { t.Fatal(err) }`. Delete `yamlBlocks`. The doc comment says the architecture book's `usage/jam/credentials.md` shows this same example.
- [ ] **Step 2: Run it.** `go test ./internal/usersecret -run CredentialsExample`. Expected: FAIL (no fixture).
- [ ] **Step 3: Add the fixture.**
- [ ] **Step 4: Run it.** Expected: PASS.
- [ ] **Step 5: Commit.** `git commit -m "usersecret: the credentials example test reads its own fixture"`

### Task 12: Remove `jam books verify`

**Files:**
- Delete: `cmd/jam/books_verify.go`, `cmd/jam/books_verify_test.go`, after moving phase 3's `cmdBooks` dispatch (`books_verify.go:18-29`) and `TestBooksCommand` into `cmd/jam/books_tree.go` and `books_tree_test.go`
- Modify: `cmd/jam/main.go:177` (the `books` entry's `Brief`: `switch|put-book`). The `books` command stays for phase 3's `jam books switch` and `jam books put-book`, which Task 1's rerun and Task 9's retries need.
- Test: `cmd/jam/books_tree_test.go`

- [ ] **Step 1: Write the failing test**

```go
// jam books verify is gone with the books' git copy (books-copy.md);
// switch and put-book stay.
func TestBooksVerifyGone(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"books", "verify"}, func(string) string { return "" }, &out, &errb); code != 2 {
		t.Fatalf("jam books verify = %d, stdout %q; want 2 (usage)", code, out.String())
	}
	if !strings.Contains(errb.String(), "expected switch|put-book") {
		t.Errorf("stderr %q: want the usage naming switch|put-book", errb.String())
	}
}
```

- [ ] **Step 2: Run it.** `go test ./cmd/jam -run BooksVerifyGone`. Expected: FAIL.
- [ ] **Step 3: Delete** `verify`, its file and its tests; `cmdBooks` (moved) answers `expected switch|put-book`. `TestBooksCommand`'s usage wants follow. `internal/books/manifest.go` stays until 6h.
- [ ] **Step 4: Run it.** `go test ./cmd/jam`. Expected: PASS, including `TestBooksSwitchCommand` and `TestBooksPutBookCommand`.
- [ ] **Step 5: Commit.** `git commit -m "jam: remove books verify"`

### Task 13: Delete `metafore/`, and rewrite `AGENTS.md`

**Files:**
- Delete: `metafore/` (the whole tree)
- Rewrite: `AGENTS.md` (`CLAUDE.md` stays `@AGENTS.md`)
- Modify: `renamed_test.go:48-51,58` (drop the `metafore/books/...` entries)
- Modify: `.github/workflows/gate.yml`:
  - Drop the `go_reads` filter and its use in the `go` output.
  - Drop `'!metafore/books/**'` from `rest`, and `metafore/**`, `cmd/jam/**` and `internal/books/**` (with their comment) from `web`.
- Modify comment links that name `metafore/books/...` in: `justfile:131-134,312`, `scripts/lint.sh:47`, `scripts/app.sh:5`, `scripts/release/release-exists.sh:4`, `tygo.yaml:1`, `renovate.json:86`, `web/app/package.json` "description". The form is `<page>.md (architecture book)`.

- [ ] **Step 1: Write the `AGENTS.md` rewrite.** It must say:
  - **Start here** with `book_read("architecture/OVERVIEW.md")`, and route from `book_read("architecture/INDEX.md")`. The architecture and help books live in Jam and are read with the book tools (`book_pages`, `book_read`). There is no copy in the repository and no team site.
  - **Docs rule.** No task is complete until its docs are updated. A docs change is a Jam request on the PR's work item: `request_create`, then `request_edit` (edits by node id, or a whole page with its `{#n…}` tags), then `request_propose`. It lands when the work item is done. A change a Jam user can see also changes its page in the help book. If a page goes stale and no request covers it, ask the editor (`j.editor`).
  - Remove the team site, docs-audit flags, `markdown-books.md`, `jam books verify`, `.manifest`, `book_export` and `books-copy.md` lines.
  - Each `metafore/books/architecture/X.md` link becomes "the architecture book's `X.md` (`book_read`)", including `DEVELOPMENT.md#a-fast-local-test-loop` and the package map in `OVERVIEW.md`.
  - The sandbox-payload, merging, `just`, TDD, hardening, secrets, toolchain and design-history paragraphs stay as they are.
- [ ] **Step 2: Delete `metafore/` and edit the files listed above.**
- [ ] **Step 3: Verify.**
  - `go test ./...` and `STRICT=1 ./scripts/lint.sh` pass.
  - `git grep -n 'metafore/' -- ':!docs/' ':!*.go' ':!internal/books/anchors/testdata/' ':!web/app/src/'` prints nothing. Go comments and the web app are 6j and 6k's sweep. The anchors testdata snapshot stays.
  - `git grep -n 'metafore/books' AGENTS.md` prints nothing.
- [ ] **Step 4: Commit.** `git commit -m "remove metafore/: the books live in Jam; AGENTS.md points at the book tools"`
- [ ] **Step 5: Docs request.** On PR 6f's work item:
  - `OVERVIEW.md` and `DEVELOPMENT.md`: coding sessions read the books with `book_read`, and the repository holds no copy.
  - `books-copy.md`: cove's copy is gone from the repository.
  - `help/commands/jam/command-syntax.md`: drop `jam books verify`.

---

## PR 6g: Landing without git

Removes build-PR-merge landing and manifest following. Unit done becomes the only trigger (spec, "Conflicts and landing"). From 6a until this PR, phase 4's Task 10 already skips merge checks and manifest following on a tree project, so PR 6f's deletion of every `.manifest` reaches no follower; this PR deletes that dead code. `BooksExport` and `GitHubCommits`' non-merge methods stay until 6h.

### Task 14: Unit done is the only landing trigger

**Files:**
- Delete: `internal/jam/books_apply_merge.go`, `internal/jam/books_apply_merge_test.go`
- Modify: `internal/jam/books_requests.go`:
  - Delete the fields `Repos`, `Health`, `Backstop`, `merges`, `follows`, `branches`, `waiting` and `following` (l.29-55).
  - Delete the copy refusal in `apply` (l.538-540), `requestPaths` (l.575), `copiedBooks` (l.602), the `BookRequestError.copied` field (l.120) and its uses, and the copy early-return in `applyDone` (l.832).
  - In `WatchUnits` (l.870), delete the `SourceGitHub` subscription, `pushQueue`, `workPushes` and `pushed`.
  - In `workUnits`, delete `sweepMerges` and its timer.
  - In `unitChanged`, delete the `unitMerges` call (l.1054).
- Modify: `cmd/jam/main.go:2309` (drop `Repos: ghCommits`), `:2459` (drop the `Health`/`Backstop` line). `ghCommits` stays for the import until 6h.
- Test: `internal/jam/books_requests_test.go`

**Interfaces:**
- Produces: `BookRequests` with no git fields. `WatchUnits(ctx, bus)` subscribes to `signal.SourceUnit` only.

- [ ] **Step 1: Write the failing tests.** Replace `TestBookRequestUnitDoneQuietForACopy` (l.595) with:

```go
// A request in a book that once had a generated copy lands on unit done
// like any other (books-lifecycle.md, "Applying").
func TestBookRequestUnitDoneAppliesACopiedBook(t *testing.T) {
	f := newReqFixture(t)
	// set acme's Books.Copies["help"], create, approve, then mark ACME-7 done
	// ...
	if got := f.request("ACME-7").State; got != books.Applied { t.Fatalf("state %s, want applied", got) }
}

// A github push applies nothing and isn't subscribed to.
func TestBookRequestWatchUnitsIgnoresPushes(t *testing.T) {
	// start WatchUnits on signaltest.Bus(t); publish a SourceGitHub push for acme's repo
	// assert no request changed state and the bus has no SourceGitHub subscriber
}
```

  Use `newReqFixture`, `f.create`, `f.do` and `f.ok`. Add `f.request(id)` as a helper if none exists.
- [ ] **Step 2: Run it.** `go test ./internal/jam -run 'BookRequestUnitDoneAppliesACopiedBook|BookRequestWatchUnitsIgnoresPushes'`. Expected: FAIL. Today the copy check returns early, and WatchUnits subscribes to pushes.
- [ ] **Step 3: Delete** as listed under Files.
- [ ] **Step 4: Run it.** `go test ./internal/jam ./cmd/jam`. Expected: PASS, including `TestBookRequestUnitDone`, `TestBookRequestWatchUnits`, `TestBookRequestWatchUnitsAfterARestart` and `TestBookRequestApproveStartedUnit`.
- [ ] **Step 5: Commit.** `git commit -m "books: unit done is the only landing; drop merge following"`

### Task 15: Drop `copy_cursors`

**Files:**
- Create: `internal/jam/migrations/00NN_books_drop_copy_cursors.sql`, with the header `-- Manifest following is gone (books-lifecycle.md, "Applying"): drop each book set's copy cursors.` followed by `ALTER TABLE book_sets DROP COLUMN copy_cursors;`
- Modify:
  - `internal/books/books.go:246-250` (`Reader.CopyCursor`) and `:319-321` (`Store.SetCopyCursor`)
  - `internal/books/mem.go:334-357` (`cursors`)
  - `internal/jam/pgstore_books.go:627-649`
  - `internal/books/bookstest/writes.go:142-143,499-516`

- [ ] **Step 1: Delete the contract test** for cursors in `bookstest/writes.go`, the interface methods, and both implementations.
- [ ] **Step 2: Add the migration.**
- [ ] **Step 3: Verify.** `go test ./internal/books/... ./internal/jam` passes. `go vet -tags integration ./internal/jam/...` compiles. The integration suite (`TestPgBookStore`) runs in CI's `store-integration.yml`.
- [ ] **Step 4: Commit.** `git commit -m "books: drop copy cursors"`

### Task 16: Docs request for PR 6g

- [ ] **Step 1:** On PR 6g's work item:
  - `books-lifecycle.md` "Applying": a request lands only when its unit is done. Delete "With a generated copy", merge checks and following.
  - `books-copy.md`: delete the "Following" and "Merge" sections.

---

## PR 6h: `book_export` and `book_import` out

### Task 17: Remove the export and the import

**Files:**
- Delete:
  - `internal/jam/squawks_books_export.go` and `squawks_books_import.go` (with `CommitChecker`, `BooksImport`, `GitHubCommits`), and their `_test.go` files
  - `cmd/jam-studio-agent/mcp_books_export.go`, `mcp_books_import.go`, and their tests
  - `internal/books/manifest.go`, `manifest_test.go`
  - `internal/books/bundle.go` and `bundle_test.go`, if `grep -rn 'books.Bundle\|ParseBundle' --include=*.go` shows only the import uses them
- Modify:
  - `internal/jam/squawks.go:99-101,272-275` (the `BooksRoutes.Import`/`Export` fields and cases)
  - `cmd/jam-studio-agent/mcp.go:725,729`
  - `internal/jam/setup_config.go:21` (drop `"book_export", "book_import"` from `IntercomTools`)
  - `internal/jam/testdata/setup/role.golden`, `studio.golden`
  - `cmd/jam/main.go:2305,2319-2329` (`ghCommits`, `booksImport`, `booksExport`, and the `BooksRoutes` fields)
  - `internal/jam/registry.go:316-325` (`ImportersFor`)
  - `internal/books/books.go`: `Store.ReplaceChecked`, whose only non-test caller was the import. Also delete it from `mem.go`, `pgstore_books.go` and `bookstest/view.go`.
  - `internal/jam/squawks_books_read_test.go:300-360` (`TestSquawksRoutesBooks`, `TestSquawksBooksOff`)
- Test: `internal/jam/squawks_books_read_test.go`, `cmd/jam-studio-agent/mcp_test.go` (`TestIntercomToolsMatchJam`), `internal/jam/setup_render_test.go` goldens

- [ ] **Step 1: Write the failing test**

```go
// book_export and book_import are gone with the git copy: their routes are
// unknown books routes.
func TestSquawksBooksExportImportGone(t *testing.T) {
	f := newSqFixture(t)
	f.h.SetBooks(&BooksRoutes{Read: &BookReader{Store: books.NewMem(anchors.StripMarks), Log: slog.New(slog.DiscardHandler)}})
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/squawks/books/export"}, {http.MethodPost, "/squawks/books/import"},
	} {
		if rec := f.do(c.method, c.path, f.ticket, "{}"); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404", c.method, c.path, rec.Code)
		}
	}
}
```

  Edit `TestSquawksRoutesBooks` to drop the `Import`/`Export` fields, the importers case and the `book_export` writer case. Edit `TestSquawksBooksOff` to drop the import and export rows.
- [ ] **Step 2: Run it.** `go test ./internal/jam -run 'SquawksBooks'`. Expected: FAIL to compile once the fields go, or 403/400 before.
- [ ] **Step 3: Delete and edit** as listed under Files. Regenerate the goldens with `go test ./internal/jam -run 'RoleSetupGolden|InstanceSetupGolden' -update-setup`, and review the diff: only `book_export, book_import` go.
- [ ] **Step 4: Run it.** `go test ./internal/jam/... ./internal/books/... ./cmd/...`. Expected: PASS, including `TestIntercomToolsMatchJam`.
- [ ] **Step 5: Commit.** `git commit -m "books: remove book_export and book_import"`

### Task 18: Retire `books.importers` and `books.copies`, with tolerant reads

**Files:**
- Modify:
  - `internal/jam/identity.go:483-503`: drop `ProjectBooks.Importers` and `ProjectBooks.Copies`, and delete `BookCopy`.
  - `internal/jam/config_files.go:724-768`: in `BooksFile`, `Importers` and `Copies` become `ignoredKey` (`yaml:"importers,omitempty"`, `yaml:"copies,omitempty"`). Drop them from `normalize`, delete `respellCopies` and its call at l.959.
  - `internal/jam/config_plan.go`: in `writeProject`'s loop (next to the `TeamSite` warning at l.731), warn `%s: books.importers: is ignored: Jam holds the books, and nothing imports them` and `%s: books.copies: is ignored: Jam holds the books, and nothing exports them`. Also edit `resolveBooks` (l.849) and `checkBooks` (l.943).
  - `internal/jam/config_export.go:263-264`.
  - `internal/jam/books_settings.go`: delete `copyBooks` and `normalizeBookCopies`, the copies checks in `booksProblems` and `prepareSetProjectBooks`, and the `internal/books` import if unused.
  - `internal/jam/adminui/books_edit.go`, `apitypes.go:400-431` (`Importers`, `Copies` and `BookCopyRow` go), `api_projects.go:79`, `api_projects_test.go:327-433`.
  - `internal/jam/storetest/registry.go:863-897`.
  - `internal/jam/config_plan_test.go:1125-1161` (the pinned `copies:`).
  - Web: `web/app/src/admin/projects/BooksPage.tsx` (the importers field, the `Copies` table and the copies problems), `ProjectPage.tsx:97` (the importers tile becomes a writers tile: `${noun(d.writers.length, "role")} writing books`), `fixtures.ts:12`, `books.test.tsx`, `web/app/src/shots/mocks.ts`, and the generated `web/app/src/admin/api/types.ts`.
- Test: `internal/jam/assistantspec_test.go` (next to `TestPlanProjectTeamSiteIgnored`), `internal/jam/identity_test.go`, `web/app/src/admin/projects/books.test.tsx`

- [ ] **Step 1: Write the failing tests**

```go
// books.importers and books.copies are ignored, whatever they hold: the plan
// warns and refuses nothing, Jam stores and exports neither, and a re-plan
// changes nothing.
func TestPlanProjectBooksRetiredKeysIgnored(t *testing.T) {
	for _, books := range []string{
		"books: {writers: [editor], importers: [editor], copies: {help: {repo: aethons-tools/cove, path: metafore/books/help}}}",
		"books: {writers: [editor], importers: [ghost], copies: {help: {repo: nope, path: ../x}}}",
		"books: {writers: [editor], copies: [an, old, value]}",
	} {
		// project.yml with role editor; planOn, applyPlan, ExportConfigTree, planOn again (as TestPlanProjectTeamSiteIgnored)
		// want warnings exactly the importers/copies lines present; no refusals; exported project.yml lacks "importers" and "copies"
		// and keeps "writers: [editor]"; the re-plan is all ConfigUnchanged
	}
}

// A project stored before the retirement still loads, its writers kept.
func TestProjectBooksRetiredFieldsDecode(t *testing.T) {
	var p Project
	raw := `{"id":"acme","books":{"importers":["x"],"writers":["w"],"copies":{"help":{"repo":"a/b","path":"p"}}}}`
	if err := json.Unmarshal([]byte(raw), &p); err != nil || !slices.Equal(p.Books.Writers, []string{"w"}) {
		t.Fatalf("decode = %v, writers %v", err, p.Books.Writers)
	}
}
```

  Web (`books.test.tsx`): `it("shows no importers or copies")` expects `screen.queryByText("Agents that import books")` and `queryByText("Copies")` to be null, and saving to post `{writers, reviewer, approvers}` only (MSW handler asserts the body keys).
- [ ] **Step 2: Run them.** `go test ./internal/jam -run 'RetiredKeysIgnored|RetiredFieldsDecode'` and `(cd web/app && npx vitest run src/admin/projects/books.test.tsx)`. Expected: FAIL. Today the plan refuses a bad copy and stores and exports both keys.
- [ ] **Step 3: Implement** as listed under Files. Then run `go generate ./internal/jam/userui/`.
- [ ] **Step 4: Run it.** `go test ./internal/jam/... && ./scripts/app-types-check.sh && (cd web/app && npm run check)`. Expected: PASS.
- [ ] **Step 5: Commit.** `git commit -m "config: retire books.importers and books.copies (read and ignored)"`
- [ ] **Step 6: Operator follow-up (jam-config).** Remove `importers:` and `copies:` from cove's `project.yml`. The plan's warnings stop.

### Task 19: Docs request for PR 6h

- [ ] **Step 1:** On PR 6h's work item:
  - Remove `books-copy.md` with `remove-page`, and drop its nav and `INDEX.md` rows.
  - `books.md`: no import or export. Books start with phase 3's book create.
  - `usage/jam/intercom.md`, the tool list (`:31-32`): drop `book_import` and its `POST /squawks/books/import` clause from the reading tools, and `book_export` and its `GET /squawks/books/export` clause and `books-copy` link from the writing tools.
  - `books-lifecycle.md` "Who may do what": no importers.
  - `config` pages that list `books:` keys: `importers` and `copies` are ignored, with a warning.
  - `help/projects/change-a-book.md`: confirm it has no export step.

---

## PR 6i: protophor's format and `third_party/protophor/`

The protophor-to-marks conversion ran once at startup (`ConvertBooks`). An installation upgrading from before it must first run a release that has it. The PR body says so.

### Task 20: Remove the protophor-format conversion

**Files:**
- Delete:
  - `internal/books/convert.go` (`NeedsConversion`, `ConvertSet`, `SameConverted`), `convert_test.go`
  - `internal/books/anchors/convert.go`, `convert_test.go`
  - `internal/books/anchors/protophor.go`, `protophor_test.go`
  - `internal/jam/books_convert.go` and its test
- Modify:
  - `cmd/jam/main.go:2315-2317` (the `ConvertBooks` call; `SwitchRemaining`'s call, added by 6d right after it, stays)
  - `internal/books/books.go:322-332` (`Store.Convert`)
  - `mem.go` (`Convert`, the `SameConverted` use at l.537)
  - `pgstore_books.go` (`Convert`, l.891)
  - `bookstest` (the Convert contract tests)
  - `internal/books/marks_to_tree_requests_test.go` (`TestMarksToTreeCoveSnapshot` covers `MarksToTree`, which stays, but builds its marks `Set` with `ConvertSet`)
- Create: `internal/books/testdata/cove-marks.json.gz`, the gzipped JSON of the marks `Set` that `coveSnapshot` builds today (`Map` nil)
- Then delete what the compiler and `deadcode` show is now unreachable in `anchors`: the protophor-anchor engine, `anchors.go`'s `FindAnchors`/`Strip*`/`EnclosedHash` and `request.go`'s `ParseRequest`/`Slot`/`FrontEntry`, if only the deleted code used them. Delete the tests that cover only deleted code: `TestMarkdownAnchorsMatchProtophor`, `TestParseRequestMatchesProtophor`, and `TestTreesMatchProtophor` when `Load` goes.

- [ ] **Step 0: Freeze the cove snapshot in marks format, before deleting anything.** While `ConvertSet` still exists, write the `Set` that `coveSnapshot(t)` builds to `internal/books/testdata/cove-marks.json.gz` once (a throwaway `go test` helper behind `-run` and an env var, deleted after use, or a few lines in a scratch `main`). Repoint `coveSnapshot` to read and unmarshal that file, with no call to `ConvertSet` and no read of the protophor-format tarball. Run `go test ./internal/books/ -run MarksToTreeCoveSnapshot`. Expected: PASS, with the same counts as before. Commit the fixture with the repointed test.
- [ ] **Step 1: Find the reach.**

```bash
go run golang.org/x/tools/cmd/deadcode@latest -test ./... | grep internal/books/anchors
```

  Run this after deleting the files above. If the module proxy is unreachable, delete candidates one at a time and run `go build ./... && go vet ./...` after each.
- [ ] **Step 2: Delete** the files and declarations it lists. Keep whatever `internal/books/tree` (phase 1's parser use) and phase 3's conversion reach.
- [ ] **Step 3: Verify.** `go test ./...` passes. `git grep -n 'ConvertBooks\|NeedsConversion\|SameConverted\|ProtophorBooks' -- '*.go'` prints nothing.
- [ ] **Step 4: Commit.** `git commit -m "books: remove the protophor-format conversion"`

### Task 21: Move the Go fixtures, then delete `third_party/protophor/`

**Files:**
- Create: `internal/books/anchors/testdata/fixtures/<name>/`, copied from `third_party/protophor/bookbuild/test/<name>/`, only for the `fixtureTrees` (`golden_test.go:25`) a remaining test still reads
- Create: `internal/jam/testdata/books-overlay/`, copied from `third_party/protophor/bookbuild/test/fixture-requests-overlay/`, for `squawks_books_read_test.go:27` (`overlayFixture`; PR 6k deletes it with the marks `book_read`)
- Modify: `internal/books/anchors/golden_test.go:23` (`const fixtures = "testdata/fixtures"`), `internal/jam/squawks_books_read_test.go:27`
- Delete:
  - `third_party/protophor/`, `internal/books/anchors/testdata/gen.mjs`, `inlines.mjs` and `tree.mjs`. They regenerate goldens from protophor's JS, and the goldens stay as reviewed files.
  - `scripts/protophor-check.sh`, `scripts/protophor-pin.sh`, `scripts/protophor-pin.test.sh`
  - `justfile` recipes `protophor-check`, `test-protophor-pin` and `request`
- Modify:
  - `.github/workflows/gate.yml`: delete the steps "protophor copy" and "protophor pin test". Drop `third_party/protophor/package-lock.json` from the web leg's cache paths and `third_party/protophor/**` from the `web` filter.
  - `renovate.json:12-15`: delete the `third_party/**` rule.
  - `.gitignore:57-59`.
  - `web/app/src/books/render/tree.ts:3`: comment.

- [ ] **Step 1: Repoint and copy.** Run `go test ./internal/books/anchors ./internal/jam -run 'Tree|Golden|BookRead|Overlay'` with the new paths, before deleting. Expected: PASS.
- [ ] **Step 2: Delete** as listed under Files.
- [ ] **Step 3: Verify.**
  - `go test ./...`, `STRICT=1 ./scripts/lint.sh` and `(cd web/app && npm run check)` pass.
  - `git grep -n 'third_party/protophor\|protophor-check\|protophor-pin' -- ':!docs/'` prints nothing.
- [ ] **Step 4: Commit.** `git commit -m "remove third_party/protophor; its Go fixtures move to testdata"`

### Task 22: Docs request for PR 6i

- [ ] **Step 1:** On PR 6i's work item:
  - Remove `protophor.md` and `protophor-plugin.md` with `remove-page`, and drop their nav and `INDEX.md` rows.
  - `books-requests.md`: delete "From protophor's format".
  - `DEVELOPMENT.md`: drop `just request` and the pin.

---

## PR 6j: MDXEditor and the marks UI out

### Task 23: The Books view is tree-only

**Files:**
- Modify: `web/app/src/books/BooksPage.tsx` (delete the `model !== "tree"` branch and its marks `View`/`Page`), `web/app/src/books/api.ts` (marks queries), `web/app/src/books/version.ts` (`applyVersion`, `applyRequests`), `web/app/src/books/point.ts` (the line-range `pointLabel` form, if phase 5 kept it beside the node-id form), `web/app/src/status/StatusPage.tsx`, `status/BoardView.tsx`, `web/app/src/shots/mocks.ts` (marks fixtures)
- Delete: every module under `web/app/src/books/edit/` and `web/app/src/books/render/` that phase 5's tree view doesn't import. Expected to go:
  - `edit/`: `PageEditor.tsx`, `plugins.tsx`, `LockedBlock.tsx`, `TeamOnlyBlock.tsx`, `ChangeMarks.tsx`, `markdown.ts`, `markdown.test.ts`, `directives.test.ts`, `session.ts`, `session.test.ts`
  - `render/`: `apply.ts`, `overlay.ts`, `requests.ts`, `tree.ts`, `model.ts`, `render.test.ts`
- Modify: `web/app/package.json` and `package-lock.json`. Remove `@mdxeditor/editor`, and each of `remark-directive`, `remark-frontmatter`, `remark-definition-list`, `remark-gfm`, `remark-parse`, `remark-rehype`, `unified`, `rehype-slug`, `github-slugger`, `hast-util-raw`, `hast-util-to-jsx-runtime`, `vfile`, `yaml`, `@types/mdast`, `@types/hast` and `hast-util-to-html` that nothing imports any more. `react-markdown` stays (`admin/ui/MarkdownView.tsx`).
- Test: `web/app/src/books/BooksPage.test.tsx`

- [ ] **Step 1: Write the failing test.** In `BooksPage.test.tsx`, `it("renders a book with no marks-model code path")`: MSW answers `GET …/books` with `{model: "tree", …}`. The test expects the page title to render from `tree.Page`. A second `it` answers `{model: "marks"}` (no project can be there after 6d) and expects the view to show `This project's books are being moved; try again shortly.` rather than the marks view. Delete the marks-view tests.
- [ ] **Step 2: Run it.** `(cd web/app && npx vitest run src/books)`. Expected: FAIL on the second case.
- [ ] **Step 3: Delete and edit** as listed under Files. Find orphans with `npx --yes madge --orphans --extensions ts,tsx src`, run in `web/app`. Then remove each dependency whose `grep -rl 'from "<dep>' src` is empty, with `npm uninstall`.
- [ ] **Step 4: Verify.** `(cd web/app && npm run check && npm run build && npm run size)` passes, with the initial JS under 350 KB gzipped. `grep -rn '@mdxeditor' web/app/src web/app/package.json` prints nothing.
- [ ] **Step 5: Commit.** `git commit -m "web/app: remove MDXEditor and the marks-model Books view"`
- [ ] **Step 6: Docs request.** On PR 6j's work item:
  - `books-view.md`: one model. Delete the marks rendering and MDXEditor sections.
  - `web-app.md`: dependencies.
  - `help/projects/change-a-book.md`: the editor is the block editor only. Retake its screenshot, which phase 5 left on the marks mocks: run `just manual-shot user/p/acme-tree/books/help/concepts/books?v=COV-1000 --selector .books-view --out /tmp/books-edit.png` (phase 5's `acme-tree` shot mocks, a request open on a page), then add it with `{op: "add-file", path: "help/projects/images/books-edit.png", data: <base64 of /tmp/books-edit.png>}`. The page's image line and its "Screenshot" note keep the same path.

---

## PR 6k: The marks engine out

### Task 24: Remove the marks model's serving code

**Files:**
- Modify (delete marks-model branches and code; keep the tree paths phase 4 added):
  - `internal/jam/squawks_books_read.go`, `squawks_books_requests.go` and `squawks_books_map.go`: the marks branches, including the `"give its path under metafore/books/"` message at l.182.
  - `internal/jam/userui/books.go` and the marks API types in `userui/apitypes.go` (`BooksView` marks fields, `BookPage`, `BookCheck` if unused), then regenerate the types.
  - `internal/jam/books_requests.go`: marks `edit`, `Approve` over `checkErrors`, `apply`, `applyTree` (l.548), `Remove`, and `recheck` (l.674) over `books.StoredSet`. Keep unit-done's trigger calling phase 4's tree landing.
  - `internal/jam/request_builds.go`: the marks branch.
  - `internal/books/check.go`: delete `Check`, `where` and `deadLinks`, and then whatever `deadcode` shows is unreachable once `MarksToTree` is kept (`requestFile`, for example). Keep `MarkTree`: phase 3's `MarksToTree` reads `MarkTree(set)`, and through it `anchors.ParseMarkRequest`, and `SwitchRemaining` (Task 9) runs it. Keep also `mapFindings`, `ParseMap`, `ParseBookConfig` and `PageLabel` (in `page.go`). `MapFile` becomes `"map.yml"`.
  - `internal/books/stored.go`: keep it whole. `BooksSwitch` reads the marks set with `StoredSetAll`, built on the unexported `storedSet`, and `bookstest` still reads with the exported `StoredSet`. Delete `StoredSet` only if `deadcode` shows nothing calls it once `recheck` goes, and update its doc comment so it no longer names Check.
  - `internal/books/books.go`: delete `CreateRequest`, `UpdateRequest`, `SetRequestState`, `Apply` and `Remove` from `Store`. Keep `Reader` (minus `CopyCursor`), `View`, `Replace` (bookstest and the conversion tests seed marks sets with it), `SetMap` and `SetCheck`, if phase 3 still keeps the map's findings there.
  - The same methods in `mem.go`, `pgstore_books.go` and `bookstest`.
  - `internal/books/anchors`: delete what is now unreachable (expected: `ops.go`, `diff.go`, `edit.go`, `apply.go`, `markapply.go`'s `ApplyMarks`/`RemoveMarks`, `markrequest.go`'s `WriteMarkRequest`, `model.go`'s `Analyze`, `yamlwrite.go`). Keep the Markdown parser (`markdown.go`, `inline.go`, `front.go`, `links.go`), `marks.go`, `StripMarks`, `OverlayMarks` and what they reach. Phase 1's `tree.FromMarkdown` and phase 3's conversion use them. The tree tests read their own snapshot, `internal/books/tree/testdata/cove-metafore.tar.gz` (phase 1's copy, roadmap decision 15), so delete `internal/books/anchors/testdata/cove-metafore.tar.gz` once no remaining `anchors` test reads it (phase 1's `TestParseSyntaxCoversCovesBooks` does while `ParseSyntax` stays).
- Delete: tests that only cover deleted code (`ops_test.go`, `diff_test.go`, `model_test.go`, the marks cases in `books_requests_test.go`, `check_test.go`'s `TestCheck*` except the map ones, `squawks_books_read_test.go`'s overlay fixture tests and `internal/jam/testdata/books-overlay/`).
- Create: `metafore_paths_test.go` (package `cove`, beside `renamed_test.go`)
- Test: `metafore_paths_test.go`, and the whole suite

- [ ] **Step 1: Write the failing guard test**

```go
// TestNoBookPathsInMessages: no Go string literal outside tests names a
// path in the removed git copy of the books (metafore/books/, metafore/requests/,
// metafore/map.yml). Comments may still cite owner pages by name.
func TestNoBookPathsInMessages(t *testing.T) {
	re := regexp.MustCompile(`metafore/(books|requests)/|metafore/map\.yml`)
	// for each git ls-files '*.go' not ending _test.go: go/parser.ParseFile (no comments);
	// ast.Inspect for *ast.BasicLit of kind token.STRING; skip ImportSpec paths;
	// t.Errorf("%s:%d: %s", file, line, lit) for each match
}
```

  Reuse `gitLsFiles` from `deleted_test.go:54`.
- [ ] **Step 2: Run it.** `go test . -run NoBookPathsInMessages`. Expected: FAIL, listing about 50 literals: `books.go:420`, `squawks_books_read.go:182`, `check.go:33`, `colima.go:181`, `destedit.go:39`, …
- [ ] **Step 3: Delete the marks serving code** as listed under Files. Find the anchors reach with `deadcode` as in Task 20, Step 1. Rewrite each remaining literal to name the page without the path, e.g. `See docker-in-sandbox.md in the architecture book.`, and update the assertions that pin those messages (e.g. `cmd/jam/config_test.go:276`). Run `go generate ./internal/jam/userui/`.
- [ ] **Step 4: Run it.** `go test ./... && STRICT=1 ./scripts/lint.sh && ./scripts/app-types-check.sh && (cd web/app && npm run check)`. Expected: PASS. Also `go vet -tags integration ./internal/jam/...` compiles, and CI's `store-integration.yml` runs the Pg contract suite.
- [ ] **Step 5: Commit.** `git commit -m "books: remove the marks model's serving code; keep what the conversion reads"`

### Task 25: Docs request for PR 6k

- [ ] **Step 1:** On PR 6k's work item:
  - `books-requests.md`: delete "Check in Go" over marks, and the marks format sections. Requests are edits only.
  - `books-lifecycle.md`: one model.
  - `books.md`: the old store is kept only so the conversion can read a project that hasn't moved. Name the follow-up that removes it.
  - `specs.md` and `status-page.md`: no marks wording.
  - `INDEX.md` rows for every page removed in 6e–6i are gone, and nav has no dangling entries. Check with phase 4's Check on the request (no `dead-link` findings).

---

## Contract notes

1. **The switch is phase 3's: resolved** (roadmap decision 11): Task 1 runs `jam books switch` and `jam books put-book`, Task 9 loops over `(*BooksSwitch).Switch(ctx, project, true)`, and Task 12 keeps `jam books switch|put-book`.
2. **The manual's embed path: resolved** (roadmap decision 9): `internal/jam/uiassets/manual/book.json` (phase 5's `ManualBook`), written verbatim by `manual.sh`; the release asset with the same bytes is `help.json`.
3. **`Finding.File`/`Line` outlive phase 6: resolved.** The roadmap now says map findings keep them; Task 24 only stops page findings from using them.
4. **"Released" help.** The release cut embeds Jam's as-is help book at the moment of the cut (NEXT), not a snapshot tied to the `release` branch. Help changes for work merged to main but not yet released could show early. The spec accepts this (no Released version of the books). The release PR body (Task 6) makes the delta visible before the merge.
5. **The marks store outlives phase 6.** "Except what the conversion needs" means the marks tables, `books.Reader`, `Store.Replace`, `books.MarkTree`, `stored.go` (`storedSet`, `StoredSetAll`) and the anchors parser and overlay stay, so an installation that upgrades with unswitched projects can still convert (Task 9). Dropping them needs a later release, once no supported upgrade path starts from the marks model. That isn't planned here.

Additions to the Shared Contract made by this plan: the embed path `internal/jam/uiassets/manual/book.json`, phase 5's, written by `manual.sh` (note 2); `manual.sh`'s environment `MANUAL_EXPORT_URL`, `MANUAL_REQUIRED` and `MANUAL_OUT`; `pr-body.sh`'s `HELP_BEFORE`, `HELP_AFTER` and `HELP_LINK`; the release asset `help.json`; `func (s *BooksSwitch) SwitchRemaining(ctx context.Context) error`.
