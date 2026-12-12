# Aethon's Tools — cove. Thin task runner over the scripts; run `just` to list.
# Build/lint logic lives in scripts/ so CI never needs `just` installed.

import? "dev/local/justfile.local"

set shell := ["bash", "-eu", "-o", "pipefail", "-c"]

# list available recipes
default:
    @just --list

# build for the current host into dist/<os>-<arch>/{jam,jam-colima} (host-sensitive)
build:
    ./scripts/build.sh

# cross-compile every supported target into dist/<os>-<arch>/{jam,jam-colima}
build-all:
    ./scripts/build.sh all

# Run the jam binary, forwarding ARGS (uses the last `just build` output —
# run `just build` first). e.g. `just jam destination list`  or  `just jam version`
jam *ARGS:
    "dist/$(go env GOOS)-$(go env GOARCH)/jam" {{ARGS}}

# run the last `just build`'s jam-colima (Studio Manager), forwarding ARGS
colima *ARGS:
    "dist/$(go env GOOS)-$(go env GOARCH)/jam-colima" {{ARGS}}

# install the host binaries (jam, jam-colima) onto your PATH.
# Default dir: $(go env GOBIN) or $(go env GOPATH)/bin (~/go/bin) — no sudo.
# Override with BINDIR, e.g. `BINDIR=/usr/local/bin just install` (may need sudo)
install: build
    #!/usr/bin/env bash
    set -euo pipefail
    bin="${BINDIR:-$(go env GOBIN)}"
    [ -n "$bin" ] || bin="$(go env GOPATH)/bin"
    plat="$(go env GOOS)-$(go env GOARCH)"
    mkdir -p "$bin"
    for b in jam jam-colima; do
      install -m 0755 "dist/$plat/$b" "$bin/$b"
      echo "installed dist/$plat/$b -> $bin/$b"
    done
    if command -v jam >/dev/null 2>&1; then
      echo "on PATH: $(command -v jam) ($(jam version))"
    else
      echo "warning: $bin is not on your PATH — add it or use BINDIR=/usr/local/bin"
    fi

# regenerate internal/basedigest/blessed/{generated.txt,layers.json} from the registry (COV-44 §4).
# no-op without GITHUB_TOKEN; needs a packages:read token to snapshot the base list.
gen-blessed:
    go run ./cmd/gen-blessed

# regenerate the Jam app's PNG icons from the J mark (internal/jam/uiassets/static/icons).
# Generated files ARE committed; a test fails when they drift from the SVG.
icons:
    go run ./cmd/gen-icons

# regenerate the jam Attach stream's gRPC code (internal/jam/attach/attachpb)
# from internal/jam/attach/proto/attach.proto. Installs protoc-gen-go,
# protoc-gen-go-grpc, and buf (pinned) into GOPATH/bin, then runs `buf generate`.
# Generated files ARE committed — CI never regenerates.
buf-gen:
    #!/usr/bin/env bash
    set -euo pipefail
    export GOPROXY=https://proxy.golang.org GOSUMDB=off GOTOOLCHAIN=local
    go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
    go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
    go install github.com/bufbuild/buf/cmd/buf@v1.45.0
    (cd internal/jam/attach && PATH="$PATH:$(go env GOPATH)/bin" buf generate)
    (cd internal/jam/managers && PATH="$PATH:$(go env GOPATH)/bin" buf generate)

# raise the blessed watermark to a published, breaking base image: resolve <tag>
# to its jam-studio-base @sha256 index digest and rewrite
# internal/basedigest/blessed/watermark.txt. Add --pr to branch+commit+open a PR.
# Needs GITHUB_TOKEN (read:packages). e.g. `just adopt-base 527-0808 --pr`
adopt-base *ARGS:
    go run ./cmd/adopt-base {{ARGS}}

# generate a self-signed dev broker cert for jam.local.aethons.tools into dev/tls/ (gitignored)
dev-cert:
    #!/usr/bin/env bash
    set -euo pipefail
    mkdir -p dev/tls
    openssl req -x509 -newkey rsa:2048 -nodes -days 365 \
      -subj "/CN=jam.local.aethons.tools" \
      -addext "subjectAltName=DNS:jam.local.aethons.tools" \
      -keyout dev/tls/key.pem -out dev/tls/cert.pem
    # openssl writes key.pem 0600; the Jam container runs as uid 10001 and, on
    # Colima mounts, cannot read a 0600 host file. Dev-only self-signed key.
    chmod 644 dev/tls/key.pem
    echo "wrote dev/tls/cert.pem, dev/tls/key.pem (CN=jam.local.aethons.tools)"

