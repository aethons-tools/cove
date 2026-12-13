---
summary: The demand/supply split for a Jam's credentials (the serve config and the config repo demand by name, the secret stores supply), and the credentials file (`~/.config/jam/credentials.yml`), the `file` store, with its sources and minters.
read_when: You are supplying the real secrets a Jam brokers or uses—writing ~/.config/jam/credentials.yml, choosing value/command/global/mint per credential, wiring `credentials-file`, finding which names a Jam demands, or migrating an inline `credentials:`/`bot-token`/`tracker-token` strategy out of a serve config.
owns: "the jam credentials-file format and location (the `file` store's contents), the value/command/global/mint source vocabulary and the minters: library, the `exchange: gcp` demand setting, the demand/supply split (the serve config's `credentials:` and the config repo demand by name, the secret stores supply), which references name a demanded credential, and fail-closed on a demand no store supplies. Does NOT own the stores, their order or their refresh (secret-stores.md)"
prereqs: serve.md for the serve config that demands credentials
tier: leaf
updated: 2026-12-13
---
# The Jam credentials file

Jam's real secrets live in [secret stores](secret-stores.md),
never in the serve config or the config repo:
those only **demand** credentials by name,
and the stores **supply** them.
This page describes the **credentials file**, the `file` store,
which supplies each credential from one of four [sources](#sources),
optionally through a [minter](#minters).
The other kind, Google Secret Manager,
and the order Jam asks the stores in,
are on [secret stores](secret-stores.md).

## Location

Set the `path` of a `file` store in [`secret-stores`](secret-stores.md#the-serve-config), or, without `secret-stores`, `credentials-file: <path>` in the [serve config](serve.md#the-serve-config).
When omitted it defaults to `${XDG_CONFIG_HOME:-~/.config}/jam/credentials.yml`.
Keep it mode `0600` and **never commit it**. A missing file is an empty store, so
every demand then fails closed (below).

## Format

```yaml
# ~/.config/jam/credentials.yml   (mode 0600, never committed)
minters:                       # inert library; reached only via a mint: reference
  anthropic-fed:
    anthropic:
      oidc:
        auth0:
          tenant: tenant.us.auth0.com
          client-id: jam-minter
          audience: "https://jam.example.com/anthropic"
          client-secret: { command: ["cat", "/run/secrets/auth0-client-secret"] }
      federation: { org: "<org-id>", rule: fdrl_example, service-account: svac_example }
global:                        # optional inert library; reached only via a global: reference
  gh-token: { command: ["gh", "auth", "token"] }
credentials:                   # name -> source: exactly one of value | command | global | mint
  anthropic-key: { mint: anthropic-fed }
  git-pat:       { global: gh-token }
  jam-db:        { value: "dev-only-password" }
  discord-bot:   { command: ["cat", "/run/secrets/discord"] }
  linear-bot:    { command: ["cat", "/run/secrets/linear"] }
```

Each `credentials:` entry sets **exactly one** source, validated on load.
`minters:` and `global:` are **inert**—reached only through an explicit
`mint:`/`global:` reference, and an entry supplies nothing until the serve
config demands its name.

## Sources

| Source | Form | Resolves to |
| --- | --- | --- |
| `value:` | a literal string | that string, verbatim |
| `command:` | a host **`argv` array** | stdout of running it on the host, trailing newline trimmed |
| `global: <name>` | a name | `global[<name>]`, which must itself be a `value` or `command` (a chain is an error) |
| `mint: <name>` | a name | a token minted by `jam mint`, built from `minters[<name>]` ([below](#minters)) |

A `command:` runs on the Jam host—only supply commands you trust.

`global:` and `minters:` are **never matched by demand name**: a demand called
`anthropic-key` does not pick up a library entry of the same name—only a
`credentials:` entry you wrote reaches one.

## Minters

A `minters:` profile is a structured identity for [`jam mint`](mint.md),
exactly one of:

* `github:`—`app-id`, `install-id`, `app-key` (a `value:` is a **path** to the
PEM, passed as `--app-key-file`; a `command:`/`global:` supplies the key
**contents**, passed as `JAM_MINT_GITHUB_APP_KEY`).
* `anthropic:`—`oidc.auth0` (`tenant`, `client-id`, `audience`,
`client-secret`—a source, passed as `JAM_MINT_AUTH0_CLIENT_SECRET`) and
`federation` (`org`, `rule`, `service-account`, optional `workspace`).

Resolving `{ mint: <profile> }` runs `jam mint <provider>` with the non-secret
fields as flags and the secret ones resolved on the host and passed as env—
never `argv`. Jam passes no `--repo`, which `jam mint github` requires, so a
`github` profile cannot mint through `mint:`: write the invocation as a
`command:` instead (`["jam", "mint", "github", "--app-id", "…", "--install-id", "…", "--app-key-file", "/path/key.pem", "--repo", "owner/name"]`).

## Demand and supply

A credential is **demanded** when the serve config lists it, by name only, under `credentials:`, or when the followed config repo names it, as the table after this example shows:

```yaml
credentials:
  anthropic-key:
  jam-db:
  discord-bot:
```

Each place in this table names a demanded credential. A credential that a key of the serve config names must be listed under `credentials:`, because serve checks at startup that a store has every listed name. Serve reads most of them once at startup; it reads `config.*.cred` and `kits.git[].cred` at each fetch ([secret stores](secret-stores.md#reading-again-without-a-restart)). A credential that the config repo names, in a connection, a destination, a role, or a spec, is a demand by itself and needs no entry in the serve config:

| Reference | Where |
| --- | --- |
| `store-postgres.password-cred` | the DB password ([](serve-store.md)) |
| a connection's credential (`cred:` in `connections/<name>.yml` in the config repo), checked when serve starts the connection—the Discord bot token, the tracker token; and its `webhook-cred:`, the tracker webhooks' signing secret, checked by the config plan ([requisitioner-config](requisitioner-config.md#a-connections-webhook-cred)) and resolved when serve starts the connection ([webhooks](requisitioner.md#webhooks-and-the-backstop-poll)) | [serve.md](serve.md) (`runtime.discord.connection`, `runtime.requisitioner.connection`; the deprecated `bot-token-cred` / `tracker-token-cred` name one directly) |
| a destination's `cred_name` | validated by the config plan ([](destinations.md)) |
| `pool.cred-name` | the pool's anthropic credential ([pool.md](pool.md)) |
| `ssh.ca-cred` | the studio-collaboration SSH CA key ([serve.md](serve.md), [collaboration](collaboration.md)) |
| `metrics.token-cred` | the `/metrics` scrape token ([monitoring.md](monitoring.md#metrics)) |
| `config.github.cred`, `config.gitlab.cred`, `config.git.cred` | the followed config repo's token, for exactly its URL (for `config.git`, an SSH private key); any source but gcp-exchange or the pool's ([config-git-sources](config-git-sources.md)) |
| `kits.git[].cred` | a git token for kit sources, by repo-URL prefix; plain static only. The prefix must be HTTPS (or loopback HTTP), end in `/`, and have a dotted host or loopback; refs containing `/` need a host without a port ([serve.md](serve.md), [kits-git](kits-git.md)) |

A demand may carry one non-secret setting, **`exchange: gcp`**:
`vertex-gcp: { exchange: gcp }`. The supplied value is then a Google credentials
JSON (`service_account`, `authorized_user`, `external_account` or
`impersonated_service_account`). The broker swaps it for short-lived
`cloud-platform` access tokens and caches each one, refreshing it 5 minutes
before it expires. If a refresh fails, the broker re-reads the supply (at most
every 10 seconds), so a re-login or a rotated key needs no restart. A destination naming the credential injects the current token,
and the JSON never leaves the host. `serve` refuses an unknown `exchange`, a JSON
of another type, or the pool's credential. See [vertex.md](vertex.md) for its use.

Jam **fails closed** on a demand that no store supplies.
At `serve` startup,
a name listed under `credentials:` that no store has aborts `serve` before the broker starts;
the error names the credential and the stores Jam asked.
For the config repo,
the config plan refuses an apply that names a credential no store has
(`credential <name>: no secret store has it`),
or one a store failed to answer for, with that store's error
(`credential <name>: a secret store failed to answer: …`).
One plan's lookups share one 30-second deadline,
and an object's credential refusals show with its other problems.
So to add a credential,
put its value in a store,
then merge the config that names it:
Jam reads its stores again while it runs
([Reading again without a restart](secret-stores.md#reading-again-without-a-restart)),
and needs no restart.
Resolved values are never written to disk, put on a command line, or logged—errors name
only credentials.

## Migrating an inline strategy

An inline strategy is a **hard parse error**, not a silent alias (unlike the
[Harbor renames](renamed-from-harbor.md)): a `command:`/`value:` under
`credentials:`, or an inline `runtime.discord.bot-token` /
`runtime.requisitioner.tracker-token`. The error names the field and points at
this file. To migrate, move each strategy into `credentials.yml` under the same
name, leave only the bare name under `credentials:`, and replace the inline
token with a connection whose credential names it (the deprecated
`bot-token-cred` / `tracker-token-cred` bind only an existing such connection:
[serve.md](serve.md#the-serve-config)).
