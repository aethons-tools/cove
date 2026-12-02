#!/usr/bin/env bash
# vale.test.sh: test for the shared Vale setup: the Jam style's rules
# (standards/vale/Jam, on the pages in standards/vale/test/), the alert levels
# that fail standards/scripts/vale.sh, and the styles it assembles (temp git
# repos). It installs the pinned vale and asciidoctor first (vale.sh --which),
# so it runs on a fresh clone. Nothing is written inside standards/.
# Run: bash standards/scripts/vale.test.sh
set -euo pipefail

std="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
root="$(git -C "$std" rev-parse --show-toplevel)"
vale_sh="$std/scripts/vale.sh"
# Install the pinned Vale and asciidoctor first (a fresh clone has neither),
# then put that asciidoctor on PATH: vale.sh's own PATH stays in its process.
vale="$("$vale_sh" --which)"
PATH="$PATH:$(echo "$root"/.vale/asciidoctor-*/node_modules/.bin | tr ' ' :)"
fail=0
expect() { # name expected actual
  if [ "$2" = "$3" ]; then printf 'ok   - %s\n' "$1"; else
    fail=1
    printf 'FAIL - %s\n  expected: %s\n  actual:   %s\n' "$1" "$2" "$3"
  fi
}

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
marker="$tmp/marker"
touch "$marker"
sleep 1

# newrepo <dir> <vocab>: a git repo with a .vale.ini as a book repo has one.
newrepo() {
  mkdir -p "$1/pages"
  git -C "$1" init -q
  cat >"$1/.vale.ini" <<INI
StylesPath = build/vale
MinAlertLevel = suggestion
Vocab = $2
[*.adoc]
BasedOnStyles = Vale, Google, Jam
INI
}
# status <repo> <page>: pass or fail, as vale.sh runs on the page.
status() {
  (cd "$1" && "$vale_sh" "pages/$2" >/dev/null 2>&1) && echo pass || echo fail
}

# --- the Jam rules, alone, on the fixtures: one line per alert ---
rules="$tmp/rules"
newrepo "$rules" Jam
(cd "$rules" && "$vale_sh" --styles >/dev/null)
cat >"$tmp/jam.ini" <<INI
StylesPath = $rules/build/vale
MinAlertLevel = suggestion
[*.adoc]
BasedOnStyles = Jam
INI
alerts() { # page
  { "$vale" --config "$tmp/jam.ini" --output line "$std/vale/test/$1" 2>&1 || true; } |
    sed -E 's/^[^:]*:([0-9]+):[0-9]+:([A-Za-z.]+):.*/\1 \2/' | sort -n | paste -sd, -
}
expect "normative page: vague words are errors, items without a keyword are suggestions" \
  "7 Jam.Normative,7 Jam.NormativeKeyword,10 Jam.NormativeKeyword,12 Jam.Normative,12 Jam.NormativeKeyword,15 Jam.Normative" \
  "$(alerts normative.adoc)"
expect "a page without :page-normative: is not checked" "" "$(alerts plain.adoc)"

# --- what fails the run: errors and warnings, not suggestions ---
repo="$tmp/repo"
newrepo "$repo" Jam
printf '= Page\n\nWe check this.\n' >"$repo/pages/warning.adoc"     # Google.We, a warning
printf '= Page\n\nIt is checked.\n' >"$repo/pages/suggestion.adoc" # Google.Passive and more, suggestions
printf '= Page\n\nIt checks this!\n' >"$repo/pages/error.adoc"     # Google.Exclamation, an error
expect "a warning fails the run" fail "$(status "$repo" warning.adoc)"
expect "an error fails the run" fail "$(status "$repo" error.adoc)"
expect "a suggestion only is reported" pass "$(status "$repo" suggestion.adoc)"
expect "no pages: nothing to check" "vale: no pages to check" "$(cd "$repo" && "$vale_sh")"

# --- the repo's own styles/ sits beside the shared ones ---
own="$tmp/own"
newrepo "$own" "Jam, Ours"
printf '= Page\n\nThe zorblax runs.\n' >"$own/pages/word.adoc"
expect "a word outside the word lists fails the run" fail "$(status "$own" word.adoc)"
mkdir -p "$own/styles/config/vocabularies/Ours"
echo zorblax >"$own/styles/config/vocabularies/Ours/accept.txt"
expect "the repo's own vocabulary in styles/ is used" pass "$(status "$own" word.adoc)"
expect "the shared word list is still there" yes \
  "$([ -f "$own/build/vale/config/vocabularies/Jam/accept.txt" ] && echo yes || echo no)"

# --- the interface ---
bad="$tmp/bad"
newrepo "$bad" Jam
sed -i.bak 's|^StylesPath = .*|StylesPath = styles|' "$bad/.vale.ini"
printf '= Page\n\nIt runs.\n' >"$bad/pages/ok.adoc"
expect "a .vale.ini without StylesPath = build/vale fails the run" fail "$(status "$bad" ok.adoc)"
expect "nothing is written inside standards/" "" "$(find "$std" -newer "$marker" | head -3)"
[ "$fail" -eq 0 ]
