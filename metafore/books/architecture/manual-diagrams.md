---
summary: Mermaid diagrams in the books—`[mermaid,alt="…"]` blocks rendered at build time to SVG image files by the shared standards/extensions/diagrams.js with mmdc and headless Chrome (scripts/manual-browser.sh), cached in manual/build/diagrams/, and dropped from the customer manual when internal.
read_when: You are drawing a diagram in a book, a build fails on a mermaid block, you are bumping mmdc, puppeteer or the pinned Chrome, or a books build can't find a headless Chrome.
owns: how the books use diagrams.js (from standards/extensions), the mmdc and puppeteer pins and manual/.puppeteerrc.cjs, scripts/manual-browser.sh, and the diagram cache (manual/build/diagrams)
prereqs: manual.md for the manual, its builds and marking content internal
tier: leaf
updated: 2026-12-02
---
# Diagrams in the books

A diagram in any book is Mermaid source in its page.
The build renders it to an SVG image file,
so the page never carries inline SVG:
Jam's content security policy for `/app/manual/` blocks inline styles,
and Mermaid styles its SVG with one.

:::mf-change{req=COV-594 id=9}
```asciidoc
.How a change lands
[mermaid,alt="A pull request passes the gate, then the review, then merges"]
----
graph LR
  PR --> gate --> review --> merge
----
```
:::

* **`alt` is required.**
It becomes the image's alt text and the SVG's `<title>`.
:mf-change[A block's id, role, and title carry over to the image,
so `[mermaid.internal,alt="…"]` is an internal diagram.]{req=COV-594 id=10}
* **Failures fail the build**,
naming the page and the line of :mf-change[the block's opening `----`:
a block with no `alt`,
and a block that]{req=COV-594 id=11} `mmdc` can't render (its error follows).
* **How**: :mf-change[`standards/extensions/diagrams.js`, shared from `aethons-tools/jam-config` (never edited here),
an Antora extension that every playbook registers (the customer one too),
adds an Asciidoctor block processor for `mermaid` listing blocks.
It runs `mmdc` (`@mermaid-js/mermaid-cli`, pinned with `puppeteer` in `manual/package.json`)
and adds the SVG to the page's module as the image `_diagrams/<hash>.svg`.]{req=COV-594 id=12}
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
* **Tests**: :mf-change[the extension's tests (`standards/extensions/test/diagrams.test.js`) run in jam-config's gate;
here, the gate's customer manual build renders the manual's diagrams with the real `mmdc`.]{req=COV-594 id=13}
