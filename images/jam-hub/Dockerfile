# The jam-hub receiver's image (usage/jam-hub/receiver.adoc): built FROM the
# already-built release binary (scripts/jam-image.sh --image jam-hub stages it
# into bin/linux-<arch>/), not compiled here. Runs on Cloud Run, which sets
# PORT; never runs as root; holds no state.
FROM alpine:3.24

LABEL org.opencontainers.image.source="https://github.com/aethons-tools/cove"

ARG TARGETARCH

# Alpine package versions are not pinnable across the rolling index; the base tag is pinned.
# hadolint ignore=DL3018
RUN apk add --no-cache ca-certificates
RUN addgroup -g 10001 jam && adduser -D -u 10001 -G jam -H jam
RUN test "$(id -u jam):$(id -g jam)" = 10001:10001

COPY bin/linux-${TARGETARCH}/jam-hub /usr/local/bin/jam-hub

# The user is created with a fixed uid/gid 10001 above and asserted by the RUN test.
# hadolint ignore=DL3066
USER jam
ENV PORT=8080
EXPOSE 8080

ENTRYPOINT ["jam-hub"]
