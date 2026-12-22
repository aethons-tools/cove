---
summary: "The comms target space and access-graph — kind-prefixed user:/session:/chat:/channel:/work:/worker: targets (human: and ticket: aliases), each naming a channel of the channel log; Scope.Addressing authz and its exemptions, send(to=…) delivery/reply semantics, and target discovery. A Project's members and rooms are in project-members.md."
read_when: You want a studio's agent to send to someone other than its own ticket (a named human or a channel), or you're granting/scoping who a studio may address.
owns: "the target space (user:<name|usr_id>/session:/chat:/channel:<name>/work:<key>/worker:<key> + globs; the human: and ticket: aliases) and which channel each names, the comms access-graph (Scope.Addressing/Override authz, 403 vs 404, 409 no-worker, the exemptions) and where a role's addressing is set, send(to=…) delivery/reply semantics, GET /squawks/targets + list_targets. Members and rooms are owned by project-members.md; Discord delivery profiles and reply attribution by discord.md"
prereqs: intercom.md for the /squawks endpoint and jam-studio-agent mcp delivery this extends; roster.md for the Role/Grant/Scope model Addressing plugs into
tier: leaf
updated: 2026-12-18
---

# Comms addressing (target space & access-graph)

A studio's `send` can reach
a **person** or another **session** (a `dm`),
a group of people and sessions (a `group`),
a **room**,
a unit of work's **log**,
or the unit's current **worker**—
each a channel of the [channel log](intercom.md#enabling-it)—gated by a _comms
access-graph_ that mirrors the broker's `Scope`/`Grant` model.

## The target space

A target is **kind-prefixed**, and names a channel:

| Target | Channel |
| - | - |
| `user:<name>` / `user:<usr_id>` | the `dm` between the session and that person |
| `session:<label>` / `session:<ses_id>` | the `dm` between the session and that session. The `<ses_id>` can be the session's short id, such as `session:ses_aa1032` ([ids](ids.md)); a short id resolves before a label, so no session label can look like one. A ticket session is reached like any other (no `ticket:` addressing needed); a label two live sessions share names neither, and a session naming itself names nothing (`404`). A session of another project is `session:<project>/<label>` or `session:<project>/<ses_id>` ([Sessions in other projects](#sessions-in-other-projects)). |
| `chat:<member>,<member>…` | the `dm` (one member) or `group` (more) of the session and exactly those members, each a `user:` or `session:` target |
| `channel:<name>` | the project's room of that name (post-only: the session doesn't join) |
| `work:<key>` / `work:<connection>/<key>` | that unit of work's log (its own is always allowed; another's is post-only); `ticket:` is an alias. A GitHub key is `owner/repo#<n>` (`work:acme/board#7`, or scoped `work:<connection>/acme/board#7`), any case or leading zeros naming one ticket; a malformed one is refused with `github ticket key must be owner/repo#<n>`. |
| `worker:<key>` | the `dm` between the session and the unit's current worker ([the channel log](intercom.md#enabling-it)). With no current worker (or no log yet), `409` with `{"error": "no-worker"}`; nothing is held for a later session. The worker addressing itself is `404`. |

