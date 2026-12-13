---
summary: The unit of work as Jam's own record—its id (`wrk_…`), its tracker reference, its event stream (the kinds, who appends each, idempotent ids), the state Jam projects from the stream, the `UnitStore` interface, its tables and backfill, and `GET /app/user/api/work/\{key}/events`.
read_when: You are adding or changing a kind of unit event, how the unit's state is projected, the `UnitStore` interface or its tables (`units`, `unit_events`, `unit_state`), the migration that backfills them from `work_units`, or anything in Jam that reads a unit's state in place of asking a tracker.
owns: the unit's identity and reference, the event kinds and their fields, the projection rules and normalized statuses, `jam.UnitStore`, the `units`, `unit_events`, and `unit_state` tables and their backfill, and the events API. Does NOT own the adapters that observe trackers and push to them (tracker-adapters.md), the Requisitioner's use of the state (requisitioner.md), the work log (intercom.md), or the unit's other API and page (work-units.md).
prereqs: work-units.md for the unit's API and page; tracker-adapters.md for where observed events come from
tier: leaf
updated: 2026-12-13
normative: true
---
# The unit of work's event stream

A unit of work is Jam's own record of one piece of work,
kept whether or not a tracker issue backs it.
Every change to a unit is an **event**, appended to the unit's stream,
and the unit's **state** is projected from its events.
Nothing writes the state directly.
Jam's operations, such as dispatch, reports, ticket lookup, and the status view,
read the state and MUST NOT ask a tracker for something the state holds.
The trackers' side, reading them into events and writing Jam's transitions back, is the adapters' ([](tracker-adapters.md)).

## Identity

| Field | Holds |
| --- | --- |
| `id` | The unit's id, `wrk_` and an `ident` body (`ident.WorkUnit`), minted when the unit is created. It never changes. |
| `project` | The project the unit belongs to. |
| `ref` | The tracker issue behind the unit: its `connection`, its `key` (`AET-42`, `owner/repo#12`, `group/project#12`), the tracker's own `issue` id, and its `url`. A unit has at most one; a **native** unit has none. |
| `reference` | `true` for a unit outside the project's tracker scope, imported only because a unit in scope is blocked by it ([](tracker-adapters.md#reference-units)). |
| `log` | The unit's work log, once it has one ([](intercom.md)). |

Two live units MUST NOT share a `ref`'s `connection` and `key`.
Wherever Jam takes a unit's key, such as `work:<key>`, `worker:<key>`, and the API's `{key}`,
it MUST take the `ref`'s key or the unit's `id`.
A native unit's work log is keyed `jam/<id>` within its project,
and a tracker-backed unit's keeps its `<connection>/<key>`.

## Events

