---
summary: The work item as Jam's own record—its id (`wrk_…`), its tracker reference, its event stream (the kinds, who appends each, idempotent ids), the state Jam projects from the stream, the `UnitStore` interface, its tables and backfill, and `GET /app/user/api/work/\{key}/events`.
read_when: You are adding or changing a kind of work item event, how the work item's state is projected, the `UnitStore` interface or its tables (`units`, `unit_events`, `unit_state`), the migrations that backfill them from the old `work_units` tables and then drop those, or anything in Jam that reads a work item's state in place of asking a tracker.
owns: the work item's identity and reference, the event kinds and their fields, the projection rules and normalized statuses, `jam.UnitStore`, the `units`, `unit_events`, and `unit_state` tables and their backfill, and the events API. Does NOT own the adapters that observe trackers and push to them (tracker-adapters.md), the Requisitioner's use of the state (requisitioner.md), the work log (intercom.md), or the work item's other API and page (work-units.md).
prereqs: record.md for the work item's API and page; events.md for each event kind
tier: leaf
updated: 2026-12-14
normative: true
---
# The work item's event stream

A work item is Jam's own record of one piece of work,
kept whether or not a tracker issue backs it.
Every change to a work item is an **event**, appended to the work item's stream,
and the work item's **state** is projected from its events.
Nothing writes the state directly.
Jam's operations, such as dispatch, reports, ticket lookup, and the status view,
read the state and MUST NOT ask a tracker for something the state holds.
The trackers' side, reading them into events and writing Jam's transitions back, is the adapters' ([](../../usage/jam/tracker-adapters.md)).

## Identity

| Field | Holds |
| --- | --- |
| `id` | The work item's id, `wrk_` and an `ident` body (`ident.WorkUnit`), minted when the work item is created. It never changes. |
| `project` | The project the work item belongs to; none for a reference work item. |
| `ref` | The tracker issue behind the work item: its `connection`, by the connection's id (`con_…`), its `key` (`AET-42`, `owner/repo#12`, `group/project#12`), the tracker's own `issue` id, and its `url`. The `issue` id MUST be unique within the connection across every repository, project, or team it reaches: Linear's issue id, GitHub's issue node id, or GitLab's global issue `id`, never a per-repository number such as a GitHub issue number or a GitLab `iid`. A work item has at most one; a **native** work item has none. Nothing creates a native work item yet: the model allows one, and a later change adds a way to make one. |
| `reference` | `true` for a work item outside every tracker scope of its connection's projects, imported only because a work item in scope is blocked by it ([](../../usage/jam/tracker-adapters.md#reference-units)). One reference work item serves every project whose work items it blocks. |
| `log` | The work item's work log, once it has one ([](../../usage/jam/intercom.md)). |

Two live work items MUST NOT share a `ref`'s `connection` and `key`.
Wherever Jam takes a work item's key, such as `work:<key>`, `worker:<key>`, and the API's `{key}`,
it MUST take the `ref`'s key, in the forms it takes today ([comms-addressing](../../usage/jam/comms-addressing.md));
the API's `{key}` also takes the work item's `id`.
Jam MUST find a work item's work log through the work item (`units.log_channel_id`), never by the log's channel key:
a target, a raise, and the relay's delivery each find the work item first, by its `ref` or its `id`, then its log.
A session raised on a work item carries the work item's `id` (`Instance.UnitID`), set at the raise,
and its report, its own-ticket checks, its log, and its teardown find the work item by that id,
so they hold when the issue's key changes while it runs.
A key the `ref` held before is an alias: `UnitByRef` MUST find the work item by it too (`unit_aliases`),
so a target or a session that still names the old key reaches the same work item.
A display of a session's ticket key (`Instance.Unit`), such as the session header's ticket, the admin console's agent lists, or an escalation's subject,
shows the key the session was raised with after the key changes, and that old key stays valid wherever Jam takes a work item's key.
A native work item's work log is keyed `jam/<id>` within its project,
and a tracker-backed work item's `<connection>/<key>`, by the `ref`'s current key:
when the key changes, Jam MUST re-key the log and re-bind it to the issue's new key
in the same transaction as the `issue.observed` that changes it,
so the relay delivers the issue's comments to the log under its new key.
A room that holds the old key's binding is re-bound to the new key in that transaction too.
When another live channel already holds the new key's binding, which only a work item of the same issue's can,
Jam MUST keep the work item's log, and log a warning that names both channels.

