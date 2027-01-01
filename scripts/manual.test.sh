#!/usr/bin/env bash
# manual.test.sh — hermetic tests for scripts/manual.sh, which embeds the help
# export Jam publishes (help.json on the books-export branch), with a fake gh.
# Run: bash scripts/manual.test.sh
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SCRIPT="$root/scripts/manual.sh"

pass=0
fail=0
ok() { pass=$((pass + 1)); printf 'ok   - %s\n' "$1"; }
bad() {
  fail=$((fail + 1))
  printf 'FAIL - %s\n' "$1"
  shift || true
  for line in "$@"; do printf '  %s\n' "$line"; done
}
assert_eq() { # name expected actual
  if [ "$2" = "$3" ]; then ok "$1"; else bad "$1" "expected: $2" "actual:   $3"; fi
}
assert_contains() { # name haystack needle
  case "$2" in *"$3"*) ok "$1" ;; *) bad "$1" "missing: $3" "in: $2" ;; esac
}

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$WORK/bin"

# A fake gh: records its arguments, prints $FAKE_GH_ASSET, or fails when unset.
cat >"$WORK/bin/gh" <<'GH'
#!/usr/bin/env bash
echo "$*" >>"$FAKE_GH_LOG"
[ -n "${FAKE_GH_ASSET:-}" ] || exit 1
cat "$FAKE_GH_ASSET"
GH
chmod +x "$WORK/bin/gh"

cat >"$WORK/good.json" <<'JSON'
{"book":{"folder":"help","name":"help","title":"Help","nav":[{"page":"p1"},{"page":"p2"}],"public":true},"pages":[
 {"id":"p1","title":"Home","front":[{"key":"title","value":"Home"}],
  "doc":{"type":"doc","content":[{"type":"paragraph","attrs":{"id":"n1"},"content":[{"type":"text","text":"Hello"}]}]}},
 {"id":"p2","title":"Guide",
  "doc":{"type":"doc","content":[{"type":"image","attrs":{"id":"n2","src":"img/a.png"}}]}}
],"files":{"img/a.png":"aGk="}}
JSON
cat >"$WORK/leak-block.json" <<'JSON'
{"pages":[{"id":"p1","title":"A","doc":{"type":"doc","content":[{"type":"internal","attrs":{"id":"n1"},"content":[]}]}}]}
JSON
cat >"$WORK/leak-phrase.json" <<'JSON'
{"pages":[{"id":"p1","title":"A","doc":{"type":"doc","content":[{"type":"paragraph","attrs":{"id":"n1"},"content":[{"type":"text","text":"x","marks":[{"type":"internal_phrase"}]}]}]}}]}
JSON
cat >"$WORK/leak-page.json" <<'JSON'
{"pages":[{"id":"p1","title":"A","front":[{"key":"internal","value":"true"}],"doc":{"type":"doc","content":[]}}]}
JSON
cat >"$WORK/leak-page-True.json" <<'JSON'
{"pages":[{"id":"p1","title":"A","front":[{"key":"internal","value":"True"}],"doc":{"type":"doc","content":[]}}]}
JSON
cat >"$WORK/leak-page-yes.json" <<'JSON'
{"pages":[{"id":"p1","title":"A","front":[{"key":"internal","value":"yes"}],"doc":{"type":"doc","content":[]}}]}
JSON
cat >"$WORK/leak-page-on.json" <<'JSON'
{"pages":[{"id":"p1","title":"A","front":[{"key":"internal","value":"on"}],"doc":{"type":"doc","content":[]}}]}
JSON
cat >"$WORK/leak-page-y.json" <<'JSON'
{"pages":[{"id":"p1","title":"A","front":[{"key":"internal","value":"y"}],"doc":{"type":"doc","content":[]}}]}
JSON
cat >"$WORK/leak-page-ON-spaced.json" <<'JSON'
{"pages":[{"id":"p1","title":"A","front":[{"key":"internal","value":" ON "}],"doc":{"type":"doc","content":[]}}]}
JSON
# Quoted, commented and tagged values YAML reads as true.
cat >"$WORK/leak-page-squoted.json" <<'JSON'
{"pages":[{"id":"p1","title":"A","front":[{"key":"internal","value":"'yes'"}],"doc":{"type":"doc","content":[]}}]}
JSON
cat >"$WORK/leak-page-dquoted.json" <<'JSON'
{"pages":[{"id":"p1","title":"A","front":[{"key":"internal","value":"\"true\""}],"doc":{"type":"doc","content":[]}}]}
JSON
cat >"$WORK/leak-page-comment.json" <<'JSON'
{"pages":[{"id":"p1","title":"A","front":[{"key":"internal","value":"true # team"}],"doc":{"type":"doc","content":[]}}]}
JSON
cat >"$WORK/leak-page-tagged.json" <<'JSON'
{"pages":[{"id":"p1","title":"A","front":[{"key":"internal","value":"!!bool true"}],"doc":{"type":"doc","content":[]}}]}
JSON
# internal: false is not team-only, embeds.
cat >"$WORK/page-internal-false.json" <<'JSON'
{"pages":[{"id":"p1","title":"A","front":[{"key":"internal","value":"false"}],"doc":{"type":"doc","content":[]}}]}
JSON
# internal: no is YAML false: not team-only, embeds.
cat >"$WORK/page-internal-no.json" <<'JSON'
{"pages":[{"id":"p1","title":"A","front":[{"key":"internal","value":"no"}],"doc":{"type":"doc","content":[]}}]}
JSON
echo '{"pages":[]}' >"$WORK/empty.json"
echo 'not json' >"$WORK/bad.json"
# A file jam can't decode: jam would serve no manual.
echo '{"pages":[{"id":"p1","title":"A","doc":{"type":"doc","content":[]}}],"files":{"img/a.png":"not base64!"}}' >"$WORK/badfile.json"
# Base64 with a trailing line break: four characters, but jam can't decode it.
cat >"$WORK/badfile-newline.json" <<'JSON'
{"pages":[{"id":"p1","title":"A","doc":{"type":"doc","content":[]}}],"files":{"img/a.png":"AAA\n"}}
JSON

