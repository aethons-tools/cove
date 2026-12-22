---
summary: "How an upgrade restarts any session (standing, personal, or ephemeral: a ticket worker or a hand raise) on the current image while keeping its state—the requests (`studio upgrade`, `standing upgrade`, the role page's Upgrade) and their answers, the prepare / wait-for-idle / restart passes, what a ticket worker keeps, the `upgrade=<state>` display, `--wait`/`--wait-timeout`, and what is lost on a Jam restart. The file keeps its standing-era name."
read_when: A session shows `image=stale` and you want it on the current image, an upgrade stays `queued`, `preparing`, `waiting-for-idle` or `waiting-for-manager`, or an upgrade answered 200, 202, 404 or 409 and you want to know why.
owns: session upgrade, for every kind—the requests and their answers, the supervisor's pending-upgrade queue (keyed by session id) and its prepare / wait-for-idle / restart passes, what a ticket worker keeps, the `upgrade=<state>` display, `--wait`/`--wait-timeout`, and in-memory pending upgrades
prereqs: standing-sessions.md for standing sessions, reset and the reconciler; standing-state.md for the volumes a restart keeps; coves.md for `image` status, managers and recovery; work-units.md for a unit's worker
tier: leaf
updated: 2026-12-18
---

# Upgrading a session

A studio keeps the image it was raised on.
When [`studio list`](coves.md#the-studio-verbs), `standing list`, or the role page shows `image=stale`—after a new Jam
build, a build-changing kit edit, a [model-spec](model-specs.md) change, or a [release](plugin-releases.md) of a plugin the model-spec names—an operator queues an **upgrade**.

## The requests

All of these queue the same upgrade, keyed by the session's id:

* `jam studio upgrade --id <label|id> [--force] [--wait] [--wait-timeout 15m]`
  (admin `POST /admin/coves/{id}/upgrade[?force=true]`), for every session kind;
* `jam standing upgrade --project P --role R <name>`
  (admin `POST /admin/roles/{project}/{role}/standing/{name}/upgrade[?force=true]`),
  which names a declared standing session;
* **Upgrade** on the role page's standing rows
  ([ui-projects](ui-projects.md)),
  highlighted when the session's image is `stale`.

A request records intent and answers at once, without waiting for a build.
A request that is refused (**404** or **409** below) answers without resolving anything.
Otherwise, before it answers, it resolves the session's model-spec plugins again
([plugin releases](plugin-releases.md)),
so a request right after a plugin release finds the image `stale`.
It waits at most 10 seconds for that:
past that, it answers from the stored resolutions,
and the resolution goes on without it, for at most 2 minutes.
It MUST answer:

* **202** `{"pending":true,"state":"queued"}` when it queues one.
  A re-queue keeps the one upgrade, OR-ing `force`.
* **200** `{"pending":false,"reason":"already current"}` when the studio's image is `ok`,
  unless `force`; `unknown` is queued.
* **409** when the session asked to `end`, when a reset is pending (the reset raises it fresh anyway),
  or when it was raised before recovery existed (`not restartable`: end it instead).
* **404** for no such session, or one that has ended.

Only operators may request an upgrade.

## The passes

The supervisor's reconcile loop takes each pending upgrade through these passes:

1. **Prepare** (`preparing`): it builds the image a raise would run now, off its lock, and
   waits until that image is ready,
   on the manager that holds the session's state only:
   a standing session's [pin](coves.md#managers-and-placement),
   and any other session's manager, where its recovery re-raises it.
   An unavailable manager keeps it `preparing`.
   Nothing is torn down meanwhile; a slow or failed build is no raise failure.
   While the build runs, the
   state carries the manager's reported step (`preparing: building step 7/12`;
   [activities](studio-managers.md#activities)).
2. **Wait for idle** (`waiting-for-idle: <state>`): right before the teardown
   it re-checks that the session is between episodes—`idled`, or live and
   `waiting`, `blocked` or `done`. `running`, `raising`, an unreported activity,
   and [`holding`](turn-end.md#holding) (background tasks a teardown would stop)
   are busy: the upgrade waits, it is never refused. `--force` skips the wait.
3. **Restart**: the session's [Restart](session-view.md), once the image is ready.
   A standing session gets a plain teardown, and its reconciler raises it again.
   Any other session is [recovered](coves.md#recovery) at once:
   its studio is torn down and re-raised under the same id, on the same manager.
   The restart pass MUST re-check that manager first:
   if it has dropped out since the prepare pass, the upgrade stays pending (`waiting-for-manager`)
   rather than restarting the session on a manager without its volumes.
   Either way its volumes are kept, and the new studio **resumes its conversation, workspace, and** [**session record**](standing-state.md#the-session-record-across-a-restart) (its Docker
   cache starts clean: it is the studio's).
   A failed teardown stays pending
   (`teardown-failed: <reason>`), retried every pass.
   A failed re-raise is the reconciler's (a standing name backs off)
   or recovery's (attempts back off, and recovery gives up as it would after a crash).
   A standing name with no studio is just raised, its backoff cleared.

An End, a standing dismissal, or a reset that lands while an upgrade is pending MUST drop it.

## What a ticket worker keeps

An upgraded ticket worker is the same session,
so it MUST keep everything a recovery keeps:

* its ticket, its report, and its allocator slot.
  Its instance stays through the restart,
  so the [Requisitioner](requisitioner.md) never sees the ticket as free;
* its place as the unit's current worker.
  The re-raise records the same worker again,
  which adds no turn to the unit's record ([work-units](work-units.md#writes));
* its work log, its channels, and the messages that arrive while it restarts,
  which its `read` returns once it's back.

## Watching an upgrade

`studio list` and `standing list` show a pending upgrade as `upgrade=<state>`,
and the role page's standing row as an **upgrade:** pill.
`--wait` on either verb polls it until done
(`--wait-timeout`, default 15m), exiting 0 once the studio runs an `ok` or `unknown` image.

Pending upgrades are **in memory**: re-run the request after a Jam restart.
Jam never upgrades a session on its own, since a restart interrupts a teammate.
