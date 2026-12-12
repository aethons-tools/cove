---
summary: "How the spec whiteboard ships to every Jam installation as the `spec-board` skill in jam-studio-base: the skill's files, the `specboard` executable built from manual/specboard/ and the build packages beside it in /opt/spec-board/, the `specboard.yml` file that tells it a repository's books, branches, and checks, and what it does without Chrome or Vale."
read_when: You are packaging, bumping or debugging the `spec-board` skill, adding `specboard.yml` to a docs repository, or the whiteboard runs in a studio but can't find the books, the branches, or a check.
owns: the `spec-board` skill (its files in jam-studio-base, the `specboard` executable and how it is built), the `specboard.yml` format and its defaults, and the whiteboard's fallbacks when a tool is missing. Does NOT own the whiteboard itself (manual-specboard.md and its pages), the seed and its `.refresh` list (OVERVIEW.md), or the marks' meaning (manual-books.md).
prereqs: manual-specboard.md for what the whiteboard does; OVERVIEW.md for jam-studio-base and the seed
tier: leaf
updated: 2026-12-12
---
# The spec board skill

The spec whiteboard ([](manual-specboard.md)) is a skill that every studio built on jam-studio-base has,
so the editor of any Jam installation can open one on its own docs.
Its source stays in `manual/specboard/`,
and cove's editor still runs it from source with `just specboard`.

## The skill's files

jam-studio-base seeds the skill with the other generic skills,
under `.init-agent-data/skills/spec-board/`.
`skills` is on the `.refresh` list ([](OVERVIEW.md)),
so a rebuilt image reaches every studio on its next boot.

:::mf-change{req=COV-661 id=22}

