#!/usr/bin/env bash
# manual.sh — embed the help manual jam serves at /app/manual/: the export Jam
# publishes as help.json on the books-export branch of the repository, written
# verbatim to internal/jam/uiassets/manual/book.json (git-ignored). Needs gh and
# jq. A snapshot build with no source embeds no manual: /app/manual/ answers
# "not built". A release sets MANUAL_REQUIRED=1 so a missing or invalid export
# fails the build. An export holding team-only content is refused either way.
#
#   MANUAL_REPO=owner/repo   read contents/help.json on its books-export branch
#                            with gh (GH_TOKEN authenticates it)
#   MANUAL_FILE=PATH         embed this local export instead, with no download
#   MANUAL_REQUIRED=1        no source, a failed download or an invalid export
#                            exits 1 instead of embedding nothing
#   MANUAL_OUT=DIR           the output dir (default internal/jam/uiassets/manual)
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
out="${MANUAL_OUT:-$root/internal/jam/uiassets/manual}"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# Swap in a new output dir through $out.tmp and $out.old, so a failed run never
# leaves the embedded directory empty (go:embed needs .keep).
swap() { # [book.json]
  rm -rf "$out.tmp" "$out.old"
  mkdir -p "$out.tmp"
  : >"$out.tmp/.keep"
  if [ $# -gt 0 ]; then cp "$1" "$out.tmp/book.json"; fi
  if [ -e "$out" ]; then mv "$out" "$out.old"; fi
  mv "$out.tmp" "$out"
  rm -rf "$out.old"
}

# skip <reason>: embed no manual and warn, or exit 1 when it is required.
skip() {
  if [ "${MANUAL_REQUIRED:-}" = 1 ]; then
    echo "manual: $1" >&2
    exit 1
  fi
  echo "manual: $1; embedding no manual" >&2
  swap
  exit 0
}

if [ -z "${MANUAL_FILE:-}" ] && [ -z "${MANUAL_REPO:-}" ]; then
  skip "no MANUAL_REPO or MANUAL_FILE"
fi

if [ -n "${MANUAL_FILE:-}" ]; then
  cp "$MANUAL_FILE" "$tmp/book.json" || skip "cannot read MANUAL_FILE $MANUAL_FILE"
elif ! gh api -H "Accept: application/vnd.github.raw" "repos/$MANUAL_REPO/contents/help.json?ref=books-export" >"$tmp/book.json"; then
  skip "cannot download help.json from the books-export branch of $MANUAL_REPO"
fi

if ! jq -e '.pages | type == "array" and length > 0' "$tmp/book.json" >/dev/null 2>&1; then
  skip "the help export is not a valid export (no pages)"
fi

# The manual opens a page by its id (/app/manual/<id>/<slug>): every page has
# one, and a doc to show. A page needs no path or label.
if ! jq -e 'all(.pages[]; (.id | type == "string" and length > 0) and (.doc | type == "object"))' "$tmp/book.json" >/dev/null 2>&1; then
  skip "the help export is not a valid export (a page with no id or no doc)"
fi

# Every file is base64, as jam decodes it: one that isn't leaves jam with no
# manual to serve. \A and \z anchor on the whole string: ^ and $ match at a
# line break too, so they would pass "AAA\n".
if ! jq -e '(.files // {}) | type == "object" and all(.[]; type == "string" and (length % 4 == 0) and test("\\A[A-Za-z0-9+/]*={0,2}\\z"))' "$tmp/book.json" >/dev/null 2>&1; then
  skip "the help export is not a valid export (a file that isn't base64)"
fi

# The export carries no team-only content: no internal pages (front field
# internal: true, yes, on or y, any case, as YAML reads a bool), no internal
# blocks or phrases. Refuse on every build, required or not. Before comparing,
# drop what YAML reads around the value: a trailing comment (true # team), a
# leading !!bool tag and surrounding quotes ('yes', "true").
if ! jq -e '[.pages[] | (.front // [])[] | select(.key == "internal" and ((.value | tostring | sub("\\s+#.*\\z"; "") | gsub("^\\s+|\\s+$"; "") | sub("^!!bool\\s+"; "") | sub("^(?<q>[\\x27\"])(?<v>.*)\\k<q>\\z"; "\(.v)") | ascii_downcase | gsub("^\\s+|\\s+$"; "")) as $v | ["true", "yes", "on", "y"] | index([$v]) != null))] + [.. | objects | select(.type == "internal" or .type == "internal_phrase")] | length == 0' "$tmp/book.json" >/dev/null; then
  echo "manual: the help export holds team-only content; refusing to embed it" >&2
  exit 1
fi

swap "$tmp/book.json"
echo "manual: embedded the help export into ${out#"$root"/}/book.json"
