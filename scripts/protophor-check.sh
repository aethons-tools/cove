#!/usr/bin/env bash
# protophor-check.sh: verify that third_party/protophor/ is the exact copy of a
# protophor release its PIN records (`just protophor-check`; the gate's web
# leg runs it): PIN is there, every file it lists has its sha256, and git has
# no file under third_party/protophor/ that PIN doesn't list. So a hand edit to the
# copy fails. See metafore/books/architecture/protophor.md ("The pinned copy").
#
#   scripts/protophor-check.sh
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"
pin=third_party/protophor/PIN
fix="third_party/protophor/ is a copy of a protophor release: change protophor, release it, and move the pin (scripts/protophor-pin.sh <tag>)"

if [ ! -f "$pin" ]; then
  echo "protophor-check: $pin is missing. $fix" >&2
  exit 1
fi
tag="$(sed -n '1s/^tag=//p' "$pin")"
commit="$(sed -n '2s/^commit=//p' "$pin")"
if [ -z "$tag" ] || [ -z "$commit" ]; then
  echo "protophor-check: $pin doesn't start with tag=<tag> and commit=<sha>. $fix" >&2
  exit 1
fi
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
# PIN's other lines are sha256sum's: "<sha256>  <path>".
tail -n +3 "$pin" | LC_ALL=C sort -u >"$tmp/expected"
sed -E 's/^[0-9a-f]+ [ *]//' "$tmp/expected" | LC_ALL=C sort -u >"$tmp/listed"
: >"$tmp/present"
fail=0
while IFS= read -r f; do
  if [ -f "$f" ]; then echo "$f" >>"$tmp/present"; else
    echo "protophor-check: $f, listed in $pin, is missing" >&2
    fail=1
  fi
done <"$tmp/listed"
: >"$tmp/actual"
if [ -s "$tmp/present" ]; then
  tr '\n' '\0' <"$tmp/present" | xargs -0 bash -c 'if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi' sha256 |
    LC_ALL=C sort -u >"$tmp/actual"
fi
git -c core.quotePath=false ls-files --cached --others --exclude-standard -- third_party/protophor | grep -vx "$pin" | LC_ALL=C sort -u >"$tmp/files" || true

while IFS= read -r line; do
  f="$(sed -E 's/^[0-9a-f]+ [ *]//' <<<"$line")"
  if [ -f "$f" ]; then
    echo "protophor-check: $f differs from $pin" >&2
    fail=1
  fi
done < <(LC_ALL=C comm -23 "$tmp/expected" "$tmp/actual")
while IFS= read -r f; do
  if [ -f "$f" ]; then
    echo "protophor-check: $f is not in $pin" >&2
    fail=1
  fi
done < <(LC_ALL=C comm -13 "$tmp/listed" "$tmp/files")
if [ "$fail" -ne 0 ]; then
  echo "protophor-check: third_party/protophor/ doesn't match protophor $tag ($commit). $fix" >&2
  exit 1
fi
echo "protophor-check: third_party/protophor/ matches protophor $tag ($commit)"
