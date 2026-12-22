#!/usr/bin/env bash
# books-roundtrip-check.sh — check that book pages come back from MDXEditor as
# they are: web/app/scripts/books-roundtrip.ts --check on the Markdown pages
# under metafore/books/ this picks. It fails naming each block that came back
# changed; `just books-roundtrip-write <page>…` normalizes those pages. The
# gate runs it on the pages a change touches, as a full run takes minutes.
# Needs Node/npm. See metafore/books/architecture/manual-mdxeditor.md.
#
#   scripts/books-roundtrip-check.sh                    # every page
#   scripts/books-roundtrip-check.sh metafore/books/help # the pages among these paths
#   scripts/books-roundtrip-check.sh --changed REF      # the pages changed since REF (every page
#                                                       # when the check or web/app's packages changed)
#   scripts/books-roundtrip-check.sh --list ...         # print the pages instead of checking
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"

list=0 changed=""
paths=()
while [ $# -gt 0 ]; do
  case "$1" in
    --list) list=1 ;;
    --changed) changed="${2:?--changed needs a git ref}"; shift ;;
    *) paths+=("$1") ;;
  esac
  shift
done

# The pages, relative to the repository's top (the one in the current
# directory, so the test can run this on a temp repo); a book's nav.md is no
# page.
top="$(git rev-parse --show-toplevel)"
cd "$top"
# A change to the check itself (the round trip, the parser it imports, the
# page editor's settings and locks) or to web/app's packages (an MDXEditor
# bump, say) checks every page, against the new editor.
checker='^web/app/(scripts/books-roundtrip(-compare)?\.ts|src/books/render/tree\.ts|src/books/edit/markdown\.ts|package-lock\.json)$'
if [ -n "$changed" ] && grep -qE "$checker" <<<"$(git diff --name-only "$changed")"; then
  changed=""
fi
if [ -n "$changed" ]; then
  files="$(git diff --name-only --diff-filter=d "$changed" -- ${paths[@]+"${paths[@]}"})"
else
  files="$(git ls-files --cached --others --exclude-standard -- ${paths[@]+"${paths[@]}"})"
fi
pages=()
while IFS= read -r f; do
  [ -f "$f" ] && pages+=("$f")
done < <(printf '%s\n' "$files" | grep -E '^metafore/books/.*\.md$' | grep -v '/nav\.md$' | sort -u || true)

if [ "$list" = 1 ]; then
  [ "${#pages[@]}" -eq 0 ] || printf '%s\n' "${pages[@]}"
  exit 0
fi
if [ "${#pages[@]}" -eq 0 ]; then
  echo "No book pages to check."
  exit 0
fi
abs=()
for p in "${pages[@]}"; do abs+=("$top/$p"); done
cd "$root/web/app"
"$root/scripts/npm-ci.sh"
BOOKS_DIR="$top/metafore/books" exec node scripts/books-roundtrip.ts --check "${abs[@]}"
