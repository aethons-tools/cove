---
summary: Standing sessions — named, long-lived teammates an operator declares on a role (e.g. `reviewer/alice-bot`); Jam keeps exactly one studio running per name, raises it again (resuming its conversation and workspace) if it dies, and tears it down with its state when the name is removed. Covers declaring, declaring one in the config repo, the `standing list|reset|upgrade` verbs and admin routes, keep-alive with backoff, reset, dismissal, admission, and messaging.
read_when: "You want a role to have a permanent, named agent running (a standing teammate), or you are removing or resetting one (upgrading one whose image is stale: standing-upgrade.md), or a standing session keeps restarting / isn't coming up and you want to know why, or you need to know how a standing session reaches people."
owns: the standing-session story — declarations on a role (`RoleAllocation.Standing`), the declaration ↔ session map (session ids), the `standing list|reset|upgrade` verbs and `/admin/roles/\{project}/\{role}/standing` routes, the standing reconciler (keep-alive, restart under the same name, backoff, dismissal), reset, standing admission (declared-name cap, file-store behavior), and how a standing session messages people
prereqs: roster.md for roles; standing-state.md for what a restart keeps; coves.md for what a raised studio does and resident mode; comms-addressing.md for `send(to=…)` targets and a role's addressing; discord.md for the Discord reply loop; serve-store.md for `store-postgres` and the allocation ledger
tier: leaf
updated: 2026-12-18
---

# Standing sessions

