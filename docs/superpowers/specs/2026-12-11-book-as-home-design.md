# The book as the project's home — design

**Status:** approved by the user 2026-12-11, from a design conversation between the user and `j.editor`. Decisions the user made are marked *(user)*. Everything else is a proposal, marked *(proposal)*, that the user can correct.
**Context:** the spec whiteboard ([manual-specboard](../../../metafore/books/architecture/manual-specboard.md)) is a side tool that the editor opens for one proposal. A change to a book's goal goes through several hand-offs, and its facts are spread across Linear, pull requests, the books, and code. The user wants the spec board to become the center of each project: the place where people and agents talk, edit, approve, and watch work land, with the project's description in front of everyone.

## Intent

1. **The metaphor is central.** *(user)* Each project is built around a metaphor. For Jam, it's two books: the product manual and the architecture book. Other projects might use other kinds of specs. People and agents don't chat in a separate session about an invisible product: the as-is description is in front of them, which makes both sides clearer.
2. **Fewer hand-offs for the user.** *(user)* Today a change takes these steps: chat, proposal pull request, the user's approval and merge, dispatch, the build pull request and its merge, a sync, and then the user's approval and merge again. Afterward, the user chats over the live book and says "yes, go". The work is dispatched, and its pull request comes back. If the build changed the book in ways the request didn't say, they talk it over on the rendered book, and the user says "yes". The change merges.
3. **The user edits directly.** *(user)* The user is a technical writer and makes many changes themself, with immediate feedback. They hand larger rewrites to an agent and pass the editing back and forth.
4. **Approval on the rendered page.** *(user)* The user approves by looking at rendered changes and results, never by reading a git diff of the source. Review stays. *(user)*

## Goals

- `main` is the committed book: how the product is. *(user)*
- A **request** is a set of changes to the book: marked ranges, each with an id and its replacement text. *(user)*
- Requests live in `main`, under `metafore/requests/` (§6), and link to their tracker tickets. *(user)*
- The project's home screen is its status view, with the book one click away and the standing agents as chat windows on both ([design](2026-12-11-metafore-status-view-design.md)). Work is dispatched in the background, as it is today. *(user; the status view replaced the book as the home screen on 2026-12-11)*
- The editor shows the page as it renders, and lets you edit it in place (§2). *(user)*
- **The books move to Markdown.** *(user: "There is nothing magical about AsciiDoc to me, and I don't want a convoluted implementation", then, after comparing the two spikes, "The markdown is already nicer to use. I think that should be our path.")* A plain-text source stays underneath: its precision, clean diffs, and small edits without a full editor are what the user values about "docs as code". *(user)*

## Non-goals

- Replacing Linear in the first parts. Requests link to their tickets (§3) until the tracker question is settled.
- A rich-text model that hides the source. *(user picked live preview in place over rich text.)*
- Changing what the books say. The move to Markdown (part 0) converts them; it doesn't rewrite them.

## Anti-goals

- **Lost diffs.** If the editor rewrites lines the user didn't touch, it has failed, however smooth it feels.
- **Back to the source diff.** If the user has to read a git diff to approve, the design failed. *(user)*
- **Overlaps surprising the user.** Requests that clash surface as a decision, made by the agents or brought to the user. They never surface as a broken build.

## Approaches

**The editor** (§2). The user chose live preview in place:

| Approach | Trade-off | Outcome |
|---|---|---|
| **Live preview in place**: the page renders, and the unit under the cursor shows its source where it stands | It keeps the real source, so precision and diffs stay as they are. It is harder to build than a split view. | **Chosen** *(user: "I am sold that it can work", after the spike)* |
| Rich text (like Google Docs) saved to the source format | It is the smoothest to type in. It can't show team-only blocks, change marks, or front matter, and every save can rewrite untouched lines. | Rejected: it costs clean diffs |
| Rendered page with a source box per block | It is the simplest to build. It is still "type here, look there", only smaller. | Rejected: it keeps the problem the user named |

The user's reason, in their words: "the experience of 'type here, look there' [is] slow and unsatisfying … the visual acrobatics of keeping the sides melded in my brain is draining."

**The format** (§0). The user weighed AsciiDoc against Markdown with plugins, on two spikes of the same page:

