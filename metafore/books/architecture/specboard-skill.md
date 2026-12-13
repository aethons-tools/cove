---
summary: "How the spec whiteboard ships to every Jam installation as the `spec-board` skill in jam-studio-base: the skill's files, the `specboard` executable built from manual/specboard/ and the build packages beside it in /opt/spec-board/, its commands, the `specboard.yml` file that tells it a repository's branches and checks, and what it does without Chrome or Vale."
read_when: You are packaging, bumping or debugging the `spec-board` skill, adding `specboard.yml` to a docs repository, or the whiteboard runs in a studio but can't find the books, the requests, the branches, or a check.
owns: the `spec-board` skill (its files in jam-studio-base, the `specboard` executable, its commands and how it is built), the `specboard.yml` format and its defaults, and the whiteboard's fallbacks when a tool is missing. Does NOT own the whiteboard itself (manual-specboard.md and its pages), the seed and its `.refresh` list (OVERVIEW.md), the request format (metafore-requests.md), or the book build (book-build.md).
prereqs: manual-specboard.md for what the whiteboard does; OVERVIEW.md for jam-studio-base and the seed
tier: leaf
updated: 2026-12-13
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

`SKILL.md`
: Tells an agent when to use the whiteboard:
a person asks to write or change a docs page with it,
or asks for a spec board.
It holds the procedure in [Running it](manual-specboard.md#running-it):
start the server with `keep_start`,
expose port 4410,
and post the link.
The skill uses `bin/specboard`'s commands where that page uses `just specboard`:
`specboard serve` starts the server.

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
and `@mermaid-js/mermaid-cli` with `puppeteer` and `mermaid`,
which the build and `mmdc` load.
`bookbuild/`: the book build, as `manual/bookbuild/` has it ([](book-build.md)).
They are files on disk, read-only in the image,
so nothing unpacks them and no two processes race to write them.
No `node` or `npm` command is on the studio,
so jam-studio-base still ships no language toolchain.


`bin/specboard`'s commands are those of `bin/specboard.js`:
`specboard serve`, `new`, `open`, `tidy`,
`build` (runs the book build for Check, with requests applied),
`site` (writes the repository's Markdown books as a team site, or with `--customer` a customer site, for the repository to publish: [The site](book-build.md#the-site)),
and `--version`, which prints the versions of the packages it carries.

The image build runs `just specboard-dist`,
which builds `bin/specboard` from `manual/specboard/` with the packages pinned in `manual/specboard/package.json`,
installs the two package trees in `lib/`,
and checks them with `specboard --version`, which prints the versions of `unified` and mermaid-cli in `lib/books/node_modules/`.
It reads mermaid-cli's version from its `package.json` by path, because the package exports only its main module.

Check's build runs in a child process, as `check.js` runs it today:
`bin/specboard build` runs `lib/bookbuild/` with the packages in `lib/books/node_modules/`.
The build's `diagrams.js` runs `mmdc` this way:
`process.execPath`, which is `bin/specboard`, with mermaid-cli's `cli.js` from `lib/books/node_modules/`,
which `bin/specboard` passes as the `mmdc` option.
So diagrams render, report their errors, and key their cache as they do today.

## specboard.yml

The whiteboard reads `specboard.yml` at the root of the repository it runs in.
It is the interface between the whiteboard and a docs repository:
every value has a default,
and with no file the defaults are cove's layout,
so cove needs no file.

```yaml
main: main                     # the branch a request starts from, proposes to, and Check builds against
release: release               # the released branch, for `specboard site`
request_branch: manual/request-{id}
checks:
  vale: scripts/vale.sh        # run on the request's text; "" skips it
```

These are the defaults.
`checks` can also name an `audit`, which is off by default, as in cove:

```yaml
checks:
  audit:                       # the docs-audit skill
    path: metafore/books/architecture
    exclude: [nav.md]
    repo_url: https://github.com/example/docs/blob/main
```

The books are the folders under `metafore/books/` that hold a `book.yml` ([](markdown-books.md)),
and the requests are the folders under `metafore/requests/` ([](metafore-requests.md)):
the request tooling reads them there, so they aren't settings.
The rendered page, Check, and `site` use the book build and the request tooling that the skill carries, not those in the repository.
A repository with no `metafore/books/` can't use the whiteboard, and `specboard serve` stops and says so.

`main`, `release`, `request_branch`
: The branch model in [](manual.md).
`{id}` is the request's id.

`checks`
: What Check runs besides `just request check` and the books' build ([](manual-specboard-check.md)).
`vale` is a command that takes page paths and prints Vale's default output, not its JSON, as `scripts/vale.sh` does.
`audit` runs the base image's `docs-audit` skill on `path`,
with an `--exclude` for each of `exclude` and `repo_url` as its `--repo-url`.

A key the whiteboard no longer reads, such as `books`, `playbook`, `goal`, or `topic_branch`, is an error,
so a repository that set one learns at once that the whiteboard changed.
The whiteboard reads the file from `main` when a request opens,
so a request that changes `specboard.yml` changes it for later requests only.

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

Git
: The repository needs an `origin` the studio can push to,
with the `main` branch.
