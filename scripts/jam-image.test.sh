#!/usr/bin/env bash
# jam-image.test.sh — hermetic tests for scripts/jam-image.sh (the jam and
# jam-hub images).
# A fake `docker` on PATH records its argv and the build context's file list.
# Run: bash scripts/jam-image.test.sh
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$HERE/.." && pwd)"
SCRIPT="$HERE/jam-image.sh"
DOCKERFILE="$REPO/images/jam/Dockerfile"

pass=0
fail=0
ok() { pass=$((pass + 1)); printf 'ok   - %s\n' "$1"; }
bad() {
  fail=$((fail + 1))
  printf 'FAIL - %s\n' "$1"
  shift || true
  for line in "$@"; do printf '  %s\n' "$line"; done
}
assert_eq() {
  if [ "$2" = "$3" ]; then ok "$1"; else bad "$1" "expected: $2" "actual:   $3"; fi
}
assert_contains() { # name haystack needle
  case "$2" in *"$3"*) ok "$1" ;; *) bad "$1" "missing: $3" "in: $2" ;; esac
}

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
STUB="$WORK/stubbin"
mkdir -p "$STUB"
export DOCKER_LOG="$WORK/docker.log"
export CTX_LOG="$WORK/ctx.log"

# Fake docker: log argv on one line, list the context dir (last arg).
cat >"$STUB/docker" <<'EOS'
#!/bin/sh
echo "$*" >>"$DOCKER_LOG"
for a; do ctx="$a"; done
(cd "$ctx" && find . -type f | sed 's|^\./||' | sort) >"$CTX_LOG"
EOS
chmod +x "$STUB/docker"
export PATH="$STUB:$PATH"

mkbin() { mkdir -p "$(dirname "$1")"; printf '#!/bin/sh\n' >"$1"; chmod +x "$1"; }
reset() { rm -rf "$WORK/dist" "$DOCKER_LOG" "$CTX_LOG"; mkdir -p "$WORK/dist"; }

# run <args...>: sets RC, ERR
run() {
  set +e
  ERR="$(cd "$REPO" && bash "$SCRIPT" "$@" 2>&1 >/dev/null)"
  RC=$?
  set -e
}

# 1. build.sh layout, single platform
reset
mkbin "$WORK/dist/linux-amd64/jam"
run --dist "$WORK/dist" --platforms linux/amd64
assert_eq "build layout: exit 0" 0 "$RC"
case "$(cat "$DOCKER_LOG")" in
  "buildx build --platform linux/amd64 -t jam:dev --load "*) ok "build layout: argv" ;;
  *) bad "build layout: argv" "actual: $(cat "$DOCKER_LOG")" ;;
esac
ctx="$(cat "$CTX_LOG")"
assert_contains "build layout: jam" "$ctx" "bin/linux-amd64/jam"
assert_contains "build layout: Dockerfile" "$ctx" "Dockerfile"

# 2. goreleaser layout, two platforms, push
reset
mkbin "$WORK/dist/jam_linux_amd64_v1/jam"
mkbin "$WORK/dist/jam_linux_arm64_v8.0/jam"
run --dist "$WORK/dist" --platforms linux/amd64,linux/arm64 \
  --tag ghcr.io/aethons-tools/jam:1-0101 --tag ghcr.io/aethons-tools/jam:latest --push
assert_eq "goreleaser: exit 0" 0 "$RC"
argv="$(cat "$DOCKER_LOG")"
assert_contains "goreleaser: platforms" "$argv" "--platform linux/amd64,linux/arm64"
assert_contains "goreleaser: tag 1" "$argv" "-t ghcr.io/aethons-tools/jam:1-0101"
assert_contains "goreleaser: tag 2" "$argv" "-t ghcr.io/aethons-tools/jam:latest"
assert_contains "goreleaser: push" "$argv" "--push"
ctx="$(cat "$CTX_LOG")"
for f in bin/linux-amd64/jam bin/linux-arm64/jam; do
  assert_contains "goreleaser: ctx $f" "$ctx" "$f"
done

# 3. missing arm64 binary
reset
mkbin "$WORK/dist/linux-amd64/jam"
run --dist "$WORK/dist" --platforms linux/amd64,linux/arm64 --push
assert_eq "missing: exit 1" 1 "$RC"
assert_contains "missing: names platform" "$ERR" "no jam for linux/arm64 (looked in"
assert_contains "missing: names paths" "$ERR" "$WORK/dist/linux-arm64/jam"
if [ ! -e "$DOCKER_LOG" ]; then ok "missing: docker not called"; else bad "missing: docker not called"; fi

