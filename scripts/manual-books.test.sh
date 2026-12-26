#!/usr/bin/env bash
# manual-books.test.sh — test for building the Markdown books in
# metafore/books/ (scripts/manual-books.sh): `just manual`, `just manual-site`,
# `scripts/manual-books.sh check` on a small fixture book in a temp git repo
# (MANUAL_TREE), and that the gate and the team site's workflow call it.
# Needs Node/npm (it installs third_party/protophor/'s packages) and git.
# Run: bash scripts/manual-books.test.sh
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
fail=0
ok() { printf 'ok   - %s\n' "$1"; }
bad() {
  fail=1
  printf 'FAIL - %s\n' "$1"
}
check() { # name command...
  local name="$1"
  shift
  if "$@" >/dev/null 2>&1; then ok "$name"; else bad "$name"; fi
}
refute() { # name command...
  local name="$1"
  shift
  if "$@" >/dev/null 2>&1; then bad "$name"; else ok "$name"; fi
}
# has <file> <regexp>, lacks <file> <regexp>: whether the file's text matches.
has() { [ -f "$1" ] && grep -Eq -- "$2" "$1"; }
lacks() { [ -f "$1" ] && ! grep -Eq -- "$2" "$1"; }

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# --- the fixture: metafore/books/help (on release and main) and
# metafore/books/architecture (on main only), with request anchors ---
repo="$tmp/repo"
help="$repo/metafore/books/help"
arch="$repo/metafore/books/architecture"
mkdir -p "$help" "$repo/internal/jam/uiassets/manual"
touch "$repo/internal/jam/uiassets/manual/.keep"
git -C "$repo" init -q -b release
commit() {
  git -C "$repo" add -A
  git -C "$repo" -c user.name=t -c user.email=t@t commit -qm "$1"
}
# protophor.yml: the customer site is help/, under /app/manual/, as cove's.
cat >"$repo/protophor.yml" <<'EOF'
site:
  title: Jam books
  customer:
    book: help
    base: /app/manual/
    back: {text: Back to Jam, href: /app/}
EOF
printf 'name: jam\ntitle: Jam manual\n' >"$help/book.yml"
printf '* [](index.md)\n* [](guide.md)\n' >"$help/nav.md"
cat >"$help/index.md" <<'EOF'
---
summary: The start page.
---
# Welcome

:::mf-change{req=COV-1000 id=1}
Start with the [guide](guide.md).
:::
::mf-insert{req=COV-1000 id=2}

Every page :mf-change[is plain]{req=COV-1001 id=1} text:mf-insert{req=COV-1001 id=2}.

:::mf-delete{req=COV-1000 id=3}
An old paragraph.
:::

:::internal
A team-only note.
:::
EOF
cat >"$help/guide.md" <<'EOF'
---
summary: The guide.
---
# The guide

Back to the [start](index.md).
EOF
commit release
git -C "$repo" checkout -q -b main
mkdir -p "$arch"
printf 'name: architecture\ntitle: Architecture\n' >"$arch/book.yml"
printf '* [](index.md)\n' >"$arch/nav.md"
printf -- '---\nsummary: The architecture.\n---\n# Architecture\n\nHow it is built.\n' >"$arch/index.md"
commit main
# A request on main, COV-1, which inserts a paragraph into the guide: Goal is
# main with it applied.
printf '\n::mf-insert{req=COV-1 id=1}\n' >>"$help/guide.md"
mkdir -p "$repo/metafore/requests/COV-1"
cat >"$repo/metafore/requests/COV-1/request.yml" <<'EOF'
title: A paragraph for Goal
changelog: Added a paragraph to the guide
slots:
  1:
    text: |
      Only in Goal.
EOF
commit request

export MANUAL_TREE="$repo"
site="$repo/manual/build/site"

