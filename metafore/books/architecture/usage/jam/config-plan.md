---
summary: The plan that `config diff` prints and a config apply carries out — its actions (the repo always wins), its refusals, warnings and order, managed marks, and the objects Jam keeps itself.
read_when: A config diff, sync or merge refused, updated, deleted or listed something unmanaged and you want to know why, or you need to know what a managed mark is or which objects Jam creates itself.
owns: the plan actions, refusals and warnings, the apply order, managed marks, unmanaged objects and Jam's own ensures
prereqs: config-git.md for the repo layout and the `config` verbs
tier: leaf
updated: 2026-12-21
---

# The config plan

`config diff` prints a **plan**—one action per object, from the config repo against the Jam—and each apply of the followed repo carries one out ([config-git](config-git.md)).

A kit's plan entry compares its `kit.yml` and its file list (mode, size, sha256, path).
Printed as `action  kind name`, then `forget  kind name  (mark only)` lines, `N unchanged`, `unmanaged: …`,
`serve-config: …`, a `warnings:` block, and a `refused:` block (each warning or refusal indented).
An update prints what it overwrites under its line: a kit its version diff (`kit.yml` lines, then the files; same tree, other source: the listing diff, its `# source:` line), any other kind a compact line diff (`--- jam` / `pass:c[+++ repo]`). A delete prints `jam:` and `repo:` blocks, its repo side `(not in the repo)`. The Config page shows the same.

**The repo always wins.** An object the repo holds is applied over Jam's copy,
whether or not it is managed and whatever was changed in Jam since its mark.

| Action | Meaning |
| - | - |
| `create` / `update` | In the repo, absent / different in Jam (managed or not). A managed mark whose object is gone from Jam and present in the repo is a `create`; absent from both, it is a `forget`. |
| `forget` | A managed mark whose object is gone from Jam and the repo: apply removes the mark only, so a later unmanaged object of that name stays untouched. Counted as a change (`N forgotten`). |
| `adopt` | An unmanaged Jam object identical to the repo's: marked managed, nothing written. A kit tracking the very repo, dir and ref its `kits/<n>.source.yml` names is adopted too (its ref moved since Jam synced: an `update`, a new version at the fetched commit). |
| `delete` | Managed, no longer in the repo. Subject to the guards below. |
| `unchanged` / `unmanaged` | Nothing to do / live but not in the repo: never touched, never deleted. |

Refusal texts (any one blocks the whole apply; nothing is written):

* `<file>: <error>`: a file that does not load or validate, located at its path.
* `cannot delete <kind> <name>: <reason>`, guarding: a role with a live
  instance; a kit a role binds (`role app/ic binds it`) or another kit builds
  on; a model spec a role resolves to; a user who owns a live personal
  session, is named in a remaining escalation tier, or is a _member of any
  project_ (managed or not); a project with live instances, unremoved
  members, unmanaged roles, standing sessions, or grants, or one a repo
  project's `accept-sessions-from` still lists (`project app accepts sessions
  from it`); a connection with
  accounts, a binding, or a chat service.

Warnings name what the plan ignores in the repo; none blocks the apply, and they are not in the plan's digest.
The Config page shows them over the plan, and Apply stays.
The one warning is `<file>: team-site: is ignored: …`, for a `project.yml` that still has the retired `team-site:` key, whatever it holds (null included).

Order: creates/updates run users, connections → destinations, model specs →
kits (parents first) → projects → roles → Jam context; deletes the reverse.
Loading, planning and validation precede the single `Store.ApplyConfig`
write, so a failure writes nothing.

**Managed marks** record which objects the repo owns (kind + name; a role is
`<project>/<role>`; the Jam context is `jam`) and the commit. They are
bookkeeping: an apply deletes only objects it once created, and the marks say
which. They live in the Jam, not the repo, and are **not** part of `jam export`
([backup](backup.md)): a restored Jam starts with none, and its next apply
adopts identical objects. Errors are file-located and never echo credential
values or unvalidated text (a type error is `line N: a value has the wrong type`).

## Objects Jam keeps itself

With no live edits, an unmanaged object is one Jam created itself or one left
from before the Jam followed a repo. Unmanaged objects the repo doesn't hold
are never deleted: the default studio kit, the seeded `claude-default` model
spec, the requisitioner's default project, the relay's author connections.
Jam's own startup ensures skip an object the repo manages, so they never edit
it: commit the repo's copy instead. If the repo deletes the default model spec
or the requisitioner's default project, serve recreates it, unmanaged, at its
next start, and a grant or enrollment naming the default project recreates
that project too; once the repo holds it again, the next apply adopts it.
