---
summary: The Jam admin console's Kits table and a kit's page (/app/admin/config/kits/<name>)—the New kit and Import from git forms, the version rail, version diffs and Pin, what a viewed version shows, Built on and Effective for a chained kit, the Source card and Versions table, Push new version, Used by and Delete.
read_when: You are viewing or changing a kit in the admin console—its versions, a diff between two, pinning, its tracked git source (Sync, Untrack, Track…), the merged chain of a kit built on a parent, pushing a new version, or why Delete is disabled.
owns: the Kits table and the kit detail page (version rail, diffs, pinning, viewed-version contents, Built on/Effective, Source card, Versions table, push form, Used by, Delete)
prereqs: ui-pages.md for how entity pages edit (branches, create-only lists); kits.md for the kit schema and versioning; kits-inheritance.md for chained kits; kits-git.md for git sources
tier: leaf
updated: 2026-11-14
---

# Admin UI kit pages

Each kit name in the Kits table (`/app/admin/config/kits`) links to `/app/admin/config/kits/<name>`. The table shows the
current version (of how many), the current version's base kind and egress count,
and how many roles raise it (for `default`, that includes roles with no kit
set). A kit built on a parent shows `kit: <parent>[@vN]` as its base. A kit
whose current version won't parse is marked **invalid**. The **New kit** form
takes a name and studio-kit YAML and validates it as a kit in the config repo
([kits](kits.md)); an existing name is refused—push new versions on the
kit's page. **Import from git** takes `<repo>[//<dir>]@<ref>` and an optional
name and imports the kit as a new version, then opens its page. Its _Track this
source_ box (on by default) also tracks the source, like `kit track`; clear
it for a one-off `kit import`.

The page has a **version rail**—every version with its short build digest
(versions sharing one reuse one image), **Pin** to make an older or newer version current (only on a branch, where it commits the pinned version's files), and links to diff a version against its predecessor or
against current. `?v=N` views a version; `?v=N&diff=M` adds a line diff of the
two versions' YAML (long unchanged runs collapsed) and says whether the build
digest changed—that is, whether that version builds a new image.

For the viewed version it shows the base (image ref, `Dockerfile`, or the
blessed default; `kit: <parent>` for a chained kit), the kit's files and its
`kit.yml` ([kits](kits.md#the-kit-verbs) has the table, the diff and
`&file=`), egress with the effective ceiling and anything excluded (COV-208),
build arguments, secret demands (name + description; never values), the prompt, the
build digest, and its `kit.yml` as stored, with **Copy**. A stored version that isn't a valid
studio kit (a pre-studio row) shows its parse error and raw text instead. A
packed context left in its `base` is masked as `«packed context, not shown»`,
with a note preceding the push form to remove it before pushing; a text the page
cannot analyse (not one plain YAML document: anchors, aliases, and merge keys
count against it) that mentions a context is not shown at all, and the page says to get it with `jam config write`. A broken version,
one the migration to trees could not convert, shows its migration error.

A kit built on a parent kit ([kits-inheritance](kits-inheritance.md)) also
shows **Built on**—each parent, root first, linked to its page with the
version it resolves to and whether the kit follows the parent's current version
or pins one—and an **Effective** card: the chain merged (egress union and
ceiling, MCP servers, build arguments, secret demands, notes, joined prompt), that is,
what a role binding the kit gets. An unchained kit has neither. A chain that
doesn't resolve (a missing or invalid parent, a cycle) shows the reason in a
banner instead. Built on and Effective describe the viewed version; Used by and
Delete (below) reflect each kit's current version.

The **Source** card shows the tracked git source—repo (linked when `https`),
dir, ref and the last synced commit (12 chars, linked on github.com and
GitLab hosts)—with **Sync** and **Untrack** (versions are kept), or a
**Track…** form when the kit has none. It also notes a
[kit set](kits-path-parents.md#where-a-set-shows). The **Versions** table lists
each version's push time, source, and commit. The import, track, sync, and
untrack controls need the git fetcher (always present in `jam serve`),
turn off their button while the fetch runs, and follow the admin API's rules and
errors ([kits-git](kits-git.md)); without one the page only shows
provenance.
Import, track, sync, and untrack act on the live Jam even on a branch:
they are not branch commits (`branchLive` in `adminui/branches.go`).

**Push new version** is pre-filled with the viewed version's full YAML; pushing
makes a new current version, or reports the kit unchanged when it equals
current. **Used by** links the roles that raise the kit and the kits whose
current version builds on it (follows or pinned). **Delete** is unavailable while
any role or kit uses the kit, and always for the built-in `default` kit (Jam
re-seeds it at serve start).

The kit's **Draft** section edits and publishes a draft: see [kits-drafts-ui](kits-drafts-ui.md).
