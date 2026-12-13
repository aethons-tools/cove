#!/usr/bin/env bash
# manual.sh — build the customer manual (metafore/books/help/, Released version
# only, internal content removed) that jam embeds, into internal/jam/uiassets/manual/
# (git-ignored). Needs Node and npm with access to the npm registry. Without
# it jam still builds: /app/manual/ answers "not built". See metafore/books/architecture/web-app.md
# and metafore/books/architecture/manual.md.
#
#   scripts/manual.sh                  # build (scripts/manual-books.sh customer)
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
out="$tree/internal/jam/uiassets/manual"
# Build into a scratch directory and swap it in only on success, so a failed
# build never leaves the embedded directory empty (go:embed needs .keep).
rm -rf "$out.tmp" "$out.old"
"$root/scripts/manual-books.sh" customer "$out.tmp"
cp "$out/.keep" "$out.tmp/.keep"
mv "$out" "$out.old"
mv "$out.tmp" "$out"
rm -rf "$out.old"
echo "manual: customer manual built into internal/jam/uiassets/manual/"
