#!/usr/bin/env bash
# vale.sh — lint the books' pages with Vale, by the shared rules in
# standards/vale/ (.vale.ini at the repo root: the Vale, Google and Jam
# styles). This script picks the pages: the AsciiDoc files under
# manual/modules/ and docs/modules/, and the Markdown under metafore/books/
# (so not docs/superpowers/ or test fixtures), and standards/scripts/vale.sh
# lints them. It assembles the
# styles into build/vale/ and fetches the pinned Vale, Google package and
# Asciidoctor.js (sha256-verified) into .vale/ (both git-ignored). Errors and
# warnings fail the run; suggestions are only reported.
# See metafore/books/architecture/manual-vale.md.
#
#   scripts/vale.sh                    # every page
#   scripts/vale.sh docs manual/x.adoc # the pages among these paths
#   scripts/vale.sh --changed REF      # the pages changed since REF
#   scripts/vale.sh --list ...         # print the pages instead of linting
#   scripts/vale.sh --which            # print the vale binary to run (and install asciidoctor)
set -euo pipefail
shared="$(cd "$(dirname "$0")/.." && pwd)/standards/scripts/vale.sh"

list=0 changed=""
paths=()
while [ $# -gt 0 ]; do
  case "$1" in
    --which) exec "$shared" --which ;;
    --list) list=1 ;;
    --changed) changed="${2:?--changed needs a git ref}"; shift ;;
    *) paths+=("$1") ;;
  esac
  shift
done

# The pages, relative to the repository's top (the one in the current
# directory, so the test can run this on a temp repo).
top="$(git rev-parse --show-toplevel)"
cd "$top"
if [ -n "$changed" ]; then
  files="$(git diff --name-only --diff-filter=d "$changed" -- ${paths[@]+"${paths[@]}"})"
else
  files="$(git ls-files --cached --others --exclude-standard -- ${paths[@]+"${paths[@]}"})"
fi
pages=()
while IFS= read -r f; do
  [ -f "$f" ] && pages+=("$f")
done < <(printf '%s\n' "$files" | grep -E '^(manual|docs)/modules/.*\.adoc$|^metafore/books/.*\.md$' | sort -u || true)

# The old scripts/vale.sh unpacked the Google package into styles/Google/
# (marked by its .version). The shared script copies styles/ over the
# pinned styles, so a leftover would override them: remove it.
if [ -f styles/Google/.version ]; then
  rm -rf styles/Google
  rmdir styles 2>/dev/null || true
fi

if [ "$list" = 1 ]; then
  [ "${#pages[@]}" -eq 0 ] || printf '%s\n' "${pages[@]}"
  exit 0
fi
exec "$shared" ${pages[@]+"${pages[@]}"}