# raise the local dev Postgres (host port 15432) and Garage blob store (13900) for Jam; see dev/README.md
dev-up:
    docker compose -f dev/docker-compose.yml up -d

# stop the local dev Postgres and Garage. Pass ARGS=-v to also wipe their data volumes.
dev-down *ARGS:
    docker --context desktop-linux compose -f dev/docker-compose.yml --profile jam down {{ARGS}}

# start Jam in its container (profile "jam") beside Postgres and Garage; see dev/docker-compose.yml
dev-jam-up:
    #!/usr/bin/env bash
    set -euo pipefail
    secrets="${JAM_SECRETS_DIR:-dev/local/secrets}"
    # Docker would create a directory at a missing bind source, so check first.
    for f in dev/jam.container.yml; do
      [ -f "$f" ] || { echo "missing $f: see the setup in dev/docker-compose.yml (templates in dev/examples/)" >&2; exit 1; }
    done
    docker --context desktop-linux compose -f dev/docker-compose.yml --profile jam up -d

# follow the Jam container's logs
dev-jam-logs:
    docker --context desktop-linux compose -f dev/docker-compose.yml logs -f jam

# run a jam verb inside the Jam container (loopback-trusted admin), e.g. `just dev-jam destination list`
dev-jam *ARGS:
    docker --context desktop-linux compose -f dev/docker-compose.yml exec jam jam {{ARGS}}

# Run jam serve against the local dev config (uses the last `just build`
# output — run `just build` + `just dev-cert` + `just dev-up` first). macOS binds a
# wildcard :443 without root; on Linux, sudo the built binary directly for that.
dev-serve *ARGS:
    "dist/$(go env GOOS)-$(go env GOARCH)/jam" serve --config dev/jam.dev.yml {{ARGS}}

# hermetic unit tests (no docker/network/ssh)
test:
    go test ./...

# build the Jam app bundle jam embeds at /app/user/ (needs Node/npm; see
# scripts/app.sh and metafore/books/architecture/web-app.md). `just build` runs it when npm is available.
app:
    ./scripts/app.sh

# the Jam app's dev server (hot reload) proxying the API to a running
# `jam serve` (JAM_URL, default http://localhost:8081); open http://localhost:5173/app/user/
app-dev:
    cd web/app && ../../scripts/npm-ci.sh && npx vite

