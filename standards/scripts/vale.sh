#!/usr/bin/env bash
# vale.sh: lint book pages with Vale, by the shared rules in standards/vale/.
# The repo's own scripts/vale.sh picks the pages and passes them here.
#
# The repo is the git work tree of the current directory: its .vale.ini (which
# must say `StylesPath = build/vale`) and its pages. Before each run this
# assembles build/vale/ at the repo's top (git-ignored) from standards/vale/Jam
# and standards/vale/config, the pinned Google package, and then the repo's
# own styles/ if it has one (its own vocabulary, say), copied over them.
#
# Vale: the one on PATH when it is the pinned version (standards/vale/vale.pin),
# else the pinned release, sha256-verified and fetched once into .vale/
# (git-ignored) at the top of the repo that holds this script. The Google
# package (standards/vale/google.pin) is fetched and verified the same way.
# Vale reads AsciiDoc through asciidoctor: the one on PATH, else the pinned
# Asciidoctor.js installed into .vale/, looked for unless every page is
# Markdown, .md or .markdown (Vale reads Markdown itself). Errors and warnings
# fail the run; suggestions are only reported. See standards/README.md.
#
#   standards/scripts/vale.sh PAGE...   # lint these pages
#   standards/scripts/vale.sh --styles  # only assemble build/vale/
#   standards/scripts/vale.sh --which   # print the vale binary to run (and install asciidoctor)
set -euo pipefail

std="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=SCRIPTDIR/../vale/vale.pin
. "$std/vale/vale.pin"
# shellcheck source=SCRIPTDIR/../vale/google.pin
. "$std/vale/google.pin"
# The tools' cache: in the repo that holds standards/.
dir="$(git -C "$std" rev-parse --show-toplevel)/.vale"

# sha256 <file>: its sha256 (shasum on macOS, which has no sha256sum).
sha256() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1
}
verified() { [ "$(sha256 "$2")" = "$1" ]; }

# fetch <url> <sha256> <out>: download to <out>, or fail if it doesn't verify.
fetch() {
  rm -f "$3.tmp"
  curl --fail --silent --show-error --location --retry 3 --output "$3.tmp" "$1"
  if ! verified "$2" "$3.tmp"; then
    echo "vale: $1 does not match the pinned sha256 $2 (got $(sha256 "$3.tmp")); not using it" >&2
    rm -f "$3.tmp"
    exit 1
  fi
  mv "$3.tmp" "$3"
}

# vale_bin: print the pinned vale, fetching it on first use.
vale_bin() {
  if command -v vale >/dev/null 2>&1 && [ "$(vale --version)" = "vale version $vale_version" ]; then
    command -v vale
    return
  fi
  local os arch platform var sha bin="$dir/vale-$vale_version/vale"
  case "$(uname -s)" in Linux) os=Linux ;; Darwin) os=macOS ;; *) os="$(uname -s)" ;; esac
  case "$(uname -m)" in x86_64 | amd64) arch=64-bit ;; aarch64 | arm64) arch=arm64 ;; *) arch="$(uname -m)" ;; esac
  platform="${os}_$arch"
  var="vale_sha256_${platform//-/_}"
  sha="${!var:-}"
  if [ -z "$sha" ]; then
    echo "vale: no pinned Vale for $platform: install vale $vale_version on PATH" >&2
    exit 1
  fi
  if [ ! -x "$bin" ]; then
    mkdir -p "$dir"
    local tgz="$dir/vale_${vale_version}_$platform.tar.gz"
    fetch "https://github.com/errata-ai/vale/releases/download/v$vale_version/vale_${vale_version}_$platform.tar.gz" \
      "$sha" "$tgz"
    rm -rf "$(dirname "$bin")" && mkdir -p "$(dirname "$bin")"
    tar -xzf "$tgz" -C "$(dirname "$bin")" vale
    rm -f "$tgz"
    echo "vale: Vale $vale_version verified into .vale/" >&2
  fi
  echo "$bin"
}

# google: print the directory of the pinned Google package, fetching it on first use.
google() {
  local zip="$dir/Google-$google_version.zip" out="$dir/Google-$google_version"
  if [ ! -f "$zip" ] || ! verified "$google_sha256" "$zip"; then
    mkdir -p "$dir"
    fetch "https://github.com/errata-ai/Google/releases/download/$google_version/Google.zip" "$google_sha256" "$zip"
    rm -rf "$out"
  fi
  if [ ! -d "$out/Google" ]; then
    rm -rf "$out.tmp"
    unzip -q "$zip" -d "$out.tmp"
    rm -rf "$out" && mv "$out.tmp" "$out"
  fi
  echo "$out/Google"
}

# styles: assemble the StylesPath, build/vale/ at the repo's top.
styles() {
  local google_dir out="$top/build/vale"
  google_dir="$(google)"
  rm -rf "$out"
  mkdir -p "$out"
  cp -R "$std/vale/Jam" "$std/vale/config" "$google_dir" "$out/"
  if [ -d "$top/styles" ]; then
    cp -R "$top/styles/." "$out/"
  fi
}

# need_asciidoctor: make sure an asciidoctor is on PATH for Vale.
need_asciidoctor() {
  command -v asciidoctor >/dev/null 2>&1 && return
  local prefix="$dir/asciidoctor-$asciidoctor_cli-$asciidoctor_core"
  if [ ! -x "$prefix/node_modules/.bin/asciidoctor" ]; then
    npm install --silent --no-save --no-package-lock --prefix "$prefix" \
      "@asciidoctor/cli@$asciidoctor_cli" "@asciidoctor/core@$asciidoctor_core" >&2
  fi
  PATH="$prefix/node_modules/.bin:$PATH"
  # The CLI pins yargs 17.3.1, which a newer Node loads as an ES module and fails.
  if ! command asciidoctor --version >/dev/null 2>&1; then
    echo "vale: the pinned Asciidoctor.js CLI doesn't run on Node $(node --version); use Node 22 (the studio kit's) or put an asciidoctor on PATH" >&2
    exit 1
  fi
}

case "${1:-}" in
  --which) bin="$(vale_bin)"; need_asciidoctor; echo "$bin"; exit 0 ;;
esac

top="$(git rev-parse --show-toplevel)"
config="$top/.vale.ini"
if [ ! -f "$config" ] || ! grep -qE '^[[:space:]]*StylesPath[[:space:]]*=[[:space:]]*build/vale/?[[:space:]]*$' "$config"; then
  echo "vale: $config must say \`StylesPath = build/vale\` (standards/scripts/vale.sh assembles it)" >&2
  exit 1
fi
if [ "${1:-}" = --styles ]; then
  styles
  echo "vale: styles assembled into build/vale/"
  exit 0
fi
if [ $# -eq 0 ]; then
  echo "vale: no pages to check"
  exit 0
fi
bin="$(vale_bin)"
styles
for page in "$@"; do
  # Anything else (.adoc, .asciidoc, .asc, a directory) may be AsciiDoc.
  case "$page" in *.md | *.markdown) ;; *) need_asciidoctor; break ;; esac
done
echo "vale: checking $# page(s)"
# Vale exits non-zero only on an error; a warning fails the run too, read from
# the summary line the pinned Vale prints ("✖ 0 errors, 2 warnings and …").
out="$(mktemp)"
trap 'rm -f "$out"' EXIT
status=0
"$bin" --config "$config" "$@" | tee "$out" || status=$?
if sed 's/\x1b\[[0-9;]*m//g' "$out" | grep -qE '[0-9]+ errors?, [1-9][0-9]* warnings? and '; then
  echo "vale: warnings fail the run, as errors do" >&2
  status=1
fi
exit "$status"
