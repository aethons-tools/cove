---
summary: The Project lifecycle on a Jam — a project as `projects/<name>/project.yml` in the config repo and its settings (`repos:`, `docs-site:`, `books:`), `jam project list`, the rule that roles, grants, members, escalation and chat service may only name an existing project, the `default` exception, removal and tombstones, and how pre-existing data is backfilled.
read_when: You are starting a new project on a Jam, setting its `repos:`, `docs-site:`, or `books:` (who may import, write, review, and approve its books, and their generated copies), a grant or a config plan failed with "project not found", you want to delete or rename a project, or you upgraded a Jam whose projects used to exist only as names.
owns: the Project lifecycle — adding, listing, renaming and removing a project, tombstones, existence enforcement, the default-project exception, the in-use refusal, and the upgrade backfill — and the keys of `project.yml` and the plan's checks on them. Does NOT own what the `books:` settings mean (books.md, books-lifecycle.md, and books-copy.md).
prereqs: roster.md for what Roles and Grants are; operators.md for the admin-client flags
tier: leaf
updated: 2026-12-22
---

# Projects

A **Project** is a first-class record on a Jam: you create it before anything
can live in it, and you can remove it only once nothing references it. It is
the top of the config tree: it owns its [roster](comms-addressing.md),
[escalation policy](escalation.md) and [chat service](discord.md), and every
[Role and Grant](roster.md) is keyed by it. Each project has an id (`prj_…`):
roles, grants, sessions and the allocation ledger refer to it by that id, so
you name it by name everywhere you type it (the config repo, the command line, the admin API,
the UI), and those show names back.

## Adding, listing, and removing

A project is a directory in the config repo, `projects/<name>/` with its
`project.yml` (members, rooms, escalation, chat service, its
[`requisitioner` block](requisitioner-config.md), and its `repos:`), its `context.md` and
its `roles/` ([config-git](config-git.md#layout)). It changes only by a
commit: by hand, or on a branch in the admin console (Config › Projects,
**New project**, and each project's pages: [](ui-projects.md);
[config-branches](config-branches.md)). A project's goals and resources for
its sessions are its `context.md` ([](session-context-authoring.md)).

```
jam project list          # every project, one per line
```

`repos:` lists the project's GitHub repositories, first the default,
each as `{repo: owner/name, connection: <a github connection>}`:
a [session assistant](session-assistant-links.md#the-link-map) links pull requests and code paths only into them,
checking each link with the connection's credential,
and a bare `#813` resolves as [bare numbers](session-assistant-links.md) says.
It is optional; the plan refuses an entry whose `repo` isn't `owner/name`
or whose `connection` isn't a `github` connection,
and a connection a repo names can't be deleted.
`docs-site:` is the optional base URL of the project's book site,
which the assistant links book pages into; without it, it links no pages.
`books:` holds the project's books settings:
`importers`, the roles whose sessions may import its books ([books](books.md#the-import));
`writers`, `reviewer`, and `approvers` ([books-lifecycle](books-lifecycle.md#who-may-do-what));
and `copies` ([books-copy](books-copy.md#settings)).
The plan refuses a role that isn't one of the project's,
an approver who isn't a member of it,
a copy's `repo` that isn't one of its `repos:`,
and a copy's `path` that isn't a clean relative path.
An admin edits it in the console, in the project's **Books** page.
:mf-change[Jam ignores a `team-site:` key, and the plan warns about it.]{req=COV-938 id=9}

Its admin-client flags: [](operators.md).

## Existence is enforced

Everything project-scoped names a project that must already exist: a role,
a member, a room, escalation and chat service (in the repo, the project's own
directory), and a `grant` or `enroll`. Naming an unknown project fails (a
plan names it, `project <name> is not in the repo or Jam`; a grant answers HTTP
**404**). Nothing is created as a side effect.

**The `default` exception.** The `default` project (also what an omitted
`--project` means) is created by the first write that names it. That way a
zero-config, single-project Jam keeps working without adding it to the repo.

**Removal.** Removing a managed project's directory deletes it; the plan
refuses (`cannot delete project acme: …`) while something still uses it:
live instances, grants into it, standing sessions, roles the repo doesn't
manage ([config-plan](config-plan.md) has the full guard). End those
first (`ungrant`/`revoke` for grants).
The project's escalation and chat service go with it, and its rooms and other
channels are archived (their history stays readable). A removed project is a
**tombstone**: its id still resolves (shown as "acme (removed)") and its name
is free—a project created under it later is a new project that inherits
nothing.

**Rename.** A project's name is its directory: moving `projects/acme/` to
`projects/apex/` is a delete of `acme` and a create of `apex`, a new project
with a new id, under the preceding removal rules. The admin console's **Rename** on
a branch commits the same move. _Update anything that names the project by
name_ too: a serve config's `runtime.requisitioner.project`, a
`dev-identity`'s deprecated `{project, human}` form, and scripts.

## Admin API

| Route | Result |
| - | - |
| `GET /admin/projects` | **200** a sorted JSON array of project names. |

## Upgrading an existing Jam

Before this change a project existed only as a string on a role or grant. On
upgrade every such name gets an empty project record, so nothing dangles:

* **Postgres** (`store-postgres`): migration `0003` inserts the missing
  `projects` rows from `roles` and actor grants, then adds a foreign key from
  `roles.project` to `projects.name`. Grants live inside the actor document, so
  the store enforces their project reference itself.
* **`jam import`**: an older backup whose roles or grants name projects it
  has no record for gets the same empty records (see [backup](backup.md)).
