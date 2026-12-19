---
summary: The shared book standards (Vale style, UI layer, Antora extensions) that every Aethon's Tools book repo uses, and how they are copied and checked.
read_when: You build, lint or style a book in any Aethon's Tools repo, or want to change the shared rules, UI or extensions.
---

# Shared book standards

The writing rules, look and Antora extensions that all Aethon's Tools books
share. aethons-tools/jam-config owns them. Each book repo (the Jam repo,
donuts) holds an exact copy in its own `standards/`, so it builds its books
from its own checkout.

**Never edit the copy in a book repo.** Its gate runs `scripts/check.sh`,
which fails on any change. Change jam-config instead (see "Changing it").

## Layout

| Path | What |
|---|---|
| `vale/Jam/`, `vale/config/` | The `Jam` Vale style, its scripts, and the `Jam` word list |
| `vale/google.pin`, `vale/vale.pin` | The Google package, Vale, and Asciidoctor.js versions and sha256s |
| `vale/test/` | Pages the style test lints |
| `ui/spring.pin` | The Spring UI bundle (antora-ui-spring) version, URL, and sha256 |
| `ui/supplemental/` | Our layer on the Spring UI: CSS, partials, a helper |
| `extensions/` | Antora extensions: `internal.js` with `internal-blocks.js`, `diagrams.js`, `prerelease.js`, `changes.js`; their tests in `extensions/test/` |
| `scripts/vale.sh` | Runs Vale on the pages it is given |
| `scripts/ui.sh` | Fetches and verifies the Spring bundle |
| `scripts/browser.sh` | Prints a headless Chrome for diagrams |
| `scripts/pin.sh`, `scripts/check.sh` | Write and verify `PIN` in a copy |
| `PIN` | Only in a copy: the jam-config commit and a sha256 of every file |

The scripts work from `standards/` at the top of any repo. They write only to
`build/` and `.vale/` at the repo's top; ignore both in git.

## Using it in a book repo

### Vale

- `.vale.ini` at the top says `StylesPath = build/vale`.
- The repo's own `scripts/vale.sh` picks its pages and runs
  `standards/scripts/vale.sh PAGE...`. It assembles `build/vale/` from
  `vale/`, the pinned Google package, and then the repo's own `styles/`, if
  any. So a word list of the repo's own goes in
  `styles/config/vocabularies/<Name>/`, and `.vale.ini` says
  `Vocab = Jam, <Name>`.
- Errors and warnings fail the run; suggestions are only reported.
- The `Jam` rules check only normative pages: an AsciiDoc page whose header
  sets `:page-normative:`, or a Markdown page whose YAML front matter (the
  `---` block at the top) sets `normative: true`. They skip code: on a
  Markdown page, the front matter, fenced and indented code blocks, inline
  code, and HTML comments.
- Vale reads Markdown itself, so the script looks for `asciidoctor` (else
  installs the pinned Asciidoctor.js into `.vale/`) unless every page it is
  given is Markdown (`.md` or `.markdown`).
- `--which` prints the Vale it runs; `--styles` only assembles `build/vale/`.

### The UI

Run `standards/scripts/ui.sh` before the build: it writes
`build/ui-spring.zip`, or the path it is given. In the playbook (paths are
relative to it):

```yaml
site:
  title: Some books            # the brand in the header
  keys:
    book_accent: '#2a6fdb'     # optional; default #a8285a
    book_accent_dark: '#7fb0ff' # optional; default book_accent, else #e07aa5
    related_sites: 'Jam books=https://…;Process=https://process.aethons.tools' # optional, header links
ui:
  bundle:
    url: ./build/ui-spring.zip
  supplemental_files: ./standards/ui/supplemental
```

The layer keeps the Next and Goal banners for the versions `next` and `goal`.

### Extensions

```yaml
antora:
  extensions:
  - require: ./standards/extensions/internal.js
  - require: ./standards/extensions/diagrams.js
  - require: ./standards/extensions/prerelease.js
    versions: [goal]           # opens the site on the other version
  - require: ./standards/extensions/changes.js
    versions: {goal: current}  # shows goal's changes against current
    unmarked: error            # or show: list unmarked differences, don't fail
asciidoc:
  attributes:
    internal: ''               # the team build; leave it unset for a public one
  extensions:
  - ./standards/extensions/internal-blocks.js
```

They load `@asciidoctor/core` and `mmdc` from the book repo's own
`node_modules`, wherever it is. Pin `antora` and `@asciidoctor/core` (and
`@mermaid-js/mermaid-cli` for diagrams) in the repo's `package.json`.

#### Marking content internal

With `internal` unset, `internal.js` drops pages with `:page-internal:`,
modules listed under `ext.internal.modules` in `antora.yml`, `[.internal]`
blocks and phrases, and files only they use. It fails the build when a kept
page links to dropped content. With `internal` set, it keeps everything and
the UI marks it "Team" and "Team only". The header comment of `internal.js`
has the details.

#### Diagrams

`diagrams.js` turns a `[mermaid,alt="…"]` listing block into an SVG image
file, rendered by `mmdc` with headless Chrome. Before the build:
`export JAM_BROWSER="$(standards/scripts/browser.sh)"`.
Without headless Chrome, the build fails, unless the extension has
`missing_browser: note`: then each diagram shows its source with the note
"Diagram not drawn: no headless Chrome", and the build logs one warning.
A block still needs `alt`.

#### Goal's changes

When the site builds both versions, `changes.js` compares each goal page
with its page in the other version, block by block. The author lists each
change as a section of `changes.adoc` (in ROOT) and marks the text it
changes (`[change=<id>]`, `:page-change: <id>`, `change::<id>[]`). Each
change site gets the old text, an anchor, and links to the change and to its
previous and next site; the Changes page tops the nav and lists every site.
An unmarked difference fails the build unless `unmarked: show`. The header
comment of `changes.js` has the details; the styles are in `ui/supplemental/css/book.css`.

## Changing it

1. Open a pull request to aethons-tools/jam-config that changes `standards/`.
   Its gate runs the tests here: `npm test`, `standards/scripts/vale.test.sh`
   and `standards/scripts/check.test.sh` (`just test`).
2. After the merge to `main`, the sync (jam-config's `standards-sync`
   workflow, `scripts/standards-sync.sh`) copies `standards/` whole into each
   book repo, writes `standards/PIN` with `scripts/pin.sh`, and opens a pull
   request there from branch `standards-sync`, or updates the open one. The
   book repo's gate checks the copy with `scripts/check.sh`, and the pull
   request waits for a review like any other. Once a review approves it, the
   same workflow (`scripts/standards-enqueue.sh`, every 30 minutes) adds it to
   the merge queue, which merges it if the gate is green.
