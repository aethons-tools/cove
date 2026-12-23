---
summary: "Books in Jam: the records Jam keeps for each project's books, requests, and map (`internal/books`, `books.Store`), what a page's text, its as-is text, and its revisions are, what a request's record holds (its fields, lifecycle state, version, and Check state), the import from a checkout (`book_import`, `POST /squawks/books/import`) and who may run it, the project's `books` settings, the reading tools (`book_pages`, `book_read`, `request_read`, `map_read`), and the books API's read routes, which the Jam app's Books view reads."
read_when: You are changing how Jam stores a project's books, requests, or map, importing a checkout's `metafore/`, a `book_import` was refused (also after the default branch's history was rewritten), you are adding or changing a book reading tool or the books API's read routes, or you need where the status view's map and request states come from.
owns: "the books records and `books.Store` (books, files, revisions, requests, the map), the import (its bundle, its route, its rules, and `books.importers`), the project's `books` settings block, the reading tools, and the books API's read routes (`/app/user/api/projects/{project}/books…`). Does NOT own a request's format and Check (books-requests.md), its lifecycle, the editing tools, and the API's write routes (books-lifecycle.md), the map's format and `map_edit` (books-map.md), the generated copy and `book_export` (books-copy.md), a page's Markdown (protophor's markdown-books.md), the Books view in the Jam app (books-view.md), or the status view (status-view.md and status-page.md)."
prereqs: projects.md for a project and its settings
tier: leaf
updated: 2026-12-22
---

# Books in Jam

Jam keeps each project's books, requests, and map as its own records,
so people read them in the Jam app and sessions read them through Jam,
and the status view reads them from Jam's store.
A project has zero or more books, zero or more requests, and at most one map.
The design is `docs/superpowers/specs/2026-12-21-protophor-in-jam-design.md`.

The records hold a page's Markdown ([Markdown books](https://aethons-tools.github.io/protophor/architecture/next/markdown-books.html)),
a request's fields and its anchors ([](books-requests.md)),
and the map's YAML ([](books-map.md)).
People and sessions write requests in Jam,
and Jam applies them to its store when they're built ([](books-lifecycle.md)).
A book can have a generated copy in a repository, which only Jam writes ([](books-copy.md)).
A project moving in imports its books from a checkout first ([The import](#the-import)).

## The records

`internal/books` holds the records and `books.Store`, which keeps them in Postgres.

**A book** has its name, the name of its folder under `metafore/books/` (`help`, `architecture`),
its `book.yml`, and its `label` from there (such as `arch/`; an empty or null one is none).
Its **files** are its pages, its `nav.md` files, its images, and its attachments,
each by its path in the book.
The store lists books, files, and requests in the byte order of their names (`B.png` before `a.md`),
and gives an empty file's bytes as nil, on Postgres as in memory.
`Store.Pages` lists a book's files with only its pages' text, not its images' or attachments' bytes:
the reading tools and the status view read pages with it.

**A page's text** is its Markdown with the open requests' anchors in it,
as a page in `metafore/books/` holds them.
Its **as-is text** is that text with every anchor stripped, as `strip` strips them ([The hash](books-requests.md#the-hash)).
A page's **label** is its book's `label` and its catalog id,
the front matter's `id` or else its path without `.md`,
as a ticket's `page:` label names it;
its **title** is its first level-1 heading (`# Title`, or `Title` over a line of `=`s), as protophor's catalog has it.

**A revision** is one version of a file's as-is text, or of an image's or attachment's bytes.
A change that leaves the as-is text alone, such as placing or dropping an anchor, makes no revision.
Each revision records the request that made it and the commit that landed it ([Applying](books-lifecycle.md#applying)):
the commit on the default branch that changed the book copy's `.manifest`,
which is a pull request's merge commit, or a commit pushed straight to the branch;
or the commit it was imported from.
The latest revision is the file's as-is version, _Next_.
Only applying a request makes a revision once a project writes its requests in Jam;
before that, any import that changes a file does.

**A request** is its id, its parent unit's tracker key, such as `COV-1000`;
its fields and new files ([](books-requests.md#a-requests-fields));
its lifecycle state and its `version` ([](books-lifecycle.md#the-states));
and its **Check state** and findings, which Jam works out on every change ([](books-requests.md#check-in-go)).
Its parent unit's work log is its conversation ([](books-lifecycle.md#the-conversation)),
and the units under that parent are its build.

**The map** is its YAML ([](books-map.md)), parsed into `status.Map` ([The JSON files](status-view.md#the-json-files)),
with its `version`, which each `map_edit` raises, and the commit it was last imported from.

`Store.View` reads a project's records in one snapshot:
a read-only repeatable-read transaction on Postgres,
and a copy of the project taken at once in the memory store.
The reading tools, Check's `books.StoredSet`, and the editing tools' tree read with it,
so a read never mixes two imports, or gives a book that an import dropped meanwhile.
The Jam app's read routes don't read with it yet.
An import stores its records and its Check in one transaction (`Store.ReplaceChecked`):
if the Check fails to store, nothing changes, and the retry sends the `books` signal.

## The import

A session imports a checkout's `metafore/` with the `book_import` tool:

```text
book_import(dir, check?)
```

`dir` is the repository's root in the session's studio, or a folder in it: the tool reads the checkout's root (`git rev-parse --show-toplevel`).
`check` is ignored, and the tool doesn't read it:
Jam runs Check on the set it imports (`books.Check`),
and stores the findings and each request's Check state with the set.
The tool reads the checkout's `HEAD` commit, and `metafore/books/`, `metafore/requests/`, and `metafore/map.yml` as that commit holds them
(`git ls-tree` and `git show HEAD:<path>`, never the working tree, so it never sends a file that git ignores or that isn't committed),
and posts them to `POST /squawks/books/import` as one bundle, for the session's project:

```json
{"commit":"b86eb3b1…",
 "books":{"help":{"files":{"book.yml":"<base64>","nav.md":"<base64>","start/signing-in.md":"<base64>"}}},
 "requests":{"COV-877":{"files":{"request.yml":"<base64>","architecture/usage/jam/books.md":"<base64>"}}},
 "map":"<map.yml's text>"}
```

An import replaces the project's books, requests, and map with the bundle's, all at once:
a book, file, or request that the bundle doesn't hold is gone,
and a file whose as-is text or bytes differ from its latest revision gets a new revision.
Importing the same tree twice changes nothing.

| Jam refuses an import | With |
| - | - |
| from a session whose role the project's `books.importers` doesn't list | 403 |
| of a commit that isn't on the default branch of the project's first `repos:` entry, or that the last import's commit isn't an ancestor of | 409, naming the commit |
| for a project with no `repos:` entry | 409 |
| for a project with a generated copy, which writes its requests in Jam ([Cutting over](books-copy.md#cutting-over)) | 409 |
| with a `map.yml` that isn't valid | 422, and the `bad-map` findings |
| with a book whose `book.yml` isn't valid, or whose `label` isn't one | 422, and the finding |
| with a book with no `book.yml`, or a request with no `request.yml` | 422, and the finding |
| larger than 64 MiB | 413 |
| that isn't a bundle: no full commit id, or a folder or path that isn't a clean relative one | 400 |
| when the first `repos:` entry's connection isn't a live GitHub connection | 409 |
| while the first `repos:` entry's connection is rate limited, without asking GitHub | 429, with `Retry-After` in seconds; the error says when the limit lifts |
| when GitHub can't answer the check | 502 |

Jam checks the commit through GitHub's compare API with the `repos:` entry's connection,
so a feature branch's or a stale checkout's books never replace `main`'s.
A refused import changes nothing; its answer is `{"error", "findings"}`.
An import that stands answers `{"commit", "changed", "books", "requests", "map"}`,
where `changed` says whether any record changed.
The tool refuses, before it posts, a checkout whose `metafore/` has changes `HEAD` doesn't hold.
`internal/jam/squawks_books_import.go` holds the route (`BooksImport`) and its GitHub check (`GitHubCommits`),
`internal/books/bundle.go` and `check.go` the bundle, its `book.yml` and `map.yml` checks, and Check,
and `cmd/jam-studio-agent/mcp_books_import.go` the tool.

If someone rewrites the default branch's history, such as with a force-push,
the last import's commit may no longer be on it,
and Jam then refuses every later import with 409.
To recover, an admin clears the project's stored commit in Jam's Postgres database,
here for the project `cove`:

```sql
UPDATE book_sets SET commit = '' WHERE project_id = (SELECT id FROM projects WHERE name = 'cove' AND status = 'live');
```

Jam takes an empty stored commit as no last import:
it checks the next import's commit against the default branch only, as for a project's first import,
and the project's records and their revisions stay as they are.

A project's settings have a `books` block,
editable in the console in the project's **Books** section ([projects](projects.md)):

```yaml
books:
  importers: [editor]   # the roles whose sessions may import; none by default
  writers: [editor]     # books-lifecycle.md
  reviewer: reviewer
  approvers: [you]
  copies: {}            # books-copy.md
```

## The reading tools

A session reads its project's books with these tools,
each a route under `/squawks/books/`:

| Tool | Answers |
| - | - |
| `book_pages(book?)` | Each book's name and label, and its pages' paths, labels, and titles: the pages protophor's catalog counts, not a nav file or a file in an `exclude` folder |
| `book_read(page, requests?)` | A page's Markdown by its path under `metafore/books/`: its as-is text, or, with `requests` (ids, or `all`; `all` anywhere in the list means all), its text with them applied, in `after` order, as `overlay` applies them |
| `request_read(id)` | A request's fields as `request.yml`, its new files' paths, its lifecycle state, its version, its Check state (null when Jam hasn't checked it, or when its `request.yml` doesn't parse), and its findings |
| `map_read()` | The map, as `status.Map`, its YAML as written, and its version ([](books-map.md#reading-and-changing-it)) |

The editing tools are in [](books-lifecycle.md#editing-a-request),
`map_edit` is in [](books-map.md#reading-and-changing-it),
and `book_export` is in [](books-copy.md#the-export).

## The books API

The Jam app reads a project's books from these routes,
for a member of the project; anyone else gets 404, as for an unknown project:

| Route | Answers |
| - | - |
| `GET /app/user/api/projects/{project}/books` | `BooksView`: each book's name, label, and nav, and the open requests with their titles and states |
| `GET …/books/{book}/pages/{path}` | `BookPage`: the page's text, its as-is text, its label, its title, its revisions (commit and time), and the open requests with an anchor in it |
| `GET …/books/{book}/files/{path}` | an image or an attachment, as [attachments](attachments.md#safety) serves a download |
| `GET …/books/requests/{id}` | `BookRequest`: its `request.yml`, its new files, its lifecycle state, its version, its Check state (null when Jam hasn't checked it, or when its `request.yml` doesn't parse), and its findings |

The editor writes through the routes in [](books-lifecycle.md#editing-a-request).
In these routes, `{book}` is the book's folder under `metafore/books/`, such as `help`,
not the `name` in its `book.yml`.

The files route follows the attachments' safety rule:
every answer carries `X-Content-Type-Options: nosniff` and `Content-Security-Policy: sandbox`,
only raster images (`png`, `jpeg`, `gif`, `webp`) are served inline,
and everything else, HTML and SVG included, is served as a download (`Content-Disposition: attachment`),
so a file in a book never runs as Jam's page.

`internal/jam/userui/apitypes.go` holds the types, mirrored in `web/app/src/api/types.ts`.
In `BooksView`, each open request has the pages it has an anchor in (`pages`);
`BookRequest` has the moves the viewer may make on it now (`moves`: `edit`, `propose`, `approve`, `apply`, `remove`),
as its state and their rights allow, which the Books view's request panel offers as buttons.
A `books` signal reaches the app's live events on each import that changes a project's records,
as `changed` does for units.
