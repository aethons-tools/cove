---
summary: Operator guide to remote Studio Managers — enabling them, the `jam manager add|list|rotate|revoke` verbs, how a manager connects to Jam, and what happens on disconnect, reconnect and revoke.
read_when: You register, rotate or revoke a Studio Manager, upgrade from the old `runtime.launcher` (its error links here), or debug a manager connection (refused stream, version mismatch, a manager shown disconnected, strays, a revoke refused), or wonder where a manager's memory/disk figures or its Activity column (kit-prepare progress) come from.
owns: the operator-facing Studio Manager story — `runtime.studio-managers`, the `manager` verbs and admin API, the Connect stream's auth and lifecycle, the managers' status reports (host stats, activities) and how Jam keeps and shows them, and disconnect/reconnect/revoke behaviour
prereqs: coves.md#managers-and-placement for how a raise picks a manager; serve.md for the serve config
tier: leaf
updated: 2026-11-05
---

# Studio Managers

A **Studio Manager** is a remote process that hosts studios on another machine and dials _into_ Jam; Jam registers it under a name.
The manager binary is [jam-colima](../jam-colima/host.md); this doc covers Jam's side.
How a raise chooses among managers is in [Managers and placement](coves.md#managers-and-placement).

## Enable it

Set `runtime.studio-managers: true` in the [serve config](serve.md).
Studios run on managers only; a serve config that still has `runtime.launcher` is refused ([retiring it](#retiring-the-in-process-launcher)).
Without this setting Jam keeps a placeholder launcher that starts no studios.
The admin UI dashboard then shows a read-only Managers panel (name, connected, version, studios/capacity, last seen, strays, and from [status reports](#status-reports) memory and disk with a bar, reclaimable, last cleanup and [activity](#activities)) and the studios table gains a Manager column.

**Warning:** turning `runtime.studio-managers` off while remote studios exist makes Jam treat them as dead, because their manager is no longer registered.
Jam then treats their studios as dead: each is torn down (a no-op, since no manager is registered to call), its identity revoked and its record dropped; the containers stay on the host.

## The verbs

All are clients of the admin API (see [](operators.md) for the client flags).

| Verb | Does |
| - | - |
| `jam manager add <name>` | Registers a manager and prints `manager <name> token (shown once): <token>`. |
| `jam manager rotate <name>` | Mints a new token, same output line; the old token stops working. |
| `jam manager list` | One line per manager: `<name>\tconnected=<bool>\tversion=<v>\tstudios=<n>\tcapacity=<c>\tlast-seen=<RFC3339\|->\tstrays=<n>\tmem=<used>/<total>\tdisk=<used>/<total>(<pct>%)\tactivities=<n>`; sizes in binary units (`46.0GiB`), `mem=-`/`disk=-` when not reported; `activities` counts its [work in progress](#activities). |
| `jam manager revoke <name> [--force]` | Removes the manager; see Revoke. |

Admin API: `GET`/`POST /admin/managers`, `POST /admin/managers/{name}/rotate`, `DELETE /admin/managers/{name}?force=true`.
Names match `^[a-z0-9][a-z0-9-]{0,62}$`; `local` is reserved (the retired launcher's name).
Jam stores only a hash of the token, so a lost token means `rotate`.
Managers are not part of config export/import ([backup](backup.md)); a restored Jam re-registers them with `manager add`.

## How a manager connects

The manager calls the gRPC method `jam.manager.v1.StudioManager/Connect` on the cove-facing TLS port (\:443) with metadata `authorization: Bearer <token>`.

* **Security:** the same RPC is also served on the plaintext dev listener `runtime.listen`, which is not loopback-enforced.
  Managers must use the TLS \:443 endpoint, because the dev listener carries the bearer token in clear.
* The `Hello` name must match the token's name, otherwise the stream is refused (`PermissionDenied`).
* The `Hello` protocol version, an integer, must equal Jam's, otherwise the stream is refused (`FailedPrecondition`) with `protocol mismatch: jam <J>, manager <M>`.
  A manager that sends no protocol version (an older binary) is refused the same way, shown as protocol `0`.
* The `Hello` build version may differ from Jam's.
  Jam still keeps it and shows it in the Managers panel and `jam manager list`, so a manager on another build stays visible.
* One stream per name: a new connection replaces the old one.
* Heartbeats every 10 seconds; a manager silent for 30 seconds is dead and shown disconnected.



## Status reports

A manager may send unsolicited **status reports** (op `status`, frame id 0): its host stats (memory and disk used/total, disk reclaimable as images, build cache and volumes, last cleanup) and its work in progress.
It sends one right after Welcome (once its first measurement is in), every 30 seconds, and (throttled to one a second) when its work in progress changes or it finishes a disk cleanup ([jam-colima's](../jam-colima/host.md#disk-cleanup)); a manager with nothing to measure sends none.
Measuring runs apart from sending, so an on-demand report never waits on a measurement (it reuses the last host stats, or the manager's newer cached ones, such as a cleanup's); a measurement over 20 seconds is cut off and reported as none.
How [jam-colima](../jam-colima/host.md#host-stats) measures its VM is on its page.

Jam keeps the latest report per manager.
Host stats are kept across a disconnect and a reconnect until the next report (the dashboard's tooltip says when they were measured); work in progress is dropped on disconnect.
They feed the dashboard, `jam manager list`, the `jam_manager_*` metrics and the `manager.disk:<name>` condition ([](monitoring.md)).
A malformed report is logged and ignored.

## Activities

A report's work in progress is a list of **activities**, each `{id, kind, kit, step, detail, started}`.
Kinds: `prepare-kit` (a kit image build; `kit` names it), `build-kit-draft` (a draft's test build) and `cleanup` (a disk cleanup).
What [jam-colima](../jam-colima/host.md#work-in-progress) reports for each is on its page.
A kit prepare is a request Jam makes and waits on; its progress reaches Jam only through these reports, never in the request's answer.

Jam shows them:

* the dashboard's Managers panel, **Activity** column: one line each, for example, `preparing kit web@v2: building step 7/12 (2m)` (what, step, for how long);
* a session raising or recovering while its manager (any manager, for one not yet placed) prepares exactly the kit its raise builds—the role's current kit (id, version and digest), else the kit it ran: `is preparing its kit image — <step>` on the [status strip](intercom-ui.md#session-status) and a `preparing kit` [card](session-card.md) pill;
* a standing upgrade's `preparing` state: `preparing: <step>` while its prepare runs ([upgrades](standing-sessions.md));
* `jam manager list`'s `activities=<n>`;
* the New session dialog, while its Start waits: `Preparing the kit image — <step> (<age>)` ([personal sessions](personal-sessions.md#starting-one-from-the-inbox)).

A fresh raise records no session until it is up, so a starting session has no status-strip line during the build; the New session dialog shows it instead.

## Disconnect

While a manager is disconnected, Jam does not guess:

* Probe answers Unknown, so its studios are not reaped.
* Teardown, Pause, Unpause and egress changes fail with "manager unavailable" until it is back; the reconciler re-drives teardown every tick.
* A raise interrupted by a dropped stream fails and is not retried on another manager.
  Any studio it left is reported as a stray on reconnect.

## Reconnect

On reconnect the manager reports its inventory and Jam reconciles:

* Jam's studios missing from the inventory become Lost, then are torn down.
* Studios the manager reports that Jam does not know are **strays**: logged, shown in `list` and the UI, and left running.
* Pinned [standing sessions](standing-sessions.md) whose state is missing there are warned about; they start fresh and keep their pin.

## Revoke

`revoke` refuses while the manager hosts studios: `manager <name> hosts <n> studios; revoke with force to forget them`.
`--force` forgets them: they are marked Lost at once, and the next reconcile pass revokes their identities and removes them from Jam's records.
Their containers are left on the host for the operator to remove.

A teardown returns the studio's jam-studio-agent log tail, which Jam logs as `cove agent log (tail, captured on teardown)`.

Manager metrics are in [`/metrics`](monitoring.md#metrics).

## Retiring the in-process launcher

Jam used to run studios itself under `runtime.launcher` as the `local` manager; that block, the `local` manager, and the `colima` verbs of the `jam` command-line tool are gone.
A serve config that still has `runtime.launcher` is refused at startup with a message pointing here.
Remove the block, run [jam-colima](../jam-colima/host.md) next to Colima, set `runtime.studio-managers: true`, and register the manager (`jam manager add`).
`colima setup-docker|check-docker` are now `jam-colima colima ...` ([docker-in-sandbox](../jam-colima/docker-in-sandbox.md)).

What Jam does at the cutover:

* **Old studios are reaped.** Studios recorded on `local` (or on no manager, from before managers existed) have their identity revoked and their record dropped, with no call to any host.
  Live or idled studios whose lease Jam itself holds go on the next reconcile pass; any held under another lease go when that lease expires.
* **Their containers keep running** on the Colima daemon until you remove them.
* **Standing sessions pinned to `local` are placed fresh** on a connected manager and re-pinned there; their state is not carried over.

The old launcher's containers, volumes, images and SSH key carry the pre-rename names; the commands that remove them are in [Remove what the old release left](renamed-from-at.md#remove-what-the-old-release-left).
