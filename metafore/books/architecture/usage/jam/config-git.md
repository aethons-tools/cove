---
summary: A Jam's configuration as a git repo — the file layout and file kinds, `config write|diff --dir`, replicating a Jam from its repo, and the config routes and upload limits. What a diff or apply plans is in config-plan.md.
read_when: You are writing a Jam's config into a repo for the first time, editing the repo's files by hand, standing up a replica, or uploading a tree to the config routes.
owns: the config repo layout and file kinds, the `jam config write|diff --dir` verbs, replicating a Jam, the `/admin/config/diff|export-tree` routes and their limits
prereqs: serve.md (layered serve configs, host keys); backup.md (how this differs from export/import)
tier: leaf
updated: 2026-12-11
---
# A Jam's configuration in git

A Jam's configuration is a directory of small YAML files in a git repo, which
you review and merge like code. **Config changes only by a commit** to the
repo the Jam follows: by hand, or on a branch in the admin console
([config-branches](config-branches.md)). Nothing changes it live: no admin
API or command-line verb writes config. Following the repo, and kits referenced by
their own source: [config-git-sources](config-git-sources.md). For a
one-file snapshot instead, see [backup](backup.md).

## Layout

```
jam.yml                          portable serve settings (see serve.md)
context.md                       Jam-wide session context
destinations/<n>.yml  model-specs/<n>.yml  users/<n>.yml  connections/<n>.yml
assistant-specs/<n>.yml          an assistant spec (see assistant-specs.adoc)
kits/<n>/kit.yml                 today's studio-kit format
kits/<n>/…                       the rest of its directory (Dockerfile, scripts…; modes 0644/0755)
kits/<n>.source.yml              or a reference to the kit's own git source
projects/<n>/project.yml  projects/<n>/context.md  projects/<n>/roles/<r>.yml
```

Other top-level files (README, `.git`) are ignored. Inside the known
directories anything else is refused (a `.yaml` extension: `use .yml`).

Every non-kit file starts `kind:` (`destination`, `model-spec`, `user`,
`connection`, `project`, `role`) and `version: 1`. Unknown fields are refused
(`users/bob.yml: unknown field "oidc"`); a `name:` must equal the filename.
Output of `config write` is deterministic (2-space YAML, sorted maps, members
and rooms). Every kind (and jam.yml) may carry `operator-notes:`, markdown for
operators only: [operator-notes.md](operator-notes.md).

```yaml
# users/bob.yml
kind: user
version: 1
logins: [bob@acme]
```

```yaml
# connections/acme.yml      service, not kind: (kind is the file kind)
kind: connection
version: 1
service: discord            # linear | discord | github | gitlab | cloudflare-access
cred: acme-bot              # a credential NAME, never a value
```

