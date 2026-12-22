---
summary: The unit of work as Jam's own record—its id (`wrk_…`), its tracker reference, its event stream (the kinds, who appends each, idempotent ids), the state Jam projects from the stream (among it the unit's `parent` and each merged pull request's `merge_commit`), the `UnitStore` interface, its tables and backfill, and `GET /app/user/api/work/\{key}/events`.
read_when: You are adding or changing a kind of unit event, how the unit's state is projected (its `parent`, a PR's `merge_commit`), the `UnitStore` interface or its tables (`units`, `unit_events`, `unit_state`), the migrations that backfill them from the old `work_units` tables and then drop those, or anything in Jam that reads a unit's state in place of asking a tracker.
owns: the unit's identity and reference, the event kinds and their fields, the projection rules and normalized statuses, `jam.UnitStore`, the `units`, `unit_events`, and `unit_state` tables and their backfill, and the events API. Does NOT own the adapters that observe trackers and push to them (tracker-adapters.md), the Requisitioner's use of the state (requisitioner.md), the work log (intercom.md), or the unit's other API and page (work-units.md).
prereqs: work-units.md for the unit's API and page; tracker-adapters.md for where observed events come from
tier: leaf
updated: 2026-12-22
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
| - | - |
| `id` | The unit's id, `wrk_` and an `ident` body (`ident.WorkUnit`), minted when the unit is created. It never changes. |
| `project` | The project the unit belongs to; none for a reference unit. |
| `ref` | The tracker issue behind the unit: its `connection`, by the connection's id (`con_…`), its `key` (`AET-42`, `owner/repo#12`, `group/project#12`), the tracker's own `issue` id, and its `url`. The `issue` id MUST be unique within the connection across every repository, project, or team it reaches: Linear's issue id, GitHub's issue node id, or GitLab's global issue `id`, never a per-repository number such as a GitHub issue number or a GitLab `iid`. A unit has at most one; a **native** unit has none. Nothing creates a native unit yet: the model allows one, and a later change adds a way to make one. |
| `reference` | `true` for a unit outside every tracker scope of its connection's projects, imported only because a unit in scope is blocked by it ([](tracker-adapters.md#reference-units)). One reference unit serves every project whose units it blocks. |
| `log` | The unit's work log, once it has one ([](intercom.md)). |

Two live units MUST NOT share a `ref`'s `connection` and `key`.
Wherever Jam takes a unit's key, such as `work:<key>`, `worker:<key>`, and the API's `{key}`,
it MUST take the `ref`'s key, in the forms it takes today ([comms-addressing](comms-addressing.md));
the API's `{key}` also takes the unit's `id`.
Jam MUST find a unit's work log through the unit (`units.log_channel_id`), never by the log's channel key:
a target, a raise, and the relay's delivery each find the unit first, by its `ref` or its `id`, then its log.
A session raised on a unit carries the unit's `id` (`Instance.UnitID`), set at the raise,
and its report, its own-ticket checks, its log, and its teardown find the unit by that id,
so they hold when the issue's key changes while it runs.
A key the `ref` held before is an alias: `UnitByRef` MUST find the unit by it too (`unit_aliases`),
so a target or a session that still names the old key reaches the same unit.
A display of a session's ticket key (`Instance.Unit`), such as the session header's ticket, the admin console's agent lists, or an escalation's subject,
shows the key the session was raised with after the key changes, and that old key stays valid wherever Jam takes a unit's key.
A native unit's work log is keyed `jam/<id>` within its project,
and a tracker-backed unit's `<connection>/<key>`, by the `ref`'s current key:
when the key changes, Jam MUST re-key the log and re-bind it to the issue's new key
in the same transaction as the `issue.observed` that changes it,
so the relay delivers the issue's comments to the log under its new key.
A room that holds the old key's binding is re-bound to the new key in that transaction too.
When another live channel already holds the new key's binding, which only a unit of the same issue's can,
Jam MUST keep the unit's log, and log a warning that names both channels.

## Events

