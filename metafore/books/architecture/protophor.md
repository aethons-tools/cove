---
summary: "Protophor in cove: why protophor is a plugin in its own repository and not part of cove, what cove keeps (its books, requests, and map, the status view, and the manual's screenshots), how cove's studios get the plugin, the pinned copy of protophor's tools in third_party/protophor/ that cove's gate and team site build run, and cove's builds of its books."
read_when: You are building cove's books or its team site, moving third_party/protophor/'s pin, wondering where a protophor page went, or deciding whether a change belongs in cove or in protophor.
owns: cove's use of protophor (third_party/protophor/ and its PIN, scripts/protophor-pin.sh, just protophor-check, cove's protophor.yml, and internal/books/anchors' golden files from the pinned copy) and cove's builds of metafore/books/ (scripts/manual-books.sh and its callers). Does NOT own the plugin (protophor-plugin.md, in the protophor repository), the versions and the manual's pages (manual.md), or the status view (usage/jam/status-view.md).
prereqs: protophor-plugin.md
tier: leaf
updated: 2026-12-22
---

# Protophor in cove

Protophor is how a team writes its books and the changes it plans to them:
the Markdown books, requests, the map, the book build, and the spec board.
It isn't a cove feature: any repository that Jam works on can use it,
so it lives in its own repository, `aethons-tools/protophor`, as a Claude Code plugin
([](protophor-plugin.md)).
Protophor's own pages are in that repository's architecture book.

## What cove keeps

* Its books, `metafore/books/help/` and `metafore/books/architecture/`,
  as a copy that Jam generates ([](usage/jam/books-copy.md)).
  Jam holds the books, their requests, and the map, which the status view and the Books view read ([](usage/jam/books.md)).
  Since cove's cutover, a page changes only through a request written in Jam,
  which its build PR writes into the checkout with `book_export`.
* The status view ([](usage/jam/status-view.md)), which reads protophor's formats,
  so a change to them changes the status view in the same release of Jam.
* The manual's screenshots, which shoot the Jam app ([](manual.md)).
* Vale and its pages' selection ([](manual-vale.md)), which `protophor.yml`'s `checks` name.
* The `just` recipes, which run the pinned copy.

## Cove's studios

A role that writes cove's books has `protophor@aethons-tools` in its model spec's plugins,
which gives it the `protophor` and `spec-board` skills and the `protophor` command.
jam-studio-base no longer seeds the `spec-board` skill or builds `/opt/spec-board/`,
so a role without the plugin has no spec board.
Every studio still has cove's pinned copy in its checkout,
so any session can run `just manual` and `just request`.

## The pinned copy: third_party/protophor/

Cove's gate and its team site's workflow run no plugin.
They run `third_party/protophor/`,
an exact copy of protophor's `src/bookbuild/` with its `package.json` and lockfile,
at a release's tag,
as cove copies `standards/` from jam-config ([](DEVELOPMENT.md)).
It isn't in `vendor/`: a `vendor/` folder at the root puts Go in vendor mode, and cove's Go builds fail.

* `third_party/protophor/PIN` holds the tag, its commit, and a SHA-256 of every file.
* `scripts/protophor-pin.sh <tag>` fetches the tag and writes the copy and `PIN`.
* `just protophor-check`, in the gate's `web` leg, fails on any file that doesn't match `PIN`.
  Never edit the copy: change protophor, release it, and move the pin.

A pull request that moves the pin changes cove's pages in the same pull request,
when the release changes a format they use.

`internal/books/anchors` ports protophor's request model to Go, for Jam:
`FindAnchors`, `Strip`, the hashes, `ParseRequest`, and `Overlay`, as `requests/model.js` and `requests/overlay.js` have them;
the writer (`PlaceAnchor`, `DropAnchor`, `Reanchor`, `WriteRequest`, `NextSlot`), as `requests/edit.js` has it;
and `Apply` and `Remove`, as `requests/apply.js` has them.
On top of the writer, `ApplyOps` applies the ops of Jam's request editing tools, the `page` op among them,
which writes a request's marks from a whole page edited.
Jam's own format replaced protophor's ([From protophor's format](usage/jam/books-requests.md#from-protophors-format)):
the port reads protophor's anchors and slots only to convert them (`anchors.Convert`).
Its golden files are the pinned copy's own output, over protophor's request fixtures and a snapshot of cove's `metafore/`,
written by `node internal/books/anchors/testdata/gen.mjs`,
and, for the writer and for `Apply` and `Remove`, by `edit.mjs` and `apply.mjs` beside it.
A pull request that moves the pin runs them again,
and changes the Go code in the same pull request when the release changes what the request commands do.
It reads pages with its own Markdown parser, which follows the book build's parser on the page structures books use:
lists, quotes, definition lists, tables, code, raw HTML, and container directives,
and the inline markup that the writer mustn't cut: emphasis, links and their definitions, code, HTML, and bare URLs.

## Cove's protophor.yml

```yaml
site:
  title: Jam books
  customer:
    book: help
    base: /app/manual/
    back: {text: Back to Jam, href: /app/}
checks:
  vale: scripts/vale.sh
  audit:
    path: metafore/books/architecture
    exclude: [superpowers/*, nav.md]
    repo_url: https://github.com/aethons-tools/cove/blob/main
```

Cove's architecture book's `book.yml` sets `label: arch/`.

## Cove's builds of its books

`scripts/manual-books.sh` runs the pinned book build,
`node third_party/protophor/bookbuild/cli.js`,
for each caller:

| Caller | Runs |
| - | - |
| `just manual [--requests <id,…\|all>]` | `manual-books.sh local`: the working tree as the version its branch is; `--requests` applies those requests and marks them |
| `just manual-site`, the team site's workflow | `manual-books.sh site`: `release` and `main` as Released and Next, and `main` with all requests applied as Goal |
| `scripts/manual.sh`, the gate's customer manual | `manual-books.sh customer <dir>`: `help/` from the working tree as Released, the customer build |
| `just manual-check` | `manual-books.sh check`: the working tree's team and customer builds |
| `just request <command>` | `node third_party/protophor/bookbuild/requests/cli.js <command>` |

`npm ci` installs the copy's packages from its lockfile, once per job.

## Where the pages went

The pages on protophor moved to its repository's architecture book:
the books' format, the book build, diagrams, requests, the map, and the spec board.
[](protophor-plugin.md) lists them.
A link to one of them from cove's pages goes to protophor's site ([Protophor's books](protophor-plugin.md#protophors-books)).
Cove's map places a ticket labeled with one of protophor's pages in its `books` district,
which covers `protophor/*`.