# A page the manual can't open by id, or can't show.
echo '{"pages":[{"title":"A","doc":{"type":"doc","content":[]}}]}' >"$WORK/noid.json"
echo '{"pages":[{"id":"p1","title":"A"}]}' >"$WORK/nodoc.json"

out="$WORK/out"
# fresh: an out dir with .keep and a book.json from an earlier run.
fresh() {
  rm -rf "$out" "$out.tmp" "$out.old" "$WORK/gh.args"
  mkdir -p "$out"
  : >"$out/.keep"
  echo earlier >"$out/book.json"
  : >"$WORK/gh.args"
}
snap() { (cd "$out" && find . -type f | sort | xargs sha256sum); }
# run <env assignments...>: runs manual.sh, sets rc and err.
run() {
  rc=0
  err="$(env PATH="$WORK/bin:$PATH" FAKE_GH_LOG="$WORK/gh.args" MANUAL_OUT="$out" "$@" bash "$SCRIPT" 2>&1 >/dev/null)" || rc=$?
}
only_keep() { assert_eq "$1" ".keep" "$(cd "$out" && find . -type f | sed 's|^\./||' | sort | tr '\n' ' ' | sed 's/ $//')"; }

# --- downloads the export ---
fresh
run MANUAL_REPO=aethons-tools/cove FAKE_GH_ASSET="$WORK/good.json"
assert_eq "downloads: exit" 0 "$rc"
if cmp -s "$out/book.json" "$WORK/good.json"; then
  ok "downloads: book.json is the export"
else
  bad "downloads: book.json differs"
fi
if [ -e "$out/.keep" ]; then
  ok "downloads: .keep kept"
else
  bad "downloads: .keep missing"
fi
assert_eq "downloads: gh arguments" \
  "api -H Accept: application/vnd.github.raw repos/aethons-tools/cove/contents/help.json?ref=books-export" \
  "$(cat "$WORK/gh.args")"
if [ ! -e "$out.tmp" ] && [ ! -e "$out.old" ]; then
  ok "downloads: no scratch dirs left"
else
  bad "downloads: scratch dirs left"
fi

# --- a local file ---
fresh
run MANUAL_FILE="$WORK/good.json"
assert_eq "local file: exit" 0 "$rc"
if cmp -s "$out/book.json" "$WORK/good.json"; then
  ok "local file: book.json equals it"
else
  bad "local file: book.json differs"
fi
assert_eq "local file: gh not run" "" "$(cat "$WORK/gh.args")"

# --- internal: no or false is not team-only ---
for v in no false; do
  fresh
  run MANUAL_FILE="$WORK/page-internal-$v.json" MANUAL_REQUIRED=1
  assert_eq "internal: $v: exit" 0 "$rc"
  if cmp -s "$out/book.json" "$WORK/page-internal-$v.json"; then
    ok "internal: $v: embedded"
  else
    bad "internal: $v: not embedded"
  fi
done

# --- no source ---
fresh
run
assert_eq "no source, snapshot: exit" 0 "$rc"
assert_contains "no source, snapshot: warns" "$err" "manual: no MANUAL_REPO or MANUAL_FILE; embedding no manual"
only_keep "no source, snapshot: only .keep"
fresh
before="$(snap)"
run MANUAL_REQUIRED=1
assert_eq "no source, release: exit" 1 "$rc"
assert_contains "no source, release: says what to set" "$err" "MANUAL_REPO"
assert_eq "no source, release: out unchanged" "$before" "$(snap)"

# --- download fails ---
fresh
run MANUAL_REPO=aethons-tools/cove
assert_eq "download fails: exit" 0 "$rc"
assert_contains "download fails: warns" "$err" "manual:"
only_keep "download fails: only .keep"
fresh
before="$(snap)"
run MANUAL_REPO=aethons-tools/cove MANUAL_REQUIRED=1
assert_eq "download fails, required: exit" 1 "$rc"
assert_eq "download fails, required: out unchanged" "$before" "$(snap)"