# 4. --load with two platforms
reset
run --dist "$WORK/dist" --platforms linux/amd64,linux/arm64
assert_eq "load multi: exit 1" 1 "$RC"
assert_contains "load multi: message" "$ERR" "--load supports one platform; use --push"
if [ ! -e "$DOCKER_LOG" ]; then ok "load multi: docker not called"; else bad "load multi: docker not called"; fi

# 4b. unsupported platform, unknown flag
reset
run --dist "$WORK/dist" --platforms linux/s390x
assert_eq "bad platform: exit 1" 1 "$RC"
assert_contains "bad platform: message" "$ERR" "unsupported platform linux/s390x"
if [ ! -e "$DOCKER_LOG" ]; then ok "bad platform: docker not called"; else bad "bad platform: docker not called"; fi
run --bogus
assert_eq "unknown flag: exit 2" 2 "$RC"
if [ ! -e "$DOCKER_LOG" ]; then ok "unknown flag: docker not called"; else bad "unknown flag: docker not called"; fi

# 5. Dockerfile contract
df="$(cat "$DOCKERFILE")"
# shellcheck disable=SC2016 # literal ${...} patterns are grep targets, not expansions
for pat in 'FROM alpine:3.24' 'ca-certificates' 'USER jam' 'ENTRYPOINT ["jam"]' \
  'CMD ["serve","--config","/etc/jam/jam.yml"]' 'ARG TARGETARCH' \
  'COPY bin/linux-${TARGETARCH}/ /usr/local/bin/' 'ENV HOME=/var/lib/jam' \
  'VOLUME /var/lib/jam' 'EXPOSE 8443 8081' 'addgroup -g 10001' '-u 10001' 'chown 10001:10001 /var/lib/jam' '= 10001:10001' \
  'LABEL org.opencontainers.image.source="https://github.com/aethons-tools/cove"'; do
  assert_contains "Dockerfile: $pat" "$df" "$pat"
done
if grep -E '^[[:space:]]*(RUN )?.*apk add' "$DOCKERFILE" | grep -Eiq 'docker|openssh|git'; then
  bad "Dockerfile: no docker/openssh/git in apk add"
else
  ok "Dockerfile: no docker/openssh/git in apk add"
fi

# 6. release.yml wiring: the binaries job builds (PR) / publishes (release) the image.
rel="$REPO/.github/workflows/release.yml"
step_block() { # name-prefix: the step's lines, up to the next step
  awk -v p="$1" 'index($0, "- name: " p) {on=1; print; next} on && /^      - / {exit} on {print}' "$rel"
}
pr_step="$(step_block 'Build Jam image (PR')"
release_step="$(step_block 'Publish Jam image (release')"
smoke_step="$(step_block 'Smoke-test Jam image')"
assert_contains "release.yml: PR step guarded" "$pr_step" "github.ref != 'refs/heads/release'"
assert_contains "release.yml: PR step builds amd64 only" "$pr_step" "scripts/jam-image.sh --platforms linux/amd64 --tag jam:ci"
case "$pr_step" in *--push*) bad "release.yml: PR step has no --push" ;; *) ok "release.yml: PR step has no --push" ;; esac
assert_contains "release.yml: smoke guarded" "$smoke_step" "github.ref != 'refs/heads/release'"
assert_contains "release.yml: smoke run" "$smoke_step" "docker run --rm jam:ci version"
assert_contains "release.yml: release step guarded" "$release_step" "github.ref == 'refs/heads/release'"
assert_contains "release.yml: release step pushes" "$release_step" "scripts/jam-image.sh --platforms linux/amd64,linux/arm64"
assert_contains "release.yml: release step --push" "$release_step" "--push"
arm_step="$(step_block 'Smoke-test Jam image (arm64')"
assert_contains "release.yml: arm64 smoke guarded" "$arm_step" "github.ref == 'refs/heads/release'"
# shellcheck disable=SC2016 # literal ${...} is the expected workflow text
assert_contains "release.yml: arm64 smoke run" "$arm_step" 'docker run --rm --platform linux/arm64 "${JAM_IMAGE}:${VERSION}" version'
# shellcheck disable=SC2016 # literal ${...} is the expected workflow text
assert_contains "release.yml: arm64 smoke checks version" "$arm_step" 'test "$out" = "$VERSION"'
filter_block="$(awk '/^go:/ {on=1; next} on {print}' "$REPO/.github/release-filters.yml")"
assert_contains "release.yml: go filter has images/jam/**" "$filter_block" "- 'images/jam/**'"
assert_contains "release.yml: go filter has jam-image.sh" "$filter_block" "- 'scripts/jam-image.sh'"
assert_contains "release.yml: go filter is the binaries input" "$filter_block" "- 'cmd/**'"
assert_contains "release.yml: JAM_IMAGE env" "$(cat "$rel")" "JAM_IMAGE: ghcr.io/aethons-tools/jam"