# build the Jam manual from your working tree into manual/build/site/: the Markdown
# books in metafore/books/ with the book build when the tree has them, else manual/
# (AsciiDoc + Antora) (needs Node/npm; see metafore/books/architecture/manual.md);
# `just manual --requests COV-1000` applies and marks those requests (ids, comma-separated, or all)
[positional-arguments]
manual *ARGS:
    if scripts/manual-books.sh has; then scripts/manual-books.sh local "$@"; \
    elif [ $# -gt 0 ]; then echo "just manual: $*: only the Markdown books (metafore/books/) take arguments" >&2; exit 2; else \
      scripts/manual-ui.sh && cd manual && ../scripts/npm-ci.sh && JAM_BROWSER="$(../scripts/manual-browser.sh || true)" npx antora antora-playbook.local.yml; fi

# build the team site (Released, Next and Goal manuals + architecture book) into manual/build/site/; local branches win;
# metafore/books/ with the book build when the tree has it (Goal is main with all its requests applied),
# else Antora (metafore/books/architecture/manual.md)
manual-site:
    if scripts/manual-books.sh has; then scripts/manual-books.sh site; else \
      scripts/manual-ui.sh && cd manual && ../scripts/npm-ci.sh && JAM_BROWSER="$(../scripts/manual-browser.sh || true)" npx antora antora-playbook.yml; fi

# the gate's check on goal: build the committed HEAD as Goal against its merge base with origin/main
# as Next; a difference with no change mark fails it (metafore/books/architecture/manual-books.md);
# with metafore/books/, the book build of the committed HEAD's books
manual-changes:
    ./scripts/manual-changes.sh

# `just request apply <id>`, `just request remove <id>`, `just request check [--json]` (an error fails it;
# the gate runs it), `just request overlay <page> (<id>... | --all)`: metafore's request commands (metafore-requests.md)
[positional-arguments]
request *ARGS:
    @cd manual && ../scripts/npm-ci.sh >&2
    @node manual/bookbuild/requests/cli.js "$@"

# screenshot a view of the Jam app on mock data into the manual, e.g.
# `just manual-shot admin/config/projects/acme --selector main --out metafore/books/help/projects/images/x.png`
# (web/app/src/shots/mocks.ts; flags and refreshing: metafore/books/architecture/manual.md)
[positional-arguments]
manual-shot *ARGS:
    ./scripts/manual-shot.sh "$@"

# lint the books' prose with Vale (.vale.ini: the Vale, Google and Jam styles), on
# every page under manual/ and docs/, or on the pages among PATHS; errors and warnings fail it
# (metafore/books/architecture/manual-vale.md). e.g. `just vale metafore/books/architecture/manual.md`
[positional-arguments]
vale *PATHS:
    ./scripts/vale.sh "$@"

# test the pages scripts/vale.sh picks and the alert levels that fail it
test-vale:
    bash scripts/vale.test.sh

# test the manual's Antora extension (books.js), the docs converter, the book build, and the
# customer fixture's leak tests on the shared standards/extensions/; with metafore/books/, then
# build its books (team and customer) from the working tree into manual/build/check/
manual-check:
    cd manual && ../scripts/npm-ci.sh && npm test
    if scripts/manual-books.sh has; then scripts/manual-books.sh check; fi

# test scripts/manual-books.sh: the recipes, scripts/manual.sh and the gate on a fixture metafore/books/
test-manual-books:
    bash scripts/manual-books.test.sh

# the spec whiteboard (manual/specboard/, metafore/books/architecture/manual-specboard.md):
# `just specboard --to <target> [--port 4410]` serves every open topic on loopback,
# `just specboard new <topic> --title <title> [--change <id>] [--to <target>]` opens a topic, and
# `just specboard pending` prints what waits for the session (exits 1 if nothing does, 2 on error), and
# `just specboard tidy <topic> [--done | --abort]` pauses a topic's checkpoints for the session to squash, and
# `just specboard build` runs the book build on the Markdown books (`--ref`, `--against`, `--book`, `--json`),
# `just specboard build <playbook> [<antora option>...]` an AsciiDoc book's build (Antora's generate) in manual/,
# as `just manual` does: `just specboard build antora-playbook.local.yml`, and
# `just specboard site [--customer] --out <dir>` writes the Markdown books' site from release, main and goal.
# Its preview uses the books' UI bundle, mmdc (manual/'s packages) and headless Chrome, as `just manual` does.
[positional-arguments]
specboard *ARGS:
    @cd manual/specboard && { ../../scripts/npm-ci.sh >&2 || exit 2; } \
      && { { ../../scripts/manual-ui.sh && (cd .. && ../scripts/npm-ci.sh); } >&2 || echo "specboard: no UI bundle or mmdc; the preview lacks the site's styles or diagrams" >&2; } \
      && cd .. && JAM_BROWSER="$(../scripts/manual-browser.sh 2>/dev/null || true)" NODE_USE_ENV_PROXY=1 exec node --use-system-ca --disable-warning=UNDICI-EHPA specboard/bin/specboard.js "$@"

# the spec whiteboard as one executable (metafore/books/architecture/specboard-skill.md): needs Node 22,
# and ends with `dist/bin/specboard --version`.
# build bin/specboard and the packages, the book build (manual/bookbuild/), standards/extensions/ and UI bundle it loads into manual/specboard/dist/ (/opt/spec-board/'s shape)
specboard-dist:
    scripts/manual-ui.sh && cd manual/specboard && ../../scripts/npm-ci.sh && node sea/build.js

# test the spec whiteboard (node --test), with manual/'s packages, which the book build it renders Markdown pages with uses;
# test/dist.test.js tests dist/ when `just specboard-dist` has built it
specboard-check:
    cd manual && ../scripts/npm-ci.sh && cd specboard && ../../scripts/npm-ci.sh && npm test

# check that standards/ is the exact copy from aethons-tools/jam-config its PIN records
standards-check:
    standards/scripts/check.sh

# build the Jam VS Code extension's .vsix into web/vscode/dist/jam.vsix (needs Node/npm)
vscode:
    ./scripts/vscode.sh

# the Jam VS Code extension's checks: typecheck, unit tests
vscode-check:
    cd web/vscode && ../../scripts/npm-ci.sh && npm run check

# Install the local VSIX to VSCodium
install-codium:
    codium --install-extension web/vscode/dist/jam.vsix --force

# the Jam app's checks: API types current, typecheck, lint, unit tests
app-check:
    ./scripts/app-types-check.sh
    cd web/app && ../../scripts/npm-ci.sh && npm run check

# headless-Chrome tests of the Jam app (both areas) and the service worker (needs chrome-headless-shell on PATH or
# JAM_BROWSER; each test skips without one)
test-browser:
    go test -tags browser ./internal/jam/userui/ ./internal/jam/adminui/ -run Browser -v

# hermetic test for the root install.sh installer (stubs gh/uname; no network)
test-install:
    bash install.test.sh

# hermetic test for scripts/release/pr-body.sh (the release PR description; temp git repo)
test-release-pr-body:
    bash scripts/release/pr-body.test.sh

# hermetic test for scripts/release/legs.sh (the legs fan-out release.yml and release-pr.yml share)
test-release-legs:
    bash scripts/release/legs.test.sh

# hermetic test for the docs-audit skill's checker (studio-image payload; temp docs trees)
test-docs-audit:
    python3 images/jam-studio-base/docs_audit_test.py

# convert Markdown docs to AsciiDoc for the architecture book, forwarding ARGS
# (metafore/books/architecture/docs-asciidoc.md). e.g. `just docs-to-adoc --keep-md 'superpowers/**' --out-dir docs docs/usage/jam/serve.md`
docs-to-adoc *ARGS:
    node manual/tools/docs-to-adoc.js {{ARGS}}

# hermetic test for scripts/local.sh (`just local`; fake docker, stub build scripts)
test-local:
    bash scripts/local.test.sh

# hermetic test for scripts/jam-image.sh, images/jam/Dockerfile and the release.yml wiring (fake docker; no daemon)
test-jam-image:
    bash scripts/jam-image.test.sh

# jam-studio-base and jam-studio images, then jam/jam-colima (dist/)
# embedding that base as their default, trusted studio base, then jam:dev from
# them, all in one Docker (DOCKER_CONTEXT, default colima; scripts/local.sh).
# build images, dist and jam:dev, all pointing at each other (local studio base)
local:
    ./scripts/local.sh

# drop the local studio base `just local` embedded, so the next build is a normal one
local-clean:
    rm -f internal/basedigest/blessed/local.txt
    @echo "local: removed the local studio base; run just build (or just local) to rebuild"

# build the Jam container image (jam:dev) from freshly built linux binaries
jam-image *ARGS:
    scripts/build.sh linux/$(go env GOARCH)
    scripts/jam-image.sh {{ARGS}}

# real-ssh integration tests of the ssh argv builders (needs ssh/sshd/ssh-keygen)
integration:
    go test -tags integration ./internal/sshargs/ -v

# jam integration: real-TLS broker round-trip, real-sshd studio SSH end to end
# (skips without sshd), kit git sources end to end (skips without git), + the
# jam packages' tagged tests
integration-jam:
    go test -tags integration ./cmd/jam/... ./internal/jam/... ./internal/allocator/...

# Discord live check: a real Discord REST round-trip through internal/discord
# (DISCORD_IT_TOKEN + DISCORD_IT_CHANNEL); skips if they are unset.
integration-discord:
    go test -tags integration ./internal/discord/ -run TestDiscordRoundTripLive -v -timeout 5m

# go vet + gofmt check + shell/Dockerfile lint (linters skipped if absent; STRICT=1 to require them)
lint:
    ./scripts/lint.sh

# install dev/test tooling (podman, shellcheck, hadolint, jq, just)
setup:
    ./scripts/setup-test-tools.sh

# operator-attention monitoring: local Prometheus + Alertmanager scraping <jam-host>
# (put scrape-token, jam-ca.pem and discord-webhook in deploy/monitoring/.local/ first)
monitoring-up jam_host:
    mkdir -p deploy/monitoring/.local
    for f in scrape-token jam-ca.pem discord-webhook; do test -s deploy/monitoring/.local/$f || { echo "missing deploy/monitoring/.local/$f (see metafore/books/architecture/usage/jam/monitoring.md)"; exit 1; }; done
    chmod 644 deploy/monitoring/.local/scrape-token deploy/monitoring/.local/jam-ca.pem deploy/monitoring/.local/discord-webhook
    sed 's/@JAM_HOST@/{{jam_host}}/g' deploy/monitoring/prometheus.yml > deploy/monitoring/.local/prometheus.yml
    JAM_HOST={{jam_host}} docker compose -f deploy/monitoring/compose.yml up -d

monitoring-down:
    JAM_HOST=unused docker compose -f deploy/monitoring/compose.yml down

pull-and-run:
    git pull
    just build
    just vscode
    just jam-image
    just dev-down
    just dev-jam-up
    just install-codium
    echo "Don't forget to reload Codium and restart the manager"