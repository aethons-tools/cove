#!/usr/bin/env bash
# manual-books.sh — build the Markdown books in metafore/books/ (help/, the
# product manual, and architecture/, the architecture book) with the book
# build (manual/bookbuild/cli.js, which runs site.js). The just recipes,
# scripts/manual.sh, scripts/manual-changes.sh, the gate and the team site's
# workflow call it when the tree has metafore/books/, and build with Antora
# otherwise. Sites go under the tree's manual/build/. Needs Node/npm. See
# metafore/books/architecture/book-build.md ("Cove's builds of metafore/books/").
#
#   scripts/manual-books.sh has            # exit 0 when the tree has metafore/books/help/book.yml
#   scripts/manual-books.sh local [--requests <id,…|all>]
#                                          # `just manual`: the working tree, as the version its branch is,
#                                          # with those requests applied and marked
#   scripts/manual-books.sh site           # `just manual-site`: release and main as Released and Next,
#                                          # and main with all its requests applied as Goal
#   scripts/manual-books.sh customer DIR   # the customer manual, help/ only, into DIR; a warning fails it
#   scripts/manual-books.sh check          # `just manual-check`: the working tree's team and customer builds
#   scripts/manual-books.sh changes        # `just manual-changes`: the committed HEAD's books
#
# The tree is MANUAL_TREE (the test's fixture), else this repository; the
# book build and its packages are always this repository's.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
tree="$(cd "${MANUAL_TREE:-$root}" && pwd)"
books=(metafore/books/help metafore/books/architecture)

# bookbuild <out> <cli.js option>...: a clean <out>, then the book build of
# the tree's books into it, with the headless Chrome diagrams render with
# (without one, only a page with a diagram fails).
bookbuild() {
  local out="$1"
  shift
  rm -rf "$out"
  (cd "$root/manual" && "$root/scripts/npm-ci.sh")
  JAM_BROWSER="${JAM_BROWSER:-$("$root/scripts/manual-browser.sh" || true)}"
  export JAM_BROWSER
  node "$root/manual/bookbuild/cli.js" --root "$tree" --out "$out" "$@"
}

case "${1:-}" in
  has) [ -f "$tree/metafore/books/help/book.yml" ] ;;
  local)
    requests=()
    case "${2:-}" in
      "") ;;
      --requests)
        requests=(--requests "${3:?--requests needs request ids, or all}")
        [ $# -eq 3 ] || {
          echo "usage: scripts/manual-books.sh local [--requests <id,…|all>]" >&2
          exit 2
        }
        ;;
      *)
        echo "usage: scripts/manual-books.sh local [--requests <id,…|all>]" >&2
        exit 2
        ;;
    esac
    # The version is named from the branch, as `just manual`'s Antora build
    # names it: any other branch builds as its own name.
    branch="$(git -C "$tree" branch --show-current)"
    case "$branch" in
      release) version=released ;;
      main) version=next ;;
      goal) version=goal ;;
      "") version=next ;;
      *) version="${branch//\//-}" ;;
    esac
    bookbuild "$tree/manual/build/site" --tree "$version" ${requests[@]+"${requests[@]}"} "${books[@]}"
    ;;
  site)
    # Goal is main with All requests applied and marked: main's committed
    # books (the local branch, else origin's) checked out in a temporary
    # worktree, built as the working tree there. Its detached HEAD makes
    # release and main build from their branches.
    main="$(git -C "$tree" rev-parse --verify --quiet 'refs/heads/main^{commit}' || git -C "$tree" rev-parse --verify --quiet 'refs/remotes/origin/main^{commit}' || true)"
    if [ -z "$main" ]; then
      echo "manual-books: no branch main, nor origin/main: the site has no Goal version" >&2
      bookbuild "$tree/manual/build/site" --branch release=released "${books[@]}"
      exit
    fi
    worktree="$(mktemp -d)"
    repo="$tree"
    trap 'git -C "$repo" worktree remove --force "$worktree" >/dev/null 2>&1 || rm -rf "$worktree"' EXIT
    git -C "$repo" worktree add --quiet --detach "$worktree" "$main"
    tree="$worktree"
    bookbuild "$repo/manual/build/site" --branch release=released --branch main=next --tree goal --requests all "${books[@]}"
    ;;
  customer)
    out="${2:?customer needs an output folder}"
    bookbuild "$out" --customer --strict --base /app/manual/ --tree released metafore/books/help
    # Jam's CSP allows no scripts on /app/manual/: search is for the team site only.
    if [ -e "$out/pagefind" ]; then
      echo "manual-books: the customer manual must not have search (Pagefind)" >&2
      exit 1
    fi
    ;;
  check)
    bookbuild "$tree/manual/build/check/team" --tree next "${books[@]}"
    bookbuild "$tree/manual/build/check/customer" --customer --strict --base /app/manual/ --tree released metafore/books/help
    ;;
  changes)
    # Committed content, not the working tree. Request anchors render as the
    # as-is text; `just request check` checks the requests.
    bookbuild "$tree/manual/build/changes-site" --branch HEAD=goal "${books[@]}"
    ;;
  *)
    echo "usage: scripts/manual-books.sh has | local [--requests <id,…|all>] | site | customer DIR | check | changes" >&2
    exit 2
    ;;
esac
