---
summary: "A book's generated copy in a repository: the project's `books.copies` settings, what the copy holds, its manifest (`.manifest`), `book_export`, which writes a request's changes into a checkout for its build pull request, `jam books verify`, which a repository's gate runs, two pull requests that change one file, and how a project cuts over from writing requests in git to writing them in Jam."
read_when: You are changing `book_export`, the manifest's format, or `jam books verify`, the gate fails `jam books verify`, a build pull request's manifest conflicts, you are setting up a book's generated copy for a project, or cutting a project over.
owns: "the generated copy, its manifest, `book_export`, `jam books verify`, the `books.copies` settings, and the cut-over. Does NOT own applying a request on merge (books-lifecycle.md), a request's format (books-requests.md), or the records (books.md)."
prereqs: books-lifecycle.md for the states and applying
tier: leaf
updated: 2026-12-21
---

# The generated copy

A book can have a **generated copy**:
its as-is files in a folder of a repository, written only by Jam.
Sessions working on code read the copy in their checkout,
and a page changes in the same pull request as the code it describes.
A copy is optional per book: a project can keep its books in Jam with no repository.
The design is `docs/superpowers/specs/2026-12-21-protophor-in-jam-design.md`, §4.

## Settings

A project's `books.copies` names each book's copy, by the book's folder:

```yaml
books:
  copies:
    help: {repo: aethons-tools/cove, path: metafore/books/help}
    architecture: {repo: aethons-tools/cove, path: metafore/books/architecture}
```

`repo` must be one of the project's `repos:` entries, matched ignoring case;
a copy saved in the console keeps the project's own spelling of it.
Each copy is editable in the console, in the project's **Books** section ([projects](projects.md)).

## What the copy holds

The copy's folder holds the book's files as Jam's store has them:
each page's as-is text, with no anchors, `book.yml`, the `nav.md` files, the images, and the attachments,
each at its path in the book,
and the manifest.
No person or session edits it by hand.
`jam books verify` fails a change whose files don't match their manifest lines.
A hand edit that also rewrites its line passes the gate,
but Jam then refuses to apply the request when the pull request merges,
because the line's hash isn't that of its own result ([Applying](books-lifecycle.md#applying)).

## The manifest

`.manifest`, at the copy's root, has a line for each other file in the copy, sorted by path:

```text
# Written by Jam's book_export for project jam, book help. Don't edit.
concepts/books.md sha256:4e1f… 12 COV-1000
images/books-edit.png sha256:9a03… 1 COV-1000
start/signing-in.md sha256:0b7c… 3 -
```

Each line is the file's path, the SHA-256 of its bytes, the store revision it was exported from,
and the request that exported it, or `-` for a whole export.
A file's line changes only when the file does,
so two pull requests that change one file change the same line.

## The export

A build session writes the copy's change with the `book_export` tool:

```text
book_export(dir, request?)
```

`dir` is the repository's root in the session's studio.
With `request`, Jam answers the files that the request changes in each book with a copy in that repository,
with the request applied to the store's text now,
and each file's manifest line, naming the request with the revision that applying it makes.
The tool writes them under each copy's `path`, deletes the pages the request removes,
and rewrites the manifest lines.
Jam refuses a request that isn't `approved` or `building`, or that Check doesn't give `ready` (409, with the findings).
Without `request`, it writes each copy whole, as the store has it now, for a cut-over or a new copy.
The tool reads `GET /squawks/books/export` (`internal/jam/squawks_books_export.go`, `cmd/jam-studio-agent/mcp_books_export.go`),
for a session whose role is in `books.writers`.

The session commits what the tool wrote with the code.
In a plan of several units, the wire-up unit's session exports, as it applied a request before.

## jam books verify

A repository's gate runs `jam books verify`, from the repository's root:
it finds each `.manifest` under the tree, and fails when a file in that folder has no line,
a line's file is missing, or a file's hash isn't its line's.
It prints each difference, one a line, and exits 1;
it exits 0 when every copy matches.
It reads only the checkout, so the gate needs no access to Jam,
and any project's repository can run it.
`cmd/jam/books_verify.go` holds it.

The gate also runs Vale and the docs audit on the copy, as on any docs.

## Two pull requests on one file

Two open build pull requests that change one file conflict in git, on its manifest line.
The second to merge rebases, and its session calls `book_export` again,
which exports from the store's text now, with the first request applied.
So a merged copy never holds a request applied to a text the store didn't have.

## Cutting over

A project whose requests are written in git cuts over to writing them in Jam once:

1. Its importer runs a last `book_import` from the default branch ([](books.md#the-import)).
   Its requests come in `approved`: a request on the default branch was agreed when its pull request merged.
   Merge a request that's still in an open pull request first, or write it again in Jam.
2. An admin sets the project's `copies` in the console.
   From then, Jam refuses `book_import` for the project (409): Jam is the books' source.
3. A pull request runs `book_export(dir)` without a request,
   deletes `metafore/requests/` and `metafore/map.yml`,
   and replaces the gate's request check with `jam books verify`.

Cove cuts over this way at the end of stage 2.