| Approach | Trade-off | Outcome |
|---|---|---|
| **Markdown** (CommonMark and GFM with remark plugins: directives, definition lists) | Every node has exact source offsets, so units and clicks map exactly, and the editor is a known pattern (Obsidian's editor is CodeMirror 6 on Markdown). It costs a new publishing pipeline and converting both books. | **Chosen** *(user)* |
| AsciiDoc (Asciidoctor.js) | It keeps Antora and the books as they are. Asciidoctor gives no inline source positions, so units come from line patterns and clicks are guessed by matching words. | Rejected: it makes the editor convoluted |

**What the user sees by default** (§3). Three options were weighed:
1. The as-is book, with each request's changes shown on demand.
2. Every open request applied, as `goal` is today.
3. Both, with a switch.

The user chose 1, starting from the as-is book with changed areas dimmed. *(user)* Option 2 stays one click away: **All requests** overlays every request that can be applied (§6).

## 1. Parts and order

| Part | What | Depends on |
|---|---|---|
| 0 | **The books in Markdown:** conversion, site, versions, team-only build, change marks, checks (§0) | — |
| A | **The editor:** live preview in place (§2) | 0 |
| B | **Requests as changes to `main`**, shown in the book (§3) | A for editing; usable read-only without it |
| C | **Approval on the rendered page**, before dispatch and after the build (§4) | B |
| D | **The project home:** the status view, with the book one click away and the standing agents beside both (§5) | A–C |

The order is 0, A, B, C, D. *(proposal; the user didn't object to A–D)* Part 0 comes first because the editor builds on the Markdown parser. The editor is the part the user feels every day, and it helps on today's spec board before requests change. Each part is its own goal proposal in the books, and the parts are proposed in this order.

## 0. The books in Markdown (part 0)

Both books (`manual/`, `docs/`) move from AsciiDoc on Antora to Markdown. *(user)* What has to carry over, each as a small, readable plugin:

| Today (AsciiDoc and Antora) | In Markdown *(proposal)* |
|---|---|
| Pages, sections, lists, links between pages | CommonMark and GFM; links point at `.md` pages |
| Definition lists (`Term::`) | `Term` then `: text` (remark-definition-list) |
| Team-only content (`ifdef::internal[]`), two builds | `:::internal` container directive; the public build drops it |
| Admonitions (`NOTE:`, `TIP:`) | `:::note`, `:::tip` directives |
| Change marks (`[change=COV-…]`, `:page-change:`) and `changes.js` | Request anchors (`mf-*` directives, §6). The Released and Next builds render a page as-is and drop its anchors; the Goal build is the overlay of all requests, with each change site marked. `changes.js` retires. |
| Page header attributes (`:summary:`, `:read_when:`, `:page-id:`) | YAML front matter |
| Mermaid diagrams (`diagrams.js`) | ` ```mermaid ` fences, rendered by the same mmdc step |
| Tables whose cells hold lists or several paragraphs | GFM tables where they fit; otherwise an HTML table or a directive. Each such table is listed in the conversion. |
| Antora's site, versions (Released, Next, Goal), and the team site's UI | A Markdown site builder with versions. The candidates are Astro Starlight and VitePress. Picking one is left to part 0's proposal. |
| Vale, the docs audit, the gate's change-mark check | Vale reads Markdown as is; the audit already handles `.md`; the mark check becomes metafore's Check (§6) |

The conversion is by tool (downdoc for most of the text, fixed up by script for definition lists, directives, and links), then reviewed page by page in the rendered site. *(proposal)* The architecture book was converted from Markdown to AsciiDoc in 2026 (`markdown-books.md`); this reverses that, and that page's tooling is retired.

**What the Markdown spike showed** (`/tmp/mdspike`, 2026-12-11): downdoc converted the Dashboard page in one pass, but it turned the definition list into bullets with hard breaks, and it left links pointing at `.adoc` pages. A definition list needs a blank line between entries, or the plugin folds the next term into the previous definition. The team-only notes worked as a `:::internal` directive.

## 2. The editor (part A)

The prototype was built and tried on 2026-12-11 (`/tmp/spike`, a throwaway: one manual page, CodeMirror 6 with Asciidoctor.js in the browser, then the same page in Markdown with unified/remark, not wired to git). The user's verdict: "Still a little rough, but I am sold that it can work."

**Behavior settled in the spike:**

- The page renders in the book's own styles: the team site's UI bundle plus `book.css`. *(user, by accepting the spike)*
- **The unit of editing** is one paragraph, one bullet or numbered step, or one definition: its term with its text. *(user)* A table is edited as a whole *(user: "Tables are hard. For now we can do the whole table at once.")*; a table editor may follow if this succeeds *(user)*. A fenced code block and a directive (`:::internal`, `:::note`) each stay one unit. *(proposal)*
- **The unit under the cursor shows its Markdown in place.** Every other unit stays rendered. *(user)*
- **The source matches the page's typography:** the same font, size, weight, and line height as the rendered element. A heading stays heading-sized, and a term stays bold. *(user)*
- **The text stays where it was.** The source text's left edge lines up with where the rendered text started. Markup that starts a line (`* `, `1. `, `## `, `: `) hangs into the left margin, so the words don't move. *(user)*
- **No bar** marks the unit being edited. The cue is a faint background tint, which can be dropped. *(user asked to drop the bar)*
- **Clicking rendered text** puts the cursor on the exact character you clicked: each rendered text node carries its source offset from the parse.
- **↑ and ↓** move one unit at a time at a unit's edge, so the cursor never lands inside a rendered unit.

**Known rough edges** from the spike, for the build to fix:

- With semantic line breaks, the source of a paragraph wraps differently from its rendering (one sentence per line in the source, joined on the page). The first line stays put, but the rest reflows. *(proposal: accept this, because semantic line breaks are the books' convention)*
- A heading's marker (`## `) can be wider than the left margin and clip. The margin needs room for the widest marker.
- Scrolling a long page jumps while rendered heights are estimated. The build needs height estimates for rendered units, or a measure-once cache.
- Links in rendered units don't navigate. In the real editor, a click edits and a modifier-click follows the link. *(proposal)*

**Source that renders as nothing:** front matter, HTML comments, request anchors (`mf-*`, §6), and content hidden in this build. Each shows as a small inline chip at its place in the page. Clicking the chip opens its source, and ↑ and ↓ stop on it. The whole-file source view stays as an escape hatch. *(proposal)*

**Where it lives:** the spec whiteboard's editor pane. It replaces the current source editor and preview column for a page, and keeps co-editing (Yjs), comments, change marks, and Check. *(proposal)* Until part B, an edit saves to the open topic's branch, as the spec board does today. A standing *Fixes* topic collects corrections (§3). The live preview renders each unit with the same remark plugins that the site build uses, so it matches the book.

## 3. Requests as changes to `main` (part B)

- **A request** has an id, a title, and a set of changes. A change is a marked range of `main`'s text plus its replacement. *(user)* The substance of the request (what it changes, why, and its discussion) lives in the request. *(user)*
- **Every change belongs to a request.** *(user)* The editor asks of each change: is it a change in the product, or a correction of the book? *(user)*
  - A **product change** is a request that is reviewed, dispatched, built, and approved (§4).
  - A **fix** (a typo, wording, or a book that doesn't match the product) goes to a standing request, *Fixes*, which collects them. *(user)* The user "requests" the batch at any time. The batch is then reviewed, committed, and merged to `main`, with no build. *(user)*
- **Storage:** each request is a directory under `metafore/requests/`, and its anchors are in `main`'s pages (§6). *(user)* Today, `goal` is a whole second copy of the books with the marks inline; it retires.
- **Re-anchoring:** the anchors move with `main`'s text, because they are in it. When someone rewrites the text inside an anchor, the request's stored hash of that text no longer matches, and the check flags the request for review (§6). This replaces the editor's `goal` sync. *(user)*
- **Shown in the book:** the view shows the as-is page and a checklist of the open requests; each request you check is overlaid on the page, and **All requests** checks them all (§6). *(user)* On the as-is page, any area that an open request changes is dimmed. Clicking it shows the cause: which request, its state, and its replacement text. *(user)*
- **"After":** when you edit a dimmed area, you or the agent can mark the edit as one that goes **after** the queued request. *(user)* An "after" edit is written against the queued request's text, not today's text, so the passage shows the request's version while you edit it. The new request is then blocked by the older one: its anchors sit in the older request's slot text, not in the page, and its `request.yml` says `after: [<older id>]` (§6). *(user)*
- **Overlaps:** a request can anchor inside another request's anchor in a page, and that puts the inner request *in conflict*. A request in conflict isn't worked, and **Apply** refuses it (§6). *(user)* The outer request isn't held up: when it applies, the inner request's anchors in its text are gone, and Check reports the inner request for re-anchoring. *(user)* When two open requests touch the same text and neither is marked "after", the reviewer, the editor, and the PM work out how to proceed. They ask the user only about what they are uncertain of. *(user)* Jam shows the overlap. The three agents record their decision on the requests: an order (an `after` field, with the later request's anchors moved into the earlier one's slot text), one combined text, or a split.
- **The goal version and its Changes pages:** the goal is the book with every open request overlaid (**All requests**), leaving out requests in conflict (§6). Each request's `changelog` line feeds the Changes pages. No one writes `goal` by hand any more. *(user)*
- **Where a request's text goes:** the build's pull request applies the request and deletes its directory, with the code. The request is done when that pull request lands. *Fixes*, which has no build, is applied by its own batch pull request, and Apply keeps its directory with no slots left (`standing: true`). *(user)* Until then, `main` stays how the product is. *(user)*
- **Tracker:** the tracker (Linear) tracks a request's dispatch and disposition only: its state, who works on it, and its pull requests. *(user)* The request and its ticket link to each other.

## 4. Approval on the rendered page (part C)

- **Before dispatch:** the request's changes are shown rendered in the book, and the reviewer's findings are pinned to the passages they concern. The user says "yes, go" there. *(user: review stays, and approval is on the rendered page)*
- **After the build:** the book is shown as the build's pull request leaves it, next to what the request asked for. The user is asked only where they differ. *(user: "unexpected metaphor changes? We chat over the live metaphor in the PR")* When they match, the build merges without the user. *(user)*
- **Minor corrections without the user:** a typo or wording correction may merge without the user, provided that a ticket is filed for the user to follow up and review the change. *(user)*
- Review findings reach the user on the page, not in a GitHub comment. *(proposal)*

## 5. The project home (part D)

- A project opens on its status view ([design](2026-12-11-metafore-status-view-design.md)), with its book one click away: the as-is book with open requests dimmed (§3). *(user, 2026-12-11, replacing "the default screen of a project is its book")*
- This is *metafore*, a layer above Jam. It's built as a view of its own, and Jam's intercom view stays as it is. *(user)*
- The standing agents (the editor, the PM, the reviewer, and others) are chat windows over the book and the status view. Each conversation can point at a passage, or at a ticket or part of the status view's map. *(user: "the standing agents as chat windows over it"; the status view added by the user on 2026-12-11)*
- Dispatch runs in the background, as Jam's Requisitioner does today. The book shows each request's state where its changes are. *(user)*
- Other kinds of metaphor are out of scope for this design. The design keeps "book" as the only kind, and names the place where another kind would plug in: the renderer and the unit splitter. *(proposal)*

## 6. Metafore: the layout and the request format

*Metafore* is the name for keeping the metaphor at the center (Intent 1). *(user)*

**The layout** is at the root of the repository *(user)*:

```
metafore/
  books/
    help/            the product manual (today's manual/)
    architecture/    the architecture book (today's docs/)
  requests/
    COV-1000/
      request.yml
      <new files, at their paths relative to metafore/books/>
```

**Anchors in a page.** A page holds only the as-is text, plus anchors. Each anchor names its request (`req`) and a slot (`id`) that's unique within the request. *(user)* A delete's slot has a hash and no text. *(user)* An anchor never nests inside an anchor of its own request. *(user)* The tooling that writes a request's anchors never encloses another request's anchor, so a new request can't put an existing one in conflict; it's written `after` it instead. *(user)* When the new request's change is wider than the older request's slot text (it rewrites the paragraph around a changed sentence), `after` can't hold it: the agents combine the two into one request or split them (§3, Overlaps). *(user)*

| Anchor | Form | Meaning |
|---|---|---|
| `:::mf-change{req=… id=…}` … `:::` | container | Replace the enclosed blocks with the slot's text |
| `:mf-change[…]{req=… id=…}` | inline | Replace the enclosed text with the slot's text |
| `::mf-insert{req=… id=…}` | leaf | Insert the slot's text here, as blocks |
| `:mf-insert{req=… id=…}` | inline | Insert the slot's text here, in the line |
| `:::mf-delete{req=… id=…}` … `:::` | container | Remove the enclosed blocks |

The example puts COV-1001 in conflict, because its insert sits inside COV-1000's change:

```markdown
:::mf-change{req=COV-1000 id=1}
* A live run on an API-key principal,
to measure cost per session and check prompt caching :mf-insert{req=COV-1001 id=4} through the broker.
:::
::mf-insert{req=COV-1000 id=2}
:::mf-delete{req=COV-1000 id=3}
* A per-role check of the tooling gap.
:::
```

**A request** is a directory, so that it can hold new files at their places. *(user)* Its `request.yml` holds the title, a `changelog` line for the Changes pages, and each slot's replacement text as Markdown in a YAML block scalar *(user)*, with a hash of the as-is text that the slot's anchor encloses *(user)*. The hash is over that text with other requests' anchors stripped and each run of whitespace collapsed to one space, so stripping an inline anchor leaves the text as it was. For a request written `after` another, the enclosed text is in the earlier request's slot text. Collapsing whitespace is deliberate: an edit that changes only whitespace, such as reflowing lines or re-indenting, doesn't make a request stale. *(user)* An insert has no hash, since it encloses nothing. *(user)* A page in `removes` carries a hash of the whole page, taken the same way. `standing: true` marks a request that Apply empties but keeps, such as *Fixes*. `after` lists the requests this one is written against. *(user)*

```yaml
title: Improve ADR 0001
changelog: Updated the prerequisites for ADR 0001
standing: false
after: []
removes:
  architecture/decisions/0002-old.md: sha256:9b1c…
slots:
  1:
    anchored: sha256:3f2a…
    text: |
      * A live run on an API-key principal,
      to measure cost per session and check prompt caching from several different strategies.
  2:
    text: |
      * Check the API status history for the past 90 days.
  3:
    anchored: sha256:c04e…
```

A new page is a file in the request's directory, at its path under `metafore/books/`. A removed page is listed under `removes`. *(user)*

**Tooling** is plain text edits, with no agent turn; the agent reviews the result for correctness and fit. *(user)*

- **Apply** puts each slot's text in place, deletes what `mf-delete` encloses, copies the new pages, removes the listed pages, strips the request's anchors, and deletes the request's directory. It refuses a request in conflict, and a request whose anchored text no longer matches its hash. *(user)* It also refuses a request whose `after` requests are still open, and it keeps a standing request's directory, with no slots left. *(user)* Apply and Remove strip a request's anchors wherever they are: in the pages, and in other requests' slot text. *(user)*
- **Remove** strips the request's anchors, keeps the as-is text, and deletes the request's directory. *(user)* It refuses a request that another request lists in `after`, whose anchors sit in its slot text. *(user)* To remove such a request, first remove the requests that are `after` it, or re-anchor them on the as-is page and drop the `after` entry. *(user)*
- **Check** reports an anchor with no request, a slot with no anchor, a request in conflict, and a stale hash. It reports, rather than fixes. *(user)* It looks for anchors in the pages and in other requests' slot text, and it also reports a duplicate slot id and an anchor nested in its own request's anchor. *(user)* In the gate, Check fails a pull request only on what makes the format unreadable: an anchor with no request, a duplicate slot id, an anchor whose `id` isn't one of its request's slots, or an anchor nested in its own request's anchor. A conflict, a slot with no anchor, and a stale hash are decisions, not breakage: Check lists them in the view and tells the editor agent, and Apply refuses the request until they're settled, so an overlap never breaks the build. *(user)*
- **Overlay** renders a page with the chosen requests applied in memory, for the view's checklist. *(user)* It applies them in `after` order, so a later request finds its anchors in the earlier one's text. A request in conflict can't be checked: the checklist shows it as in conflict, and **All requests** leaves it out. *(user)* Checking a request also checks the requests in its `after`. *(user)* **All requests** also leaves out any request whose `after` names a request it leaves out. *(user)*

**What this changes elsewhere** *(user)*: part 0's conversion writes the books into `metafore/books/`; the `goal` branch, its sync, and the spec whiteboard's topics on `goal` retire, and `goal`'s open changes become request directories. Tooling that names `manual/` or `docs/` moves with the books: the `just` recipes and `scripts/` (`vale.sh` among them), the doc map and docs-audit flags in `AGENTS.md`, the book build, and the gate. `docs/superpowers/` isn't a book, so it stays where it is. *(user)*

## Decisions from the builder check

The user answered on 2026-12-11:

1. Every edit belongs to a request. Fixes collect under a standing *Fixes* request, which the user requests as a batch (§3).
2. The substance stays in the request, and the tracker only tracks dispatch and disposition (§3).
3. A build whose book changes match its request merges without the user. So may a minor correction, with a follow-up ticket for the user (§4).
4. A table is edited as a whole for now (§2).
5. The books move to Markdown (§0), decided after comparing the two spikes.

## What's left to the builder

- Part 0: the site builder, the conversion scripts, and how versions and the two builds are produced.
- Part A: keeping co-editing, comments, and marks working with the new editor.
- Part B's tooling: the apply, remove, check, and overlay commands for the format in §6.
- Layout and interaction details of parts C and D, which come to the user as goal proposals with mockups.