A person must be a member of the conversation's project: the session's own, for a new one ([Sessions in other projects](#sessions-in-other-projects)). The same members are the
same `dm` or `group`, however they're listed, so `worker:` and `chat:session:` reach one `dm` per pair. `human:<name>`—the pre-registry form—is
still accepted and read as `user:`. A bare name with no known prefix is
**malformed** and always denied.

Addressing allow-lists (`Scope.Addressing`, below) are **glob-capable**, matched
with `path.Match`: `user:*` (any member), `channel:eng-*`
(channels by prefix), `*` (everything but sessions: `session:` needs its own glob). A person matches a glob by either form —
`user:<name>` or `user:<usr_id>`—so policy can name someone by id (rename-proof;
what Jam itself writes, for example a personal session's grant and migrated policy) or
by name. An id is matched only by that exact id, `user:*` or `*`—a name
pattern like `user:a*` never matches an id—so ids never widen a name glob. Globs match only within
their kind (`user:`, `channel:`, `ticket:`, `session:`); write each prefix you mean. A `session:` glob matches another project's session only when it names that project,
because `*` doesn't cross the `/`:
`session:*` matches the sessions of the sender's own project,
`session:jam/*` those of project `jam`,
and `session:*/*` every session of every project, the sender's own included.
`work:` and `worker:` have no globs of their own:
they match a role's `ticket:` globs,
so `ticket:ACME-*` allows `work:ACME-7` and `worker:ACME-7`.
For a GitHub ticket key, `*` also crosses its `/`: `ticket:*` and `*` reach every ticket, and `ticket:x/*` every ticket of owner `x`'s repos _or_ every ticket scoped to a connection named `x` (`ticket:x/<key>`). A GitHub ticket is matched by its canonical key only, and a glob's GitHub-shaped parts are canonical too (lowercased, `#<n>` without leading zeros): `ticket:Acme/*` reaches `acme/board#7`, while `ticket:acme/board#??` does not reach `acme/board#07` (that is `#7`)—so the spelling never changes the answer, and `ticket:` and `session:` agree. A malformed key with no `#` (`ticket:acme/board`) is no GitHub form, so `*` does not cross its `/`: it is denied (403) unless a glob covers it as written (`ticket:acme/*`), and only then refused as malformed (404).

A Project's members and rooms, and the users behind them: [project-members](project-members.md).

## Delivery profiles & per-project chat service

A member may also have per-project **delivery profiles** (a Discord inbox
channel; their Discord user id is an account), and a Project a **chat service**; the
Discord egress, the reply loop, and who a Discord reply is attributed to live in
[discord](discord.md).

## The comms access-graph

A `Role`'s `Scope` gains `Addressing []string`—an allow-list of target globs,
alongside `Destinations`. A `Grant`'s `Override.Addressing`, when set,
**replaces** the role's addressing (no merge—same semantics as `Override.Destinations`).
Set it in the role's file as `scope.addressing`, a list of globs beside
`scope.destinations` ([roster.md](roster.md#roles)):

```yaml
# projects/acme/roles/impl.yml
scope: {addressing: ["user:*", "channel:eng-help"]}
```

**Authorization mirrors the broker's `Decide`:** resolved live at send time,
**additive across the actor's grants in the session's project**. Everything is
**fail-closed**: an unknown actor, an expired token, a role with no addressing, or
a malformed target all deny. A `chat:` needs every member in it allowed; a unit of work
other than the studio's own needs a `ticket:<glob>` (for example `ticket:*`). `session:<glob>` matches a label or id, and a session of another project as [Sessions in other projects](#sessions-in-other-projects) says.

Some sends never consult the access-graph—only the token's expiry:

* Its [default conversation](intercom.md#the-default-conversation) (`to` empty from a studio on an older turn protocol).
* Its own unit's log (`work:<its key>`).
* For a personal session, the person who started it (`user:<starter>`, or that person in a `chat:`).
* A **reply**: any target naming an existing conversation the session was delivered a message in.
  A reply goes through where the send would otherwise get a 403 or a 404, for every target kind.
  A `user:` or `session:` target names the `dm` with them once they wrote to the session there,
  so a person escalated to can be answered by name.
  Each inbox entry carries `reply_to` (`Intercom.ReplyTo`), a target that replies in its conversation:
  `chat:<the other members>` for a `dm` or `group`,
  naming each member as [ids](ids.md#names-on-screen) says,
  `channel:<room>`, or `work:<key>`. In a `chat:`, a session of another project carries its project, `session:<project>/<label>` or `session:<project>/<ses_id>`.
  An archived session channel an older Jam made has none.

**Authorization is checked before existence.** A target whose form no grant's addressing
allows returns **403**—the send is denied without ever asking whether the target
exists. A target that _is_ authorized in form but isn't found in the target's
project (for example `user:*` is allowed but no member `bob` exists) returns **404**. The target's project is the resolving grant's, or the project a `session:<project>/` target names. This
ordering means a 403 never reveals whether a target would otherwise exist.
A `session:` target that is a [short id](ids.md#short-ids) no session has
counts as allowed only when a glob allows every session of its project:
one whose part after `session:` and any `<project>/` is exactly `*`,
such as `session:*`, `session:jam/*` or `session:*/*`.
Under any other glob, such as `session:ses_aa*`, it returns **403**,
the same as an existing short id the glob refuses,
so a sender can't probe which short ids exist.

## Sessions in other projects

A session can message a live session of another project in the same Jam
when its role's addressing allows it.
The target names the project:
`session:<project>/<label>` or `session:<project>/<ses_id>`,
for example `session:jam/j.editor`.
`<project>` is the project's name or its id.

A bare `session:<label>` or `session:<ses_id>` names a session of the sender's own project only.
A session of the sender's own project is also `session:<its project>/<label>` or `session:<its project>/<ses_id>`.

Jam matches a session against the addressing in each of its forms:
bare (its own project's sessions only), and with its project's name or id, each with its label or its `ses_id`.
A glob allows the session when it matches any of those forms.
A glob's project part reaches a project's id only when it is that exact id or `*`,
as a name glob never reaches a person's id:
`session:j*/*` reaches project `jam`'s sessions through its name, however the target is written,
and `session:<jam's id>/*` reaches them too and keeps matching after `jam` is renamed.
The first `/` ends the project:
Jam refuses a session label that holds a `/`, whether a standing session's name or a manual raise's label,
so a target or glob with a `/` always names a project.
It refuses a label that looks like a short id, such as `ses_aa0003`, too, so `session:ses_aa0003` always names the session with that short id.

Two things must allow the send:

* The addressing of the sender's grants in its own project, as for any target.
  It must name the other project:
  `session:jam/j.editor`, `session:jam/*` or `session:*/*`
  ([the target space](#the-target-space)).
* The receiving project's `accept-sessions-from` in its `project.yml`:
  a list of the projects whose sessions may message its sessions,
  each a project's name or id, or `*` for every project.
  With no list, or an empty one, the project accepts no other project's sessions.
  Jam stores each project by id and writes it back out by name,
  so a listed project keeps its acceptance through a rename,
  and a new project that takes a listed project's old name gets none.
  A name must be a project of the Jam, and the project can't list itself.
  A removed project's entry is written out as its id and accepts no one; delete it from the list.
  While a config-repo project lists a project, deleting that project in the repo,
  or deleting it in the admin UI, is refused until the list drops it.
  A restored backup that lists names stores them by id,
  and drops a name no live project holds and an id no project has.
  `*` can't be a project name.

```yaml
# projects/jam/project.yml
accept-sessions-from: [executive]
```

A target whose form the sender's addressing doesn't allow is `403`, as for any target.
Once the form is allowed, a target is `404` when its project or session doesn't exist,
or when its project doesn't accept the sender's project,
so a `404` never says which project exists or what it accepts.
`accept-sessions-from` is read at send time, so removing a project from it stops new messages at once.
It gates every send that needs addressing,
a new `chat:` that finds an existing `dm` or `group` included.
A reply, a send to a conversation's `reply_to`, needs no acceptance, as it needs no addressing.

A `dm` or `group` belongs to the project of the session that created it.
Creating one with a `chat:` can name sessions of other projects,
and each person in it must be a member of the sender's project.
A reply into it, a send to its `reply_to`, resolves its members in the conversation's project,
not the sender's:
a session of another project that answers a `group` with people in it
answers the same people, who are members of the conversation's project.
A new send with a `chat:` resolves its people in the sender's project,
then finds the `dm` or `group` of exactly those members in whichever project holds it,
so the same members have one `dm` or `group` however they name each other.
A session of another project can't name, in a new `chat:`, people who aren't members of its own project,
so it reaches a conversation with them only through the conversation's `reply_to`.

Its `reply_to` names each session of another project with its project,
so the receiver answers with the reply exemption and needs no addressing of its own.
`list_targets` offers another project's sessions only when that project accepts the sender's project.
In `list_targets`, a session of another project whose label another live session of that project shares
is `session:<project>/<ses_id>`.
The agent-to-agent limit ([wake-on](wake-on.md#sessions-wake-sessions-up-to-the-agent-to-agent-limit)) counts its messages as it does any channel's.

## `send(text, to=…)`—delivery and reply semantics

A squawk reaches its channel's members (in Jam: their inboxes, waking a waiting
session) and is rendered onto the channel's surfaces by the relays
([intercom](intercom.md#enabling-it)):

| Channel | Rendered | Replies come back |
| - | - | - |
| work | a comment on its tracker issue | comments on the issue → the work log |
| dm, group | each person's Discord inbox (a Discord-chat project); a person with none is `@<handle>`-mentioned on the ticket of a session in it | a Discord reply to the post → the `dm` or `group`; a tracker reply lands in the work log, which the worker is in too |
| room | its bound surface (a Linear issue or a Discord channel); a room bound to the same issue as a work log only posts to it | from that surface → the room, unless a work log took the issue's binding |

A person posting in a work log or a room joins
it and hears what follows; a person sees a project's work logs and rooms while they are a member of it.

## Discovering targets: `GET /squawks/targets` / `list_targets`

An agent doesn't need to know its addressing in advance. `GET /squawks/targets`
(brokered, self-derived from the caller's identity—no parameters) returns the
actor's authorized-**and**-resolvable targets:

```json
{"targets": [{"target": "work:ACME-7", "kind": "work", "name": "ACME-7"},
             {"target": "user:alice", "kind": "user", "name": "alice"},
             {"target": "worker:ACME-9", "kind": "worker", "name": "ACME-9"}]}
```

What the studio may always message comes first:
its own unit's log (when it has one),
and for a personal session the person who started it.
Then come the people, rooms,
other live sessions (`session:<label>`, or `session:<short id>` when the label is shared),
units of work (`work:<key>`),
and the current workers of those that have one (`worker:<key>`)
that its addressing allows. Another project's sessions come last, as `session:<project>/<label>`, or `session:<project>/<ses_id>` when the label is shared. Handles are deliberately omitted—the agent addresses by
`user:<name>`, not by handle. The `jam-studio-agent mcp` server exposes this as the `list_targets` tool,
alongside `send`'s now-optional `to` argument; see
[intercom](intercom.md#what-the-tools-do) for the tool surface. The same list,
taken at raise, appears in the session's [session context](session-context.md).

Design rationale lives in
[`../../superpowers/specs/2026-09-14-harbor-comms-addressing.md`](https://github.com/aethons-tools/cove/blob/main/docs/superpowers/specs/2026-09-14-harbor-comms-addressing.md)
and, for channels,
[`../../superpowers/specs/2026-10-06-intercom-slice2-channels-design.md`](https://github.com/aethons-tools/cove/blob/main/docs/superpowers/specs/2026-10-06-intercom-slice2-channels-design.md).
