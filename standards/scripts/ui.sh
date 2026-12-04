#!/usr/bin/env bash
# ui.sh: fetch the books' UI bundle (spring-io/antora-ui-spring, MPL-2.0, at
# the pin in standards/ui/spring.pin) and verify its sha256, so Antora (whose
# own ui.bundle.url fetch can't check a checksum) only ever reads a verified
# bundle. It goes to build/ui-spring.zip at the repo's top (git-ignored), or
# to the path given. The playbook points ui.bundle.url at that path and adds
# standards/ui/supplemental as ui.supplemental_files. See standards/README.md.
#
#   standards/scripts/ui.sh [OUT]   # no-op when the verified bundle is already there
set -euo pipefail
std="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=SCRIPTDIR/../ui/spring.pin
. "$std/ui/spring.pin"
top="$(git -C "$std" rev-parse --show-toplevel)"
out="${1:-$top/build/ui-spring.zip}"

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1
}
verified() { [ "$(sha256 "$1")" = "$spring_sha256" ]; }

if [ -f "$out" ] && verified "$out"; then
  exit 0
fi
mkdir -p "$(dirname "$out")"
tmp="$out.tmp"
rm -f "$tmp"
curl --fail --silent --show-error --location --retry 3 --output "$tmp" "$spring_url"
if ! verified "$tmp"; then
  echo "ui: $spring_url does not match the pinned sha256 $spring_sha256 (got $(sha256 "$tmp")); not using it" >&2
  rm -f "$tmp"
  exit 1
fi
mv "$tmp" "$out"
echo "ui: antora-ui-spring $spring_version verified into $out"
