# AGENTS.md

`cove` — the Jam service (`jam`) and the hardened Claude Code studios it builds and runs.

**Start here:** [`metafore/books/architecture/OVERVIEW.md`](metafore/books/architecture/OVERVIEW.md) —
what this repo builds, the studio image's security model, the package map, and how to build/test/run.
For anything else, route from the docs map, [`metafore/books/architecture/INDEX.md`](metafore/books/architecture/INDEX.md)
(the architecture book, in Markdown: a link is a relative path to the page's `.md` file).
The human view of the same docs is the architecture book on the team site, with search
([`manual-books.md`](metafore/books/architecture/manual-books.md)); agents read the files.
Run the docs-audit checker with this repo's flags (`--exclude nav.md --exclude changes.md --repo-url …`),
as [`markdown-books.md`](metafore/books/architecture/markdown-books.md#auditing-the-architecture-book) ("Auditing the architecture book") gives them.

## Quick orientation

- **Module:** `github.com/aethons-tools/cove` · **Binaries:** `jam` (minting is `jam mint`), `jam-colima` (remote Studio Manager host process), `jam-studio-agent` (embedded in studio images), `jam-hub` (the signal hub's webhook receiver); dev tools `adopt-base`, `gen-blessed`, `gen-icons`
- **Entry points:** `cmd/jam/main.go` (the Jam service and its CLI — start at [`metafore/books/architecture/usage/jam/INDEX.md`](metafore/books/architecture/usage/jam/INDEX.md)), `cmd/jam-studio-agent/main.go` (the in-studio agent supervisor), `internal/mintcmd` (`jam mint`, the token minter).
- **Packages:** see the package map in [the overview](metafore/books/architecture/OVERVIEW.md#architecture).

## Working in this repo

- **This repo *builds* sandboxes — keep template files distinct from the repo's own files.**
  Everything under `internal/assemble/*/image-files/` (and the harness layer's
  `internal/harnessinstall/payload/`) is *payload*:
  a template tree copied into the studio images a Studio Manager builds,
  not configuration for this repo.
  Likewise `images/*/image-files/`: for example,
  `images/jam-studio-base/image-files/home/agent/.init-agent-data/CLAUDE.md`
  and its `SANDBOX.md` are instructions *for an agent running inside a built sandbox* —
  they are not instructions for you working in this repo (that's this file).
  When reviewing or documenting, always say which side of the line a file is on,
  and never edit a template as if it were this repo's config, or vice versa.

- **No task is complete until the repo's docs are updated.**
  Do not consider work done, and do not open a commit or PR,
  until the documentation describing what you changed is updated in the *same* change.
  Route the update to the doc that owns the subject
  (start from [`metafore/books/architecture/OVERVIEW.md`](metafore/books/architecture/OVERVIEW.md)),
  and keep `docs/` in sync — never leave docs describing the old behavior.
  A change a Jam user can see also updates its page in the product book, `metafore/books/help/`.
  The pages under `metafore/books/` are a copy that Jam generates: never edit them by hand,
  because `jam books verify` in the gate fails on any page that differs from its book's `.manifest`.
  A book page changes only through a request written in Jam,
  which your PR writes into the checkout with `book_export`
  ([`books-copy.md`](metafore/books/architecture/usage/jam/books-copy.md)).
  If your change makes a page stale and no request covers it, ask the editor (`j.editor`) for one.
  Note this covers *this repo's* docs; a change to the template tree above
  updates the sandbox's docs, which is a separate concern.

- **Merging:** agents merge their own PRs into `main` when `gate` is green and the review
  passed; only the user merges into `release` (that merge is the release). Never push to `release` directly.

- **Build/test via `just`** (run `just` to list recipes):
  `just test` (hermetic unit tests), `just build`, `just jam <args>`, `just lint`, `just integration` (real-ssh, needs ssh/sshd).
  While iterating, run only what you changed: see [A fast local test loop](metafore/books/architecture/DEVELOPMENT.md#a-fast-local-test-loop).
- **Tests are hermetic by default** —
  they drive `internal/runner.Fake`,
  so no Docker, network, or live VM is needed.
  Keep new tests that way;
  put real-ssh tests behind the `integration` build tag.
- **Use TDD** —
  write the failing test first.
  The codebase separates a pure *plan* (argv builders, config parsing, assembly) from *execution* (the `Runner`),
  specifically so logic is testable without a VM.
  Preserve that split.
- **The hardening layer is a security boundary.**
  Files under `internal/assemble/hardening/` (nftables, squid, sshd, entrypoint, git credential helper) are applied *last*
  and must always win over user files.
  Don't move hardening into the overridable layer or weaken the egress allow-list
  without understanding the threat model in the overview.
- **Secrets never hit disk or argv — and never hit logs.**
  Resolver commands run on the host;
  values flow into the VM in memory only.
  Don't add code paths that write secret values to files, logs, or command lines.

- **Toolchain quirks** —
  this repo is developed in an egress-locked sandbox;
  see [`metafore/books/architecture/DEVELOPMENT.md`](metafore/books/architecture/DEVELOPMENT.md) for the `GOPROXY`/`GOPATH` settings that make `go` work here.

## Design history

Authoritative design docs and the implementation plans live under [`docs/superpowers/`](docs/superpowers/).
`specs/2026-10-26-jam-only-design.md` is the record of why Jam is the only mode; read it before making structural changes.
