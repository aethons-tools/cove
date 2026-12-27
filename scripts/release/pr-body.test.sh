#!/usr/bin/env bash
# pr-body.test.sh — hermetic tests for scripts/release/pr-body.sh and
# release-exists.sh (the release PR's scripts), in a temp git repo.
# Run: bash scripts/release/pr-body.test.sh
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SCRIPT="$HERE/pr-body.sh"
EXISTS="$HERE/release-exists.sh"
LINK=https://jam.test/app/user/p/jam/books/help

pass=0
fail=0
ok() { pass=$((pass + 1)); printf 'ok   - %s\n' "$1"; }
bad() {
  fail=$((fail + 1))
  printf 'FAIL - %s\n' "$1"
  shift || true
  for line in "$@"; do printf '  %s\n' "$line"; done
}
assert_eq() {
  if [ "$2" = "$3" ]; then ok "$1"; else bad "$1" "expected: $2" "actual:   $3"; fi
}
assert_contains() { # name haystack needle
  case "$2" in *"$3"*) ok "$1" ;; *) bad "$1" "missing: $3" "in: $2" ;; esac
}
assert_lacks() { # name haystack needle
  case "$2" in *"$3"*) bad "$1" "unexpected: $3" "in: $2" ;; *) ok "$1" ;; esac
}

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
cd "$WORK"
git init -q -b main .
git config user.email t@example.com
git config user.name t
mkdir -p internal
echo a >internal/foo.go
git add -A && git commit -q -m "init"
# Before the release branch exists, the release PR workflow does nothing.
assert_eq "no origin/release => exists=false" "exists=false" "$(bash "$EXISTS")"
# The remote-tracking refs the workflow uses.
git update-ref refs/remotes/origin/release HEAD
assert_eq "origin/release => exists=true" "exists=true" "$(bash "$EXISTS")"
LEGS='{"base":"false","studio_image":"false","binaries":"true"}'

# main == release: nothing to release.
out="$(bash "$SCRIPT" origin/release HEAD "$LEGS")"
assert_eq "no commits => empty output" "" "$out"

# Export fixtures: PublicBookExport shape, pages an array keyed by id.
mkdir -p ex
cat >ex/before.json <<'JSON'
{"book":{"name":"help"},"pages":[
 {"id":"p1","path":"start.md","title":"Start","doc":{"t":"a","k":1}},
 {"id":"p2","path":"projects/old.md","title":"Old","doc":{"t":"b"}}],"files":{}}
JSON
cat >ex/after.json <<'JSON'
{"book":{"name":"help"},"pages":[
 {"id":"p3","path":"projects/new.md","title":"New","doc":{"t":"c"}},
 {"id":"p1","path":"start.md","title":"Start","doc":{"t":"a2"}}],"files":{}}
JSON
cat >ex/moved.json <<'JSON'
{"book":{"name":"help"},"pages":[
 {"id":"p1","path":"begin.md","title":"Start","doc":{"t":"a","k":1}},
 {"id":"p2","path":"projects/old.md","title":"Old","doc":{"t":"b"}}],"files":{}}
JSON
# Same content as before.json: object keys reordered, empty front spelled out.
cat >ex/same.json <<'JSON'
{"files":{},"pages":[
 {"doc":{"k":1,"t":"a"},"title":"Start","path":"start.md","id":"p1","front":[]},
 {"doc":{"t":"b"},"title":"Old","path":"projects/old.md","id":"p2"}],"book":{"name":"help"}}
JSON
echo 'not json' >ex/bad.json
echo '{"pages":[{"path":"a.md","title":"A"}]}' >ex/noid.json
echo '{"pages":[{"id":"p1","title":"A"}]}' >ex/nopath.json
echo '{"pages":[{"id":"p1","path":7,"title":"A"}]}' >ex/numpath.json
# Titles and paths that need escaping.
cat >ex/odd.json <<'JSON'
{"book":{"name":"help"},"pages":[
 {"id":"p1","path":"start.md","title":"Start","doc":{"t":"a","k":1}},
 {"id":"p4","path":"my guides/a#b.md","title":"See [x] @alice \\ here","doc":{"t":"d"}}],"files":{}}
JSON
: >ex/empty.json
users() { printf '%s\n' "$1" | sed -n '/## What changes for users/,/## What it rebuilds/p'; }
body() { HELP_BEFORE=${1-} HELP_AFTER=${2-} HELP_LINK=${3-} bash "$SCRIPT" origin/release HEAD "$LEGS"; }
NOBEFORE="The help book's changes aren't known: no export from the last release."
NOAFTER="The help book's changes aren't known: the published export couldn't be read."

# Go-only change: the same export on both sides.
echo b >>internal/foo.go
git commit -q -am "fix: go only (#11)"
out="$(body ex/before.json ex/before.json "$LINK")"
assert_contains "no help changes => users section says so" "$out" "No user-visible changes."
assert_contains "merged section lists PR" "$out" "#11"