`SKILL.md`
: Tells an agent when to use the whiteboard:
a person asks to write or change a docs page with it,
or asks for a spec board.
It holds the procedure in [Running it](manual-specboard.md#running-it):
start the server with `keep_start`,
expose port 4410,
post the link,
and keep the `specboard` alarm while the server runs.
The skill uses `bin/specboard`'s commands where that page uses `just specboard`:
`specboard --to <target>` starts the server, and the alarm's gate is `specboard pending`.

:::

`/opt/spec-board/bin/specboard`
: One executable, built with Node's single-executable support,
that holds the server and the client bundle.
It loads every other package, and the book build, from `/opt/spec-board/lib/`
with `module.createRequire`.
When its first argument is a path to a `.js` file,
its main sets `process.argv` to `[execPath, file, ...args]` and loads the file with `import()`,
so the file runs as it does under `node <file>`.
Code that starts a script with `process.execPath`, such as `diagrams.js` starting `mmdc`, then runs unchanged.
The image puts it under `/opt/spec-board/`, not in the skill's folder,
so the seed doesn't copy it on every boot.

`/opt/spec-board/lib/`
: Two package trees, because the two lockfiles pin different versions of some shared packages, such as `ws`:
`specboard/node_modules/`, as `npm ci` installs it from `manual/specboard/package-lock.json`,
which the server loads;
and `books/node_modules/`, as `npm ci` installs it from `manual/package-lock.json`, where the packages are `devDependencies`:
the book build's packages (`unified`, the `remark` and `rehype` plugins, and the rest),
:mf-change[Antora's site generator for AsciiDoc books,
]{req=COV-661 id=7}and `@mermaid-js/mermaid-cli` with `puppeteer` and `mermaid`,
:mf-change[which the two builds and `mmdc` load.]{req=COV-661 id=19}
`bookbuild/`: the book build, as `manual/bookbuild/` has it ([](book-build.md)).
:mf-change[`standards/extensions/`: cove's copy of the AsciiDoc books' extensions.
]{req=COV-661 id=8}They are files on disk, read-only in the image,
so nothing unpacks them and no two processes race to write them.
No `node` or `npm` command is on the studio,
so jam-studio-base still ships no language toolchain.

:::mf-delete{req=COV-661 id=9}

`ui-bundle.zip`
: The team site's UI bundle, the one `scripts/manual-ui.sh` verifies,
for an AsciiDoc book whose playbook names none.

:::

`bin/specboard`'s commands are those of `bin/specboard.js`:
:mf-change[`specboard --to <target>`, `pending`, `new`, `tidy`,
`build` (runs a book's build for Check: the book build, or Antora's `generate <playbook>` for an AsciiDoc book),]{req=COV-661 id=10}
`site` (writes the repository's Markdown books as a team site, or with `--customer` a customer site, for the repository to publish: [The site](book-build.md#the-site)),
:mf-change[and `seen`, `reply`, and `resolve`, which answer comments ([](manual-specboard-comments.md)).]{req=COV-661 id=21}

The image build runs `just specboard-dist`,
which builds `bin/specboard` from `manual/specboard/` with the packages pinned in `manual/specboard/package.json`,
installs the two package trees in `lib/`,
and checks them with `specboard --version`, which prints the versions of :mf-change[`unified`, Antora, and mermaid-cli]{req=COV-661 id=11} in `lib/books/node_modules/`.
It reads mermaid-cli's version from its `package.json` by path, because the package exports only its main module.

:::mf-change{req=COV-661 id=12}

Check's two builds run in child processes, as `check.js` runs them today:
`bin/specboard build` runs `lib/bookbuild/`, or Antora for an AsciiDoc book, with the packages in `lib/books/node_modules/`.
Both builds' `diagrams.js` run `mmdc` this way:
`process.execPath`, which is `bin/specboard`, with mermaid-cli's `cli.js` from `lib/books/node_modules/`,
which `bin/specboard` passes as the `mmdc` option.
So diagrams render, report their errors, and key their cache as they do today.

:::

## specboard.yml

:::mf-change{req=COV-661 id=13}

The whiteboard reads `specboard.yml` at the root of the repository it runs in.
It is the interface between the whiteboard and a docs repository:
every value has a default,
and with no file the defaults are cove's layout,
so cove needs no file.
These are the defaults while cove's books are AsciiDoc;
once `manual/book/book.yml` exists, `books` is `[manual/book, docs]` and `playbook` is empty,
and once `docs/book.yml` exists, the audit's `exclude` is `[superpowers/*, nav.md, changes.md]`.

```yaml
books: [manual, docs]          # folders that hold a book.yml or an antora.yml; each can have a Changes page
playbook: manual/antora-playbook.yml  # AsciiDoc books only: the Antora playbook
goal: goal                     # the branch a topic starts from and proposes into
main: main                     # the as-built branch Check compares against
release: release               # the released branch, for `specboard site`
topic_branch: manual/goal-{topic}
checks:
  vale: scripts/vale.sh        # run on the topic's changed pages; omit to skip
  audit:                       # the docs-audit skill; omit to skip
    path: docs
    exclude: [superpowers/*, modules/ROOT/pages/changes.adoc]
    repo_url: https://github.com/aethons-tools/cove/blob/main
```

`books`
: Each book's folder. A book can't be in another: `[site, site/guide]` is an error.
The page tree shows these books,
and **New topic** adds a section to each book's Changes page,
`<book>/changes.md`.
A folder with a `book.yml` is a Markdown book ([](markdown-books.md)),
and the preview, Check, and `site` use the book build that the skill carries, not one in the repository.
A folder with an `antora.yml` is an AsciiDoc book, which works as before ([AsciiDoc books](manual-specboard.md#asciidoc-books)),
with its Changes page at `<book>/modules/ROOT/pages/changes.adoc`.

`playbook`
: For AsciiDoc books only: the Antora playbook the preview reads site attributes from, and Check builds with.
Check adds `changes.js` to it when the playbook doesn't name it.

`goal`, `main`, `release`, `topic_branch`
: The branch model in [](manual.md).
`{topic}` is the topic's name.
The comments branch stays `specboard/<topic>`.

`checks`
: What Check runs besides the books' build ([](manual-specboard-check.md)).
`vale` is a command that takes page paths and prints Vale's default output, not its JSON, as `scripts/vale.sh` does.
`audit` runs the base image's `docs-audit` skill on `path`,
with an `--exclude` for each of `exclude` and `repo_url` as its `--repo-url`.

The whiteboard reads the file from `goal` when a topic opens,
so a topic that changes `specboard.yml` changes it for later topics only.

:::

## When a tool is missing

Chrome
: The preview renders a Mermaid block with the Chrome that `JAM_BROWSER` names,
or `/opt/chrome-headless-shell`.
With neither, it shows the block's source with a note.
Check shows one finding that says diagrams were neither drawn nor checked:
their Mermaid isn't checked, but a block without `alt` still fails in both the preview and Check.

Vale
: When the `vale` command isn't there, Check says so in its findings
and runs the rest.

:::mf-change{req=COV-661 id=14}

Git
: The repository needs an `origin` the studio can push to,
with the `goal` and `main` branches.
Without `goal`, `specboard --to` stops and says to create it from `main`.

:::
