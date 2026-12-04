#!/usr/bin/env bash
# pin.sh: write standards/PIN, the record of a copy of standards/: the
# jam-config commit it came from, then the sha256 of every file under
# standards/ (git's files: tracked, or new and not ignored), in sha256sum's
# format. The sync from aethons-tools/jam-config runs it on each copy it
# sends; nobody else does. check.sh verifies the copy against it.
#
#   standards/scripts/pin.sh <commit>   # the full jam-config commit sha
set -euo pipefail
commit="${1:-}"
if ! [[ "$commit" =~ ^[0-9a-f]{40}([0-9a-f]{24})?$ ]]; then
  echo "usage: standards/scripts/pin.sh <commit>: the full sha of the aethons-tools/jam-config commit" >&2
  exit 2
fi
std="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$(git -C "$std" rev-parse --show-toplevel)"

sha256() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }

files=()
while IFS= read -r f; do
  [ "$f" != standards/PIN ] && [ -f "$f" ] && files+=("$f")
done < <(git -c core.quotePath=false ls-files --cached --others --exclude-standard -- standards | LC_ALL=C sort -u)
[ "${#files[@]}" -gt 0 ] || { echo "pin: no files under standards/" >&2; exit 1; }
{
  echo "commit=$commit"
  sha256 "${files[@]}"
} >standards/PIN.tmp
mv standards/PIN.tmp standards/PIN
echo "pin: standards/PIN lists ${#files[@]} files at $commit"
