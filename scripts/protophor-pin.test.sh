#!/usr/bin/env bash
# protophor-pin.test.sh: test for scripts/protophor-pin.sh and
# scripts/protophor-check.sh, on a temp copy of cove's scripts that pins a
# fixture protophor repository (PROTOPHOR_REPO) with two tags.
# Run: bash scripts/protophor-pin.test.sh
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
g() { git -C "$1" -c user.name=t -c user.email=t@t "${@:2}"; }

# The fixture protophor: src/ with the book build, the spec board and the
# command; v0.1.0, then v0.2.0, which changes a file and drops one.
up="$tmp/protophor"
mkdir -p "$up/src/bookbuild/lib" "$up/src/specboard" "$up/src/cli"
echo '{}' >"$up/src/package.json"
echo '{}' >"$up/src/package-lock.json"
echo 'module.exports = {}' >"$up/src/.puppeteerrc.cjs"
echo 'one' >"$up/src/bookbuild/cli.js"
echo 'old' >"$up/src/bookbuild/lib/old.js"
printf 'with space\n' >"$up/src/bookbuild/lib/a file.js"
echo 'board' >"$up/src/specboard/index.js"
echo 'cli' >"$up/src/cli/cli.js"
echo 'readme' >"$up/README.md"
g "$up" init -q -b main
g "$up" add -A
g "$up" commit -qm one
g "$up" tag v0.1.0
echo 'two' >"$up/src/bookbuild/cli.js"
g "$up" rm -q src/bookbuild/lib/old.js
g "$up" commit -qam two
g "$up" tag v0.2.0
v1="$(g "$up" rev-parse v0.1.0)"
v2="$(g "$up" rev-parse v0.2.0)"

# The consumer: a git repo with cove's two scripts.
repo="$tmp/cove"
mkdir -p "$repo/scripts"
cp "$root/scripts/protophor-pin.sh" "$root/scripts/protophor-check.sh" "$repo/scripts/"
printf '/third_party/protophor/node_modules/\n/third_party/protophor/build/\n' >"$repo/.gitignore"
g "$repo" init -q
export PROTOPHOR_REPO="$up"
pin="$repo/third_party/protophor/PIN"
# check: protophor-check.sh's exit (pass or fail) and its last line.
check() {
  local out status=pass
  out="$("$repo/scripts/protophor-check.sh" 2>&1)" || status=fail
  printf '%s: %s' "$status" "$(tail -n 1 <<<"$out")"
}
# says <line>: yes if protophor-check.sh prints the line, else no.
says() {
  local out
  out="$("$repo/scripts/protophor-check.sh" 2>&1 || true)"
  if grep -qxF "$1" <<<"$out"; then echo yes; else echo no; fi
}
fix="third_party/protophor/ is a copy of a protophor release: change protophor, release it, and move the pin (scripts/protophor-pin.sh <tag>)"

expect "pin refuses a name that isn't a tag" fail "$("$repo/scripts/protophor-pin.sh" main >/dev/null 2>&1 && echo pass || echo fail)"
expect "pin refuses a tag protophor doesn't have" fail "$("$repo/scripts/protophor-pin.sh" v9.9.9 >/dev/null 2>&1 && echo pass || echo fail)"
expect "  and writes no copy" no "$([ -e "$repo/third_party/protophor" ] && echo yes || echo no)"
expect "check fails with no PIN" "fail: protophor-check: third_party/protophor/PIN is missing. $fix" "$(check)"

"$repo/scripts/protophor-pin.sh" v0.1.0 >/dev/null
expect "the copy is src/'s packages and book build" \
  ".puppeteerrc.cjs,PIN,bookbuild/cli.js,bookbuild/lib/a file.js,bookbuild/lib/old.js,package-lock.json,package.json" \
  "$(cd "$repo/third_party/protophor" && find . -type f | sed 's|^\./||' | LC_ALL=C sort | paste -sd, -)"
expect "  at the tag" one "$(cat "$repo/third_party/protophor/bookbuild/cli.js")"
expect "PIN starts with the tag and its commit" "tag=v0.1.0,commit=$v1" "$(head -n 2 "$pin" | paste -sd, -)"
expect "PIN's sums verify" ok "$(cd "$repo" && tail -n +3 third_party/protophor/PIN | sha256sum --check --quiet && echo ok)"
expect "an exact copy passes" "pass: protophor-check: third_party/protophor/ matches protophor v0.1.0 ($v1)" "$(check)"
g "$repo" add -A
g "$repo" commit -qm pin

# Installed packages and the diagrams' cache are ignored, so they pass.
mkdir -p "$repo/third_party/protophor/node_modules/x" "$repo/third_party/protophor/build/diagrams"
echo x >"$repo/third_party/protophor/node_modules/x/index.js"
echo x >"$repo/third_party/protophor/build/diagrams/a.svg"
expect "node_modules/ and build/ pass" pass "$(check | cut -d: -f1)"

echo '# edited' >>"$repo/third_party/protophor/bookbuild/cli.js"
expect "an edited file fails" "fail: protophor-check: third_party/protophor/ doesn't match protophor v0.1.0 ($v1). $fix" "$(check)"
expect "  and it names the file" yes "$(says "protophor-check: third_party/protophor/bookbuild/cli.js differs from third_party/protophor/PIN")"
g "$repo" checkout -q -- third_party

echo 'new' >"$repo/third_party/protophor/bookbuild/new.js"
expect "an added file fails" fail "$(check | cut -d: -f1)"
expect "  and it names the file" yes "$(says "protophor-check: third_party/protophor/bookbuild/new.js is not in third_party/protophor/PIN")"
rm "$repo/third_party/protophor/bookbuild/new.js"

rm "$repo/third_party/protophor/bookbuild/lib/a file.js"
expect "a removed file fails" fail "$(check | cut -d: -f1)"
expect "  and it names the file" yes "$(says "protophor-check: third_party/protophor/bookbuild/lib/a file.js, listed in third_party/protophor/PIN, is missing")"
g "$repo" checkout -q -- third_party

sed -i.bak '3s/^[0-9a-f]\{4\}/0000/' "$pin" && rm "$pin.bak"
expect "an edited PIN fails" fail "$(check | cut -d: -f1)"
g "$repo" checkout -q -- third_party

"$repo/scripts/protophor-pin.sh" v0.2.0 >/dev/null
expect "moving the pin takes the new tag's files" two "$(cat "$repo/third_party/protophor/bookbuild/cli.js")"
expect "  drops the files the tag dropped" no "$([ -e "$repo/third_party/protophor/bookbuild/lib/old.js" ] && echo yes || echo no)"
expect "  keeps node_modules/" yes "$([ -e "$repo/third_party/protophor/node_modules/x/index.js" ] && echo yes || echo no)"
expect "  and passes" "pass: protophor-check: third_party/protophor/ matches protophor v0.2.0 ($v2)" "$(check)"

# The wiring: the gate's web leg runs the check, and cove has no vendor/,
# which would put Go in vendor mode.
expect "cove has no vendor/" no "$([ -e "$root/vendor" ] && echo yes || echo no)"
expect "the gate runs just protophor-check" yes "$(grep -Eq 'run: just protophor-check' "$root/.github/workflows/gate.yml" && echo yes || echo no)"

[ "$fail" -eq 0 ]