## Events

| Field | Holds |
| --- | --- |
| `unit` | The work item's id. |
| `seq` | The event's place in the work item's stream: `1` for the first, then one more for each, with no gaps. |
| `id` | The event's id, unique within the work item. |
| `kind` | One of the kinds below. |
| `source` | `jam`, or the id (`con_…`) of the connection whose adapter observed it, as in `ref`. |
| `actor` | Who acted, when known: a session, a member, or a tracker account (`directory.author`'s form). |
| `at` | When it happened, by its source. |
| `recorded` | When Jam appended it. |
| `data` | The kind's fields, as JSON. |

Appending an event whose `id` the work item already holds MUST be a no-op that returns the held event's `seq`,
so a re-poll, a retried request, or a restart appends nothing twice.
An `issue.observed` event's id names what was observed, `<connection>:<issue>:<updated>`,
and a PR watcher event's is its work-log entry's id ([pr-watcher](pr-watcher.md#what-it-posts)), and a `ci.changed`'s is fresh;
`issue.gone`, `issue.back`, and `unit.moved` have fresh ids, and the adapter appends them only when they change the work item's state
([the resync](../../usage/jam/tracker-adapters.md#the-resync));
a Jam event's id is a fresh `ident` body unless its row says otherwise.

Each event kind, its data, what it means, and when it can occur are in [](events.md).

The Requisitioner MUST append `unit.claimed` only when the work item's stream is still at the `seq` it read,
so two claims of one work item can't both succeed (`UnitStore.AppendAt`).
A claim MUST be released (`claim.released`), so a work item can be dispatched again once its session is gone:

* with `reason` `ended` when its session ends (`Intercom.Ended`), whether or not the session ever became the worker;
* with `reason` `lost` when the Requisitioner finds, on a pass, a claim older than 5 minutes
whose session has no live or recovering Instance,
such as a claim whose raise never ran because Jam restarted.

On the same pass, the Requisitioner MUST append `worker.stopped`, with `reason` `lost`,
for a current worker whose session has no live or recovering Instance,
such as one whose stop failed to append when it ended.

A released claim leaves the work item's `status` as it is:
as today, a person moves the issue back to READY to dispatch it again.

## The state

`jam.UnitState` is the identity fields and these:
`title`, `body`, `url`, `state` (the tracker's state name), `status`, `priority`, `labels`, `dispatch`, `class`,
`blockers`, `held`, `gone` (why the issue can't be read in scope, or none), `observed` (the tracker's fields as the adapter last observed them), `echoes` (the statuses Jam started pushing that the adapter hasn't observed since, oldest first), `claim`, `workers`, `prs` (each with its `ci`: `result`, `sha`, `failed`, `link`, and when it changed), `reported` (state and when), `created`, `updated`, `done_at`, and `seq`, the last event applied.

* **Order.** Jam MUST apply a work item's events in `seq` order,
each setting only the fields its row lists.
Projecting the same events again MUST give the same state.
* **Status.** A work item's `status` is one of
`backlog`, `ready`, `in-progress`, `in-review`, `needs-input`, `blocked`, `done`, `canceled`, and `unmapped`.
A work item with `gone` set keeps its last status, and is never dispatched or shown on the board.
An adapter maps a tracker's state to it as the status view's board roles do (`tracker.BoardRole`).
Jam's events and observed ones both set it, and the later event wins.
An `issue.observed` carries `status` only when the tracker's status changed since the adapter last observed it
([import](../../usage/jam/tracker-adapters.md#import)).
An `issue.observed` whose `updated` is earlier than the work item's `updated` is out of date, and MUST set nothing.
When one carries a `status` that is in `echoes`, it is Jam's own move coming back:
it MUST drop the newest echo with that status and every echo before it, and MUST NOT set the work item's `status`.
The moves after it are still on their way, so their echoes stay.
When it carries a `status` that isn't in `echoes`, it is a person's move:
it MUST clear `echoes` and set the work item's `status`.
So a person who moves an issue in the tracker after Jam claimed it moves the work item,
an issue read again for another change, or Jam's own move coming back, doesn't,
and a person's later move back to a status Jam pushed is a move, because that echo was already used up.
* **Blockers.** A blocker is satisfied when its work item's `status` is `done`,
or `canceled` on GitHub (closed as not planned):
as today, any closed GitHub or GitLab issue satisfies its dependents, and a canceled Linear issue still blocks.
A blocker whose work item is `gone` as `deleted` or `unreadable` is never satisfied, and shows the state `unknown` and an empty `Team`,
as a blocker the token can't read does today ([status-view](../../usage/jam/status-view.md));
one `gone` as `out-of-scope` is judged by its status.
The adapter creates a blocker's work item before it records the blocked issue's `blockers`
([reference work items](../../usage/jam/tracker-adapters.md#reference-units)),
so every blocker has a work item to judge.
* **Priority.** A Linear issue's priority, `1` (urgent) to `4` (low), and `0` for none;
always `0` on GitHub and GitLab.
* **Dispatch and class.** `dispatch` is true when a label starts with the project's `dispatch-label-prefix`;
`class` is the rest of the first label that starts with its `class-label-prefix`.

## The store

```go
type UnitStore interface {
	// Append appends evs to unit's stream in one transaction and returns the state after them.
	Append(ctx context.Context, unit ident.ID, evs ...UnitEvent) (UnitState, error)
	// AppendAt appends only while unit's stream is at seq (ErrUnitMoved otherwise).
	AppendAt(ctx context.Context, unit ident.ID, seq int64, evs ...UnitEvent) (UnitState, error)
	// Create mints a unit and appends its unit.created; with a ref, it returns the live unit that already holds it.
	Create(ctx context.Context, project ident.ID, ref *UnitRef, reference bool) (UnitState, error)
	Unit(id ident.ID) (UnitState, bool)
	UnitByRef(connection, key string) (UnitState, bool)
	UnitByIssue(connection, issueID string) (UnitState, bool) // by the tracker's own id
	UnitByLog(log ident.ID) (UnitState, bool)                 // by its work log; the newest unit's, should two hold it
	List(f UnitFilter) []UnitState // by project, connection, statuses, dispatch, reference, gone, and updated since
	Events(unit ident.ID, afterSeq int64, limit int) []UnitEvent
}
```

Each append MUST publish a `unit` [signal](../../usage/jam/signal-format.md) naming the work item, its project, and the last event appended.
It makes the project's Requisitioner run a pass,
and the Jam app's live refresh send `changed` ([signal-hub](../../usage/jam/signal-hub.md#what-consumes-a-signal)).
A reference work item's signal names each project whose work items it blocks.

## Storage

Migration `0034_units.sql` adds three tables:

| Table | Holds |
| --- | --- |
| `units` | One row per work item: `id`, `project_id` (`NULL` for a reference work item), the `ref` (`connection`, `key`, `issue_id`, `url`; unique by `connection` and `key`, and by `connection` and `issue_id`, while set), `reference`, `log_channel_id`. |
| `unit_events` | One row per event, keyed by `unit_id` and `seq`, unique by `unit_id` and `id`: `kind`, `source`, `actor`, `at`, `recorded_at`, `data` (`jsonb`). |
| `unit_state` | One row per work item: `seq` and the projected state (`jsonb`), with `status`, `dispatch`, `gone`, `priority`, and `updated` as columns for `List`. |

An append locks the work item's `units` row, inserts the events, and rewrites its `unit_state` row,
all in one transaction.
The migration backfills a work item for each `work_units` row:
its `unit.created`, with the `ref` from the work log's key,
an `issue.observed` with the issue's title and URL and no `updated` (the zero time), so the adapter's first read isn't out of date,
then a `worker.started` and `worker.stopped` for each worker's turn,
a `unit.reported` for its state, and a `pr.observed` for each PR, in time order.
Migration `0035_drop_work_units.sql` then drops the `work_units`, `work_unit_workers`, and `work_unit_prs` tables,
and indexes `units` by `log_channel_id` for `UnitByLog`, which the rail's views of a work log read ([rail-api](../../usage/jam/rail-api.md)).

## Events API

`GET /app/user/api/work/{key}/events?after=<seq>&limit=<n>` returns the work item's events after `after`,
oldest first, at most `limit` (default `100`, at most `500`).
Access MUST follow the work item's API ([](record.md#api)).
Each event has `seq`, `kind`, `source`, `actor`, `at`, and `data`;
an `issue.observed` event's `body` is left out.
