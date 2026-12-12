#!/usr/bin/env bash
# manual-browser.sh — print the headless Chrome the books' diagrams render with
# (standards/extensions/diagrams.js runs mmdc with $JAM_BROWSER), by the shared
# standards/scripts/browser.sh: $JAM_BROWSER when set, else the kit's
# /opt/chrome-headless-shell, else a pinned chrome-headless-shell fetched once
# into build/chrome/ (git-ignored). Every build that renders the books runs
# it: scripts/manual.sh, the justfile's manual recipes, the gate and the team
# site workflow. See metafore/books/architecture/manual-diagrams.md.
#
#   export JAM_BROWSER="$(scripts/manual-browser.sh)"
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
exec "$root/standards/scripts/browser.sh"
