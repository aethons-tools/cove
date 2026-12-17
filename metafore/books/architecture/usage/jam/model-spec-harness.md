---
summary: What a model-spec builds into a cove's image — the harness layer (exact CLI version + plugins, seeded and enabled, plus Claude Code's managed settings), which Claude settings are sandbox policy vs. claude-default preferences, its place in the image identity — and the one-time model-spec store migration (COV-242 version split, COV-245 claude-default preferences, and the every-startup scan clearing the removed destination oauth_beta flag (COV-241)).
read_when: You are changing a model-spec's version or plugins and want to know when coves get the new CLI/plugins, a plugin release left studios `image=stale` or failed a build with a moved commit, a plugin is missing or unexpectedly enabled in a cove, you need to know where a Claude setting (theme, remote control, permissions default, …) comes from in a cove, or Jam logged a model-spec migration warning after an upgrade.
owns: the model-spec → image harness layer (install, plugin seed and enablement, managed settings, rebuild timing), plugin releases (resolving each plugin to a commit, the check interval, and the seed's commit check), the managed-settings vs. preference classification, and the one-time model-spec store migration (marker, steps, rules, warnings)
prereqs: model-specs.md for the spec schema and validation
tier: leaf
updated: 2026-12-17
---
# Model-spec harness layer and migration

A spec's `type`, `version` and `claude.plugins` are **build inputs**, not
per-episode settings: they decide the image's harness layer.

## The harness layer

The image's harness layer—between the kit base and the sealed hardening
([OVERVIEW](../../OVERVIEW.md#how-the-build-context-is-assembled))—installs the
command-line tool with the native installer at exactly `version` and pre-seeds the plugins
(marketplace added, plugins installed at build, folded into `/agent-data`). The
raise resolves the role's spec **before** the kit image, whose build-digest
includes them ([kits](kits.md))—so changing `version` or `plugins` builds a
new image at each role's next raise, and a running cove keeps its image. No
spec delivered = claude-default's install. **Enablement follows the spec, too:**
the seed enables exactly the installed plugins in the first-boot user settings
(for interactive sessions), and each episode's `--settings` enables the spec's
plugins ([What a cove applies](model-specs.md#what-a-cove-applies)); the managed settings enable none. `plugins: []`
installs and enables nothing, so nothing is auto-installed at runtime.

**An upgraded session gets the new image's plugins (COV-745).** The seed
reaches `/agent-data` whole only on first boot, so a standing session upgraded
in place would keep its first image's plugins. Instead, each start of
jam-studio-agent (`internal/pluginsync`, as the agent, before any `claude`
runs) merges the image seed's plugin set into the volume: each plugin cache
version and marketplace clone the image ships replaces the volume's copy, the
image's entries in `installed_plugins.json` and `known_marketplaces.json`
replace the volume's (other entries stay, and `installed_plugins.json` takes
the image's `version`), and `settings.json` gains each
image plugin missing from `enabledPlugins` and the image's
`extraKnownMarketplaces` entries. Every other setting, the login, and history
stay; a rewritten file keeps its key order and its `<`, `>` and `&` as written. A plugin the user set to `false` stays off. A stamp of the image's
registries (`plugins/.jam-image-plugins`) makes a start on an unchanged image a
no-op. A merge failure, such as an unparseable `settings.json`, is logged and
leaves that file as it was. The merge only adds: a plugin removed from the
spec stays in an upgraded volume.

### Plugin releases

A plugin id such as `protophor@aethons-tools` names a plugin, not a revision of it,
so Jam resolves each plugin a model-spec names to a commit,
and the image's build digest includes those commits.
When the commit a plugin resolves to changes,
every studio whose model-spec names that plugin shows `image=stale`.
Nothing upgrades the studio on its own:
an operator [upgrades](standing-upgrade.md) it.

Jam resolves the plugins in two steps, in process with go-git and plain HTTP
(the Jam host has no git binary), on the Jam host's network:

1. For each marketplace, Jam lists the marketplace repository's refs
(one request, like `git ls-remote`) for the tip of its default branch.
When that tip has moved since Jam last read it,
Jam reads the marketplace's `.claude-plugin/marketplace.json` at the tip:
for a marketplace on GitHub, with one request to `raw.githubusercontent.com`;
for one on another host, from a shallow clone (depth 1) that Jam keeps only in memory.
2. For each plugin, Jam reads the plugin's `source` in that file:
   * A source that names a repository (`github`, `url`, or `git-subdir`) resolves to its `sha` when it pins one.
     Otherwise, it resolves to the commit its `ref` names,
     or to the tip of the repository's default branch when it has no `ref`,
     from a listing of the repository's refs.
     `protophor@aethons-tools` is this kind:
     its source is the `plugin/` folder at the `plugin` branch of `aethons-tools/protophor`
     ([](../../protophor-plugin.md)),
     so it resolves to the tip of that branch.
   * A source that's a path in the marketplace repository resolves to the marketplace's tip.
     Every commit to the marketplace's default branch changes that tip,
     so the studios that use such a plugin show `image=stale` after any commit to the marketplace,
     even when the plugin didn't change.
   * Any other source, such as `npm`, names no git repository, so Jam can't resolve it:
     the plugin adds no commit to the digest, and each check logs a warning that names it.

So each check costs one ref listing per marketplace,
and a read of `marketplace.json` when the marketplace's tip has moved;
and one ref listing per plugin whose source names a repository and pins no `sha`.

The check needs outbound HTTPS from the Jam host
to `github.com`, to `raw.githubusercontent.com`,
and to any other host a plugin's source names.
Jam sends no credential, so every repository must be public.
When a host doesn't answer or a repository is private,
the check skips each plugin it can't resolve:
the plugin keeps its last resolution,
and Jam logs a warning that names the plugin and the reason.
Studios that use the plugin don't show `image=stale` for its releases until the check resolves it again.
The commit a plugin resolves to is the one Claude Code records as the plugin's `gitCommitSha` in `installed_plugins.json`.

Jam stores each plugin's latest resolution, so a restart keeps it,
and resolves every plugin again each `runtime.plugin-check-interval`
([](coves.md#tuning-the-supervisor-runtime)).
A raise, an image status, and a build all use the stored resolution.
An [upgrade request](standing-upgrade.md#the-requests) also resolves its session's plugins again.
When Jam can't resolve a plugin,
because its repository doesn't answer or its marketplace no longer lists it,
the plugin keeps its last resolution,
and Jam logs a warning that names the plugin.
A plugin Jam has never resolved adds no commit to the digest.

`claude plugin install` installs a plugin's current commit and can't be told which one,
so the plugin seed checks what it installed:
after the install, it compares each plugin's `gitCommitSha` with the stored commit.
A plugin that moved between the check and the build fails the build,
with a message that names the plugin and both commits.
Jam then resolves that plugin again,
so the next attempt builds the new commit.
A plugin Jam has never resolved isn't checked.

:::note
The first resolution after this change ships adds commits to every image's digest,
so every studio shows `image=stale` once.
:::

## Managed settings vs. preferences (COV-245)

Claude Code's **managed settings** (`/etc/claude-code/managed-settings.json`,
root-owned `0644`; payload `internal/harnessinstall/payload/claude/`) are
installed by the harness layer's `claude` stage, not the sealed hardening layer:
they are Claude-specific. A kit still cannot override them—the harness stage
builds on top of the kit base and only hardening follows. They hold *only
sandbox-wide policy*, which outranks any `--settings` or user setting:

| Key | Why it is policy |
| --- | --- |
| `autoUpdates: false`, `env.DISABLE_AUTOUPDATER`/`DISABLE_UPDATES` | A command-line tool change is a spec `version` edit + rebuild, never a self-update. |
| `disableRemoteControl: false`, `remoteControlAtStartup: true` | How sessions are reachable—a sandbox decision. |
| `skipDangerousModePermissionPrompt`, `bypassPermissionsModeAccepted` | The one-time bypass acceptance, so no session stalls on the prompt. |
| `disableAutoMode: "disable"` | Which permission modes exist is permission policy (`policy.mode` never offers auto). |
| `permissions.defaultMode: bypassPermissions` | For **interactive** sessions (a `claude` run without the harness `argv`, for example over SSH into a studio). A Jam episode's `--dangerously-skip-permissions` / `--permission-mode` flag outranks it ([](model-spec-policy.md)). |

Model-specs may not set these keys ([validation](model-specs.md#validation)).

The **preferences** the managed settings used to force—`agentPushNotifEnabled`,
`alwaysThinkingEnabled`, `disableAgentView` (it only hides a UI view),
`inputNeededNotifEnabled`, `prefersReducedMotion`, `showThinkingSummaries`,
`showTurnDuration`, `spinnerTipsEnabled: false`, `theme: dark`
(`modelspec.DefaultClaudeSettings`, the one source)—are now a **baseline**:
the `claude` stage renders them at build and merges them _under_ the first-boot
seed `settings.json` (`merge-baseline-settings.sh`, after the plugin seed), so
every session starts from them—interactive or headless, with any spec or
none, on any kit base. claude-default also carries them as its
`claude.settings`, explicitly.

### Where a Claude setting comes from (highest wins)

1. **Managed settings**—the preceding sandbox policy; nothing overrides it.
2. **Session flags**—a Jam episode's permission flags and `--settings` file:
the spec's `claude.settings` plus its plugin enablement.
3. Project settings in the repo being worked on (Claude Code's own rules).
4. **User settings** (`/agent-data/settings.json`, seeded on a fresh state
volume): the base image's `settings.json` and the plugin seed's enablement,
over the **baseline preferences**, which are lowest.

Stage order is command-line tool → plugin seed → baseline → managed settings, each its own
`COPY`/`RUN` layer: the seed's build-time `claude plugin` commands never run
under the managed update controls, and editing one layer's input never re-runs
the network-bound seed.

## The one-time migration

A one-time store migration, recorded by a schema marker
(`jam_settings` key `model_spec_schema`, now `2`), runs at the first
`jam serve` startup after an upgrade—and on [import](backup.md) of a
backup taken before it—applying each step the marker has not recorded, so no
step ever re-runs (an operator's later edits are never undone).

**Step 1 (COV-242, the version split)** rewrites **every** stored spec:

* a non-exact `version` becomes `DefaultClaudeVersion`; the old range is kept as
`version-constraint` when it admits the pin (`>=2.0.0`, `2.x`, `*`), so coves
on images built before the upgrade keep passing their check. A range that
doesn't (`2.0.x`, `>=3.0.0`) becomes the pin, with a WARN naming the spec;
* plugin ids that are malformed or name an unknown marketplace are dropped
(WARN naming the spec and plugin), as are `enabledPlugins` /
`extraKnownMarketplaces` in `claude.settings`;
* a spec left with no plugins gets claude-default's—every image carried them
before. After the marker, an explicit `plugins: []` is kept as written.

**Step 2 (COV-245, settings)** rewrites `claude.settings`:

* every spec drops the managed sandbox-policy keys Jam now refuses
(`autoUpdates`, `disableRemoteControl`, `remoteControlAtStartup`,
`skipDangerousModePermissionPrompt`, `bypassPermissionsModeAccepted`,
`disableAutoMode`), each with a WARN naming the spec and key—so stored
specs stay updatable and old backups importable;
* a stored `claude-default` gains each
[baseline preference](#managed-settings-vs-preferences-cov-245) key it
lacks; a value the operator already set (say `theme: light`) is kept.

### The legacy `oauth_beta` scan

Not a marker step: at **every** `jam serve` startup (and on every
[import](backup.md)) Jam scans the destinations for the removed `oauth_beta`
flag (COV-241)—stored rows and backups keep loading it, and an older binary
may still write it during a rolling deploy. Each flag is cleared (the serve log
names the destinations). A pool-backed destination needs nothing more: the
broker adds the beta for every [pool credential](pool.md#the-oauth-20-beta). For a
flagged destination with another credential, every spec whose principal is that
credential gains `{name: anthropic-beta, ensure-list-item: oauth-2025-04-20}`—
appended after its rules (the flag applied last), never duplicated; a spec
already at 16 rules gets a WARN instead. (The scan doesn't know the pool's
`cred-name`: a spec naming it literally gets a redundant rule—harmless.)
