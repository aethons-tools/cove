#!/usr/bin/env bash
# books-roundtrip-check.test.sh — test for scripts/books-roundtrip-check.sh:
# the pages it picks, and that the check passes a page in MDXEditor's form and
# fails one that isn't, naming its block, team-only content's too (a temp
# git repo); and that a change to the check or web/app's packages picks every
# page. The check runs MDXEditor, so it needs web/app's packages
# (scripts/npm-ci.sh installs them).
# Run: bash scripts/books-roundtrip-check.test.sh
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
fail=0
expect() { # name expected actual
  if [ "$2" = "$3" ]; then printf 'ok   - %s\n' "$1"; else
    fail=1
    printf 'FAIL - %s\n  expected: %s\n  actual:   %s\n' "$1" "$2" "$3"
  fi
}

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# --- the pages it picks ---
repo="$tmp/repo"
mkdir -p "$repo"/{docs,metafore/books/help,metafore/books/architecture,metafore/requests/COV-1/help}
git -C "$repo" init -q
printf '# Fine\n\nA page in _the_ form MDXEditor writes.\n' >"$repo/metafore/books/help/fine.md"
printf '# Gone\n' >"$repo/metafore/books/architecture/gone.md"
printf '# Nav\n' >"$repo/metafore/books/help/nav.md"
printf '# Request\n' >"$repo/metafore/requests/COV-1/help/r.md"
printf '# Other\n' >"$repo/docs/other.md"
git -C "$repo" add -A
git -C "$repo" -c user.name=t -c user.email=t@t commit -qm one
expect "all pages: the Markdown under metafore/books/ but nav.md, not requests or other Markdown" \
  "metafore/books/architecture/gone.md,metafore/books/help/fine.md" \
  "$(cd "$repo" && "$root/scripts/books-roundtrip-check.sh" --list | paste -sd, -)"
printf '# Bad\n\nA page with *emphasis* in stars.\n' >"$repo/metafore/books/help/bad.md"
echo "more" >>"$repo/docs/other.md"
echo "more" >>"$repo/metafore/books/help/nav.md"
git -C "$repo" rm -q metafore/books/architecture/gone.md
git -C "$repo" add -A
git -C "$repo" -c user.name=t -c user.email=t@t commit -qm two
expect "changed pages: added and modified, not deleted or nav.md" \
  "metafore/books/help/bad.md" \
  "$(cd "$repo" && "$root/scripts/books-roundtrip-check.sh" --list --changed HEAD^1 | paste -sd, -)"
expect "given paths: only the pages among them" \
  "metafore/books/help/fine.md" \
  "$(cd "$repo" && "$root/scripts/books-roundtrip-check.sh" --list metafore/books/help/fine.md docs | paste -sd, -)"
expect "no pages changed: nothing to check, and it passes" \
  "No book pages to check." \
  "$(cd "$repo" && "$root/scripts/books-roundtrip-check.sh" --changed HEAD)"
# --- the check ---
out="$tmp/out"
status=0
(cd "$repo" && "$root/scripts/books-roundtrip-check.sh" metafore/books/help/fine.md >"$out" 2>&1) || status=$?
expect "a page in MDXEditor's form passes" "0 PASS" "$status $(grep -o '^PASS' "$out" || true)"
status=0
(cd "$repo" && "$root/scripts/books-roundtrip-check.sh" --changed HEAD^1 >"$out" 2>&1) || status=$?
expect "a page that isn't fails" "1 FAIL" "$status $(grep -o '^FAIL' "$out" || true)"
expect "the failure names the page, the block and the change" \
  "help/bad.md: paragraph: emphasis marker changed" \
  "$(grep -o '^help/bad.md: paragraph: [a-z ]*' "$out" || true)"
printf '# Team\n\nA *star* and :internal[a secret] here.\n' >"$repo/metafore/books/help/team.md"
status=0
(cd "$repo" && "$root/scripts/books-roundtrip-check.sh" metafore/books/help/team.md >"$out" 2>&1) || status=$?
expect "a block with :internal[] in a line is checked, not only locked" \
  "1 help/team.md (team-only content edited in place): paragraph: emphasis marker changed" \
  "$status $(grep -o '^help/team.md ([a-z -]*): paragraph: [a-z ]*' "$out" || true)"
rm "$repo/metafore/books/help/team.md"

# --- every page when the check or the packages change ---
for checker in web/app/package-lock.json web/app/scripts/books-roundtrip.ts web/app/scripts/books-roundtrip-compare.ts \
  web/app/src/books/render/tree.ts web/app/src/books/edit/markdown.ts; do
  mkdir -p "$repo/$(dirname "$checker")"
  echo "change" >>"$repo/$checker"
  git -C "$repo" add -A
  git -C "$repo" -c user.name=t -c user.email=t@t commit -qm "$checker"
  expect "$checker changed: every page" \
    "metafore/books/help/bad.md,metafore/books/help/fine.md" \
    "$(cd "$repo" && "$root/scripts/books-roundtrip-check.sh" --list --changed HEAD^1 | paste -sd, -)"
done
expect "other web/app files changed: no pages" \
  "" \
  "$(cd "$repo" && echo x >web/app/other.ts && git add -A && git -c user.name=t -c user.email=t@t commit -qm other && "$root/scripts/books-roundtrip-check.sh" --list --changed HEAD^1 | paste -sd, -)"

exit "$fail"
