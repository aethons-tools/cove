---
summary: "The metafore plugin: the aethons-tools/metafore repository, which is a Claude Code marketplace holding one plugin, metafore; the plugin's skills and its one command, metafore; metafore.yml, which tells the tools a repository's branches, checks, and site; book.yml's label; how a release is built and pinned; and how Jam installs it. Metafore's own books live in the same repository."
read_when: You are changing what the metafore plugin holds, releasing it, adding metafore to a role or to a repository, writing or reading metafore.yml, or a studio has no metafore command or skill.
owns: the aethons-tools/metafore repository's layout, the aethons-tools marketplace, the plugin's skills and the metafore command's subcommands, the metafore.yml format and its defaults, book.yml's label, and the release (the plugin branch and its tags). Does NOT own the books' format, requests, the map, the book build or the spec board (their own pages, which move into this repository with this one), or how cove uses the plugin (metafore.md).
prereqs: metafore.md for why metafore is a plugin and what cove keeps
tier: leaf
updated: 2026-12-12
---
# The metafore plugin

Metafore is a Claude Code plugin, `metafore`,
in the `aethons-tools` marketplace.
Its repository, `aethons-tools/metafore`, holds the plugin, its tools' sources, and metafore's own books.
A role has metafore when its model spec lists `metafore@aethons-tools` in its plugins
([](usage/jam/model-specs.md)).
Cove is one repository that uses it ([](metafore.md)).

This page moves into the metafore repository with the pages that describe metafore,
and becomes the first page of its architecture book.

## The repository

```text
.claude-plugin/marketplace.json  the aethons-tools marketplace: one plugin, metafore
plugin/                          what the marketplace installs, as built on the plugin branch
  .claude-plugin/plugin.json     the plugin's name and version
  skills/metafore/SKILL.md       books, requests, and the map
  skills/spec-board/SKILL.md     the spec board
  bin/metafore                   the command
  lib/                           the executables and their packages
src/
  bookbuild/                     the book build and the request tool, with package.json and its lockfile
  specboard/                     the spec board, with package.json and its lockfile
  cli/                           the metafore command
metafore.yml                     the tools' settings for this repository
metafore/
  books/architecture/            metafore's architecture book
  requests/                      its open requests
```

The repository is public, as cove is.
On `main`, `plugin/` holds the skills and `plugin.json`, but no `lib/`.
`marketplace.json` names the plugin's source as this repository at the `plugin` branch, in the folder `plugin/`,
so Claude Code installs a built plugin.

## The skills

`metafore`
: Tells an agent how to read and change a repository's books:
the layout under `metafore/`, a page's front matter, a request's anchors and `request.yml`,
and the `metafore` commands that check, build, and apply them.
It holds the format, not a team's process:
who approves a request, and when it lands, are the role's to say.

`spec-board`
: The spec board's skill, which jam-studio-base seeds today:
when to open a board, and how to run it with `keep_start`, expose it, and post the link.
It runs `${CLAUDE_PLUGIN_ROOT}/bin/metafore board`.

## The metafore command

`bin/metafore` runs the executable in `lib/` for the machine's architecture.
The executable is built with Node's single-executable support, as `specboard` is today,
so a studio needs no `node` or `npm`.
Every subcommand runs in the repository at the current directory, or at `--root`.

| Command | Does | Today |
| --- | --- | --- |
| `metafore build [--requests <id,…\|all>]` | Builds the books, the working tree as the version its branch is | `just manual`, `cli.js` |
| `metafore site [--customer]` | Writes the team site, or the customer site, for the repository to publish | `just manual-site`, `specboard site` |
| `metafore request check\|apply\|remove\|overlay` | The request commands | `just request` |
| `metafore board serve\|new\|open\|tidy` | The spec board | `specboard` |
| `metafore --version` | Prints the plugin's version and its packages' | `specboard --version` |

The arguments are the ones each tool takes today.
`metafore build` and `metafore site` find the books themselves:
every folder under `metafore/books/` that holds a `book.yml`.

## metafore.yml

`metafore.yml` at the repository's root tells the tools what they can't find in `metafore/`.
It replaces `specboard.yml`.
Every key has a default, so a repository that takes the defaults needs no file,
and an unknown key is an error.

```yaml
main: main                        # the as-is branch: requests are written on it
release: release                  # the released branch, Released on the site
request_branch: manual/request-{id}
site:
  title: Jam books                # the team site's title; the repository's name by default
  customer:                       # omit for no customer site
    book: help                    # the book the customer site builds
    base: /app/manual/            # its path on its host
    back: {text: Back to Jam, href: /app/}   # the link at the top of each page
checks:
  vale: scripts/vale.sh           # takes page paths; omit to skip
  audit:                          # the docs-audit skill; omit to skip
    path: metafore/books/architecture
    exclude: [superpowers/*]
    repo_url: https://github.com/aethons-tools/cove/blob/main
```

`main`, `release`, `request_branch`, and `checks` are `specboard.yml`'s keys, unchanged.
`site` takes the place of what cove's scripts and the book build hard-code today:
the team site's title, the customer book, its base, and its link back to the app.

## A page's label

`book.yml` takes a `label`:
the prefix of its pages' labels in a ticket's `page:` label.
It's empty by default.
Cove's architecture book sets `label: arch/`,
which the book build gives today to any book named `architecture`.
Metafore's own architecture book sets `label: metafore/`,
so `page:metafore/metafore-requests` and `page:arch/metafore-requests` can't be confused.

## A release

Metafore's release workflow runs when a `v<version>` tag is pushed on `main`.
It builds `lib/` for each architecture Jam's studio images run on,
checks it with `metafore --version`,
and commits `plugin/` with `lib/` to the `plugin` branch,
tagged `plugin-v<version>`.
`plugin.json`'s `version` is the tag's version.

A studio gets the plugin when its image is built ([](usage/jam/model-spec-harness.md)),
from the `plugin` branch as it is then.
A repository's gate and site build don't run a plugin:
they run a pinned copy of `src/` ([](metafore.md)).
A release that changes a format,
such as a new key in `request.yml`,
reaches a repository's pages in the same pull request that moves its pin.

## In Jam

Jam knows the `aethons-tools` marketplace
as the source `aethons-tools/metafore`,
beside `claude-plugins-official`.
Adding it is a code change in `internal/jam/modelspec`,
as adding any marketplace is.
An operator adds the plugin to a role in the console, in the model spec's **Plugins**.

The spec board's Jam features, the status page's Board and pointing,
work when the board runs in a Jam studio, as they do today;
elsewhere, the board works without them.

## Metafore's books

Metafore writes its own pages as it asks other repositories to:
an architecture book in `metafore/books/architecture/`, with requests in `metafore/requests/`.
Its workflow builds them with `metafore site`
and publishes the team site on GitHub Pages, at `https://aethons-tools.github.io/metafore/`;
there is no customer site.
Its tickets are in the COV team in Linear, labeled with its pages, such as `page:metafore/book-build`.

## The move

These pages move from cove's architecture book into metafore's,
with their text as it is when they move:
`markdown-books.md`, `book-build.md`, `manual-diagrams.md`, `metafore-requests.md`, `metafore-map.md`,
and `manual-specboard.md` with its four pages:
`-marks`, `-check`, `-checkpoints`, and `-coediting`.
This page takes the place of `specboard-skill.md`, which goes.
Where those pages name `manual/bookbuild/`, `manual/specboard/`, `just`, or `specboard.yml`,
they name `src/`, the `metafore` command, and `metafore.yml` instead,
and where they name a book by its name to give it a label, they name `label`.