| Field | Holds |
| - | - |
| `unit` | The unit's id. |
| `seq` | The event's place in the unit's stream: `1` for the first, then one more for each, with no gaps. |
| `id` | The event's id, unique within the unit. |
| `kind` | One of the kinds below. |
| `source` | `jam`, or the id (`con_…`) of the connection whose adapter observed it, as in `ref`. |
| `actor` | Who acted, when known: a session, a member, or a tracker account (`directory.author`'s form). |
| `at` | When it happened, by its source. |
| `recorded` | When Jam appended it. |
| `data` | The kind's fields, as JSON. |

Appending an event whose `id` the unit already holds MUST be a no-op that returns the held event's `seq`,
so a re-poll, a retried request, or a restart appends nothing twice.
An `issue.observed` event's id names what was observed, `<connection>:<issue>:<updated>`,
and a `pr.observed`'s or `pr.reviewed`'s is its work-log entry's id ([pr-watcher](pr-watcher.md#what-it-posts)), and a `ci.changed`'s is fresh;
`issue.gone`, `issue.back`, and `unit.moved` have fresh ids, and the adapter appends them only when they change the unit's state
([the resync](tracker-adapters.md#the-resync));
a Jam event's id is a fresh `ident` body unless its row says otherwise.

| Kind | Source | Data | Sets |
| - | - | - | - |
| `unit.created` | `jam` | `project`, `ref`, `reference` | identity; `status` `backlog` |
| `issue.observed` | adapter | `updated`, and the fields that changed among `key`, `issue` (the tracker's id, which the first observation of a backfilled unit sets), `title`, `body`, `parent` (its parent issue's unit id), `url`, `state`, `status`, `priority`, `labels`, `blockers` (unit ids), `held` (more relations than the adapter reads), `created`, `done_at` | `observed` and `updated`; those fields, but `status` only as [the state](#the-state) says; `dispatch` and `class` from `labels` |
| `issue.gone` | adapter | `reason`: `deleted`, `out-of-scope`, or `unreadable` | `gone` (the reason); `status` unchanged |
| `issue.back` | adapter | none | `gone` cleared |
| `unit.moved` | adapter | `project`, `from` | `project`: the project whose tracker scope holds the issue now; `reference` cleared; the work log moves with it |
| `unit.claimed` | `jam` | `session`, `role`; id `claim:<session>` | `claim` (the session, the role, and when); `status` `in-progress` |
| `claim.released` | `jam` | `session`, `reason`: `ended` or `lost`; id `release:<session>` | `claim` cleared, when that session holds it |
| `raise.failed` | `jam` | `session`, `role`, `error` | `claim` cleared; `status` `needs-input` |
| `worker.started` | `jam` | `session`, `label`; id `start:<session>` | a new worker, stopping the current one |
| `worker.stopped` | `jam` | `session`, `reason`: `ended` or `lost`; id `stop:<session>` | that worker's stop |
| `unit.reported` | `jam` | `state`, `summary`, `pr`, `session` | `reported`, `status` the reported state; `pr` as a new `open` PR when the unit has none with its URL |
| `unit.blocked` | `jam` | `session`, `reason` (an unfinished session ended); id `block:<session>` | `reported` and `status` `blocked` |
| `pr.observed` | adapter | `url`, `number`, `title`, `state`, and `merge_commit` once the PR has merged | that PR's fields |
| `pr.reviewed` | adapter | `url`, `review`, `outcome`, `link` | nothing; the PR watcher's work-log entry |
| `ci.changed` | adapter | `url` (the PR's), `sha` (its head commit), `result`, `failed`, `link` (the checks page, or the pipeline) ([pr-watcher](pr-watcher.md#the-ci-result)) | that PR's `ci` |
| `push.started` | `jam` | `push` (the outbox row's `id`), `status` (a move's status; none for a comment); id `push:<row id>` | a move's status added to `echoes`, with the row's `id` |
| `push.failed` | `jam` | `push`, `error`; id `push-failed:<row id>` | that row's echo dropped |

The Requisitioner MUST append `unit.claimed` only when the unit's stream is still at the `seq` it read,
so two claims of one unit can't both succeed (`UnitStore.AppendAt`).
A claim MUST be released (`claim.released`), so a unit can be dispatched again once its session is gone:

* with `reason` `ended` when its session ends (`Intercom.Ended`), whether or not the session ever became the worker;
* with `reason` `lost` when the Requisitioner finds, on a pass, a claim older than 5 minutes
  whose session has no live or recovering Instance,
  such as a claim whose raise never ran because Jam restarted.

On the same pass, the Requisitioner MUST append `worker.stopped`, with `reason` `lost`,
for a current worker whose session has no live or recovering Instance,
such as one whose stop failed to append when it ended.

A released claim leaves the unit's `status` as it is:
as today, a person moves the issue back to READY to dispatch it again.

## The state

`jam.UnitState` is the identity fields and these:
`title`, `body`, `url`, `state` (the tracker's state name), `status`, `priority`, `labels`, `dispatch`, `class`,
`blockers`, `parent` (its parent unit's id, which the adapter reads with the relations, or none), `held`, `gone` (why the issue can't be read in scope, or none), `observed` (the tracker's fields as the adapter last observed them), `echoes` (the statuses Jam started pushing that the adapter hasn't observed since, oldest first), `claim`, `workers`, `prs` (each with its `ci`: `result`, `sha`, `failed`, `link`, and when it changed), `reported` (state and when), `created`, `updated`, `done_at`, and `seq`, the last event applied.

* **Order.** Jam MUST apply a unit's events in `seq` order,
  each setting only the fields its row lists.
  Projecting the same events again MUST give the same state.
* **Status.** A unit's `status` is one of
  `backlog`, `ready`, `in-progress`, `in-review`, `needs-input`, `blocked`, `done`, `canceled`, and `unmapped`.
  A unit with `gone` set keeps its last status, and is never dispatched or shown on the board.
  An adapter maps a tracker's state to it as the status view's board roles do (`tracker.BoardRole`).
  Jam's events and observed ones both set it, and the later event wins.
  An `issue.observed` carries `status` only when the tracker's status changed since the adapter last observed it
  ([import](tracker-adapters.md#import)).
  An `issue.observed` whose `updated` is earlier than the unit's `updated` is out of date, and MUST set nothing.
  When one carries a `status` that is in `echoes`, it is Jam's own move coming back:
  it MUST drop the newest echo with that status and every echo before it, and MUST NOT set the unit's `status`.
  The moves after it are still on their way, so their echoes stay.
  When it carries a `status` that isn't in `echoes`, it is a person's move:
  it MUST clear `echoes` and set the unit's `status`.
  So a person who moves an issue in the tracker after Jam claimed it moves the unit,
  an issue read again for another change, or Jam's own move coming back, doesn't,
  and a person's later move back to a status Jam pushed is a move, because that echo was already used up.
* **Blockers.** A blocker is satisfied when its unit's `status` is `done`,
  or `canceled` on GitHub (closed as not planned):
  as today, any closed GitHub or GitLab issue satisfies its dependents, and a canceled Linear issue still blocks.
  A blocker whose unit is `gone` as `deleted` or `unreadable` is never satisfied, and shows the state `unknown` and an empty `Team`,
  as a blocker the token can't read does today ([status-view](status-view.md));
  one `gone` as `out-of-scope` is judged by its status.
  The adapter creates a blocker's unit before it records the blocked issue's `blockers`
  ([reference units](tracker-adapters.md#reference-units)),
  so every blocker has a unit to judge.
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
	List(f UnitFilter) []UnitState // by project, connection, statuses, dispatch, reference, gone, updated since, and busy (a claim or a current worker)
	Events(unit ident.ID, afterSeq int64, limit int) []UnitEvent
}
```

Each append MUST publish a `unit` [signal](signal-format.md) naming the unit, its project, and the last event appended.
It makes the project's Requisitioner run a pass,
and the Jam app's live refresh send `changed` ([signal-hub](signal-hub.md#what-consumes-a-signal)).
A reference unit's signal names each project whose units it blocks.

## Storage

Migration `0034_units.sql` adds three tables:

| Table | Holds |
| - | - |
| `units` | One row per unit: `id`, `project_id` (`NULL` for a reference unit), the `ref` (`connection`, `key`, `issue_id`, `url`; unique by `connection` and `key`, and by `connection` and `issue_id`, while set), `reference`, `log_channel_id`. |
| `unit_events` | One row per event, keyed by `unit_id` and `seq`, unique by `unit_id` and `id`: `kind`, `source`, `actor`, `at`, `recorded_at`, `data` (`jsonb`). |
| `unit_state` | One row per unit: `seq` and the projected state (`jsonb`), with `status`, `dispatch`, `gone`, `priority`, and `updated` as columns for `List`. |

An append locks the unit's `units` row, inserts the events, and rewrites its `unit_state` row,
all in one transaction.
The migration backfills a unit for each `work_units` row:
its `unit.created`, with the `ref` from the work log's key,
an `issue.observed` with the issue's title and URL and no `updated` (the zero time), so the adapter's first read isn't out of date,
then a `worker.started` and `worker.stopped` for each worker's turn,
a `unit.reported` for its state, and a `pr.observed` for each PR, in time order.
Migration `0035_drop_work_units.sql` then drops the `work_units`, `work_unit_workers`, and `work_unit_prs` tables,
and indexes `units` by `log_channel_id` for `UnitByLog`, which the rail's views of a work log read ([rail-api](rail-api.md)).

## Events API

`GET /app/user/api/work/{key}/events?after=<seq>&limit=<n>` returns the unit's events after `after`,
oldest first, at most `limit` (default `100`, at most `500`).
Access MUST follow the unit's API ([](work-units.md#api)).
Each event has `seq`, `kind`, `source`, `actor`, `at`, and `data`;
an `issue.observed` event's `body` is left out.