# --- `just manual-site`: release and main, and main with its requests as Goal ---
echo 'An edit not yet committed.' >>"$help/guide.md"
check "just manual-site builds the Markdown site" just -f "$root/justfile" manual-site
check "  Goal is main with its request applied" has "$site/jam/goal/guide.html" 'Only in Goal'
check "  and marked" has "$site/jam/goal/guide.html" 'data-req="COV-1"'
check "  Next is main, as is" lacks "$site/jam/next/guide.html" 'Only in Goal|mf-|COV-1'
check "  Goal is the committed main, not the working tree" lacks "$site/jam/goal/guide.html" 'not yet committed'
check "  and leaves no worktree behind" test "$(git -C "$repo" worktree list | wc -l)" -eq 1
git -C "$repo" checkout -q -- metafore
check "  Released has help/" has "$site/jam/released/index.html" '<h1 id="welcome">Welcome</h1>'
check "  Next has the architecture book" has "$site/architecture/next/index.html" 'How it is built'
refute "  Released has no architecture book" test -e "$site/architecture/released"
check "  the anchors render as the as-is text" has "$site/jam/next/index.html" '<p>Every page is plain text\.</p>'
check "  the deleted and changed text stays" has "$site/jam/next/index.html" 'An old paragraph\.'
check "  no anchor is left" lacks "$site/jam/next/index.html" 'mf-|COV-100'
check "  team-only content is marked" has "$site/jam/next/index.html" '<div class="internal"><p>A team-only note'
check "  search" test -d "$site/pagefind"
refute "  no Antora output" test -e "$site/jam/released/_"

# --- `just manual`: the working tree, as the version its branch is ---
echo 'An edit not yet committed.' >>"$help/guide.md"
check "just manual builds the working tree" just -f "$root/justfile" manual
check "  as Next, on main" has "$site/jam/next/guide.html" 'An edit not yet committed'
refute "  and only Next" test -e "$site/jam/released"
check "  with no request applied" lacks "$site/jam/next/guide.html" 'Only in Goal'
check "just manual --requests builds it with those requests" just -f "$root/justfile" manual --requests COV-1
check "  applied" has "$site/jam/next/guide.html" 'Only in Goal'
check "  and marked" has "$site/jam/next/guide.html" 'data-req="COV-1"'
check "  from the working tree" has "$site/jam/next/guide.html" 'An edit not yet committed'
refute "manual-books.sh local refuses a stray argument" "$root/scripts/manual-books.sh" local --nope
refute "  and one after --requests' ids" "$root/scripts/manual-books.sh" local --requests COV-1 --nope

git -C "$repo" checkout -q -- metafore

# --- `scripts/manual-books.sh check` and failures ---
check "manual-books.sh check builds the team and customer sites" "$root/scripts/manual-books.sh" check
check "  team" test -f "$repo/manual/build/check/team/architecture/next/index.html"
check "  customer" test -f "$repo/manual/build/check/customer/jam/released/index.html"
echo 'A [broken link](gone.md).' >>"$help/guide.md"
refute "a broken link fails manual-books.sh check" "$root/scripts/manual-books.sh" check
git -C "$repo" checkout -q -- metafore

# --- `just request`: metafore's request commands ---
# The fixture's COV-1000 and COV-1001 have anchors but no directory: errors.
refute "request check fails on an anchor with no request" node "$root/third_party/protophor/bookbuild/requests/cli.js" check --root "$repo"
check "  and says where" sh -c "node '$root/third_party/protophor/bookbuild/requests/cli.js' check --root '$repo' | grep -q '^error: metafore/books/help/index.md:6: no-request: '"

# --- the gate checks each book copy against its manifest ---
check "the gate runs jam books verify" grep -Eq 'run: go run \./cmd/jam books verify' "$root/.github/workflows/gate.yml"

# --- the wiring: each build goes through manual-books.sh, and none through Antora ---
check "the team site's workflow doesn't build or fetch goal" lacks "$root/.github/workflows/manual-site.yml" '\bgoal\b'
for f in justfile .github/workflows/gate.yml .github/workflows/manual-site.yml; do
  check "$f calls manual-books.sh" grep -Eq 'manual-books\.sh' "$root/$f"
  check "  and not Antora" lacks "$root/$f" 'antora|manual-changes'
done
[ "$fail" -eq 0 ]
