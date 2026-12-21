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
[*.{adoc,md}]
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
[*.{adoc,md}]
BasedOnStyles = Jam
INI
alerts() { # page in standards/vale/test/, or a path
  local page="$1"
  [ -e "$page" ] || page="$std/vale/test/$1"
  { "$vale" --config "$tmp/jam.ini" --output line "$page" 2>&1 || true; } |
    sed -E 's/^[^:]*:([0-9]+):[0-9]+:([A-Za-z.]+):.*/\1 \2/' | sort -n | paste -sd, -
}
expect "normative page: vague words are errors, items without a keyword are suggestions" \
  "7 Jam.Normative,7 Jam.NormativeKeyword,10 Jam.NormativeKeyword,12 Jam.Normative,12 Jam.NormativeKeyword,15 Jam.Normative" \
  "$(alerts normative.adoc)"
expect "a page without :page-normative: is not checked" "" "$(alerts plain.adoc)"
expect "normative Markdown page: the same, skipping front matter, code (after a heading, setext underline, break, one-line comment or fence too), HTML comments (not the text after one) and thematic breaks; a heading or break ends a list and an item, unless it is indented to the item's content; an inline comment ends at a blank line, a heading, an item that can interrupt a paragraph (not an ordered one that doesn't start at 1, unless the paragraph is in a blockquote), a blockquote, an HTML block, a break or a comment that begins a line, inside a blockquote too, each counted from the content of the list item it is indented to, in a blockquote too; code in a blockquote is skipped" \
  "11 Jam.Normative,11 Jam.NormativeKeyword,14 Jam.NormativeKeyword,16 Jam.Normative,16 Jam.NormativeKeyword,19 Jam.Normative,40 Jam.Normative,46 Jam.Normative,48 Jam.Normative,51 Jam.Normative,75 Jam.Normative,81 Jam.Normative,83 Jam.NormativeKeyword,116 Jam.Normative,123 Jam.Normative,123 Jam.NormativeKeyword,129 Jam.Normative,139 Jam.Normative,142 Jam.Normative,152 Jam.Normative,155 Jam.Normative,156 Jam.Normative,159 Jam.Normative,163 Jam.Normative,163 Jam.NormativeKeyword,165 Jam.Normative,168 Jam.Normative,168 Jam.NormativeKeyword,177 Jam.Normative,177 Jam.NormativeKeyword,180 Jam.Normative,184 Jam.Normative,190 Jam.Normative,190 Jam.NormativeKeyword,192 Jam.NormativeKeyword,193 Jam.Normative,193 Jam.NormativeKeyword,196 Jam.NormativeKeyword,200 Jam.Normative,203 Jam.Normative,206 Jam.Normative,209 Jam.Normative,213 Jam.Normative,219 Jam.Normative,222 Jam.Normative,225 Jam.Normative,227 Jam.NormativeKeyword,228 Jam.Normative,230 Jam.NormativeKeyword,240 Jam.Normative,248 Jam.NormativeKeyword,264 Jam.NormativeKeyword,265 Jam.Normative,270 Jam.Normative,281 Jam.Normative,284 Jam.Normative,289 Jam.Normative" \
  "$(alerts normative.md)"
