#!/usr/bin/env bash
# check.test.sh: test for pin.sh and check.sh, on temp git repos that hold a
# copy of standards/ as a book repo does.
# Run: bash standards/scripts/check.test.sh
set -euo pipefail

std="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
fail=0
expect() { # name expected actual
  if [ "$2" = "$3" ]; then printf 'ok   - %s\n' "$1"; else
    fail=1
    printf 'FAIL - %s\n  expected: %s\n  actual:   %s\n' "$1" "$2" "$3"
  fi
}
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
commit=0123456789abcdef0123456789abcdef01234567

# consumer <dir> <remote>: a git repo with a committed copy of standards/ and
# its PIN, as the sync leaves it.
consumer() {
  mkdir -p "$1"
  git -C "$1" init -q
  git -C "$1" remote add origin "$2"
  # The scripts and a few files: what matters is that it is a copy.
  mkdir -p "$1/standards/scripts" "$1/standards/vale"
  cp "$std/scripts/pin.sh" "$std/scripts/check.sh" "$1/standards/scripts/"
  cp -R "$std/vale/Jam" "$1/standards/vale/"
  printf 'with space\n' >"$1/standards/vale/a file.txt"
  "$1/standards/scripts/pin.sh" "$commit" >/dev/null
  git -C "$1" add -A
  git -C "$1" -c user.name=t -c user.email=t@t commit -qm copy
}
# check <repo>: check.sh's exit (pass or fail) and its last line.
check() {
  local out status=pass
  out="$("$1/standards/scripts/check.sh" 2>&1)" || status=fail
  printf '%s: %s' "$status" "$(tail -n 1 <<<"$out")"
}
# says <repo> <line>: yes if check.sh prints the line, else no.
says() {
  local out
  out="$("$1/standards/scripts/check.sh" 2>&1 || true)"
  if grep -qxF "$2" <<<"$out"; then echo yes; else echo no; fi
}
fix="standards/ is a copy from aethons-tools/jam-config: change it there"

repo="$tmp/book"
consumer "$repo" https://github.com/aethons-tools/a-book.git
expect "PIN starts with the commit" "commit=$commit" "$(head -n 1 "$repo/standards/PIN")"
expect "PIN lists every file but itself, in sha256sum's format" \
  "standards/scripts/check.sh,standards/scripts/pin.sh,standards/vale/Jam/Normative.yml,standards/vale/Jam/NormativeKeyword.yml,standards/vale/a file.txt" \
  "$(tail -n +2 "$repo/standards/PIN" | sed -E 's/^[0-9a-f]{64}  //' | paste -sd, -)"
expect "PIN's sums verify" ok "$(cd "$repo" && tail -n +2 standards/PIN | sha256sum --check --quiet && echo ok)"
expect "pin.sh refuses a short sha" fail "$("$repo/standards/scripts/pin.sh" 0123abc >/dev/null 2>&1 && echo pass || echo fail)"
expect "an exact copy passes" "pass: check: standards/ matches aethons-tools/jam-config $commit" "$(check "$repo")"

echo "# edited" >>"$repo/standards/vale/Jam/Normative.yml"
expect "an edited file fails" "fail: check: standards/ doesn't match aethons-tools/jam-config $commit. $fix" "$(check "$repo")"
expect "it names the edited file" yes \
  "$(says "$repo" 'check: standards/vale/Jam/Normative.yml differs from standards/PIN')"
git -C "$repo" checkout -q -- standards

echo "new" >"$repo/standards/vale/extra.yml"
expect "a file PIN doesn't list fails" "fail: check: standards/ doesn't match aethons-tools/jam-config $commit. $fix" "$(check "$repo")"
expect "it names the extra file" yes \
  "$(says "$repo" 'check: standards/vale/extra.yml is not in standards/PIN')"
rm "$repo/standards/vale/extra.yml"

rm "$repo/standards/vale/a file.txt"
expect "a missing file fails" "fail: check: standards/ doesn't match aethons-tools/jam-config $commit. $fix" "$(check "$repo")"
git -C "$repo" checkout -q -- standards
expect "restored, it passes again" "pass: check: standards/ matches aethons-tools/jam-config $commit" "$(check "$repo")"

git -C "$repo" rm -q standards/PIN
expect "a copy without PIN fails" "fail: check: standards/PIN is missing. $fix" "$(check "$repo")"

source="$tmp/jam-config"
mkdir -p "$source/standards/scripts"
git -C "$source" init -q
git -C "$source" remote add origin https://github.com/aethons-tools/jam-config.git
cp "$std/scripts/check.sh" "$source/standards/scripts/"
expect "jam-config itself, without PIN, has nothing to check" \
  "pass: check: this is aethons-tools/jam-config, the source of standards/ (no standards/PIN): nothing to check" \
  "$(check "$source")"
[ "$fail" -eq 0 ]
