---
summary: Running the Jam service — `jam serve`, the serve-config YAML and its key table (listen, admin-listen, tls/admin-tls, store-postgres, state-dir, credentials, the subscription account pool), the credential-broker model, and the off-loopback fail-closed rule; the store, upgrades, layering and destinations have their own pages.
read_when: You are standing up or configuring a Jam service — writing its serve config, wiring the real credentials it brokers, enabling the subscription-OAuth account pool, or exposing the admin API beyond loopback.
owns: the `jam serve` command + serve-config key table (listen/admin-listen/tls/admin-tls/store-postgres/state-dir/credentials/pool/ssh/config/kits/blobs/previews/destinations), the broker model, and the off-loopback exposure guard (the store and ledger are serve-store.md's, upgrade notes serve-upgrades.md's, the `--config` overlay serve-layering.md's, destinations destinations.md's)
prereqs: INDEX.md for the service overview; operators.md for the `operator-auth.oidc` block referenced here
tier: leaf
updated: 2026-12-12
---
# Running Jam (`jam serve`)

`jam serve --config <file>` runs one process that is both the **broker**
(the reverse proxy studios send Anthropic/git through) and a **loopback admin API**
(the control plane the `jam` admin verbs talk to). Both are backed by a
single **Postgres** store (`store-postgres`, required). The serve config is bootstrap-only: destinations,
roles, kits and the rest of the configuration live in the config repo the Jam
follows ([config-git](config-git.md)); enrollments and grants are made at
runtime via the admin API.

```
jam serve --config /etc/jam/jam.yml
```

## The serve config

:::mf-change{req=COV-799 id=7}

```yaml
display-name: Aethon           # optional; the admin UI's title bar reads "Aethon Jam"
listen: ":443"                 # broker listener (coves connect here; TLS in prod)
admin-listen: "127.0.0.1:8081" # admin API listener (operator surface)
ui-hosts:                      # optional; extra Host values the browser UI accepts on loopback
  - jam.local.example       # a custom name that DNS-binds to 127.0.0.1
ui-origins:                    # optional; extra origins the UI's write (CSRF) check accepts
  - http://localhost:8090      # e.g. a proxy fronting the admin listener
tls:                           # broker server cert (required for a real :443)
  cert: /etc/jam/tls/fullchain.pem
  key:  /etc/jam/tls/privkey.pem
admin-tls:                     # optional; admin-API cert. Falls back to tls: if unset
  cert: /etc/jam/tls/admin-fullchain.pem
  key:  /etc/jam/tls/admin-privkey.pem
store-postgres:                  # REQUIRED — the live data (identities, roles, kits, destinations, squawks, session events)
  host: db.internal
  database: jam
  user: jam
  sslmode: verify-full
  password-cred: jam-db
state-dir: /var/lib/jam/state    # optional; relay files, plugin marketplace cache (default shown in the key table)
credentials-file: /home/jam/.config/jam/credentials.yml  # optional; the XDG default shown
credentials:                        # name-only DEMANDS — strategies live in the credentials file
  anthropic-key:
  git-pat:
  discord-bot:
  linear-bot:
pool:                               # optional — subscription-OAuth account pool (see below)
  store: /var/lib/jam/pool.json     # host-side pool file (accounts + identity→account bindings)
  cred-name: anthropic-sub          # the anthropic destination cred this pool serves
  refresh-interval: 5m              # optional (default 5m)
  refresh-margin: 15m               # optional (default 15m) — refresh when within this of expiry
operator-auth:                      # see operators.md — omit for loopback-only admin
  oidc:
    issuer:   https://YOUR_TENANT.us.auth0.com/
    audience: https://jam.example.com/admin
    require-scope: jam:admin
    device-client-id: "…"
    device-scope: "openid profile"
runtime:                            # optional — supervisor lease/reconcile timing
  lease-ttl: 60s
  reconcile-interval: 30s           # must be < lease-ttl
  listen: "127.0.0.1:9090"          # OPTIONAL plaintext Attach gRPC dev listener; prod uses the :443 mux
  discord:
    connection: discord-main        # a `jam connection` of kind discord
  requisitioner:
    connection: linear-acme         # a `jam connection` of kind linear or github (the tracker block's)
  wake:                             # optional — wake-on engine timing (see intercom.adoc)
    warm-timeout: 5m
```
:::

