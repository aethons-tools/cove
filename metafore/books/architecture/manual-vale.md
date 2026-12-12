---
summary: "Vale on the books' pages: .vale.ini (styles Vale, Google and Jam), the shared Jam style, word list and pins in standards/vale/ (from aethons-tools/jam-config), scripts/vale.sh picking the pages for standards/scripts/vale.sh, `just vale`, `just test-vale`, and the gate step on every page."
read_when: Vale fails the gate or reports on a page you changed, you are adding a term to the word list or changing a Jam rule, or you are bumping the Vale or Google pin.
owns: .vale.ini, scripts/vale.sh (which pages), scripts/vale.test.sh, a word list of this repo's own (styles/), and the gate's Vale step
prereqs: manual.md for the manual and its builds
tier: leaf
updated: 2026-12-11
---
# Linting the books' prose

:::mf-change{req=COV-591 id=1}
[Vale](https://vale.sh) checks the prose of the pages under `manual/` and `docs/`
(the AsciiDoc in their `modules/`, so not `docs/superpowers/` or the extensions' test fixtures),
and the Markdown pages under `metafore/books/`.
:::

* **Config**: `.vale.ini` at the repository root applies the styles `Vale`, `Google`, and :mf-change[`Jam`.]{req=COV-591 id=2}
`Google.OxfordComma` is an error;
`Google.Colons` and `Google.Headings` are suggestions,
because they can't tell a proper noun from a word that should be lowercase;
`Vale.Spelling` checks American English.
:mf-change[Vale skips a Markdown page's front matter (`IgnoredScopes`), as it skips an AsciiDoc page's header attributes.
On a Markdown page, `[*.md]` applies the same rules and ignores directive syntax:]{req=COV-591 id=3}
a line that is a container's fence or a leaf directive (`BlockIgnores`),
and an inline directive's name and attributes (`TokenIgnores`).
The blocks a container encloses, and a phrase's text, are linted.
* **Shared**: the `Jam` style, its word list, and the Vale, Google, and Asciidoctor.js pins
are in `standards/vale/`,
an exact copy from `aethons-tools/jam-config` (`standards/README.md`, "Vale").
Never edit it here: the gate's `standards/scripts/check.sh` fails on any change.
Change jam-config, and its `standards-sync` pull request brings the copy here.
* **Style `Jam`** lives in `standards/vale/Jam/`, with its scripts in `standards/vale/config/scripts/`.
On a page whose :mf-change[header sets `:page-normative:`]{req=COV-591 id=4},
`Jam.Normative` reports a vague word
(`usually`, `might`, `try to`, `typically`, `should try`, `ideally`, `as needed`)
outside code as an error,
and `Jam.NormativeKeyword` reports a list item with no RFC 2119 keyword
(MUST, MUST NOT, SHOULD, SHOULD NOT, MAY) as a suggestion:
a rule needs one,
but a step that only describes what happens needs none,
and only the author can tell the two apart.
A Vale rule has one level, so these are two rules.
* **Word list**: `standards/vale/config/vocabularies/Jam/accept.txt`,
the terms the books use that the dictionary lacks.
Vale also enforces each entry's case,
so add a common noun as `[Ss]parkline`.
A term only this repo uses would go in a word list of its own,
`styles/config/vocabularies/<Name>/accept.txt`, with `Vocab = Jam, <Name>` in `.vale.ini`;
this repo's is `Cove`, with Google Cloud names.
* **Running it**: `scripts/vale.sh` picks the pages and `standards/scripts/vale.sh` lints them,
assembling the styles into `build/vale/` (`.vale.ini` says `StylesPath = build/vale`).
`just vale` checks every page, `just vale <paths>` the pages among them,
and `scripts/vale.sh --changed <ref>` the pages added or changed since `<ref>`.
Errors and warnings fail it;
suggestions are only reported.
Vale itself exits non-zero only on an error,
so the shared script also fails when the summary line Vale prints counts a warning.
The `gate` workflow runs it on every page,
so a pull request fixes any error or warning on any page, not only on the pages it touches.
`just test-vale` tests the page selection and which alert levels fail the run;
jam-config tests the `Jam` rules.
* **Pins**: the shared script uses the `vale` on `PATH` when it is the pinned version (as in the studio kit);
otherwise it fetches the pinned Vale into `.vale/`.
It always fetches the pinned `Google` package into `.vale/`.
Both are checked against a sha256 and are git-ignored, as `build/` is.
:mf-change[Vale reads AsciiDoc through `asciidoctor`:
the one on `PATH`, else the pinned Asciidoctor.js, installed into `.vale/` with npm.
Its command-line tool runs on Node 22 (the studio kit's), not on Node 26,
so the gate's Vale step sets up Node 22.]{req=COV-591 id=5}
To bump a pin, change `standards/vale/vale.pin` or `google.pin` in jam-config
together with the studio kit's,
so the kit and the build run the same Vale.
