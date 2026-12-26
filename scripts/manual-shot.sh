#!/usr/bin/env bash
# manual-shot.sh — screenshot one view of the Jam app on mock data into the
# temp file, to add to the help book with a request's `add-file` edit: serves web/app with Vite on its mock API
# (web/app/src/shots/mocks.ts) and shoots it with the kit's headless Chrome
# (JAM_BROWSER overrides). Paths are relative to the repo root.
#
#   scripts/manual-shot.sh <route> --out /tmp/<name>.png \
#     [--selector <css>] [--click <css>]... [--type <css>=<text>]... [--pad 8] [--width 1280] [--height 800] [--scale 2]
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root/web/app"
"$root/scripts/npm-ci.sh"
SHOT_CWD="$root" node scripts/shot.mjs "$@"
