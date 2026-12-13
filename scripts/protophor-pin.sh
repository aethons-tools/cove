#!/usr/bin/env bash
# protophor-pin.sh: write third_party/protophor/, the pinned copy of protophor's
# tools that cove's gate and team site build run, from a release's tag: the
# tag's src/package.json, src/package-lock.json, src/.puppeteerrc.cjs and
# src/bookbuild/, exactly. Then write third_party/protophor/PIN: the tag, its
# commit, and the sha256 of every file of the copy, in sha256sum's format.
# scripts/protophor-check.sh (`just protophor-check`) verifies the copy
# against it. See metafore/books/architecture/protophor.md ("The pinned copy").
#
#   scripts/protophor-pin.sh <tag>   # a release's tag, such as v0.1.0
#
# PROTOPHOR_REPO is the repository to fetch it from (the test's fixture),
# else https://github.com/aethons-tools/protophor.git.
set -euo pipefail
tag="${1:-}"
if ! [[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+([.+-][0-9A-Za-z.+-]*)?$ ]]; then
  echo "usage: scripts/protophor-pin.sh <tag>: a protophor release's tag, such as v0.1.0" >&2
  exit 2
fi
repo="${PROTOPHOR_REPO:-https://github.com/aethons-tools/protophor.git}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"
dest=third_party/protophor
# What the copy holds: the book build and the packages it runs with.
paths=(src/package.json src/package-lock.json src/.puppeteerrc.cjs src/bookbuild)

sha256() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
git -C "$tmp" init -q
git -C "$tmp" fetch -q --depth 1 "$repo" "refs/tags/$tag:refs/tags/$tag"
commit="$(git -C "$tmp" rev-parse "refs/tags/$tag^{commit}")"
mkdir "$tmp/copy"
git -C "$tmp" archive "$commit" -- "${paths[@]}" | tar -x -C "$tmp/copy"

# Replace the copy; its installed packages and diagrams' cache (ignored) stay.
mkdir -p "$dest"
find "$dest" -mindepth 1 -maxdepth 1 ! -name node_modules ! -name build -exec rm -rf {} +
cp -R "$tmp/copy/src"/. "$dest"/

files=()
while IFS= read -r f; do files+=("$f"); done < <(cd "$tmp/copy" && find src -type f | sed "s|^src/|$dest/|" | LC_ALL=C sort)
{
  echo "tag=$tag"
  echo "commit=$commit"
  sha256 "${files[@]}"
} >"$dest/PIN"
echo "protophor-pin: $dest/ is protophor $tag ($commit), ${#files[@]} files"