The cove-facing `listen:`/`tls:` endpoint serves **both** the HTTP broker and the
[Attach](../jam-studio-agent/attach.md#the-attach-stream) gRPC stream on the one :443 TLS port: Jam
terminates TLS once, then multiplexes the decrypted stream by `content-type`
(`application/grpc` → the Attach server, everything else → the broker). This is
why a hardened studio—whose sealed egress only permits `CONNECT … :443`—can
reach the Attach stream at all. `runtime.listen` is now only an **optional plaintext dev listener** (no TLS, for local testing), not the production path.

| Key | Required | Purpose |
| --- | --- | --- |
| `display-name` | no | Names this Jam in the [admin UI](ui.md): the title bar and browser tab title read `<name> Jam`. One line of printable text, at most 64 characters, trimmed; anything else fails serve at startup. Unset, the UI says `Jam`. Don't end it in `Jam`—the title bar adds that. |
| `operator-notes` | no | The Jam's operator notes (markdown, operators only). Not a serve setting: serve ignores it, a config apply takes it from the followed repo—[](operator-notes.md). |
| `listen` | yes | Address the cove-facing endpoint serves on—**both** the broker and the [Attach](../jam-studio-agent/attach.md#the-attach-stream) gRPC stream, multiplexed by `content-type`. Use `:443` in production—a sealed studio can only `CONNECT` to 443. |
| `admin-listen` | no | Address the admin API serves on. Omit to run the broker alone. |
| `ui-hosts` | no | Extra `Host` values the browser UI accepts on a **loopback** connection, beyond the loopback literals (`127.0.0.1`/`::1`/`localhost`). Set a custom name that DNS-binds to loopback (for example, `jam.local.example`); otherwise the UI refuses it as a possible DNS-rebinding attempt. See [Signing in: one login, one Principal](ui.md#signing-in-one-login-one-principal). |
| `ui-origins` | no | Extra exact origins (`scheme://host[:port]`, no path) the browser UI's write checks (`/app/admin` and `/app/user`) accept, besides the request's own `Host`. For a proxy that fronts the admin listener on another address (for example, `http://localhost:8090`). Matching is exact: another port or scheme is another origin. Malformed entries fail serve at startup. They are also the only pages, besides a preview's own pages (`'self'`), that may frame a preview, and framed preview pages post their status to the first entry, so list the production UI origin first ([Framing (the Jam pane)](previews.md#framing-the-jam-pane)); serve warns when previews are on and this is empty. |
| `dev-identity` | no | **Dev only.** `{user}` (a user's name or id; the old `{project, human}` still works, with a deprecation warning, as exactly the user that roster human became in the migration): loopback browser requests to `/app` act as that user with **no login**: an admin under the user's first login (or `local` if they have none), and a member through their first OIDC identity, so the user needs one (`jam user oidc`) and a project membership. A real login session still wins. It never applies off loopback, and the `Host` check still runs. serve refuses it unless `admin-listen` is loopback, and logs a `DEV IDENTITY ACTIVE` warning at startup. Never set it in production. |
| `tls.cert` / `tls.key` | for a real broker | The broker's own server certificate (it serves its own TLS per connector—no MITM CA). |
| `admin-tls.cert` / `admin-tls.key` | no | A separate cert for the admin API; falls back to `tls:` when unset. |
| `store-postgres` | **yes** | The Postgres store: control plane, squawk Log, session events, allocation ledger. A block of `host`, `port`, `database`, `user`, `sslmode`, and `password-cred`. `serve` refuses to start without it. See [](serve-store.md). |
| `state-dir` | no | Directory for the relay engines' small local files (`relay-cursors.json`, `relay-markers.json`, `relay-receipts.json`) and for `plugin-marketplaces/`, the cache of plugin marketplaces Jam fetches to resolve model-spec plugins to commits (one bare, shallow, blob-less repository per marketplace; deleting it is always safe). Default `$XDG_STATE_HOME/jam`, else `~/.local/state/jam`; created `0700` when needed. Must resolve to an **absolute** path: with `HOME` unset, a relative `XDG_STATE_HOME`, or a relative `state-dir`, `serve` fails at startup rather than write under the working directory. See [Upgrading relay state](serve-upgrades.md#upgrading-relay-state). |
| `session-events-retention` | no | How long session events are kept (`<N>d` or a Go duration; empty keeps forever); see [](session-events.md). |
| `credentials-file` | no | Path to the protected file that supplies credentials, Jam's one `file` store when `secret-stores` is unset. Default `${XDG_CONFIG_HOME:-~/.config}/jam/credentials.yml`. See [credentials](credentials.md). With `secret-stores` set, serve refuses it: give the `file` store a `path` there instead. |
| `credentials.<name>` | as needed | The credentials the broker injects, **named only** (an empty entry); strategies live in the credentials file—see [credentials](credentials.md). Referenced by a destination's `cred-name`. Values are resolved on the host, in memory—never written to the store. A name listed here that no [secret store](secret-stores.md) supplies aborts `serve`. A credential that only the config repo names needs no entry here ([demand and supply](credentials.md#demand-and-supply)). |
| `secret-stores` | no | The ordered list of the stores that supply credentials, each a `file` store (a credentials file) or a `gcp` store (Google Secret Manager); Jam asks them in order. Unset: one `file` store, `local`, at `credentials-file`. See [secret stores](secret-stores.md#the-serve-config) for its keys. |
| `pool` | no | Enables the [subscription account pool (OAuth 2.0)](pool.md): the anthropic destination's credential is resolved from a pool of subscription accounts by cove identity, coves launch in subscription mode, and a background refresher rotates pool tokens. Requires `pool.store` (the path to the pool JSON file) and `cred-name`; `refresh-interval`/`refresh-margin` default to 5m/15m and `token-url`/`client-id`/`scope` default to the probed Claude Code constants. Absent ⇒ the anthropic destination keeps its configured credential and coves launch in API-key mode. |
| `metrics` | no | Serves the operator-attention exposition at `/metrics` on the broker listener: `token-cred` (required) names a demanded credential holding the Prometheus scrape token; `alertmanager-url` (optional) is linked from the admin UI's Health tab. Unset ⇒ no `/metrics`. See [](monitoring.md). |
| `ssh` | no | Enables studio SSH collaboration: Jam's SSH user CA issues short-lived (8-hour) certs for the studio's `agent` user, and every studio Jam raises trusts it. `ca-cred` (required) names a demanded, plain static credential whose value is the **ed25519** private key of the CA (OpenSSH or PKCS#8 PEM, unencrypted), supplied by the [credentials file](credentials.md)—for example, generate it with `ssh-keygen -t ed25519 -f jam-ssh-ca -N ''` and supply it as `{ command: ["cat", "/path/to/jam-ssh-ca"] }`. The key stays in Jam's memory and is never logged. Unset ⇒ SSH collaboration off. Setting it up and using it: [collaboration](collaboration.md). |
| `config` | no | The config repo this Jam follows, the only way its configuration changes: exactly one of `config.github`, `config.gitlab` (each `{url, cred, branch, dir}`, an `https` repo) and `config.git` (a local path or SSH: `{url, branch, dir, cred, host-keys}`). Unset ⇒ the stored config runs read-only. The fields, URL forms and errors: [config-git-sources](config-git-sources.md). A host key. |
| `kits` | no | Git credentials for [kit git sources](kits-git.md): `kits.git` is a list of `{url, cred}`. `url` is a repo-URL **prefix**—`https` (plain `http` only for a loopback host), ending in `/`, with no userinfo, and a **dotted host or loopback** (a single-label host is refused); each `url` may appear once. `cred` names a demanded, plain static credential (not `exchange: gcp`, not the pool's), supplied by the [credentials file](credentials.md): the token, or `user:token`. Unset ⇒ repos are fetched anonymously (public only). Prefix matching, the username Jam sends and the fetch limits are in [kits-git](kits-git.md#credentials-kitsgit). |
| `blobs` | no | The attachments bucket, S3-compatible (Garage, AWS S3, R2, GCS interop, MinIO): `endpoint` (`http(s)://host[:port]`, no userinfo), `bucket`, `region`, `path-style` (true for Garage and MinIO), `max-size` (per file, for example, `25MB`, the default; at most `1GB`), and `access-key-cred` / `secret-key-cred`—demanded, plain static credentials resolved in memory and never logged. At startup Jam checks the bucket and **refuses to start** if it is unreachable or missing. Unset ⇒ attachments off. See [attachments](attachments.md). |
| `previews` | no | Enables [studio previews](previews.md), served on the admin listener at `<name>--<label>.<domain>`, with login at `jam.<domain>`. `domain` (required) is a lowercase DNS name of at least two labels, for example, `jam-previews.example`: use a registrable domain apart from the admin host's, against cookie tossing (framing works either way; serve warns when they share one; [Setting up previews (operator)](previews.md#setting-up-previews-operator)). `tls.cert` / `tls.key` (required) is a wildcard certificate covering `*.<domain>`, served by SNI next to the admin cert. serve fails at startup if it does not cover the domain. Point DNS `*.<domain>` at the Jam host. Requires the admin listener on TLS (`admin-listen` plus `admin-tls`, or off-loopback with `tls:`) and `operator-auth.oidc.browser-client-id`. Every request for `<domain>` or a name under it goes to the preview handler (404 unless it is a preview or the login host), so reach the admin API and UI at a name outside `<domain>`: not `jam.<domain>`. serve refuses an `admin-listen` host or `ui-hosts` entry under it. Register `https://jam.<domain>/__jam/auth/callback` as a redirect URI with the IdP. Unset ⇒ previews off. |
| `destinations` | no | The destinations domain: endpoints with a `subdomain` are reached at `<subdomain>.<domain>` on the broker listener. `domain` (required) is a lowercase DNS name of at least two labels; `tls.cert` / `tls.key` (required) is a wildcard certificate covering `*.<domain>`. Neither is, holds nor lies under `previews.domain`. See [The destinations domain](destinations.md#the-destinations-domain). Unset ⇒ no endpoint may have a subdomain. A `destinations:` **list** (destination definitions, as serve configs once held them) is ignored with a warning: those live in the config repo. |
| `operator-auth.oidc` | to gate the admin API | OIDC operator identity—see [](operators.md). Omitted ⇒ the admin API trusts loopback only. |
| :mf-change[`runtime.lease-ttl` / `runtime.reconcile-interval`]{req=COV-799 id=8} | no | :mf-change[Managed-cove supervisor timing (defaults `60s` / `30s`; the reconcile interval must be less than the lease TTL).]{req=COV-799 id=15} See [coves](coves.md). |
| `runtime.listen` | no | Optional **plaintext** Attach gRPC dev listener (no TLS), for local testing. Omit in production—the Attach gRPC is multiplexed on `:443` alongside the broker. |
| `runtime.studio-managers` | no | `true` lets remote Studio Managers connect and registers the `manager` admin verbs. Studios run on Studio Managers only; the old `runtime.launcher` block is removed and refused at startup (see [Retiring the in-process launcher](studio-managers.md#retiring-the-in-process-launcher)). See [](studio-managers.md). |
| `runtime.dispatch` | no | What is Jam-wide about the per-project Requisitioner blocks: the cap on ticket sessions across every project, and the intervals of the backstop poll and the tracker adapters' resync. Serve refuses a bad value. See [requisitioner-config](requisitioner-config.md#config-runtimedispatch). |
| `runtime.requisitioner` | no | **Deprecated** (accepted with a warning): read as the `requisitioner` block of its `project` (`default` when unset); serve refuses to start when that project's `project.yml` also sets one ([the old block](requisitioner-config.md#the-old-runtimerequisitioner-block)). Enables the Requisitioner: Jam polls a tracker and raises a managed studio per ready ticket. Requires `role`, `max-concurrent` (>0), exactly one of a `linear`, `github` or `gitlab` block, and `connection`: a **connection** of that kind, whose credential must be demanded in `credentials:`. Serve refuses to start on an unknown connection, another kind, or a credential that isn't demanded. The deprecated, Linear-only `tracker-token-cred: <credential>` still works (with a warning), but only binds an **existing** `linear` connection whose credential is that one; it never creates or rebinds one. Without one, serve refuses to start (`… no linear connection (the deprecated *-token-cred no longer creates one; add connections/linear.yml to the config repo, or set runtime.requisitioner.connection)`, or `the linear connection's credential is "<x>", not "<y>"`). Optional `pull-requests` names a `github` or `gitlab` connection for the PR watcher. Serve doesn't refuse a bad one: an unknown name is ignored, as if unset, and a connection of another kind is skipped with a warning, so its pull requests aren't read. Unset, a GitHub or GitLab tracker's own connection reads its pull requests ([](pr-watcher.md)). Its pre-rename key is still accepted with a warning ([](renamed-from-harbor.md)). See [](requisitioner.md). |
| `runtime.discord` | no | Enables the resident Discord relay engine (egress, and the ingress that routes replies). Requires `connection`: a connection of kind `discord` whose credential (the bot token) is demanded in `credentials:`, resolved on the host—never logged/injected; the deprecated `bot-token-cred` only binds an **existing** `discord` connection whose credential is that one, with the same refusals as `tracker-token-cred` earlier in this table. No Requisitioner needed. Polls every project whose chat service is `discord`. See [discord](discord.md) and [intercom](intercom.md#enabling-it). |
| `runtime.push` | no | Web Push notifications for the Jam app. `vapid-private-key-cred` (required): a `credentials:` entry holding the base64url P-256 VAPID private key, resolved on the host—never on disk, in `argv` or logs; `subject` (required): `mailto:` or `https:` contact for the push service; `preview` (default `true`; `false` sends the body "New message"). Runs the egress-only push relay engine (its mark lives in `relay-markers.json`). Omitted ⇒ push off. Generate a key with `jam push keygen`. |
| `runtime.signal-hub` | no | The signal hub every "something changed" signal takes: `topic` and `subscription` (`gcppubsub://` URLs) both or neither, and `cred`, a `credentials:` entry holding a Google service account key (unset: Application Default Credentials). Omitted ⇒ an in-memory bus. See [signal-hub](signal-hub.md#config-runtimesignal-hub). |
| `runtime.wake` | no | Wake-on engine timing: `poll-interval`, `warm-timeout` (`wait-max` is deprecated and ignored: no session is torn down for waiting). `session-wake-limit` is the deprecated name of `runtime.agent-wakes.count` (accepted with a warning; setting both is an error). Each field falls back to the matching `runtime.requisitioner` field, then the default. See [wake-on](wake-on.md). |
| `runtime.agent-wakes` | no | The agent-to-agent limit: `count` (default 8; `0` = session posts never wake sessions; negative refused) and `window` (a positive duration, default `10m`). Past it, session posts in a channel wake no session. See [wake-on](wake-on.md#sessions-wake-sessions-up-to-the-agent-to-agent-limit). |
| `runtime.escalation-poll-interval` | no | How often the escalation engine checks waiting sessions (default `30s`; falls back to `runtime.requisitioner.escalation-poll-interval`). The engine runs with or without a Requisitioner. See [escalation](escalation.md). |

### Postgres store (`store-postgres`)

The `store-postgres` block, what the store holds, the removed storage keys and the allocation ledger: [](serve-store.md). Upgrade notes for its data and the relay files: [](serve-upgrades.md).

### Running studios

Jam runs no studios itself: [Studio Managers](studio-managers.md) next to Colima host them, set up per [jam-colima](../jam-colima/host.md).
With `runtime.studio-managers` off (dev and tests), `jam studio raise` records a placeholder instance and starts nothing.

## Layering serve configs

`--config` is repeatable; how files merge and which keys are per-host: [](serve-layering.md).

## The broker model

The broker is **client-addressed, per-connector**—there is no MITM CA to
install. A studio re-addresses Jam per service (`ANTHROPIC_BASE_URL=<base>/anthropic`,
git `insteadOf` → `<base>/git/`), presents only its **identity token**, and Jam:

1. authenticates the identity (by token hash) and authorizes the request against
the actor's role scope (see [](roster.md)),
2. swaps the identity token for the **real** downstream credential (from
`credentials:`), and
3. re-originates the request upstream.

The conscious trade: Jam sees the plaintext of brokered traffic (the client
sent it there on purpose), in exchange for collapsing N cove-side secrets into one
defended Jam.

## Destinations

A destination is one brokered upstream, a file in the config repo; its fields and the destinations domain are in [](destinations.md).

## The subscription account pool (`pool:`)

The optional `pool:` block runs cove `claude` as a *pooled subscription
principal* (cheaper, model-entitled) instead of the federated `anthropic-key`
credential: the anthropic destination flips to `bearer`, each cove is seeded a
dummy subscription credential whose access token is its own identity, and the
broker injects a pooled account's real token per request. See
[](pool.md) for the mechanism, the `jam pool` verb, broker-owned token
refresh, and the egress it needs.

## Exposing the admin API (fail-closed)

A loopback `admin-listen` stays plain HTTP. The admin API *refuses to bind
off-loopback unless both* a TLS cert (`admin-tls` or `tls`) **and**
`operator-auth.oidc` are configured—an unauthenticated, plaintext control plane
can never be exposed to the network by accident. To administer a Jam from
another machine, give it a routable `admin-listen`, TLS, and OIDC, then point
clients at its `https://` admin URL ([](operators.md)).

For the broker's threat model and boundary rationale, follow the design-history
pointer in [INDEX](INDEX.md).

## Push notifications

`runtime.push` turns on Web Push for the Jam app; `jam push keygen` prints a fresh VAPID key pair (store the private half as the demanded credential). Setup, egress and behaviour: [](push.md).
