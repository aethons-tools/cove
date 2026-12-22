---
summary: Operator sign-in and the admin client — gating the admin API with `operator-auth.oidc`, the `login`/`logout`/`whoami` device flow, the `--token`/env fallback, and `settings.yml` app profiles (`--app`).
read_when: You are gating Jam's admin API behind Auth0/OIDC, signing an operator in, passing an operator token from CI, or managing several Jams from one machine with `--app` profiles.
owns: the operator-auth.oidc server block, the login/logout/whoami device flow, the admin-token resolution (flag → env → cached login), and the settings.yml app-profile model
prereqs: serve.md for where operator-auth.oidc sits in the serve config; INDEX.md for the admin-verb client story
tier: leaf
updated: 2026-12-18
---

# Operator sign-in & the admin client

Every `jam` admin verb (`destination`, `role`, `grant`, `ungrant`, `actors`, `user`, `account`,
`enroll`, `revoke`, `kit`, `studio`) is a client of a running Jam's admin API. This doc
covers how that client authenticates and how one machine targets several Jams.

By default the admin API is **loopback-only**—no login required; the verbs just
work against `127.0.0.1`. Gate it with OIDC when the admin API is reachable beyond
loopback (see the fail-closed rule in [](serve.md)).

## Gating the admin API (`operator-auth.oidc`)

Add the block to the serve config to require a validated operator identity on
every admin request:

```yaml
operator-auth:
  oidc:
    issuer:   https://YOUR_TENANT.us.auth0.com/
    audience: https://jam.example.com/admin
    require-scope: jam:admin          # optional; matched against the token's scope/permissions
    device-client-id: "…"                # the Native app's client id (for CLI `login`)
    device-scope: "openid profile"       # optional device-flow scopes
    browser-client-id: "…"               # optional; enables browser (Authorization Code + PKCE) login for the /app browser app
    browser-scope: "openid profile email" # optional; default shown, must include openid
```

Jam validates the bearer's signature, `iss`, `aud`, and `exp` via go-oidc, and
logs the operator `sub` on every mutation. `require-scope`, when set, is matched
against the token's space-delimited `scope` **or** its `permissions[]` array (the
latter needs Auth0 RBAC "Add Permissions in the Access Token" + the permission
assigned to the user).

`device-client-id` gates the command-line tool **device flow** (this doc). `browser-client-id`
(a public SPA/Native client) gates **browser login for `/app`** via
Authorization Code + PKCE, reusing the same `issuer`/`audience`/`require-scope`
(the login requests `require-scope` on top of `browser-scope`); the session's
access token is re-verified per request just like a bearer, and makes the
viewer an admin. See [Signing in: one login, one Principal](ui.md#signing-in-one-login-one-principal).

**Auth0 app type matters:** `login` uses the OAuth 2.0 **device flow**, which
requires a **Native** app with the **Device Code** grant enabled—_not_ a
Machine-to-Machine app (an M2M app returns `403` on device authorization).

## `login` / `logout` / `whoami`

```
jam login   --admin-url https://jam.example.com   # device-flow sign-in
jam whoami                                            # show the cached sign-ins + expiry
jam logout                                            # clear the cached token
```

`login` self-configures from Jam's auth-exempt `GET /admin/login-config`
(`{issuer, audience, client_id, scope}`), runs the device flow (prints a URL +
user code to approve in a browser), and caches the resulting operator token at
`~/.config/jam/{app}-admin-token.json` (mode `0600`).
An expired cache triggers a fresh `login` on the next verb.

`login` first reads the profile's cache for the sign-in it would make:
`{app}-admin-token.json`, or `{app}-participant-token.json` with `--participant`.
It keeps that sign-in, without running the device flow or calling Jam, when all of these hold:

* The cache holds a token, with a `sub`.
  A sign-in whose identity provider issues opaque access tokens has no `sub`, so it's never kept.
* Its `admin_url` is the Jam this `login` targets:
  `--admin-url`, else the profile's `admin-url`, else `http://127.0.0.1:8081`.
  The two compare equal after every trailing `/` is dropped from each.
  An empty `admin_url` is another Jam.
* Its `expiry` is at least 5 minutes away.
  A zero `expiry` never expires, so it always counts.

It then prints one line and exits 0:
`already logged in as <sub>; token expires <expiry>; use --force to log in again`,
with `participant` after `as` for a participant sign-in,
`<expiry>` in RFC 3339, and `never` for a zero `expiry`.
`--admin-url` is saved to the profile before the check, so the profile remembers the Jam either way.

Any other cache, or one that can't be read,
starts the device flow as before, and the new sign-in replaces it.
`--force` always starts the device flow.
The check reads only the cache, so a token Jam has stopped accepting, such as one revoked at the identity provider,
still counts as valid: sign in with `--force` to replace it.

`whoami` reads the profile's cached sign-ins, without calling Jam,
and prints one line for each it has: `operator` from `{app}-admin-token.json`
and `member` from `{app}-participant-token.json`
([collaboration](collaboration.md)), each with its `sub` and expiry,
and `expired` for one past it.
With neither, it says the profile isn't signed in and exits non-zero.

`login` against a Jam with no `operator-auth.oidc` exits cleanly (the
login-config endpoint returns 404 → "not OIDC-gated; no login required").

`login --participant` signs a collaborator in as a participant instead, for
studio SSH and sharing—see [collaboration](collaboration.md).

## How the admin token is resolved

Each admin verb picks its operator token in this precedence:

1. `--token <value>` flag,
2. `JAM_ADMIN_TOKEN` environment variable,
3. the cached login session for the `--app` profile.

A stale `JAM_ADMIN_TOKEN` in the environment **shadows** a fresh login
session—if a verb unexpectedly `401`s or `403`s right after a successful
`login`, check for a leftover environment variable (the command-line tool warns when the environment shadows a cached
session).

## App profiles (`settings.yml`, `--app`)

One machine often talks to several Jams (prod, a dev Jam, …). `settings.yml`
at `~/.config/jam/settings.yml` holds **named app profiles**, each with the
endpoints for one Jam:

```yaml
default:
  admin-url: https://jam.example.com
  base-url:  https://jam.example.com      # broker base, for the enroll snippet
dev-app:
  admin-url: http://127.0.0.1:8081
  base-url:  http://127.0.0.1:8080
```

* Every verb takes `--app <name>` (default `default`) to pick the profile; the
  token cache is per-app (`{app}-admin-token.json`).
* `--admin-url` overrides the profile's `admin-url` for one invocation; passing it
  to `login` **persists** it to the profile.
* `--base-url` (on `enroll`) overrides `base-url` for the printed snippet.

So `jam --app dev-app actors` lists the dev Jam's actors using the dev
profile's endpoint + cached token. The admin verbs themselves are documented in
[](roster.md) (RBAC + enrollment) and [kits](kits.md) (registry);
`destination` is in [](serve.md); the managed-cove verbs are in
[coves](coves.md).
