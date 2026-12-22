---
summary: Section index for operating `jam` — the durable central service that brokers a studio's credentials/egress, holds the actor roster (RBAC), and serves the kit registry.
read_when: You are running or administering a Jam service — standing it up, signing an operator in, deciding who can reach what, or registering kits — and need the map of its operator docs.
owns: the map of the jam operator/usage docs and how they relate
prereqs: ../../OVERVIEW.md for the studio image and its security model
tier: section
updated: 2026-12-22
---

# `jam`—operating the central service

`jam` is a **durable, always-on host service** that a fleet of hardened studios points at. It does three things for the studios it serves:

* **Brokers credentials + egress**—a studio reaches Anthropic and git through
  Jam with only a scoped _identity token_; Jam holds the real credentials
  and injects them. The high-value secrets live in Jam, never in the studio.
* **Holds the roster (RBAC)**—a top-level **Actor** (one identity + token) is
  granted **Role**s within **Project**s; a Role owns the security scope the broker
  enforces.
* **Serves the kit registry**—named, versioned kit definitions a Role can bind.

`jam` ships as one binary (minting is `jam mint`), released alongside
[`jam-colima`](../jam-colima/INDEX.md) for remote manager hosts: install
them with the one-command installer and keep them current with `jam update` (see
[installing the binaries](../../OVERVIEW.md#installing-the-binaries)).
Its command syntax is in the manual (`metafore/books/help/commands/jam/command-syntax.md`).

This is the _how to run and administer it_ layer.
For _why_ it's built this way (threat model, the broker's boundary relocation, the
five pillars), see the design history:
[`../../superpowers/specs/2026-09-10-harbor-design.md`](https://github.com/aethons-tools/cove/blob/main/docs/superpowers/specs/2026-09-10-harbor-design.md).

## Which doc for which task

| Doc | Read when |
| - | - |
| [mint](mint.md) | You are supplying a credential that mints a token: a GitHub App installation token or an Anthropic WIF bearer. |
| [dispatch-runbook](dispatch-runbook.md) | You are standing up (or reproducing) a real Linear→studio dispatch loop end to end and want the ordered steps + the field gotchas (egress, cert-name, flat-vs-grouped labels), not the per-field reference. |
| [credentials](credentials.md) | You are supplying the real secrets a Jam brokers/uses—writing \~/.config/jam/credentials.yml, choosing value/command/global/mint per credential, or wiring credentials-file—and want the file format and the demand/supply split. For where the values come from (the credentials file or Google Secret Manager) read [secret-stores](secret-stores.md); for the Credentials page, [ui-credentials](ui-credentials.md). |
| [serve.md](serve.md) | Standing up the service: `jam serve`, the serve-config YAML (listen, TLS, `store-postgres`, `state-dir`, credentials, the subscription account pool) and its key table, the broker model, where studios run (Studio Managers), and the off-loopback exposure rule. |
| [serve-store](serve-store.md) | You are writing the `store-postgres` block, `serve` refused to start over the store or a removed storage key, you want a local Postgres to develop against, or you need to know how Jam caps concurrent sessions (the allocation ledger). |
| [serve-upgrades](serve-upgrades.md) | You are upgrading a Jam across the project-id or channel-log release, or one that moved the relay files into `state-dir`, and need the steps and what is lost if you skip one. |
| [serve-layering](serve-layering.md) | You run `jam serve` with more than one `--config`, serve refused a merged config that lacks a required key or refused a host key in the first file, or a `config diff` of `jam.yml` says `differs (restart to apply)`. |
| [destinations](destinations.md) | You are adding or changing a destination (route, upstream, `identity_in`/`apply`, `allow_paths`, `cred_name`), setting up the `destinations:` domain for subdomain endpoints, or a brokered request got 403/400/404 from the route or path rules. |
| [header-specs](header-specs.md) | Adding a destination whose upstream wants the credential in a header the presets don't cover (or bare in Authorization, like Linear), choosing an `identity_in`/`apply` preset, or debugging a 401 / wrong upstream auth header. |
| [destination-endpoints](destination-endpoints.md) | You are giving one service several addresses in one destination (an `endpoints:` list), a destination write or config plan was refused over an endpoint (a name, a clashing route, a reserved path, a subdomain), or you need to know which endpoint the broker picks for a host and path. |
| [destination-api](destination-api.md) | You are calling or changing /app/admin/api/destinations (the destination page's reads and writes), or a destination write from the admin UI was refused and you want to know which field the error names. |
| [destination-header-logging](destination-header-logging.md) | A brokered request fails auth and you need to see which identity header the studio sent or which credential and username Jam forwarded (redacted), or you are turning a destination's `log_headers_in`/`log_headers_out` on or off. |
| [connector](connector.md) | Adding a destination a studio needs client-side setup for (environment variables like GH_HOST, git routing), wondering why a studio has some ANTHROPIC\_\_\_/GH\_\_\_ variable, or wiring `gh` through Jam. |
| [vertex.md](vertex.md) | You want a role's coves to run Claude on Vertex AI under Jam (the GCP credential brokered as `exchange: gcp`, a path-guarded destination per region), are adding a Vertex region/project, or a Vertex cove gets 403 `path not allowed` / 502 `credential unavailable`. |
| [pool.md](pool.md) | Running coves on a subscription-OAuth account pool: identity→account binding + bearer injection, the broker's `oauth-2025-04-20` beta (replacing the removed `oauth_beta` / `--oauth-beta`), the `jam pool` verb, broker-owned token refresh, and the egress/rollout it needs. |
| [monitoring.md](monitoring.md) | You want to be alerted when Jam needs a human, are setting up `metrics:` or the deploy/monitoring bundle, or a condition on the Health tab / a Discord alert from Jam needs explaining. |
| [operators.md](operators.md) | Signing an operator in: `operator-auth.oidc`, `login`/`logout`/`whoami`, the `--token`/env fallback, and `settings.yml` app profiles (`--app`). |
| [projects.md](projects.md) | You are starting a new project on a Jam, setting its `repos:`, `docs-site:`, or `books:` (who may import, write, review, and approve its books, and their generated copies), a grant or a config plan failed with `project not found`, you want to delete or rename a project, or you upgraded a Jam whose projects used to exist only as names. |
| [roster.md](roster.md) | You are deciding who can reach what on a Jam—adding or changing a role (its scope, kit, allocation), granting roles to actors, enrolling a studio, viewing the roster, or revoking an identity. |
| [prompt-cache](prompt-cache.md) | You are building, configuring, or tuning a role's `cache` profile, checking why a session's cache writes are 5-minute or 1-hour writes, or why a waiting session was woken with `keep-warm` or `compact-due`, or compacted, before its cache went cold. |
| [role-egress](role-egress.md) | You are limiting or widening what a role's studios may reach on the network (`scope.egress`), a raise failed naming a domain outside the kit's ceiling, or a studio was torn down after egress re-apply failures. |
| [kits-index](kits-index.md) | You are adding, changing, building on, importing from git or editing a kit, or a kit write, import or raise was refused—the map of the kit docs. |
| [model-specs.md](model-specs.md) | You are authoring, listing, changing or deleting a model-spec, binding a role to one, a model-spec write or delete was refused, a cove failed its `claude` version check, you are bumping the harness command-line tool version or plugins, or you need to know which spec fields a cove actually applies and when an edit takes effect. |
| [model-spec-harness.md](model-spec-harness.md) | You are changing a model-spec's version or plugins and want to know when coves get them, a plugin is missing or unexpectedly enabled in a cove, you need to know where a Claude setting (theme, remote control, permissions default) comes from, or Jam logged a model-spec migration warning after an upgrade. |
| [plugin-releases.md](plugin-releases.md) | A plugin release left studios `image=stale` or didn't, a build failed with a plugin's moved commit, Jam logged a warning that it couldn't resolve a plugin, or you need what the Jam host must reach to resolve plugins. |
| [model-spec-policy.md](model-spec-policy.md) | You are setting a model-spec's policy.mode / allow / deny, or a cove's agent was denied (or allowed) a tool and you need the `claude` flags it ran with. |
| [model-spec-headers.md](model-spec-headers.md) | A model-spec's principal must send an extra upstream header (for example the `oauth-2025-04-20` beta for a subscription token outside the pool), a `principal.headers` write was refused, or a header rule isn't reaching the upstream. |
| [backup](backup.md) | Backing up or restoring a Jam's config (actors, roles, kits, destinations, model-specs, assistant-specs, projects) with `jam export`/`import`—the file's scope, the refuse-unless-empty restore, and the token-hash sensitivity note. |
| [config-git](config-git.md) | You are writing a Jam's config into a repo for the first time, editing the repo's files by hand, standing up a replica, or a config diff, sync, or merge refused, updated, or listed something unmanaged. |
| [config-plan](config-plan.md) | A config diff, sync or merge refused, updated, deleted or listed something unmanaged and you want to know why, or you need to know what a managed mark is. |
| [operator-notes.md](operator-notes.md) | You want to record why a config object exists or how to handle it, for other operators only; are wondering whether agents see an object's notes; or a notes edit, its plan op, or its console section behaves unexpectedly. |
| [config-branches](config-branches.md) | You want to change a Jam's config (add a role, edit a kit, a user, a project) in the admin console, are merging a branch or opening a PR, wondering why a save, merge or live write was refused (stale branch, conflict, checked-out branch, read-only), or changing the branch editor (the router, workspaces, `configrepo`). |
| [config-git-sources](config-git-sources.md) | You want a Jam to follow a config repo (on GitHub, GitLab, a local path or over SSH), or to know why it applied, or didn't apply, a commit; are confirming the first apply, running `config sync\|status\|diff --git`, are referencing a kit by its own git source (`kits/<name>.source.yml`), or a config sync or follow failed to fetch, refused a commit, or refused a host key. |
| [coves](coves.md) | You are raising/tearing down a managed studio, inspecting the runtime registry, need to know how a session whose studio died is recovered (re-raised with its state), tuning the supervisor's lease/reconcile timing, or running the cove-side Attach client (jam-studio-agent). |
| [coves-raise](coves-raise.md) | A raise on a Studio Manager failed or did something unexpected (egress refused, kit not ready, an image rebuilt), you are changing the raise sequence or kit-prepare protocol, or a live studio's egress differs from its role's. |
| [jam-studio-agent/](../jam-studio-agent/INDEX.md) | You are configuring or debugging the studio side: the Attach stream, agent episodes, and open episodes between turns. It's a section of its own. |
| [studio-managers.md](studio-managers.md) | You register, rotate or revoke a remote Studio Manager (`jam manager add\|list\|rotate\|revoke`, `runtime.studio-managers`), or debug a manager connection, its strays, a refused revoke, its reported memory/disk, or its activities (kit-prepare progress). |
| [container](container.md) | You run Jam from its container image (`ghcr.io/aethons-tools/jam`, the dev compose `jam` service), reach its admin API, decide what must persist, or point managers at it. |
| [inspect](inspect.md) | You want to see everything a studio (or a raise of a role now) is set up with—context files, egress, destinations, environment, model-spec, kit/image, seed, MCP, policy—or why a studio differs from its role: `role inspect`, `studio inspect --diff`, or an agent or role page's Setup section. |
| [session-context-authoring.md](session-context-authoring.md) | You want sessions of a role or project (or every session on the Jam) to know something at raise—rules, goals, repos—and need where it goes in the config repo, its format, limits, or API. |
| [session-context.md](session-context.md) | You are writing a kit prompt, debugging what a session was told at raise, or changing how session context is compiled or delivered. |
| [personal-sessions.md](personal-sessions.md) | You want your own session of a role: New session in the Inbox, linking your login (operators), the role's personal caps, `session request\|list\|release`, talking to it until you release it, and why it needs `store-postgres`. |
| [personal-idle-ladder](personal-idle-ladder.md) | Your personal session is nagging you or was reclaimed, you want to answer a nag with `keep`/`release`, or you are tuning a role's `idle-after`/`nag-every`/`reclaim-after`. |
| [standing-sessions.md](standing-sessions.md) | You want a role to have a permanent, named agent running (a standing teammate), or you are removing or resetting one, or a standing session keeps restarting / isn't coming up and you want to know why, or you need to know how a standing session reaches people. |
| [standing-upgrade](standing-upgrade.md) | A session of any kind (a ticket worker too) shows `image=stale` and you want it on the current image, or an upgrade is stuck `preparing`/`waiting-for-idle` or was refused. |
| [standing-state.md](standing-state.md) | You need to know what survives a session's restart, recovery or upgrade (every kind keeps state), where its conversation and workspace live (labeled volumes), why it did or didn't resume, or which volumes Jam may delete. |
| [collaboration](collaboration.md) | You want to SSH or point an IDE at an agent's studio, share a studio with a teammate, set a role's `collaborate` policy or the `ssh:` serve config, or a `jam ssh` connection was refused or timed out. |
| [collaboration-sharing](collaboration-sharing.md) | You want to let a teammate into an agent's studio (`studio share`), see who can reach it (`studio access`), remove a share, or an open SSH or preview connection was dropped. |
| [vscode.md](vscode.md) | You want to open an agent's session or studio in VS Code or VSCodium from the Jam app or a link, are installing, updating or signing in the Jam extension (`jam vscode install`, the update offer, `jam.url`, Sign In/Out), or it showed an error (host identification changed, participant sign-in missing, jam not found, can't SSH into, signed out). |
| [vscode-notifications](vscode-notifications.md) | You want VS Code or OS notifications from Jam, two windows (or none) notified, or no banners show on macOS or Linux. |
| [vscode-kits.md](vscode-kits.md) | You want to edit a kit's files in VS Code or VSCodium instead of the console, are choosing the branch the Kits view edits on, a kit save failed (`changed on the Jam`, `the draft is gone`), or a Build from VS Code failed. |
| [vscode-hub.md](vscode-hub.md) | You are using or changing the VS Code rail or hub, or using several Jams—a rail click or double-click, ▣, the needs-you badge, Jam: Open Hub, the Jam Hub launcher, conversation tabs, the hub's views, the pending handoff—or a click went to the wrong window. |
| [vscode-checklist.md](vscode-checklist.md) | You changed `web/vscode` or are cutting a release with it, and must build the `.vsix` or verify it by hand (VS Code can't run in CI). |
| [previews.md](previews.md) | You want to open or script against a studio preview, set up previews on a Jam (`previews:`, DNS, wildcard cert), run your own web IDE in a studio, or a preview link returns 404, 403, 502, or 504. |
| [requisitioner.md](requisitioner.md) | You are enabling Jam's always-on intake—raising a managed studio per ready unit of work its tracker adapter imports (Linear, GitHub Issues or GitLab Issues)—tuning its concurrency cap / poll interval, setting up tracker webhooks, or asking why a ready ticket wasn't raised (among the reasons, its parent unit's request is `draft` or `proposed`). |
| [requisitioner-trackers](requisitioner-trackers.md) | You are pointing a Requisitioner at a Linear team, a GitHub repository, or a GitLab project (states, blockers, keys, token), still run the old `runtime.requisitioner` serve block, or a READY issue without a `dispatch:` label wasn't raised. |
| [requisitioner-config.md](requisitioner-config.md) | You are writing a project's `requisitioner` block, setting `runtime.dispatch` or a connection's `webhook-cred`, a config plan refused a requisitioner block, or serve refused the old `runtime.requisitioner` beside a project's. |
| [signal-index](signal-index.md) | You are running Jam where GitHub or a tracker can't reach it, setting up the signal hub's `jam-hub` receiver, or working on the signal hub: the bus, its sources and consumers, the signal format and receiver, or setting it up on Google Cloud. |
| [ui-index](ui-index.md) | You are using, exposing or changing the Jam app in a browser—the `/app` login and routes, the admin console's pages, editing from the UI, attention badges, old links—the map of the UI docs. |
| [session-events.md](session-events.md) | You want to watch, audit, or export what a managed studio's agent did—the captured Claude Code event stream, its storage/retention config, redaction, and the export API. |
| [session-observe.md](session-observe.md) | You are building, configuring, or reviewing a role that reads other sessions (the optimizer): the `scope.observe` grant and the `/squawks/observe` endpoints and tools. |
| [comms-index](comms-index.md) | You are working on how sessions and people talk—the intercom tools, wake-on and turn end, the Jam app, addressing and members, names and short ids, push, Discord, whiteboards, attachments, asks, escalation—the map of those docs. |
| [books-requests](books-requests.md) | You are changing a request's format, the anchors, the hash, or Check in Jam (`internal/books/anchors`, `internal/books`), a finding is reported on a request or the map and you need what it means, or you need what makes a request `ready`. |
| [books-lifecycle](books-lifecycle.md) | You are changing how a request is created, edited, proposed, approved, applied, or removed in Jam, the editing tools or the books API's write routes, who may do which, or a request didn't apply when its pull request merged. |
| [books-copy](books-copy.md) | You are changing `book_export`, the manifest, or `jam books verify`, the gate fails `jam books verify`, a build pull request's manifest conflicts, you are setting up a book's generated copy, or cutting a project over. |
| [books-map](books-map.md) | You are drawing or changing a project's map, Check reports a map finding, you are changing `books.ParseMap` or the map tools (`map_read`, `map_edit`), or you need how a page's label matches a district. |
| [app-tokens](app-tokens.md) | You are signing a client (the VS Code extension) in to Jam with an app token—the consent/PKCE flow, lifetimes, operator standing, what a bearer may reach (a 400/401/403), the per-user cap—or revoking one. |
| [renamed-from-at.md](renamed-from-at.md) | You are upgrading from a release whose binaries were `at-jam`/`at-mint`/`at-studio-manager`, or you have a kit, script, environment variable, or path that still says `at-`, `cove-` or `harbor.cove`, and need the new name and the upgrade steps. |
| [renamed-from-harbor.md](renamed-from-harbor.md) | You have a kit, config, script, or environment variable that still says `harbor`, or saw a `deprecated name` warning, and need the new name and how long the old one keeps working. |
| [studio-kit-migration.md](studio-kit-migration.md) | Your `jam.yml` still sets `runtime.launcher` (or the old `install-manifest`), or a pre-existing full-kit registry row now fails `kit show`/resolution, and you need what to change. |
| [docker-in-sandbox](../jam-colima/docker-in-sandbox.md#prerequisite-install-sysbox-in-the-colima-vm-one-time) | You are preparing a Jam host's colima VM for `docker: true` kits—`jam-colima colima setup-docker` / `check-docker`. |

## The shape of a working Jam

1. **Run it**—write a serve config and start `jam serve` ([serve.md](serve.md)).
2. **Gate the admin API** (beyond loopback) and sign in ([operators.md](operators.md)).
3. **Point it at its config repo** ([config-git-sources](config-git-sources.md)): config
   changes only by a commit to it, by hand or on a branch ([config-branches](config-branches.md)).
4. **Commit the project** ([projects.md](projects.md)), **destinations, roles**, and **kits**
   ([kits](kits.md)), then **enroll** studios or grant roles ([roster.md](roster.md)).
5. **Raise managed studios** against a role and track them through the runtime
   registry ([coves](coves.md)).

Every admin verb (`destination`, `model-spec`, `project`, `role`, `grant`, `ungrant`, `actors`, `enroll`,
`revoke`, `kit`, `studio`, `session`, `standing`, `config`) is a thin client of the running Jam's admin API: it takes
`--app`/`--admin-url` to pick the target and `--token` (or a cached login) to
authenticate. That client story lives in [operators.md](operators.md); the
per-verb detail lives in the preceding docs.
