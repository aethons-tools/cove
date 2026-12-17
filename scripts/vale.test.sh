#!/usr/bin/env bash
# vale.test.sh — test for this repo's Vale wiring: the pages scripts/vale.sh
# picks and the alert levels that fail it, linted by standards/scripts/vale.sh
# with this repo's .vale.ini (a temp git repo). The Jam style's own rules are
# tested in aethons-tools/jam-config (standards/scripts/vale.test.sh). Its
# first lint installs the pinned Vale, so it runs on a fresh clone.
# Run: bash scripts/vale.test.sh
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

# --- the pages scripts/vale.sh lints ---
repo="$tmp/repo"
mkdir -p "$repo"/{docs/superpowers,web,third_party/protophor/bookbuild/test/fixture-goal} \
  "$repo"/metafore/{books/help,books/architecture/decisions,requests/COV-1/help}
git -C "$repo" init -q
cp "$root/.vale.ini" "$repo/.vale.ini"
# The word list of this repo's own that .vale.ini names (Vocab).
cp -R "$root/styles" "$repo/styles"
for f in metafore/books/help/f.md metafore/books/architecture/decisions/g.md metafore/books/help/book.yml \
  metafore/books/help/x.adoc metafore/requests/COV-1/help/h.md docs/superpowers/c.md web/e.md \
  third_party/protophor/bookbuild/test/fixture-goal/i.md; do
  echo "# Page" >"$repo/$f"
done
git -C "$repo" add -A
git -C "$repo" -c user.name=t -c user.email=t@t commit -qm one
# Install the pinned Vale with a first lint, so a failed install shows here,
# not as a failed lint below.
expect "a clean page passes (and the pinned Vale is installed)" pass \
  "$( (cd "$repo" && "$root/scripts/vale.sh" metafore/books/help/f.md >/dev/null) && echo pass || echo fail)"
expect "all pages: the Markdown under metafore/books/, not requests, other Markdown or test fixtures" \
  "metafore/books/architecture/decisions/g.md,metafore/books/help/f.md" \
  "$(cd "$repo" && "$root/scripts/vale.sh" --list | paste -sd, -)"
echo "more" >>"$repo/metafore/books/help/f.md"
echo "more" >>"$repo/docs/superpowers/c.md"
echo "# New" >"$repo/metafore/books/help/new.md"
git -C "$repo" rm -q metafore/books/architecture/decisions/g.md
git -C "$repo" add -A
git -C "$repo" -c user.name=t -c user.email=t@t commit -qm two
expect "changed pages: added and modified, not deleted" \
  "metafore/books/help/f.md,metafore/books/help/new.md" \
  "$(cd "$repo" && "$root/scripts/vale.sh" --list --changed HEAD^1 | paste -sd, -)"
expect "given paths: only the pages among them" \
  "metafore/books/help/new.md" \
  "$(cd "$repo" && "$root/scripts/vale.sh" --list metafore/books/help/new.md docs web/e.md | paste -sd, -)"

# --- what fails the run: errors and warnings, not suggestions ---
md="$repo/metafore/books/help"
mdstatus() { # page
  (cd "$repo" && "$root/scripts/vale.sh" "metafore/books/help/$1" >/dev/null 2>&1) && echo pass || echo fail
}
printf '# Page\n\nWe check this.\n' >"$md/warning.md"     # Google.We, a warning
printf '# Page\n\nIt is checked.\n' >"$md/suggestion.md" # Google.Passive and more, suggestions
printf '# Page\n\nIt checks this!\n' >"$md/error.md"     # Google.Exclamation, an error
expect "a warning fails the run" fail "$(mdstatus warning.md)"
expect "an error fails the run" fail "$(mdstatus error.md)"
expect "a suggestion only is reported" pass "$(mdstatus suggestion.md)"

# --- directives' syntax and the front matter are ignored ---
# Attributes that would warn (Google.We) and fail (Google.Latin) as prose,
# around text that passes.
cat >"$md/anchors.md" <<'EOF'
---
summary: We check this, e.g. here!
---
# Page

:::mf-change{req=COV-1000 id=1 note="we wrote e.g. this"}
* A live run on an API-key principal,
to measure cost :mf-insert{req=COV-1001 note="we, e.g."} through the broker.
:::
::mf-insert{req=COV-1000 id=2 note="we, e.g."}

:::mf-delete{req=COV-1000 id=3 note="we, e.g."}
* A per-role check of the tooling gap.
:::

A :mf-change[phrase]{req=COV-1000 id=4 note="we, e.g."} and a :internal[team phrase] here.

:::note
A note.
:::
EOF
expect "directives' names, fences and attributes, and the front matter, are not linted" pass "$(mdstatus anchors.md)"
sed 's/A per-role check/We check/' "$md/anchors.md" >"$md/in-delete.md"
expect "the blocks a container encloses are" fail "$(mdstatus in-delete.md)"
sed 's/\[phrase\]/[phrase, e.g. this]/' "$md/anchors.md" >"$md/in-phrase.md"
expect "a phrase's text is" fail "$(mdstatus in-phrase.md)"
[ "$fail" -eq 0 ]
