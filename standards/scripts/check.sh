#!/usr/bin/env bash
# check.sh: verify that this repo's standards/ is the exact copy its
# standards/PIN records: PIN is there, every file it lists has its sha256, and
# git has no file under standards/ that PIN doesn't list. The book repos' gates
# run it, so a hand edit to the copy fails. In aethons-tools/jam-config, where
# standards/ is the source and has no PIN, there is nothing to check.
#
#   standards/scripts/check.sh
set -euo pipefail
std="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$(git -C "$std" rev-parse --show-toplevel)"
fix="standards/ is a copy from aethons-tools/jam-config: change it there"

if [ ! -f standards/PIN ]; then
  if git remote get-url origin 2>/dev/null | grep -qE '[/:]aethons-tools/jam-config(\.git)?/?$'; then
    echo "check: this is aethons-tools/jam-config, the source of standards/ (no standards/PIN): nothing to check"
    exit 0
  fi
  echo "check: standards/PIN is missing. $fix" >&2
  exit 1
fi

commit="$(sed -n '1s/^commit=//p' standards/PIN)"
if [ -z "$commit" ]; then
  echo "check: standards/PIN doesn't start with commit=<sha>. $fix" >&2
  exit 1
fi
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
# PIN's lines are sha256sum's: "<sha256>  <path>".
tail -n +2 standards/PIN | LC_ALL=C sort -u >"$tmp/expected"
sed -E 's/^[0-9a-f]+ [ *]//' "$tmp/expected" | LC_ALL=C sort -u >"$tmp/listed"
: >"$tmp/present"
while IFS= read -r f; do
  if [ -f "$f" ]; then echo "$f" >>"$tmp/present"; else echo "check: $f, listed in standards/PIN, is missing" >&2; fi
done <"$tmp/listed"
: >"$tmp/actual"
if [ -s "$tmp/present" ]; then
  tr '\n' '\0' <"$tmp/present" | xargs -0 bash -c 'if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi' sha256 |
    LC_ALL=C sort -u >"$tmp/actual"
fi
git -c core.quotePath=false ls-files --cached --others --exclude-standard -- standards | grep -vx standards/PIN | LC_ALL=C sort -u >"$tmp/files" || true

fail=0
[ "$(wc -l <"$tmp/present")" -eq "$(wc -l <"$tmp/listed")" ] || fail=1
while IFS= read -r line; do
  f="$(sed -E 's/^[0-9a-f]+ [ *]//' <<<"$line")"
  if [ -f "$f" ]; then
    echo "check: $f differs from standards/PIN" >&2
    fail=1
  fi
done < <(LC_ALL=C comm -23 "$tmp/expected" "$tmp/actual")
while IFS= read -r f; do
  echo "check: $f is not in standards/PIN" >&2
  fail=1
done < <(LC_ALL=C comm -13 "$tmp/listed" "$tmp/files")
if [ "$fail" -ne 0 ]; then
  echo "check: standards/ doesn't match aethons-tools/jam-config $commit. $fix" >&2
  exit 1
fi
echo "check: standards/ matches aethons-tools/jam-config $commit"
