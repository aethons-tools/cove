#!/usr/bin/env bash
# pr-body.sh <base> <head> <legs-json> — the release PR description (markdown).
# Prints nothing when <head> has no commits beyond <base>. Sections: what changes
# for users (the help book's pages, from the last release's export HELP_BEFORE
# against the published export HELP_AFTER, each page linked into the Books view
# at HELP_LINK/<id>/<slug> when that is set), what it rebuilds (the legs that are "true" in
# <legs-json>), and the merged PRs. An export that is unset, missing or unreadable
# is reported as unknown, never as "No user-visible changes."
set -euo pipefail

[ $# -eq 3 ] || { echo "usage: pr-body.sh <base> <head> <legs-json>" >&2; exit 2; }
base=$1 head=$2 legs=$3
before=${HELP_BEFORE:-}
after=${HELP_AFTER:-}
link=${HELP_LINK:-}

[ "$(git rev-list --count "$base..$head")" -gt 0 ] || exit 0

# readable <file>: a JSON export with a pages array, every page with a string id
# and a string title. A page is named by its id; it needs no path.
readable() {
  [ -n "$1" ] && [ -f "$1" ] && jq -e '(.pages | type == "array") and all(.pages[]; (.id | type) == "string" and (.title | type) == "string")' "$1" >/dev/null 2>&1
}

echo "## What changes for users"
echo
known=1
if ! readable "$before"; then
  echo "The help book's changes aren't known: no export from the last release."
  known=0
fi
if ! readable "$after"; then
  echo "The help book's changes aren't known: the published export couldn't be read."
  known=0
fi
if [ "$known" -eq 1 ]; then
  # Pages keyed by id; a page is {id, title, doc, front}, with a missing front
  # equal to an empty one. Anything else a page carries, such as the path and
  # label of an export from before pages lost them, is no change. Lines sort by
  # title, then id. A title is escaped: \, [ and ] can't break its link, and
  # @name pings no one (a zero-width space follows the @). A link is the page's
  # Books view route: its id, then its title's slug (jam.PageSlug's).
  lines=$(jq -rn --slurpfile b "$before" --slurpfile a "$after" --arg link "$link" '
    def pages: .pages | map({key: .id, value: {id, title, doc, front: (.front // [])}}) | from_entries;
    def title($p): $p.title | tostring | gsub("(?<c>[\\\\\\[\\]])"; "\\\(.c)") | gsub("@"; "@\u200b");
    def slug($p): $p.title | ascii_downcase | gsub("[^a-z0-9]+"; "-") | gsub("^-|-$"; "");
    def url($p): ($p.id | @uri) + (slug($p) | if . == "" then "" else "/" + . end);
    def pagelink($p): if $link == "" then title($p) else "[\(title($p))](\($link)/\(url($p)))" end;
    def key($p): [($p.title | ascii_downcase), $p.id];
    ($b[0] | pages) as $old | ($a[0] | pages) as $new
    | [ ($new | to_entries[]
         | select(($old[.key]) == null) | {key: key(.value), line: "- new: \(pagelink(.value))"}),
        ($old | to_entries[]
         | select(($new[.key]) == null) | {key: key(.value), line: "- removed: \(title(.value))"}),
        ($new | to_entries[]
         | select(($old[.key]) != null and $old[.key] != .value)
         | {key: key(.value), line: "- changed: \(pagelink(.value))"}) ]
    | sort_by(.key)[].line')
  if [ -n "$lines" ]; then printf '%s\n' "$lines"; else echo "No user-visible changes."; fi
fi

echo
echo "## What it rebuilds"
echo
rebuilt=0
for leg in base studio_image binaries; do
  if printf '%s' "$legs" | grep -Eq "\"$leg\"[[:space:]]*:[[:space:]]*\"true\""; then
    echo "- $leg"
    rebuilt=1
  fi
done
if [ "$rebuilt" -eq 0 ]; then echo "Nothing is rebuilt."; fi

echo
echo "## Merged"
echo
git log --first-parent --format='- %s' "$base..$head"
