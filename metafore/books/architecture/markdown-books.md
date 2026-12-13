---
summary: "The source format of a Markdown book, the format Jam's book build reads: where a book's pages, images and attachments live (book.yml, areas, nav.md), the front matter each page carries, and the Markdown they are written in (CommonMark, GitHub tables, definition lists, links to .md pages, heading slugs, mermaid fences, and the :::internal, :::note and change directives). It also gives the docs-audit flags for cove's architecture book."
read_when: You are writing or converting a page of a Markdown book, setting up a repository's Markdown book, adding a page, an area or an image to a book, marking content team-only or a goal change, or changing what the book build accepts. Or you are running the docs-audit checker on the architecture book.
owns: the books' layout on disk (book.yml, areas, nav.md, images/, attachments/), the page front matter, and the Markdown syntax the books use. Does NOT own how they are built (book-build.md), the versions and the team-only build (manual.md), what the change marks mean and the Changes page (manual-books.md), or diagrams' rendering (manual-diagrams.md).
prereqs: decisions/0003-markdown-books.md for why Markdown
tier: leaf
updated: 2026-12-13
---
# The books' Markdown

A Markdown book is the format that Jam's book build reads ([](book-build.md)),
in any repository that uses it.
A page is plain CommonMark with GitHub's tables,
a few extensions that the book build's plugins read,
and nothing else: the build fails on raw HTML,
except HTML comments and a table that doesn't fit GitHub's ([Tables](#tables)).
Write one clause per line (semantic line breaks), so diffs read clause by clause.

## The layout

A book is a folder with a `book.yml`:

```yaml
name: jam                 # the book's name in URLs
title: Jam manual
nav: [nav.md, projects/nav.md, commands/nav.md, conventions/nav.md]
internal_areas: []        # areas the customer build drops whole
exclude: []               # folders that are not pages, such as superpowers/
```

* **Areas** are the book's top folder and the folders that `nav` names, each with its own `nav.md`.
A book with one area has only its top folder, and its `nav` is `[nav.md]`.
A folder that `exclude` names, such as a folder of design notes, stays outside the book.
* **A page** is a `.md` file in the book, other than a `nav.md`.
Its URL is its path in the book, so `concepts/spec-board.md` is `concepts/spec-board.html`, as under Antora.
Its id is its path without `.md` unless the front matter sets `id`;
the `page:<id>` labels on Linear name it.
* **Images** are in an `images/` folder, and clickable mockups (HTML) in an `attachments/` folder,
each beside the pages that use them, in the area or the book's top folder.
* **`nav.md`** is a nested bullet list.
An item is a link to a page, or plain text that heads the items under it.

## Front matter

Every page opens with YAML front matter, then its title as the only level-1 heading:

```markdown
---
id: projects/agent-context
conventions: [sentence-case]
---
# Telling a project's agents what they need to know
```

| Field | What |
| --- | --- |
| `id` | The page's id, when it differs from its path. |
| `conventions` | The anchors in the Conventions area (`conventions/index.md`) that the page follows. |
| `summary`, `read_when`, `owns`, `prereqs`, `tier`, `updated` | A docs tree's page metadata, such as this architecture book's, which the docs map and the docs audit read. |
| `internal: true` | The whole page is team-only ([Marking content internal](manual.md#marking-content-internal)). |
| `normative: true` | The page states rules, in RFC 2119 words ([](manual-vale.md)). |
| `change: COV-508` | The whole page is the change `COV-508`, a change mark ([Goal's change marks](#goals-change-marks)). |

## The Markdown

* **Links between pages** are relative links to the `.md` file:
`[the agent context](../projects/agent-context.md)`, with `#slug` for a section.
A link with no text, `[](agent-context.md)`, shows the page's title.
They work on GitHub as they do on the site.
The build fails on a link to a page or a section that isn't there.
* **Section ids** are the headings' slugs, as GitHub makes them:
`## Checkpoints and Propose` is `#checkpoints-and-propose`.
A page has no explicit ids.
* **Definition lists**: the term on its own line, then its text on lines that start with `: `,
and a blank line before the next term
(without it, the next term joins the text):

  ```markdown
  Released
  : What the latest release does.

  Next
  : What `main` does.
  ```
* **Notes**: a `:::note` container, closed by `:::`.
* **Comments**: `<!-- … -->`, which neither build publishes.
* **Request anchors** (`mf-change`, `mf-insert`, `mf-delete`) in a page in `metafore/books/`: the build renders the as-is text and drops them ([Request anchors](book-build.md#request-anchors)).
* **Images**: `![The project page](images/project-page.png)`, with the alt text required.
* **Diagrams**: a `` ``  ```mermaid ```` fence with its alt text after the language,
`` ``  ```mermaid alt="A pull request passes the gate, then the review" ````
([](manual-diagrams.md)).
An alt text with a `"` in it goes in single quotes (`alt='Say "hi"'`), and one with a `'` in double quotes:
the build reports an alt text that holds its own quote, even escaped.

### Tables

A table is a GitHub table, its first row the header.
A cell holds one paragraph of inline text.
A table that needs more, such as a list in a cell,
is an HTML `<table>` with no attributes but `colspan` and `rowspan` on a cell,
and an `href` on a link (`<a>`) that is relative or an `http`, `https` or `mailto` URL:
the one place raw HTML is allowed.

### Team-only content

| What | How |
| --- | --- |
| A block, or several | a `:::internal` container, closed by `:::` |
| A phrase | `:internal[the phrase]` |
| A whole page | `internal: true` in its front matter |
| A whole area | the area in `book.yml`'s `internal_areas` |

A container inside another uses one more colon on its fences (`::::internal` around a `:::note`).
What the two builds do with them, and the leak checks: [Marking content internal](manual.md#marking-content-internal).

### Goal's change marks

The book build still supports change marks, though no book has them:
they were `goal`'s, and `goal` is frozen (COV-586).

| What | How |
| --- | --- |
| A block, or several, or a section | a `:::change{id=COV-508}` container around them, closed by `:::` |
| Removed text, with no new text in its place | a `::change{id=COV-508}` line where it was |
| A removed page | `::change{id=COV-508 removed=projects/old-page.md}`, in the change's section of the Changes page |
| A whole page | `change: COV-508` in its front matter |

Removed text goes with the first `::change` line among the differences around it.
A `::change` line also ends a change site, so the new text on each side of it gets a site of its own,
and a site whose new text replaced the removed text links to the site that shows it.
What the marks mean, and the Changes page: [Goal's changes](manual-books.md#goals-changes).

## Auditing the architecture book

The docs-audit checker (`docs_audit.py`, in the studio image's `docs-audit` skill; its SKILL.md has the flags)
reads cove's architecture book as any Markdown docs tree:
front matter as metadata, relative links as links, and `metafore/books/architecture/INDEX.md` as the map.
These are the flags:

```bash
python3 <skill>/scripts/docs_audit.py metafore/books/architecture --exclude nav.md \
  --exclude changes.md --repo-url https://github.com/aethons-tools/cove/blob/main
```

* `nav.md` is the nav, not a page, so it has no front matter.
* `changes.md` is a book's Changes page, which goes with change marks:
the build puts it at the top of the nav, so it is in neither `nav.md` nor the map.
No book has one now, since `goal` is frozen
([Goal's changes](manual-books.md#goals-changes)).
* `--repo-url` makes a link to a file outside the book, such as a design in `docs/superpowers/`, count as a link.
