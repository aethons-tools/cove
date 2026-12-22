---
summary: "Decision record for giving Jam Markdown books (a format, a book build of Jam's own on `unified` and `remark`, and the spec board on it) rather than Antora, Astro Starlight, VitePress, or Astro, and then moving cove's two books to it: the options weighed, the decision, the order (capability first, then migration), and what it costs the shared standards, the other books, and the spec board."
read_when: You are about to bring back AsciiDoc or Antora, move the books to a site framework, add a Markdown extension to the books, retire the spec board's AsciiDoc support, or move another book to Markdown.
owns: the decision on the books' source format and site builder, the order of the capability and the migration, the options weighed, and what would reopen it
prereqs: protophor's markdown-books.md for the format and book-build.md for the build (../protophor.md)
tier: leaf
updated: 2026-12-13
---

# ADR 0003: Markdown books, a Jam capability built by Jam's own book build

**Status:** accepted, December 11, 2026 (COV-572).

## Context

The user wants to edit the books in place:
the page renders, and only the part under the cursor shows its source
(the book-as-home design, part A:
[design](https://github.com/aethons-tools/cove/blob/main/docs/superpowers/specs/2026-12-11-book-as-home-design.md)).
An editor like that maps every rendered character back to its place in the source.

Two spikes rendered the same manual page that way on December 11, 2026.
On AsciiDoc, Asciidoctor gives no source positions inside a block,
so the spike split units by line patterns and guessed where a click landed by matching words.
On Markdown, the remark parser gives every node its exact source offsets,
so units and clicks mapped exactly.
The user saw nothing in AsciiDoc worth a convoluted editor,
and, after trying both spikes, chose Markdown as the path.

The spec board ships with Jam to every installation ([](../protophor-plugin.md)),
so what it works on is part of the product, not only how cove keeps its own books.
And Jam already reads a book site: a `page` link in a session's message resolves through the site's index
([](../usage/jam/session-assistant-links.md)).

What the books' build does today,
and what any replacement must keep ([](../manual.md), [](../manual-books.md)):

* Three versions from three branches: Released, Next, and Goal.
* A team build that shows team-only content, and a customer build that drops it and fails on a leak.
* The customer manual, embedded in Jam at `/app/manual/`, under a content security policy.
* Goal's change marks, compared page by page against Next, and the gate's check on `goal`.
* Mermaid diagrams rendered to SVG files.
* One team site for both books, which has a book switcher and search.

## Decision

**Markdown books are a Jam capability.**
A book is Markdown: CommonMark with GitHub's tables,
YAML front matter, definition lists, and directives
([The books' Markdown](https://aethons-tools.github.io/protophor/architecture/next/markdown-books.html)).
Jam's book build (`manual/bookbuild/`, now protophor's `src/bookbuild/`; [](../protophor.md)) turns a repository's books into a team site and a customer site ([The book build](https://aethons-tools.github.io/protophor/architecture/next/book-build.html)).
It ships in the `spec-board` skill, so any installation can build, preview, and check Markdown books,
and Jam's `page` links read the index it writes.
It is a set of unified plugins over `remark` and `rehype`,
with a page catalog, page layouts written as plain functions, and search by Pagefind on the team site.
The spec board's preview, and part A's editor after it, render a page with the same plugins,
so a page looks the same in the editor and on the site.

**Capability first, then migration**, in this order:

1. **The capability.** The book build, Markdown books in the spec board, Jam's `page` links on a book build's site,
   and the customer manual's content security policy.
   The spec board keeps working on AsciiDoc books as it does today,
   so no installation has to move.
2. **cove's books.** The one-time conversion, cove's builds and checks switched to the book build, and `goal` converted after `main`.
3. **Later, each on its own decision.** The process book and donuts,
   and retiring the spec board's AsciiDoc support when no book needs it.

**Script files, not inline script.**
The customer manual's policy moves from `script-src 'none'` to the Jam app's `script-src 'self'`:
a layout can load script files from Jam's origin,
such as `book.js` for the theme switch and the collapsible nav,
and no page has inline script or inline style ([The site](https://aethons-tools.github.io/protophor/architecture/next/book-build.html#the-site)).

## Options weighed

| Option | Trade-off | Outcome |
| - | - | - |
| **A book build of Jam's own** on `unified` and `remark` | One parser for the site, the preview, and the editor. No layout has inline script or style, so the customer manual fits Jam's policy without exceptions. Versions stay branches, built one by one, as today. It costs a few hundred lines that Jam keeps: the catalog, the nav, the layouts, and the version and book switchers. | **Chosen** (the user) |
| Astro Starlight | Navigation, search, and a polished look come with it. Its pages carry inline scripts, such as the one that sets the color theme before the first paint, and its code blocks set inline styles: Jam's policy blocks both unless each one's hash is pinned and kept up to date across upgrades. Versions need a plugin from outside the project. Its Markdown runs through the Astro pipeline, a second configuration beside the editor's. | Rejected |
| VitePress | A fast site with search built in. Each page is a client-side app, and it has no versions. | Rejected |
| Astro, without Starlight | Routing, a development server, and remark plugins, with no script unless a page adds one. Every layout is still Jam's to write, so it adds a framework to keep up to date and saves only the routing. | Rejected |
| Keep AsciiDoc, with an editor on Asciidoctor.js | The books and Antora stay as they are. The editor maps clicks by guessing, and units come from line patterns: the convoluted implementation the user ruled out. | Rejected |
| Migrate cove's books first, as cove's own tooling | Fewer moving parts at once. The spec board would serve Markdown only, which breaks it for every installation with AsciiDoc books. | Rejected (the user) |

## Consequences

* **Two formats in the spec board for a while.**
  It kept its AsciiDoc path, with Antora, until COV-666 retired that support.
  New editing features, such as part A's editor, come to Markdown books only.
* **The shared standards.** The book build's plugins ship with Jam, not in jam-config's `standards/`.
  Once cove's books move, cove stops loading `standards/extensions/` and `standards/ui/`,
  which stay in its copy, unchanged, for the gate's check.
  It keeps `standards/vale/` and `standards/scripts/`,
  and two shared scripts learn about Markdown in aethons-tools/jam-config ([](../manual-vale.md)).
* **The conversion** of cove's books uses a one-time tool
  (`manual/tools/adoc-to-md.js`, removed once `goal` was [frozen](../manual-books.md#goals-changes)),
  and each page is reviewed rendered.
  The plan was that, once it merged into `main`, the editor would convert `goal`'s pages with the same tool before the next sync,
  so the sync would compare Markdown with Markdown,
  and that a spec board topic still open then would be proposed or converted first.
  `goal` was frozen instead ([Goal's changes](../manual-books.md#goals-changes)), so its pages were never converted.
* **The team site's look** changes: the Spring UI bundle is an Antora theme,
  so the book build has a style sheet of its own, which both sites and the preview use.
* **Anchors** are the headings' GitHub slugs.
  A link from outside the books to an explicit AsciiDoc id that differs from its heading's slug stops landing on the section.

## What would reopen it

* A site framework that builds a site with no inline script or style, with versions from branches, from the same remark plugins.
* The book build growing past what one person can read in an afternoon.
