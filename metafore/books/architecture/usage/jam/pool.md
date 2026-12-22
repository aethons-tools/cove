---
summary: The subscription-OAuth account pool—running cove `claude` as a pooled subscription principal instead of a federated service-account token, how the broker binds identity→account and injects the real bearer plus the `oauth-2025-04-20` beta (which replaced the removed destination `oauth_beta` / `--oauth-beta`), the `jam pool` verb, broker-owned token refresh, and the egress/rollout notes.
read_when: You are enabling or operating the subscription account pool — seeding accounts, flipping the anthropic destination to bearer, sizing the pool, or reasoning about token refresh and the egress it needs; or `--oauth-beta` / `oauth_beta` was refused, or a pool cove's `anthropic-beta` is in question.
owns: the subscription account pool — the `pool:` behavior, the identity→account binding + bearer injection, the broker's oauth beta for pool credentials (and the oauth_beta flag's removal), the `jam pool` verb, the broker-owned refresher (endpoint + egress), and the pool rollout
prereqs: serve.md for the `pool:` config block + the broker model and `destination` verb; coves.md for how a raised cove is credentialed
tier: leaf
updated: 2026-11-13
---

# The subscription account pool

By default the `anthropic` [destination](destinations.md) injects a single
configured credential (for example, a `jam mint anthropic` federated service-account
token). Those tokens are a **distinct principal** from a personal subscription—
not entitled to the same models—and cost markedly more per token. The
**subscription account pool** runs coves as a _subscription_ principal instead,
drawing from a pool of real `claude` subscription logins. It is enabled by the
[`pool:`](serve.md#the-serve-config) serve-config block.

## How it works

With a `pool:` block, each raised cove is seeded _`ANTHROPIC_AUTH_TOKEN` \= its
Jam identity token_ (via the connector snippet—no `.credentials.json`, no
`ANTHROPIC_API_KEY`). `claude` sends that identity as a _static
`Authorization: Bearer`_ with **no OAuth 2.0 session**—it never validates,
refreshes, or contacts `platform.claude.com`, so a `401` can't make it
self-destruct its own credentials (the failure mode of the earlier dummy-
`claudeAiOauth` approach—see the spec's Revision B).

The anthropic destination carries the identity on the bearer
(`--identity-in bearer --apply bearer`, `--cred-name` \= the pool's `cred-name`).
The broker authenticates the identity exactly as before
(`HashToken` → actor → `Decide`—see the [broker model](serve.md#the-broker-model)),
resolves the credential from the pool—binding the identity to a pool account
**for the cove's life** (spreading new identities across the least-loaded
accounts) and injecting that account's **current** access token—and, because
`AUTH_TOKEN` mode does **not** send it, **adds the `oauth-2025-04-20` beta** to
the forwarded `anthropic-beta` header ([below](#the-oauth-20-beta)). So
`api.anthropic.com` sees a genuine subscription request with the pool account's
real bearer.

Because a subscription carries its own rate limits, _size the pool to your cove
concurrency_—one account can back several coves but throttles.

The launcher chooses the mode; the cove is unaware. See
[coves-raise](coves-raise.md) for where credentialing lands
in the raise sequence.

## Seeding accounts (`jam pool`)

Capture a real login once (`claude auth login` on a trusted machine → its
`.credentials.json`) and add it to the host-side pool store:

```
jam pool add  --store /var/lib/jam/pool.json --name pool-a --from-file ./credentials.json
jam pool list --store /var/lib/jam/pool.json    # names + expiries, never tokens
```

`pool add`/`list` write the host-side store file **directly** (not via the admin
API); `--from-file` defaults to stdin. Then point the anthropic destination at the
pool, by a commit to the config repo ([Destinations](destinations.md)):

```yaml
# destinations/anthropic.yml
kind: destination
version: 1
route: /anthropic/
upstream: https://api.anthropic.com
identity_in: bearer
cred_name: anthropic-sub
apply: bearer
```

The pool's `cred-name` does **not** need a `credentials:` entry—with a `pool:`
block configured, destination validation accepts it, and the pool resolves it by
identity.

### The OAuth 2.0 beta

Anthropic accepts a subscription OAuth 2.0 token only with the `oauth-2025-04-20`
`anthropic-beta`, which a cove on `ANTHROPIC_AUTH_TOKEN` doesn't send. The beta
belongs to the **credential type**, so the broker ensures it—appended to the
cove's betas, never duplicated—on **every** request whose credential the pool
supplied: whatever the route, the actor's model-spec (even one that fails to
resolve) or its [header rules](model-spec-headers.md) (it is applied after them,
so a `set` rule can't drop it). Nothing to configure.

It replaced the destination `oauth_beta` flag (COV-241), now refused with a pointer here. A stored or
backed-up destination still carrying the flag keeps loading; the
[legacy-flag scan](model-spec-harness.md#the-legacy-oauth_beta-scan) clears it.
A flagged destination whose credential is **not** the pool (a single subscription
token) loses the broker's guarantee, so the scan gives the specs naming that
credential the equivalent principal header rule
`{name: anthropic-beta, ensure-list-item: oauth-2025-04-20}`.

**Account exclusivity.** A pool account must be a `claude auth login` _grant
nothing else holds._ Subscription refresh tokens rotate on every use, and reusing
a rotated token trips the provider's theft defense and revokes the whole grant—
so copying an _active_ interactive login into the pool guarantees an eventual
`invalid_grant`. Give each pool account its own dedicated login (same Anthropic
account is fine; the _grant_ must be exclusive), and don't use that login
interactively elsewhere.

> **Egress lock (COV-208):** brokered coves run a **StudioKit** whose egress
> ceiling structurally excludes `anthropic.com`/`claude.com`/`claude.ai` (and
> subdomains), so a cove reaches Anthropic **only** through the jam host; the
> interactive `claude auth login` path keeps the full allow-list on the
> interactive kit. It's defense-in-depth—the cove holds no real Anthropic
> credential (only the fake identity). The ceiling and `kit show` output are in
> [kits](kits.md#the-egress-ceiling-cov-208); the raise-side build protocol is
> in [coves-raise](coves-raise.md#the-studiokit-and-its-kit-prepare-protocol).

## Broker-owned refresh

A background refresher rotates each account's token ahead of expiry (within
`refresh-margin`, on the `refresh-interval` cadence) by
`POST https://platform.claude.com/v1/oauth/token` (`grant_type=refresh_token`,
JSON body). This is **Jam's own host egress**, not a cove path—so if `jam serve` runs inside a hardened sandbox, add `platform.claude.com` to **Jam's**
egress allow-list. Token values are never logged; a refresh failure logs the
endpoint's OAuth 2.0 `error`/`error_description` (for example, `invalid_grant`) so it is
diagnosable without exposing secrets.

## Rollout

The `pool:` block gates everything: with it absent, the anthropic destination
keeps its configured (`x-api-key`/federated) credential and coves launch in
API-key mode—nothing changes until you seed a pool and flip the destination.

Design rationale + the probes behind it live in
[`../../superpowers/specs/2026-09-29-subscription-oauth-account-pool-design.md`](https://github.com/aethons-tools/cove/blob/main/docs/superpowers/specs/2026-09-29-subscription-oauth-account-pool-design.md).