A connection's `service:` is its kind.
A `cloudflare-access` connection's credential holds a Cloudflare Access service token,
`<client id>:<client secret>`;
:mf-change[it only reads a project's team site (`team-site:`, [projects.md](projects.md#adding-listing-and-removing)),
so a room can't bind it.]{req=COV-877 id=12}

```yaml
# model-specs/fast.yml      harness-version, not version: (version is the file's)
kind: model-spec
version: 1
type: claude
harness-version: "2.1.0"
principal: {credential: anthropic}
```

```yaml
# projects/app/project.yml  members, rooms, escalation, chat-service, requisitioner
kind: project
version: 1
members: [{user: bob, delivery: [{service: discord, address: "bob#1"}]}]
rooms: [{key: ops, bindings: [{connection: acme, ref: ACME-1}]}]
```

```yaml
# projects/app/roles/ic.yml   a role's context is inline YAML: context: {core, leaves}
kind: role
version: 1
kit: app
scope: {destinations: [gh], ttl: 1h}
```

`context.md` (Jam and project) is optional YAML front matter holding
`leaves:` (`name`, `read-when`, `body`) followed by the core as the markdown
body; the core's trailing newlines are trimmed and one is written. A core
that opens with `---` and has no leaves is written after empty front matter
(`---` twice) so it reads back as the core. A CRLF core is written with LF (as it is read). A YAML string yaml.v3 would not read back as written (a leading newline or space on a multi-line value, a tab) is written double-quoted, so every value Jam accepts round-trips. After upgrading past this, a managed object whose canonical form changed (a re-quoted string, a CRLF core) plans as an `update` once.

Inline kits are `kits/<n>/kit.yml`, with path parents across `kits/` (`base: {kit: ../web-dev}`) rewritten to `name@vN`
on apply. An `@vN` is refused: in a role's `kit`, `<path>: kit <ref> pins a version; versions are per-Jam — name the kit`;
in a kit's `base.kit`, `kits/<n>/kit.yml: base.kit <ref> pins a version; versions are per-Jam — name the kit or use a path parent`. Versions written by `--dir` record provenance repo `local`, dir `kits/<name>` (from git: the config repo, dir, ref
and commit). A kit is written as its directory: every file of its current version at its mode, with a parent that is also in the tree written `../<parent>` in `kit.yml` (apply re-pins it). A write mirrors `kits/<n>/`: it removes every other file there that the directory's `.dockerignore` does not exclude (the exported one, else the directory's own: a regular file under 64 KiB, kept with what it excludes, or the dir is left alone); a `kits/<n>/` left beside `kits/<n>.source.yml` is refused as left over—remove it. A kit written as `kits/<n>.source.yml` loses its `kits/<n>/`, and back. A kit too big for the config upload limits is still written; apply it from a git source. A repo written by an older Jam (`base.context-dir` and `kits/<n>/context/`) is refused until a `config write`: [the upgrade step](kits-directory.md#stored-as-trees). Checkouts keep Git's file modes under any serve umask, so a tracked kit fetched before under
a non-022 umask gets one new version on its next sync.
`config write` renders a kit's parent as a path parent only when its pin equals the parent's current version (apply
re-pins to current). A kit the write includes (managed, or any with `--all`) pinned behind its in-tree parent fails the
write (409 on the route): `kit <child> pins <parent>@v<N> but <parent> is at v<M>; versions are per-Jam — build <child> on <parent> by name (its current version) before config write`.

**Never in the repo:** token hashes, actors, grants, OIDC identities, accounts, instances, intercom state, channel
membership, pool state, credential values, the legacy roster. The file types have no field for them.

## The verbs

All take `--app` (settings/token profile), `--admin-url` (overrides the app's settings) and `--token` (operator token; environment variable `JAM_ADMIN_TOKEN`).

| Command | Does |
| --- | --- |
| `config write <dir> [--all] [--force]` | Render managed objects (`--all`: every live one) into `<dir>`, plus `jam.yml` whenever the serve has a portable config; remove files of managed objects Jam no longer has. Refuses a `<dir>` outside a git working tree without `--force`. |
| `config diff --dir <path>` (or `--git`, or neither: the followed repo) | Plan the checkout against the Jam; writes nothing. Exit 1 on refusals. |
| `config sync\|status` | Apply the followed repo, and the follower's state: [config-git-sources](config-git-sources.md). |

Starting a repo: `config write --all` into a checkout once, `git diff`, commit
and push, point the serve config at it, and confirm the first apply
([config-git-sources](config-git-sources.md#following)). Afterwards edit
the files, `config diff --dir` to see the plan, commit and push: the follower
applies it within a minute. There is no apply of a checkout: `config apply`
and `config release` are gone.

What a diff or apply plans, its refusals, managed marks and the objects Jam keeps itself: [config-plan](config-plan.md).

## Replicating a Jam

Serve the replica with `--config jam.yml --config jam.local.yml` (portable
settings from the repo, host keys in the local file; see
[](serve-layering.md) for the overlay, host keys and the
`same | differs | absent | unknown` comparison `config diff` reports), supply
the credentials the destinations and connections name, point its `config:`
block at the same repo ([config-git-sources](config-git-sources.md)), and
confirm the first apply (`config sync`). People sign in again (OIDC identities
are not copied) and the seeded `claude-default` is adopted if identical to the
repo's, otherwise updated.

## Routes and limits

`config write|diff` call these (behind the `/admin/*` operator gate):

| Route | Does |
| --- | --- |
| `POST /admin/config/diff` | Plan an uploaded tree (`configtar` tar.gz body). |
| `GET /admin/config/export-tree?all=1` | Render the tree: `files`, `remove`, and `kits` (each `kits/<n>` directory's files: base64 `data`, `mode`; the writer mirrors the dir to them, an empty list to nothing but what its `.dockerignore` excludes: see [the layout](#layout)). A kit pinned behind its in-tree parent is 409. |

Uploads: `Content-Type: application/gzip` (any other type is 415, so a
browser's no-cors `text/plain` POST to a loopback admin port is refused;
`application/json` is a `{source}` body —
[config-git-sources](config-git-sources.md#routes)). Gzip body ≤ 16 MiB,
unpacked files ≤ 16 MiB, ≤ 2000 entries, and the decompressed tar stream
bounded (413 beyond any); regular files and directories only, no absolute
or `..` paths (400).
Audit: a `config applied` log entry (source, commit, counts, operator) plus
each object's usual `admin …` entry with `via=config`.
