---
summary: Root map of this repo's documentation—start here, route from here.
read_when: You need information from the docs. Always start here; open only the rows that match your task.
owns: routing for all docs
prereqs: none
tier: index
updated: 2026-12-12
---
# Documentation index

This is a **map, not a manual**. Find the row whose "Read when" matches your task,
open only that doc, and stop when you have enough.

:::mf-change{req=COV-594 id=22}
| Doc | Read when |
| --- | --- |
| [](OVERVIEW.md) | You need what this repo builds (the studio image, its hardening and egress tiers), the package map, or how to build/test/run. |
| [](DEVELOPMENT.md) | You are building or testing this repo inside the egress-locked dev sandbox and `go` or `just` won't fetch or build, or you need how CI works (the merge gate, the release pipeline). |
| [](local-build.md) | You want a local Jam whose studios run on images you just built (`just local`), or see "local studio base" in `jam version`, or a release build refused a `local.txt`. |
| [](web-app.md) | You are changing the Jam app (`web/app`: the user area at `/app/user/`, the admin console at `/app/admin/`), adding an `/app/user/api` or `/app/admin/api` route it reads, or building/testing it. |
| [](manual.md) | You are changing anything a Jam user can see (its manual page changes in the same PR), writing a manual page, taking or refreshing its screenshots, marking content team-only, proposing a change to the manual as a request, or building the manual. |
| [](manual-books.md) | You are adding a book to the team site (Jam books) or changing how this one is published, looking for the process book, touching search or the book switcher, writing goal's Changes page or change marks, the gate's change-mark check on goal, how Goal shows requests, or changing or bumping the team site's UI bundle. |
| [](manual-diagrams.md) | You are drawing a diagram in a book, a build fails on a mermaid block, you are bumping mmdc, puppeteer or the pinned Chrome, or a books build can't find a headless Chrome. |
| [](manual-specboard.md) | You are proposing a change to a book's goal with someone, running or exposing the spec whiteboard, its topics, page tree or preview misbehave, the `specboard` alarm wakes you, or you are changing manual/specboard/. |
| [](manual-specboard-coediting.md) | Two editors of a whiteboard page disagree, an edit is lost or shows twice, the session's file edits don't show in the editors, or you are changing manual/specboard/src/cosync.js or the editor's sync. |
| [](manual-specboard-check.md) | Check on a whiteboard topic lists a finding at the wrong line, misses one the gate fails on, or fails to run, or you are changing manual/specboard/src/check.js or the screen's findings. |
| [](manual-specboard-checkpoints.md) | A whiteboard topic didn't commit or push, a checkpoint failed or credited the wrong person, someone clicked Propose, or you are tidying a topic's commits. |
| [](manual-specboard-comments.md) | A whiteboard comment is in the wrong place, posts twice or never, the `specboard` alarm wakes you with comments, you are answering them, or you are changing manual/specboard/src/comments.js or the screen's comments. |
| [](manual-specboard-marks.md) | A whiteboard topic's marks are missing, wrong or keep changing, its preview shows Not marked, its change sites, flags or Changes tab look wrong, or you are changing manual/specboard/src/marks.js or src/compare.js. |
| [](specboard-skill.md) | You are packaging, bumping or debugging the `spec-board` skill, adding `specboard.yml` to a docs repository, or the whiteboard runs in a studio but can't find the books, the branches, or a check. |
| [](manual-vale.md) | Vale fails the gate or reports on a page you changed, you are adding a term to the word list or changing a Jam rule, or you are bumping the Vale or Google pin. |
| [](docs-asciidoc.md) | You are converting a doc in docs/ to AsciiDoc, adding or moving a page of this book (the architecture book), auditing a docs tree that mixes .md and .adoc, or changing the converter or the checker's AsciiDoc handling. |
| [](markdown-books.md) | You are writing or converting a page of a Markdown book, setting up a repository's Markdown book, adding a page, an area or an image to a book, marking content team-only or a goal change, or changing what the book build accepts. |
| [](book-build.md) | You are changing how a book page renders, adding a Markdown extension or a layout, the book build fails on a page, the spec board's preview differs from the site, or you are converting a page from AsciiDoc. |
| [](metafore-requests.md) | You are writing or reviewing a request, running `just request` (apply, remove, check, overlay), changing a request command or requests/model.js, or a request is reported in conflict, stale, after-blocked or with a slot with no anchor. |
| [](metafore-map.md) | You are drawing or changing `metafore/map.yml`, a check reports `bad-map`, `map-empty-district` or `map-uncovered-page`, or you are reading or changing `map.json`, `requests.json` or a page's label. |
| [](usage/jam/status-view.md) | You are changing the status view (`/app/user/p/<project>/status`): a tracker's `ListBoard`, the status rules, placement on the map, the status API and its team-site fetcher, or the status page in the Jam app. |
| [](usage/INDEX.md) | You are running one of the executables this repo ships and need the section that covers it. |
| [usage/jam/](usage/jam/INDEX.md) | You are running or administering a Jam (`jam serve`, the `jam` command line, operators, the roster, kits, studios, the intercom). |
| [usage/jam-studio-agent/](usage/jam-studio-agent/INDEX.md) | You are configuring or debugging the process in a studio that holds its Attach stream and runs its agent. |
| [usage/jam-colima/](usage/jam-colima/INDEX.md) | You are setting up, running, or debugging a Studio Manager host. |
| [usage/jam-hub/](usage/jam-hub/INDEX.md) | You are deploying, configuring, or debugging the signal hub's webhook receiver. |
| [usage/build-tools/](usage/build-tools/INDEX.md) | You are running `adopt-base`, `gen-blessed`, or `gen-icons` while building or releasing Jam. |
| [decisions/](decisions/INDEX.md) | You are about to reopen a design choice, or want to know why Jam doesn't do something that seems obvious (the decision records). |
| [superpowers/](https://github.com/aethons-tools/cove/blob/main/docs/superpowers) | You need the design history (dated specs in `specs/` and implementation plans in `plans/`) behind a structural decision. |
| [](TODO.md) | You want the loose backlog of known follow-ups not yet filed as tickets. |
:::
