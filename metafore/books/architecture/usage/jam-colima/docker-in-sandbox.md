---
summary: "The operator guide to docker-in-sandbox—turning on `docker: true`, the one-time Sysbox VM prerequisite, registry allow-list recipes, how nested-container egress behaves, and the feature's limitations."
read_when: You are enabling Docker inside studios (workloads that run `docker build` / `docker compose up` / testcontainers)—setting `colima.docker` on a Studio Manager, installing Sysbox in the colima VM (`jam-colima colima setup-docker`), allow-listing a registry, or debugging a nested container that can't reach the network.
owns: the docker-in-sandbox usage story—the Sysbox VM prerequisite (install hook + colima `docker:` runtime registration), registry allow-list recipes, nested-container egress behavior, and docker-in-sandbox limitations, and the `jam-colima colima setup-docker`/`check-docker` commands that automate it
prereqs: ../../OVERVIEW.md for the image + egress model; host.md#config for the manager's `colima.docker` setting
tier: leaf
updated: 2026-11-11
---

# Docker inside the sandbox

Set `colima.docker: true` in a Studio Manager's config and its studios get a _working Docker for testing
workloads_—`docker build`, `docker compose up`, and **testcontainers** all run
_inside_ the sandbox—with the egress lock and the rest of the hardening intact.
It runs on the **Sysbox** runtime, which requires a _one-time install in the
colima VM_ (below); the manager's preflight fails fast and points you here if missing.

