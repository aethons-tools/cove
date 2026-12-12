#!/usr/bin/env bash
# lint.sh — go vet + gofmt check + shell/Dockerfile lint.
#
# Extracted from the justfile so CI runs exactly these checks without needing
# `just` installed (see the justfile header); `just lint` delegates here. Keep
# the logic in this script, not in the recipe or the workflow, so the local loop
# and CI can never drift apart.
#
# The optional linters (shellcheck, hadolint) are not required: a fresh clone
# can lint without the full tool setup (scripts/setup-test-tools.sh installs
# them), so a missing one is skipped with a note. That default is a kindness
# locally and a trap in CI — a gate whose linters are all absent passes without
# linting anything. Set STRICT=1 to make a missing linter an error instead;
# CI does.
#
# (A comment whose first word is "shellcheck" parses as a shellcheck directive,
# not prose — hence the wording above.)
#
# Usage:
#   scripts/lint.sh            # skip optional linters that aren't installed
#   STRICT=1 scripts/lint.sh   # a missing optional linter is an error (CI)
set -euo pipefail

STRICT="${STRICT:-0}"

# have <tool> — true if the tool should run. Absent tools are skipped, or fail
# the run under STRICT=1.
have() {
  local tool="$1"
  if command -v "$tool" >/dev/null 2>&1; then
    return 0
  fi
  if [ "$STRICT" = "1" ]; then
    echo "lint: $tool is not installed, and STRICT=1 requires it" >&2
    echo "lint: install it with scripts/setup-test-tools.sh" >&2
    exit 1
  fi
  echo "lint: $tool not installed (skipping)"
  return 1
}

go vet ./...

# gofmt recurses into any directory it is given, so handing it package *dirs*
# descends into whatever else lives under them. Once the module root is itself a
# package (a root-level .go file exists), that dir is `.`, and gofmt walks the
# sandbox's in-workspace .gopath/ GOPATH (see metafore/books/architecture/DEVELOPMENT.md), whose vendored
# third-party sources are not ours to format. So ask the toolchain for the exact
# .go files of the module's packages and check only those — no directory argument
# means no recursion can ever reach .gopath/.
gofiles=()
# The go list -f template below is Go text/template ($d, {{...}}) — deliberately
# single-quoted so the shell keeps it literal, not a shell expansion.
# shellcheck disable=SC2016
while IFS= read -r f; do
  gofiles+=("$f")
done < <(go list -f '{{$d := .Dir}}{{range .GoFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}{{range .TestGoFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}{{range .XTestGoFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}{{range .CgoFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}' ./...)

unformatted="$(gofmt -l "${gofiles[@]}")"
if [ -n "$unformatted" ]; then
  echo "gofmt -w needed for:" >&2
  echo "$unformatted" >&2
  exit 1
fi

if have shellcheck; then
  shellcheck install.sh install.test.sh scripts/release/*.sh testdata/install-legacy*.sh \
    scripts/*.sh \
    internal/assemble/hardening/image-files/usr/local/bin/*.sh \
    internal/assemble/hardening/image-files/usr/local/lib/jam/*.sh \
    internal/harnessinstall/payload/*/*.sh
fi

if have hadolint; then
  hadolint images/jam-studio-base/Dockerfile images/jam-studio/Dockerfile internal/assemble/hardening/Dockerfile images/jam/Dockerfile images/jam-hub/Dockerfile
fi