# Pages that took the scripts before COV-822 many times Vale's 2s script
# timeout, and these a fraction of it: a vague word in inline code many times
# a line, and fences that each hold a <!-- the --> after a long last line
# would close. The vague word on the last line shows the page was checked.
# Jam.Normative only: Jam.NormativeKeyword's time isn't under test.
sed 's/^BasedOnStyles = Jam$/&\nJam.NormativeKeyword = NO/' "$tmp/jam.ini" >"$tmp/vague.ini"
vague() { # page
  { "$vale" --config "$tmp/vague.ini" --output line "$1" 2>&1 || true; } |
    sed -E 's/^[^:]*:([0-9]+):[0-9]+:([A-Za-z.]+):.*/\1 \2/' | sort -n | paste -sd, -
}
{ printf -- '---\nnormative: true\n---\n\n'
  for i in $(seq 500); do
    printf 'Step %s MUST use' "$i"
    for _ in $(seq 20); do printf " \`might\`"; done
    echo .
  done
  printf '\nIt might run.\n'
} >"$tmp/large.md"
expect "normative Markdown page: one with many inline code spans finishes in time" "506 Jam.Normative" "$(vague "$tmp/large.md")"
{ printf -- '---\nnormative: true\n---\n\n'
  # shellcheck disable=SC2016 # a fence, not a command
  for _ in $(seq 500); do printf '```\n<!-- a comment opener\n```\n\n'; done
  printf 'Text'
  for _ in $(seq 4000); do printf ' and more text'; done
  echo " <!-- a comment --> after it might be vague."
} >"$tmp/fences.md"
expect "normative Markdown page: one with many fences holding <!-- finishes in time" "2005 Jam.Normative" "$(vague "$tmp/fences.md")"
printf -- '---\nnormative: true  # a rule page\n---\n\nIt might run.\n' >"$tmp/comment.md"
printf -- '---\nnormative: true\n...\n\nIt might run.\n' >"$tmp/dots.md"
printf -- '\xef\xbb\xbf---\nnormative: true\n---\n\nIt might run.\n' >"$tmp/bom.md"
for page in comment dots bom; do
  expect "normative Markdown page: front matter with $page" "5 Jam.Normative" "$(alerts "$tmp/$page.md")"
done
expect "a Markdown page without normative: true is not checked" "" "$(alerts plain.md)"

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

# --- Markdown pages only: no asciidoctor needed ---
# A PATH with only the tools vale.sh uses, the pinned vale, and node and npm
# that fail and leave a mark: the cached Asciidoctor.js runs on node.
bin="$tmp/bin"
mkdir -p "$bin"
for t in env bash git dirname uname cut sha256sum shasum curl tar unzip rm mkdir mv cp grep mktemp tee sed cat; do
  if command -v "$t" >/dev/null 2>&1; then ln -s "$(command -v "$t")" "$bin/$t"; fi
done
ln -s "$vale" "$bin/vale"
for t in node npm; do
  printf '#!/bin/sh\necho %s >>"%s"\nexit 1\n' "$t" "$tmp/asciidoctor-used" >"$bin/$t"
  chmod +x "$bin/$t"
done
printf -- '---\ntitle: Page\n---\n\n# Page\n\nIt runs.\n' >"$repo/pages/ok.md"
expect "Markdown pages only: runs with no asciidoctor on PATH" pass \
  "$( (cd "$repo" && PATH="$bin" "$vale_sh" pages/ok.md >/dev/null 2>&1) && echo pass || echo fail)"
expect "Markdown pages only: never looks for asciidoctor" no \
  "$([ -e "$tmp/asciidoctor-used" ] && echo yes || echo no)"
printf '= Page\n\nIt runs.\n' >"$repo/pages/ok.adoc"
expect "an AsciiDoc page among them still needs asciidoctor" fail \
  "$( (cd "$repo" && PATH="$bin" "$vale_sh" pages/ok.md pages/ok.adoc >/dev/null 2>&1) && echo pass || echo fail)"
cp "$repo/pages/ok.adoc" "$repo/pages/ok.asciidoc"
cp "$repo/pages/ok.adoc" "$repo/pages/ok.asc"
for page in pages/ok.asciidoc pages/ok.asc pages; do
  rm -f "$tmp/asciidoctor-used"
  (cd "$repo" && PATH="$bin" "$vale_sh" pages/ok.md "$page" >/dev/null 2>&1) || true
  expect "$page among them looks for asciidoctor" yes "$([ -e "$tmp/asciidoctor-used" ] && echo yes || echo no)"
done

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