For _why_ this design is safe (no `--privileged`, no host socket) and the full
threat model, see the [Sysbox docker-in-sandbox design](https://github.com/aethons-tools/cove/blob/main/docs/superpowers/specs/2026-08-08-sysbox-docker-in-sandbox-design.md).

## Enabling it

The switch is the `colima.docker` setting in the manager's config
([Config](host.md#config)):

```yaml
colima:
  docker: true
```

When set, every studio that manager raises runs so that:

* the **studio container itself** runs under `--runtime=sysbox-runc`, which lets a
  normal **rootful `dockerd`** run inside an _unprivileged_ container;
* the inner daemon is exposed on the default socket, so the `agent` user runs
  `docker …` with **no `DOCKER_HOST` to set** (it is in the `docker` group);
* a **bounded cache volume** (`<container>-docker`) is mounted at the inner
  `/var/lib/docker`, so pulled layers and build cache last the studio's life;
  teardown removes it ([](../jam/standing-state.md)).

A manager without the setting is **byte-for-byte unchanged**—no Sysbox runtime, no
cache volume, no systemd.

## Prerequisite: install Sysbox in the colima VM (one-time)

Sysbox is a **VM-level runtime**—Jam _detects_ it but never installs it. Two
things must hold, both surviving `colima stop/start`: Sysbox installed in the colima
VM, and Docker having the `sysbox-runc` runtime **registered**. Configure them
separately, because _colima owns `/etc/docker/daemon.json` and regenerates it on
every start_—a runtime entry written by the Sysbox `.deb` postinstall (or by
hand) is wiped on the next boot, so register it through colima's own config.

**The quick way—`jam-colima colima setup-docker`.** On the colima host (the [manager host](host.md)), run:

```console
$ jam-colima colima setup-docker --dry-run   # show the change as a diff, write nothing
$ jam-colima colima setup-docker             # write it (backs up colima.yaml.bak first)
$ colima restart                             # runs the hook — restarts every cove in the VM
$ jam-colima colima check-docker             # ok: sysbox-runc is registered
```

Both act on the manager's VM, its [`colima.profile`](host.md#config) (read from `--config <path>`, else the default config when it exists, else `default`; `--profile <name>` overrides), and first print which profile and why: they edit `<colima home>/<profile>/colima.yaml`, probe that profile's docker context, and hint `colima restart --profile <name>` for a non-default one.
The colima home is found as colima finds it: `$COLIMA_HOME`, else `~/.colima`, else
`$XDG_CONFIG_HOME/colima`. It writes exactly the two pieces below: one provision
hook it owns (marked `# managed by jam-colima colima setup-docker`; a hook under an older marker is still recognized by its Sysbox download and adopted; re-running replaces
it, your other hooks are kept, and a hand-written Sysbox hook from the manual steps
below, or one it wrote under an older marker, is replaced by it) and the `sysbox-runc` runtime entry. With nothing to
change the file is untouched. `--sysbox-version` (default and minimum
`0.7.1`) picks the release. A changing run keeps comments but normalizes
formatting, and edits a symlinked config's target. It never restarts colima.
`check-docker` runs the manager's preflight probe (non-zero if the runtime is missing).

To do it by hand instead (or to see what the command writes):

**1. Install Sysbox** with a colima **provision hook** (a system-mode script re-run on
every VM boot). Open the colima config and add a `provision:` entry:

```console
$ colima start --edit
```

```yaml
# in the colima config:
provision:
  - mode: system
    script: |
      #!/usr/bin/env bash
      set -euo pipefail
      command -v sysbox-runc >/dev/null 2>&1 && exit 0   # idempotent: already installed
      arch="$(dpkg --print-architecture)"                 # amd64 | arm64
      ver="0.7.1"   # minimum proven (older 0.6.x lacks time-namespace support — see below);
                    # check https://github.com/nestybox/sysbox/releases for newer
      apt-get update && apt-get install -y jq
      curl -fsSL -o /tmp/sysbox.deb \
        "https://github.com/nestybox/sysbox/releases/download/v${ver}/sysbox-ce_${ver}.linux_${arch}.deb"
      apt-get install -y /tmp/sysbox.deb                   # installs sysbox-runc; starts sysbox{,-mgr,-fs}
```

**2. Register the runtime** via colima's `docker:` config passthrough—colima merges
this into `daemon.json` on every start, which is the durable seam that survives the
preceding regeneration. Add a top-level `docker:` block to the same config:

```yaml
# in the colima config:
docker:
  runtimes:
    sysbox-runc:
      path: /usr/bin/sysbox-runc
```

Saving triggers the VM restart that runs the hook (kernel ≥6.3: idmapped mounts,
no shiftfs). Confirm the runtime is registered:

```console
$ colima ssh -- docker info -f '{{json .Runtimes}}' | jq 'has("sysbox-runc")'
true
```

If `docker: true` and the runtime is absent, a raise **fails the preflight**
(pointing back here) rather than silently falling back.

**Version floor.** Use Sysbox **≥ 0.7.1**; 0.6.x fails container create with
`OCI runtime create failed: namespace {"time" ""} does not exist`.

> The hook is idempotent on the binary, so it **won't upgrade** a VM that already
> has an older `sysbox-runc`—upgrade once by hand (`apt-get install` the newer
> `.deb`; `setup-docker` prints the command—stop running coves first, the install
> restarts docker in the VM). A one-off `colima ssh` install (no hook) is lost on
> the next `colima stop/start`.

## Allow-listing registries

Image pulls ride the sandbox's **squid proxy**, so each registry's domains must be
in the studio kit's `egress:` list ([kits](../jam/kits.md))—the same additive allow-list every other egress uses
([four additive allow-lists](../../OVERVIEW.md#egress-four-additive-allow-lists-and-a-ceiling)).
Both the daemon _and_ BuildKit route through squid, so this covers `docker build`
too, not just `docker run` pulls.

The registries need their **blob CDNs**, not just their API hosts—pulls fail
mid-layer otherwise:

```yaml
egress:
  # Docker Hub (docker.io)
  - registry-1.docker.io
  - auth.docker.io
  - index.docker.io
  - .cloudfront.docker.com    # the blob CDN (CloudFront) — required for layer downloads
  # GitHub Container Registry (ghcr.io)
  - ghcr.io
  - pkg-containers.githubusercontent.com
```

Add only the registries a kit's studios actually pull from. When a pull is blocked, the
denial surfaces as a squid `403` naming the host—add it here.

## Nested-container egress

A nested container's traffic is masqueraded and **forwarded** out the uplink, so it
would sidestep the agent's `output`-chain egress lock. An **always-on** `nftables`
`forward`-chain drop closes that gap (accepting only established/related), so:

* **Inter-container and localhost traffic just works**—same-network
  container-to-container is L2-bridged and never traverses the `forward` hook, and
  loopback is unaffected. Typical single-network `docker compose` / testcontainers
  setups need nothing extra.
* **The sandbox reaches its containers.** The `output` chain accepts traffic onto the
  sandbox's own docker bridges (`docker0`, `br-*`), so host-run code—a dev server,
  migrations, `psql`, testcontainers' published ports—connects to a nested container
  by published port (`127.0.0.1:5432`) or container IP. That traffic never leaves the
  sandbox; a container's own onward traffic is still forwarded and dropped.
* **A container that needs the _external_ network must go through the proxy.** Point
  standard proxy environment at the sandbox's squid, reachable on the Docker bridge gateway
  (`172.17.0.1` on the default bridge):

  ```console
  $ docker run --rm \
      -e HTTP_PROXY=http://172.17.0.1:3128 \
      -e HTTPS_PROXY=http://172.17.0.1:3128 \
      -e NO_PROXY=localhost,127.0.0.1 \
      curlimages/curl -fsS https://ghcr.io > /dev/null
  ```

  The host must still be in the kit's `egress:` list—the _same_ allow-list, no bypass.

The full egress model is in the
[design spec §E](https://github.com/aethons-tools/cove/blob/main/docs/superpowers/specs/2026-08-08-sysbox-docker-in-sandbox-design.md#e-egress).

## Limitations

* **No `--privileged` containers** inside the sandbox—Sysbox provides isolation
  host-side; nested workloads run unprivileged.
* **Cross-_network_ container routing is dropped.** The `forward` drop also blocks
  routing between two nested bridges (multi-network compose that routes between
  networks). Single-network setups are fine.
* **The cache is bounded, not durable storage.** The `/var/lib/docker` volume is
  BuildKit-GC-capped—treat it as a cache for build layers and base images, not an
  image archive.
* **Requires Sysbox in the colima VM** (see earlier); the preflight guides you if absent.

See the [design spec §J](https://github.com/aethons-tools/cove/blob/main/docs/superpowers/specs/2026-08-08-sysbox-docker-in-sandbox-design.md#j-limitations-document-up-front)
for the reasoning behind each.