# A nested commit, and a merge commit on main (--first-parent keeps the PR line).
echo n >>internal/foo.go
git commit -q -am "docs: more (#13)"
git checkout -q -b side
echo s >side.txt && git add -A && git commit -q -m "side-branch commit"
git checkout -q main
git merge -q --no-ff side -m "Merge side (#14)"
out="$(body ex/before.json ex/after.json "$LINK")"
u="$(users "$out")"
assert_contains "merge commit listed" "$out" "Merge side (#14)"
assert_lacks "merged side commit hidden by first-parent" "$out" "side-branch commit"
assert_contains "users heading" "$out" "## What changes for users"
assert_contains "changed page linked" "$out" "- changed: [Start]($LINK/start)"
assert_contains "new page linked" "$out" "- new: [New]($LINK/projects/new)"
assert_contains "removed page named" "$out" "- removed: Old"
assert_lacks "removed page not linked" "$out" "$LINK/projects/old"
assert_lacks "users section not empty" "$out" "No user-visible changes."
assert_eq "lines in path order" "- new: [New]($LINK/projects/new)
- removed: Old
- changed: [Start]($LINK/start)" "$(printf '%s\n' "$u" | grep '^- ')"
assert_contains "rebuilds heading + binaries" "$(printf '%s\n' "$out" | sed -n '/## What it rebuilds/,/## Merged/p')" "binaries"
assert_lacks "unselected leg absent" "$(printf '%s\n' "$out" | sed -n '/## What it rebuilds/,/## Merged/p')" "studio_image"
assert_contains "merged heading" "$out" "## Merged"
assert_contains "merged lists #13" "$out" "#13"

out="$(HELP_BEFORE=ex/before.json HELP_AFTER=ex/after.json bash "$SCRIPT" origin/release HEAD '{"base":"false","studio_image":"false","binaries":"false"}')"
assert_contains "no legs => nothing rebuilt" "$out" "Nothing is rebuilt"

# A move is a change, linked at the new path.
out="$(body ex/before.json ex/moved.json "$LINK")"
assert_contains "move => changed at the new path" "$out" "- changed: [Start]($LINK/begin)"
assert_lacks "move => not linked at the old path" "$out" "$LINK/start"

# Identical apart from key order: nothing changed.
out="$(body ex/before.json ex/same.json "$LINK")"
assert_contains "key order only => no changes" "$out" "No user-visible changes."
assert_lacks "key order only => no changed line" "$out" "- changed:"

# No export to compare against: never "No user-visible changes."
for case in unset missing empty bad noid nopath numpath; do
  case "$case" in
    unset) out="$(body "" ex/after.json "$LINK")" ;;
    missing) out="$(body ex/nope.json ex/after.json "$LINK")" ;;
    empty) out="$(body ex/empty.json ex/after.json "$LINK")" ;;
    bad) out="$(body ex/bad.json ex/after.json "$LINK")" ;;
    noid) out="$(body ex/noid.json ex/after.json "$LINK")" ;;
    nopath) out="$(body ex/nopath.json ex/after.json "$LINK")" ;;
    numpath) out="$(body ex/numpath.json ex/after.json "$LINK")" ;;
  esac
  assert_contains "before $case => not known" "$out" "$NOBEFORE"
  assert_lacks "before $case => no 'no changes'" "$out" "No user-visible changes."
  assert_lacks "before $case => no diff lines" "$out" "- new:"
done
out="$(body ex/before.json ex/nope.json "$LINK")"
assert_contains "after missing => not readable" "$out" "$NOAFTER"
assert_lacks "after missing => no 'no changes'" "$out" "No user-visible changes."
out="$(body ex/before.json ex/bad.json "$LINK")"
assert_contains "after not json => not readable" "$out" "$NOAFTER"
assert_contains "after not json => still has merged" "$out" "## Merged"
out="$(body ex/before.json ex/nopath.json "$LINK")"
assert_contains "after without a path => not readable" "$out" "$NOAFTER"
assert_contains "after without a path => still has merged" "$out" "## Merged"
out="$(body "" "" "$LINK")"
assert_contains "both missing => no export line" "$out" "$NOBEFORE"
assert_contains "both missing => unreadable line" "$out" "$NOAFTER"

# No link base: names only.
out="$(body ex/before.json ex/after.json "")"
assert_contains "no link => plain new" "$out" "- new: New"
assert_contains "no link => plain changed" "$out" "- changed: Start"
assert_lacks "no link => no URL" "$out" "]("

# Titles are escaped and paths percent-encoded.
ZW=$'\xe2\x80\x8b' # U+200B, a zero-width space
out="$(body ex/before.json ex/odd.json "$LINK")"
assert_contains "odd title and path => escaped link" "$out" \
  "- new: [See \\[x\\] @${ZW}alice \\\\ here]($LINK/my%20guides/a%23b)"
assert_lacks "odd title => no bare @alice" "$out" "@alice"
out="$(body ex/odd.json ex/before.json "$LINK")"
assert_contains "removed odd title => escaped" "$out" "- removed: See \\[x\\] @${ZW}alice"
out="$(body ex/before.json ex/odd.json "")"
assert_contains "no link => title still escaped" "$out" "- new: See \\[x\\] @${ZW}alice"

# Workflow wiring: release-pr.yml reads both exports from GitHub, never from Jam.
WF="$HERE/../../.github/workflows/release-pr.yml"
assert_eq "workflow downloads help.json once" "1" "$(grep -c 'gh release download.*--pattern help.json' "$WF")"
assert_eq "workflow reads the books-export branch raw" "1" \
  "$(grep -c 'gh api -H "Accept: application/vnd.github.raw".*contents/help.json?ref=books-export' "$WF")"
assert_eq "workflow has no curl" "0" "$(grep -c 'curl' "$WF" || true)"
assert_eq "JAM_URL only builds HELP_LINK" "0" "$(grep 'JAM_URL' "$WF" | grep -vc 'HELP_LINK' || true)"
assert_eq "workflow sets HELP_LINK from JAM_URL" "1" "$(grep -c 'HELP_LINK:.*vars.JAM_URL' "$WF")"
for v in HELP_BEFORE HELP_AFTER HELP_LINK; do
  assert_eq "workflow passes $v" "1" "$(grep -c "^ *$v:" "$WF")"
done
assert_eq "workflow has no metafore/" "0" "$(grep -c 'metafore/' "$WF" || true)"

printf '\n%d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
