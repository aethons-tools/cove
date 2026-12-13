---
summary: Mermaid diagrams in the books—`mermaid` fences with `alt="…"` rendered at build time to SVG image files by the book build's diagrams.js plugin with mmdc and headless Chrome (scripts/manual-browser.sh), cached in manual/build/diagrams/, and dropped from the customer manual when internal.
read_when: You are drawing a diagram in a book, a build fails on a mermaid block, you are bumping mmdc, puppeteer or the pinned Chrome, or a books build can't find a headless Chrome.
owns: how the books use the diagrams.js plugin (manual/bookbuild/plugins/diagrams.js), its failures and options, the mmdc and puppeteer pins and manual/.puppeteerrc.cjs, scripts/manual-browser.sh, and the diagram cache (manual/build/diagrams)
prereqs: manual.md for the manual, its builds and marking content internal
tier: leaf
updated: 2026-12-13
---
# Diagrams in the books

A diagram in any book is Mermaid source in its page.
The build renders it to an SVG image file,
so the page never carries inline SVG:
Jam's content security policy for `/app/manual/` blocks inline styles,
and Mermaid styles its SVG with one.

````markdown
```mermaid alt="A pull request passes the gate, then the review, then merges"
graph LR
  PR --> gate --> review --> merge
```
````

* **`alt` is required.**
It becomes the image's alt text and the SVG's `<title>`.
A diagram inside a `:::internal` container is an internal diagram.
* **Failures fail the build**,
naming the page and the line of the fence:
a fence with no `alt`,
an `alt` that holds its own quote, even escaped ([The Markdown](markdown-books.md#the-markdown)),
a diagram that `mmdc` can't render (its error follows),
and an `mmdc` run that takes longer than two minutes (the option `timeout_ms`, default 120000),
so a hung Chrome fails the page instead of the build hanging.
* **How**: the book build's `diagrams.js` plugin ([](book-build.md)), in every build, the customer one too.
It runs `mmdc` (`@mermaid-js/mermaid-cli`, pinned with `puppeteer` in `manual/package.json`)
and adds the SVG beside the page as the image `_diagrams/<hash>.svg`.
With no headless Chrome and the option `missing_browser: note`, as the spec board sets it,
each diagram shows its source with the note `Diagram not drawn: no headless Chrome`,
and the build logs one warning.
`manual/.puppeteerrc.cjs` keeps `npm ci` from downloading a browser.
* **Chrome**: `mmdc` runs with `$JAM_BROWSER`,
else the kit's `/opt/chrome-headless-shell/chrome-headless-shell`.
`scripts/manual-browser.sh` runs the shared `standards/scripts/browser.sh`, which prints that path,
or, on linux64 without either,
fetches a pinned, sha256-verified chrome-headless-shell (Chrome for Testing) into `build/chrome/` (git-ignored).
Every build that renders the books runs it:
`scripts/manual.sh` (so `just build` and the release),
`just manual`, `just manual-site`,
the gate's customer manual,
and the team site workflow.
Locally a missing Chrome fails the build only when it has a diagram to render.
Its pin is in that script, in jam-config: bump it with `puppeteer`'s in `manual/package.json`.
* **Cache**: renders are kept in `manual/build/diagrams/` (git-ignored),
keyed by the source and `mmdc`'s version,
so an unchanged diagram never starts Chrome.
No rendered diagram is committed: the source in the page is the only copy.
* **Tests**: the book build's tests (`manual/bookbuild/test/diagrams.test.js`) render diagrams with a stub `mmdc`;
the gate's customer manual build renders the manual's diagrams with the real one.