| Field | Holds |
| --- | --- |
| `unit` | The unit's id. |
| `seq` | The event's place in the unit's stream: `1` for the first, then one more for each, with no gaps. |
| `id` | The event's id, unique within the unit. |
| `kind` | One of the kinds below. |
| `source` | `jam`, or the name of the connection whose adapter observed it. |
| `actor` | Who acted, when known: a session, a member, or a tracker account (`directory.author`'s form). |
| `at` | When it happened, by its source. |
| `recorded` | When Jam appended it. |
| `data` | The kind's fields, as JSON. |

Appending an event whose `id` the unit already holds MUST be a no-op that returns the held event's `seq`,
so a re-poll, a retried request, or a restart appends nothing twice.
An observed event's id names what was observed
(`<connection>:<issue>:<updated>` for an issue, the PR watcher's `pr:` ids for a pull request);
a Jam event's id is a fresh `ident` body unless its row says otherwise.

| Kind | Source | Data | Sets |
| --- | --- | --- | --- |
| `unit.created` | `jam` | `project`, `ref`, `reference` | identity; `status` `backlog` |
| `issue.observed` | adapter | the fields that changed among `title`, `body`, `url`, `state`, `status`, `priority`, `labels`, `blockers` (unit ids), `created`, `updated`, `done_at` | `observed`; those fields, but `status` only as [the state](#the-state) says; `dispatch` and `class` from `labels` |
| `issue.gone` | adapter | `reason`: `deleted`, `out-of-scope`, or `unreadable` | `status` `gone` |
| `unit.claimed` | `jam` | `session`, `role`; id `claim:<session>` | `claim`; `status` `in-progress` |
| `claim.released` | `jam` | `session`; id `release:<session>` | `claim` cleared, when that session holds it |
| `raise.failed` | `jam` | `session`, `role`, `error` | `claim` cleared; `status` `needs-input` |
| `worker.started` | `jam` | `session`, `label`; id `start:<session>` | a new worker, stopping the current one |
| `worker.stopped` | `jam` | `session`; id `stop:<session>` | that worker's stop |
| `unit.reported` | `jam` | `state`, `summary`, `pr`, `session`; id `report:<session>:<hash>`, the SHA-256 of the state, summary, and `pr` | `reported`, `status` the reported state; `pr` as a new `open` PR when the unit has none with its URL |
| `unit.blocked` | `jam` | `session`, `reason` (an unfinished session ended); id `block:<session>` | `reported` and `status` `blocked` |
| `pr.observed` | adapter | `url`, `number`, `title`, `state` | that PR's fields |
| `pr.reviewed` | adapter | `url`, `review`, `outcome`, `link` | nothing; the PR watcher's work-log entry |

The Requisitioner MUST append `unit.claimed` only when the unit's stream is still at the `seq` it read,
so two claims of one unit can't both succeed (`UnitStore.AppendAt`).
When a session ends (`Intercom.Ended`), Jam MUST append `claim.released` for each unit whose claim it holds,
so a unit can be dispatched again once its session is gone,
whether or not the session ever became its worker.

## The state

`jam.UnitState` is the identity fields and these:
`title`, `body`, `url`, `state` (the tracker's state name), `status`, `priority`, `labels`, `dispatch`, `class`,
`blockers`, `observed` (the tracker's fields as the adapter last observed them), `claim`, `workers`, `prs`, `reported` (state and when), `created`, `updated`, `done_at`, and `seq`, the last event applied.

* **Order.** Jam MUST apply a unit's events in `seq` order,
each setting only the fields its row lists.
Projecting the same events again MUST give the same state.
* **Status.** A unit's `status` is one of
`backlog`, `ready`, `in-progress`, `in-review`, `needs-input`, `blocked`, `done`, `canceled`, `unmapped`, and `gone`.
An adapter maps a tracker's state to it as the status view's board roles do (`tracker.BoardRole`).
Jam's events and observed ones both set it, and the later event wins.
An `issue.observed` sets it only when the tracker's status changed since the adapter last observed it,
and isn't the status of the adapter's last push for the unit
([import](tracker-adapters.md#import)):
so a person who moves an issue in the tracker after Jam claimed it moves the unit,
and an issue read again for another change, or Jam's own move coming back, doesn't.
* **Blockers.** A blocker is satisfied when its unit's `status` is `done`
(a closed GitHub or GitLab issue is `done`; a `canceled` Linear issue still blocks, as it does today).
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
	List(f UnitFilter) []UnitState // by project, statuses, dispatch, reference, and updated since
	Events(unit ident.ID, afterSeq int64, limit int) []UnitEvent
}
```

Each append MUST publish a `changed` signal naming the unit and its project,
which wakes the project's Requisitioner and refreshes the Jam app's views.

## Storage

Migration `0033_units.sql` adds three tables:

| Table | Holds |
| --- | --- |
| `units` | One row per unit: `id`, `project_id`, the `ref` (`connection`, `key`, `issue_id`, `url`; unique by `connection` and `key` while set), `reference`, `log_channel_id`. |
| `unit_events` | One row per event, keyed by `unit_id` and `seq`, unique by `unit_id` and `id`: `kind`, `source`, `actor`, `at`, `recorded_at`, `data` (`jsonb`). |
| `unit_state` | One row per unit: `seq` and the projected state (`jsonb`), with `status`, `dispatch`, `priority`, and `updated` as columns for `List`. |

An append locks the unit's `units` row, inserts the events, and rewrites its `unit_state` row,
all in one transaction.
The migration backfills a unit for each `work_units` row:
its `ref` from the work log's key and the issue's title and URL,
then a `worker.started` and `worker.stopped` for each worker's turn,
a `unit.reported` for its state, and a `pr.observed` for each PR, in time order.
Migration `0034_drop_work_units.sql` then drops the `work_units`, `work_unit_workers`, and `work_unit_prs` tables.

## Events API

`GET /app/user/api/work/{key}/events?after=<seq>&limit=<n>` returns the unit's events after `after`,
oldest first, at most `limit` (default `100`, at most `500`).
Access MUST follow the unit's API ([](work-units.md#api)).
Each event has `seq`, `kind`, `source`, `actor`, `at`, and `data`;
an `issue.observed` event's `body` is left out.