A **standing session** is a named, long-lived agent that an operator declares on
a role, such as `reviewer/alice-bot`. The declaration is the desired state.
Jam keeps **exactly one studio running per declared name**. If the studio dies, Jam
raises it again under the same name, and it **resumes**: its conversation and
workspace persist across restarts ([State across restarts](#state-across-restarts)).
When the name is removed, Jam tears the studio down and deletes that state. Its admission is capped by the allocation ledger.

## Declaring one

A standing session is declared on its role, in the role's file in the config
repo (`allocation.standing`, a list of `{name, prompt}`), and changes only by
a commit: by hand, or on the role page in the admin console on a branch
([Roles](roster.md#roles), [config-branches](config-branches.md)).

```yaml
allocation:                  # projects/acme/roles/reviewer.yml
  standing:
    - {name: alice-bot, prompt: "You review every PR on acme/app …"}
```

Removing the entry dismisses it ([Dismissal](#dismissal)). Operating them is live:

```
jam standing list --project acme --role reviewer
jam standing reset --project acme --role reviewer alice-bot
jam standing upgrade --project acme --role reviewer alice-bot
```

Like every admin verb they take `--app`/`--admin-url`/`--token`
([](operators.md)); without `--project` they act on the `default` project.

* **list** prints each declared name, its session id (`-` until first raised), and that
  studio's `phase` and [`image`](coves.md#the-studio-verbs) status (`-` when none runs,
  or—with a warning on stderr—when Jam can't list studios).
* **reset** keeps the name but deletes its studio and state, so Jam raises it
  fresh (see [Reset](#reset)).
* **upgrade** queues a restart on the current image, keeping its state
  (`--force`, `--wait`; see [](standing-upgrade.md)).

Each declaration **is a session** (Jam's standing-session map): its first raise
starts one with a minted `ses_…` id (`standing list` shows it); every restart or
upgrade sets that same session up in a new studio—same id, conversation and
workspace—and a [reset](#reset) ends it. Sessions from before session ids keep
their `standing-<project>-<role>-<name>` id. A name is refused if
it is declared twice on the role, contains `/`,
or looks like a short id, such as `ses_aa0003` ([ids](ids.md)), since a short id resolves before a label.

## The admin routes

| Route | Result |
| - | - |
| `GET /admin/roles/{project}/{role}/standing` | **200** with the declared list, prompts included, each with its pending `upgrade` state (omitted when none). **404** for an unknown role. |
| `POST /admin/roles/{project}/{role}/standing/{name}/upgrade[?force=true]` | **202** `{"pending":true,"state":…}` queued; **200** already current or not started yet. **409** a reset is pending or the session id is held by another studio; **404**; **503** without the standing reconciler. See [Upgrading](standing-upgrade.md). |
| `POST /admin/roles/{project}/{role}/standing/{name}/reset` | **200** `{"pending":false}`: studio torn down and state deleted, declaration kept. **202** `{"pending":true,"reason":…}`: still in progress (see [Reset](#reset)). **404** if the role or the name doesn't exist. **409** if the session id is held by a studio that isn't this session. **503** without the standing reconciler. |

The role page in the admin UI has **Upgrade** and **Reset** buttons (with a
confirm) on each standing session, and on a branch **Dismiss** ([Role pages](ui-projects.md#role-pages)).

## What "kept alive" means

Jam's **standing reconciler** runs whenever `jam serve` runs. It needs no
Requisitioner and no config. Every 30 seconds it walks every role's declarations. For each
name:

* **Its studio is live**: nothing to do.
* **It has no studio**: Jam asks the Allocator for a standing slot (see
  [Admission](#admission)), then raises the studio as the name's session, with
  the declared prompt as-is. Who it is (the standing session `<name>`) and how to
  message people come from the Boilerplate of its [session context](session-context.md).
* **Its studio died**: the supervisor detects it and tears it down (see
  [coves](coves.md#the-model)). That frees its reservation, and the next pass
  raises the name again. The new studio **resumes** the old one's conversation
  and workspace ([State across restarts](#state-across-restarts)).

**Backoff.** If a raise fails, Jam releases the slot and waits before trying
that name again: 30 seconds, then doubling (1 minute, 2 minutes, …) up to 30 minutes. The backoff is per name,
so one failing name doesn't delay another. It resets once the name has a live
studio, and it is kept in memory, so a Jam restart retries at once. A denied or
failed _grant_ is logged and retried on the next pass, without backoff.
A role whose [egress policy](role-egress.md) asks for a domain outside the
kit's ceiling fails every raise this way, so its standing sessions back off (each
failure logged, naming the domain) until the policy or the kit is fixed.

If Jam stops partway through raising a standing session—after creating its
identity but before recording the studio—the identity is left behind with no studio.
The reconciler removes it on its next pass (standing ids are Jam's own) and
raises the session normally, rather than failing "already exists" from then on.

A standing studio is **resident**, like a personal session: it waits after every
turn instead of ending, and it is never torn down for waiting (see
[jam-studio-agent/attach](../jam-studio-agent/attach.md#jam-studio-agent-the-in-cove-client) and
[wake-on](wake-on.md)). Past the `warm-timeout`
it is still paused and woken on a reply. It gets **no idle nags** and is never
reclaimed, because it has no owner. That ladder is for
[personal sessions](personal-idle-ladder.md) only.

## State across restarts

A standing studio keeps its conversation and workspace in named Docker volumes
that outlive its container and re-attach when the name is raised again; a
restarted session resumes with `claude --continue`,
and keeps its inbox cursor, alarms, and the rest of its [session record](standing-state.md#the-session-record-across-a-restart).
No teardown deletes the volumes—only
[Reset](#reset) and [Dismissal](#dismissal) do. The volumes, their labels
and the resume rules are in [](standing-state.md). A standing session is pinned to its manager ([Managers and placement](coves.md#managers-and-placement)).

## Reset

`standing reset` (or the UI's **Reset**) tears the name's studio down, _deletes
its volumes and ends its session_, keeping the declaration; the reconciler then
starts a **new session** (a new id, so a new inbox too) with the declared prompt. It runs inside the reconciler (one pass
at a time) and clears the name's raise backoff. Use it when a session's
conversation or workspace has gone bad. A name that is down has its volumes
deleted all the same. If the teardown or the deletion fails (a volume still in
use), the reset is **pending**: the name is held back from raising—it would
re-attach the old state—and every pass retries until it completes. The pending
mark is in memory: a Jam restart forgets it, and the name is raised on whatever
state remains.

## Upgrading a standing session

`standing upgrade` restarts a standing session on the current image, keeping its state: [](standing-upgrade.md).

## Dismissal

Once a name is no longer declared, or its role is removed, the next pass tears its
studio down and **deletes its volumes** once no container uses them (retrying
every pass until it can), so declaring the name again starts fresh. This also
covers a name dismissed while its studio was down. Removing the name only changes
the declaration, so the studio goes away within about one pass (30 seconds) of the apply. The
teardown releases the reservation like any other.

To stop a standing session for good, remove its name. Tearing its studio down by
hand (`studio teardown`) only restarts it: the next pass raises it again,
resuming its state.

## Admission

A standing grant must name a declared session. Otherwise it is denied.

* The grant goes through the allocation ledger and is
  capped at **the number of names declared on the role**
  ([The allocation ledger](serve-store.md#the-allocation-ledger)). Standing
  reservations are counted separately from ephemeral and personal ones, so a dead
  name's slot can't be taken by another kind. A standing reservation leaked by a
  crash between the grant and the raise is reclaimed by the reconcile sweep.

## Messaging

A standing session has no channel of its own ([intercom](intercom.md)).
Any project member may message it in a `dm`
(from [`/app/user`](intercom-ui.md));
a session whose addressing allows `session:<name>` reaches it in a `dm` too;
an [escalation](escalation.md) opens a `dm` or `group` with people.
On an older turn protocol, a `send` with no `to` answers where it was last messaged;
with nowhere to answer, it fails (`400`).
A `to` posts elsewhere, within its role's `--addressing`.
Its [session context](session-context.md) says so, and a reply
wakes it with its own resume text ("… `send` without `to` answers where you were last messaged;
pass `to` to answer anywhere else."); it `read`s the reply.
Under the [turn-end rule](structured-turn-end.md#the-turn-end-rule),
a `send` names its conversation instead. See
[comms-addressing](comms-addressing.md) for the targets and
[discord](discord.md#egress--the-reply-loop) for the reply loop.

A standing studio also appears in `studio list`. Its Instance records `name` and
`session_kind: standing`.
