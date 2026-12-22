---
summary: How Jam resolves each plugin a model-spec names to a commit, so a plugin release marks studios `image=stale` — the two-step resolution, the network it needs, the stored resolution and check interval, and the plugin seed's commit check.
read_when: A plugin release left studios `image=stale` or didn't, a build failed with a plugin's moved commit, Jam logged a warning that it couldn't resolve a plugin, or you need what the Jam host must reach to resolve plugins.
owns: plugin releases (resolving each plugin to a commit, the network and credentials it needs, the stored resolution, the check interval, and the seed's commit check)
prereqs: model-spec-harness.md for the harness layer that installs the plugins
tier: leaf
updated: 2026-12-18
---

# Plugin releases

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
When a host doesn't answer, a repository is private,
or a marketplace no longer lists a plugin,
the check skips each plugin it can't resolve:
the plugin keeps its last resolution,
and Jam logs a warning that names the plugin and the reason.
Studios that use the plugin don't show `image=stale` for its releases until the check resolves it again.
The store refuses a resolved commit that isn't 40 lowercase hex characters:
the plugin keeps its last resolution, and Jam logs a warning that names it.
The commit a plugin resolves to is the one Claude Code records as the plugin's `gitCommitSha` in `installed_plugins.json`.

Jam stores each plugin's latest resolution, so a restart keeps it,
and resolves every plugin again each `runtime.plugin-check-interval`
([](coves.md#tuning-the-supervisor-runtime)).
A raise, an image status, and a build all use the stored resolution.
An [upgrade request](standing-upgrade.md#the-requests) also resolves its session's plugins again.
A plugin Jam has never resolved adds no commit to the digest.

`claude plugin install` installs a plugin's current commit and can't be told which one,
so the plugin seed checks what it installed:
after the install, it compares each plugin's `gitCommitSha` with the stored commit.
A plugin that moved between the check and the build fails the build,
with a message that names the plugin and both commits.
Jam then resolves that plugin again,
so the next attempt builds the new commit.
A plugin Jam has never resolved isn't checked.
A moved line for a plugin the harness doesn't pin is ignored, and Jam logs a warning that names it.

:::note
The first resolution after this change ships adds commits to every image's digest,
so every studio shows `image=stale` once.
:::
