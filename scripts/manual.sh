#!/usr/bin/env bash
# manual.sh — build the customer manual (manual/, Released version only,
# internal content removed) that jam embeds, into internal/jam/uiassets/manual/
# (git-ignored). Needs Node and npm with access to the npm registry. Without
# it jam still builds: /app/manual/ answers "not built". See metafore/books/architecture/web-app.md
# and metafore/books/architecture/manual.md.
#
#   scripts/manual.sh                  # build (npm ci + antora)
#   APP_OPTIONAL=1 scripts/manual.sh   # skip, with a warning, when npm is missing
#   MANUAL_TREE=DIR scripts/manual.sh  # build DIR's books into DIR's internal/jam/uiassets/manual/ (the test)
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
tree="${MANUAL_TREE:-$root}"
cd "$root/manual"

if ! command -v npm >/dev/null 2>&1; then
  if [ "${APP_OPTIONAL:-}" = 1 ]; then
    echo "manual: npm not found; skipping the customer manual (jam builds without it, and /app/manual/ answers \"not built\")" >&2
    exit 0
  fi
  echo "manual: npm is required (install Node 22): the manual is served at /app/manual/; APP_OPTIONAL=1 skips it" >&2
  exit 1
fi
# MANUAL_TREE is for the book build's path: Antora's playbook writes into this repository.
out="$root/internal/jam/uiassets/manual"
"$root/scripts/manual-books.sh" has && out="$tree/internal/jam/uiassets/manual"
# Build into a scratch directory and swap it in only on success, so a failed
# build never leaves the embedded directory empty (go:embed needs .keep).
rm -rf "$out.tmp" "$out.old"
if "$root/scripts/manual-books.sh" has; then
  "$root/scripts/manual-books.sh" customer "$out.tmp"
else
  "$root/scripts/npm-ci.sh"
  # The headless Chrome diagrams render with. Without one the build still runs,
  # and fails only when it has a diagram to render (diagrams.js says so).
  JAM_BROWSER="$("$root/scripts/manual-browser.sh" || true)"
  export JAM_BROWSER
  npx antora antora-playbook.jam.yml
  # Jam's CSP allows no scripts on /app/manual/: search is for the team site only.
  if [ -e "$out.tmp/search-index.js" ]; then
    echo "manual: the customer manual must not have search (antora-playbook.jam.yml enables @antora/lunr-extension?)" >&2
    exit 1
  fi
  # The customer manual is the product book only: never the team-only process book.
  if [ -e "$out.tmp/process" ]; then
    echo "manual: the customer manual must not have the process book (antora-playbook.jam.yml registers extensions/books.js?)" >&2
    exit 1
  fi
  # Nor the team-only architecture book (docs/).
  if [ -e "$out.tmp/architecture" ]; then
    echo "manual: the customer manual must not have the architecture book (antora-playbook.jam.yml adds docs/ or registers extensions/books.js?)" >&2
    exit 1
  fi
fi
cp "$out/.keep" "$out.tmp/.keep"
mv "$out" "$out.old"
mv "$out.tmp" "$out"
rm -rf "$out.old"
echo "manual: customer manual built into internal/jam/uiassets/manual/"