# 7. --image jam-hub: its own Dockerfile and binary, amd64 from goreleaser's layout.
reset
mkbin "$WORK/dist/jam-hub_linux_amd64_v1/jam-hub"
run --image jam-hub --dist "$WORK/dist" --platforms linux/amd64 --tag jam-hub:ci
assert_eq "jam-hub: exit 0" 0 "$RC"
case "$(cat "$DOCKER_LOG")" in
  "buildx build --platform linux/amd64 -t jam-hub:ci --load "*) ok "jam-hub: argv" ;;
  *) bad "jam-hub: argv" "actual: $(cat "$DOCKER_LOG")" ;;
esac
ctx="$(cat "$CTX_LOG")"
assert_contains "jam-hub: ctx binary" "$ctx" "bin/linux-amd64/jam-hub"
case "$ctx" in *bin/linux-amd64/jam$'\n'*|*bin/linux-amd64/jam) bad "jam-hub: no jam in ctx" ;; *) ok "jam-hub: no jam in ctx" ;; esac
reset
mkbin "$WORK/dist/linux-amd64/jam"
run --image jam-hub --dist "$WORK/dist" --platforms linux/amd64
assert_eq "jam-hub missing: exit 1" 1 "$RC"
assert_contains "jam-hub missing: names binary" "$ERR" "no jam-hub for linux/amd64"
reset
run --image jam-colima --dist "$WORK/dist" --platforms linux/amd64
assert_eq "unknown image: exit 2" 2 "$RC"
assert_contains "unknown image: message" "$ERR" "unknown image jam-colima"
if [ ! -e "$DOCKER_LOG" ]; then ok "unknown image: docker not called"; else bad "unknown image: docker not called"; fi

hub_df="$(cat "$REPO/images/jam-hub/Dockerfile")"
# shellcheck disable=SC2016 # literal ${...} patterns are grep targets, not expansions
for pat in 'FROM alpine:3.24' 'ca-certificates' 'USER jam' 'ENTRYPOINT ["jam-hub"]' 'ARG TARGETARCH' \
  'COPY bin/linux-${TARGETARCH}/jam-hub /usr/local/bin/jam-hub' 'ENV PORT=8080' '= 10001:10001' \
  'LABEL org.opencontainers.image.source="https://github.com/aethons-tools/cove"'; do
  assert_contains "jam-hub Dockerfile: $pat" "$hub_df" "$pat"
done

hub_pr="$(step_block 'Build jam-hub image (PR')"
hub_smoke="$(step_block 'Smoke-test jam-hub image')"
hub_rel="$(step_block 'Publish jam-hub image (release')"
assert_contains "release.yml: jam-hub PR step guarded" "$hub_pr" "github.ref != 'refs/heads/release'"
assert_contains "release.yml: jam-hub PR step builds" "$hub_pr" "scripts/jam-image.sh --image jam-hub --platforms linux/amd64 --tag jam-hub:ci"
case "$hub_pr" in *--push*) bad "release.yml: jam-hub PR step has no --push" ;; *) ok "release.yml: jam-hub PR step has no --push" ;; esac
assert_contains "release.yml: jam-hub smoke guarded" "$hub_smoke" "github.ref != 'refs/heads/release'"
assert_contains "release.yml: jam-hub smoke version" "$hub_smoke" "docker run --rm jam-hub:ci version"
assert_contains "release.yml: jam-hub smoke healthz" "$hub_smoke" "/healthz"
assert_contains "release.yml: jam-hub release guarded" "$hub_rel" "github.ref == 'refs/heads/release'"
assert_contains "release.yml: jam-hub release amd64" "$hub_rel" "scripts/jam-image.sh --image jam-hub --platforms linux/amd64"
assert_contains "release.yml: jam-hub release --push" "$hub_rel" "--push"
assert_contains "release.yml: JAM_HUB_IMAGE env" "$(cat "$rel")" "JAM_HUB_IMAGE: ghcr.io/aethons-tools/jam-hub"
assert_contains "release.yml: go filter has images/jam-hub/**" "$filter_block" "- 'images/jam-hub/**'"

printf '\n%d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
