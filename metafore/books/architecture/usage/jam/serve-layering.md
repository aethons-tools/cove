---
summary: "`jam serve --config` repeated — how several serve-config files merge, the host keys the first (repo-owned) file may only set as defaults, the check of the merged config, and how `config diff` compares the repo's `jam.yml`, including host-key defaults, with the running config."
read_when: You run `jam serve` with more than one `--config`, serve refused a merged config that lacks a required key or refused a host key in the first file, or a `config diff` of `jam.yml` says `differs (restart to apply)`.
owns: the layered `--config` overlay, the host-key table, the merged-config check, and the `jam.yml` diff states
prereqs: serve.md for the serve-config keys; config-git.md for the config repo layout
tier: leaf
updated: 2026-12-13
---
# Layering serve configs

`--config` is repeatable: `jam serve --config jam.yml --config jam.local.yml`.
Files merge in order—maps merge by key, scalars and lists replace—so a
later file overrides an earlier one. One `--config` behaves as before.

The first file is the portable, repo-owned one (a Jam's `jam.yml`); per-host settings belong in a later file.
The first file may leave a **host key** out, or set it as a default that a later file overrides
(for example, `listen: 127.0.0.1:8080`, for the hosts whose `jam.local.yml` doesn't set one).
Two host keys stay refused in the first file:
`dev-identity`, because a default would turn sign-in without a login on for every host that doesn't override it,
and `config`, because the repo it names can't also carry it.
Serve refuses them at start when it reads two or more files, and `config diff` and a config-repo apply refuse them in `jam.yml`.
`ui-origins` may have a default, such as the Jam's production UI origin;
a host that is reached at another origin sets its own list.
The refusal names the file and the key:
`jam.yml: dev-identity is a host key that only a later file may set`.

Serve checks the config once every file is merged, never one file alone,
so a key the key table marks required ([serve](serve.md#the-serve-config)) may come from any file,
and a block may be split across files as long as the merged block has its required fields (`ssh.ca-cred`, `previews.domain`).

A required key that no file sets refuses the start with an error that names the key and every file read:
`store-postgres is required; it is unset or empty after reading jam.yml, jam.local.yml`.

| Host key | Why it is per-host |
| --- | --- |
| `listen`, `admin-listen` | bind addresses |
| `ui-hosts`, `ui-origins` | host names the UI is reached by |
| `dev-identity` | local-only sign-in |
| `tls`, `admin-tls`, `previews.tls`, `destinations.tls` | certificate files on this host |
| `store-postgres` | this host's database |
| `state-dir`, `credentials-file`, `secret-stores`, `pool.store` | paths on this host (a `file` store's `path`) |
| `config` | the repo it names can't also carry it |

The config diff compares the repo's `jam.yml` with the merged
config of the running serve, minus the host keys a later file on that host sets: `same`, `differs (restart to apply)` with dotted key
paths, `absent` (no `jam.yml`) or `unknown` (no running serve config).
The `config` verbs and the repo layout are in [config-git](config-git.md).

A host-key default in `jam.yml` counts when the running serve uses it, that is, when no later file on that host overrides the key:
changing a `listen` default reports `differs (restart to apply)` on a host that uses the default and `same` on one that sets its own `listen`.
