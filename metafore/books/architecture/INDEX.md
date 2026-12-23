---
summary: Root map of this repo's documentation—start here, route from here.
read_when: You need information from the docs. Always start here; open only the rows that match your task.
owns: routing for all docs
prereqs: none
tier: index
updated: 2026-12-21
---

# Documentation index

This is a **map, not a manual**. Find the row whose "Read when" matches your task,
open only that doc, and stop when you have enough.

| Doc | Read when |
| - | - |
| [](OVERVIEW.md) | You need what this repo builds (the studio image, its hardening and egress tiers), the package map, or how to build/test/run. |
| [](DEVELOPMENT.md) | You are building or testing this repo inside the egress-locked dev sandbox and `go` or `just` won't fetch or build, you want a fast test loop while iterating, or you need how CI works (the merge gate, the release pipeline). |
| [](local-build.md) | You want a local Jam whose studios run on images you just built (`just local`), or see "local studio base" in `jam version`, or a release build refused a `local.txt`. |
| [](web-app.md) | You are changing the Jam app (`web/app`: the user area at `/app/user/`, the admin console at `/app/admin/`), adding an `/app/user/api` or `/app/admin/api` route it reads, or building/testing it. |
| [](manual.md) | You are changing anything a Jam user can see (its manual page changes in the same PR), writing a manual page, taking or refreshing its screenshots, marking content team-only, proposing a change to the manual as a request, or building the manual. |
| [](manual-books.md) | You are adding a book to the team site (Jam books) or changing how this one is published, looking for the process book, touching search or the book switcher, writing a Changes page or change marks, how Goal shows requests, or changing the team site's look. |
| [](protophor.md) | You are building cove's books or its team site, moving `third_party/protophor/`'s pin, wondering where a protophor page went, or deciding whether a change belongs in cove or in protophor. |
| [](protophor-plugin.md) | You are changing what the protophor plugin holds, releasing it, adding protophor to a role or to a repository, writing or reading `protophor.yml`, or a studio has no `protophor` command or skill. |
| [](manual-vale.md) | Vale fails the gate or reports on a page you changed, you are adding a term to the word list or changing a Jam rule, or you are bumping the Vale or Google pin. |
| [](manual-mdxeditor.md) | The gate's books leg fails on a page you changed, you are writing a book page and want it in the editor's form, you are changing MDXEditor's settings or version, or you are reading the round trip's report. |
| [](usage/jam/status-view.md) | You are implementing or changing `ListBoard`, which lists a project's board from its units in Jam's store, the status rules, placement on the map, the shape of the map or the requests' states as Jam reads them, or the status API's types (`userui.StatusView` and its parts, `web/app/src/api/types.ts`). |
| [](usage/jam/status-page.md) | You are changing the status API's handler or how it reads the map, requests, and pages from Jam's books store, the status page in the Jam app (`web/app/src/status/`, `src/routes/Status.tsx`), its map, cards or agent chats, what a message's `Pointing at:` line says, or the **Board** view, which shows the Books view. |
| [](usage/jam/books.md) | You are changing how Jam stores a project's books, requests, or map, importing a checkout's `metafore/`, a `book_import` was refused (also after the default branch's history was rewritten), you are adding or changing a book reading tool or the books API's read routes, or you need where the status view's map and request states come from. |
| [](usage/jam/books-view.md) | You are changing the Books view in the Jam app, how it renders a page or a request's changes, its editor (**New request**, the request panel, the page editor, locked blocks, change marks), its routes or the **Books** tab, or how the status page links to a page. |
| [](usage/jam/specs.md) | You are changing how a work item carries its changes to the books, the approval gate, which items the Requisitioner holds for an unapproved spec, the spec tools, or moving requests onto their units. |
| [](usage/jam/books-requests.md) | You are changing a request's format, the anchors, the hash, or Check in Jam, a finding is reported on a request or the map and you need what it means, or you need what makes a request `ready`. |
| [](usage/jam/books-lifecycle.md) | You are changing how a request is created, edited, proposed, approved, applied, or removed in Jam, the editing tools or the books API's write routes, who may do which, or a request didn't apply when its pull request merged. |
| [](usage/jam/books-copy.md) | You are changing `book_export`, the manifest, or `jam books verify`, the gate fails `jam books verify`, a build pull request's manifest conflicts, you are setting up a book's generated copy, or cutting a project over. |
| [](usage/jam/books-map.md) | You are drawing or changing a project's map, Check reports a map finding, you are changing `books.ParseMap` or the map tools, or you need how a page's label matches a district. |
| [](usage/jam/work-unit-stream.md) | You are adding or changing a kind of unit event, how a unit's state is projected, the `UnitStore` interface or its tables (`units`, `unit_events`, `unit_state`), or anything in Jam that reads a unit's state in place of asking a tracker. |
| [](usage/jam/tracker-adapters.md) | You are changing how Jam reads a tracker or writes to one, the `tracker.Adapter` interface or one of its implementations, the outbox (`unit_outbox`) and its retries, the adapter's cursor or resync, reference units, or what a tracker's rate limit holds up. |
| [](usage/jam/pr-watcher.md) | You are changing how Jam watches a unit's pull requests or merge requests, how it reads their CI and reduces it to one result, what it posts to the work log, or what it costs a connection's rate limit (`prWatcher`, `cmd/jam/relay_prs.go`). |
| [](usage/INDEX.md) | You are running one of the executables this repo ships and need the section that covers it. |
| [usage/jam/](usage/jam/INDEX.md) | You are running or administering a Jam (`jam serve`, the `jam` command line, operators, the roster, kits, studios, the intercom). |
| [usage/jam-studio-agent/](usage/jam-studio-agent/INDEX.md) | You are configuring or debugging the process in a studio that holds its Attach stream and runs its agent. |
| [usage/jam-colima/](usage/jam-colima/INDEX.md) | You are setting up, running, or debugging a Studio Manager host. |
| [usage/jam-hub/](usage/jam-hub/INDEX.md) | You are deploying, configuring, or debugging the signal hub's webhook receiver. |
| [usage/build-tools/](usage/build-tools/INDEX.md) | You are running `adopt-base`, `gen-blessed`, or `gen-icons` while building or releasing Jam. |
| [decisions/](decisions/INDEX.md) | You are about to reopen a design choice, or want to know why Jam doesn't do something that seems obvious (the decision records). |
| [superpowers/](https://github.com/aethons-tools/cove/blob/main/docs/superpowers) | You need the design history (dated specs in `specs/` and implementation plans in `plans/`) behind a structural decision. |
| [](TODO.md) | You want the loose backlog of known follow-ups not yet filed as tickets. |