# --- bad export ---
for f in bad empty badfile badfile-newline noid nodoc; do
  fresh
  before="$(snap)"
  run MANUAL_FILE="$WORK/$f.json" MANUAL_REQUIRED=1
  assert_eq "$f, required: exit" 1 "$rc"
  assert_eq "$f, required: out unchanged" "$before" "$(snap)"
  fresh
  run MANUAL_FILE="$WORK/$f.json"
  assert_eq "$f: exit" 0 "$rc"
  assert_contains "$f: warns with the reason" "$err" "not a valid export"
  only_keep "$f: only .keep"
done

# --- leaks refuse, required or not ---
for f in leak-block leak-phrase leak-page leak-page-True leak-page-yes leak-page-on leak-page-y leak-page-ON-spaced leak-page-squoted leak-page-dquoted leak-page-comment leak-page-tagged; do
  for req in "" 1; do
    fresh
    before="$(snap)"
    run MANUAL_FILE="$WORK/$f.json" MANUAL_REQUIRED="$req"
    assert_eq "$f (required='$req'): exit" 1 "$rc"
    assert_contains "$f (required='$req'): says why" "$err" "team-only content"
    assert_eq "$f (required='$req'): out unchanged" "$before" "$(snap)"
  done
done

# --- wiring ---
if grep -Fq 'bash scripts/manual.sh' "$root/.goreleaser.yaml"; then
  ok "goreleaser runs manual.sh"
else
  bad "goreleaser doesn't run manual.sh"
fi
if grep -Eq 'npm|curl|JAM_URL' "$SCRIPT"; then bad "manual.sh mentions npm, curl or JAM_URL"; else ok "manual.sh needs no npm, curl or Jam"; fi
if grep -Fq 'contents/help.json?ref=books-export' "$SCRIPT"; then
  ok "manual.sh reads the books-export branch"
else
  bad "manual.sh doesn't read contents/help.json?ref=books-export"
fi

# --- the name the server reads ---
if grep -Fq '"book.json"' "$root/internal/jam/uiassets/uiassets.go"; then
  ok "uiassets reads book.json"
else
  bad "uiassets doesn't name book.json"
fi
if grep -Fq 'internal/jam/uiassets/manual' "$SCRIPT" && grep -Fq 'book.json' "$SCRIPT"; then
  ok "manual.sh's default target is uiassets/manual/book.json"
else
  bad "manual.sh's default target differs"
fi

# --- release wiring ---
rel="$root/.github/workflows/release.yml"
snapstep="$(sed -n '/Build binaries (PR/,/^      - /p' "$rel")"
relstep="$(sed -n '/Build binaries (release)/,/^      - /p' "$rel")"
pubstep="$(sed -n '/Publish release/,$p' "$rel")"
if printf '%s\n' "$relstep" | grep -Fq 'MANUAL_REQUIRED: "1"'; then ok "release step requires the manual"; else bad "release step lacks MANUAL_REQUIRED"; fi
if printf '%s\n' "$snapstep" | grep -Fq 'MANUAL_REQUIRED'; then bad "PR step requires the manual"; else ok "PR step doesn't require the manual"; fi
for step in snapstep relstep; do
  # shellcheck disable=SC2016 # literal workflow expressions
  for want in 'MANUAL_REPO: ${{ github.repository }}' 'GH_TOKEN: ${{ secrets.GITHUB_TOKEN }}'; do
    if printf '%s\n' "${!step}" | grep -Fq "$want"; then ok "$step sets $want"; else bad "$step lacks $want"; fi
  done
done
if printf '%s\n' "$pubstep" | grep -Fq 'cp internal/jam/uiassets/manual/book.json dist/help.json'; then ok "publish copies book.json to help.json"; else bad "publish doesn't copy book.json to dist/help.json"; fi
if printf '%s\n' "$pubstep" | grep -Fq 'dist/help.json' && printf '%s\n' "$pubstep" | sed -n '/gh release create/,$p' | grep -Fq 'dist/help.json'; then ok "gh release create lists dist/help.json"; else bad "gh release create doesn't list dist/help.json"; fi
if grep -Fq '/jam/released/' "$rel"; then bad "release.yml still seds /jam/released/"; else ok "release.yml has no /jam/released/ sed"; fi
if printf '%s\n%s\n%s\n' "$snapstep" "$relstep" "$pubstep" | grep -Eq 'curl|JAM_URL'; then bad "build or publish steps reach Jam (curl or JAM_URL)"; else ok "build and publish steps don't reach Jam"; fi
if grep -Fq protophor "$root/.github/release-filters.yml"; then bad "release-filters.yml mentions protophor"; else ok "release-filters.yml has no protophor"; fi

printf '%d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
