---
summary: Tracker adapters—one per tracker connection, the only code that calls Linear, GitHub Issues, GitLab Issues, or GitHub pull requests—how each imports its tracker as unit events (changes since a cursor, the resync, reference units), pushes Jam's transitions back through the outbox, carries the comment relay, and keeps to its connection's rate limit.
read_when: You are changing how Jam reads a tracker or writes to one, the `tracker.Adapter` interface or one of its implementations, the outbox (`unit_outbox`) and its retries, the adapter's cursor or resync, reference units, or what a tracker's rate limit holds up.
owns: "`tracker.Adapter` and its implementations, import (cursor, resync, reference units), the outbox and its push rules, the adapter's rate-limit handling, and its status. Does NOT own the events and the state they project (work-unit-stream.md), the Requisitioner (requisitioner.md), the webhook route and the backstop's health check (requisitioner.md#webhooks-and-the-backstop-poll), or the comment relay's mapping of comments to entries (intercom.md)."
prereqs: work-unit-stream.md for the events an adapter appends; requisitioner-config.md for the connections and state maps
tier: leaf
updated: 2026-12-13
normative: true
---
# Tracker adapters

A **tracker adapter** is the one piece of Jam that talks to a tracker.
`jam serve` runs one per connection that some project's `requisitioner` block names,
as its tracker or as its `pull-requests`.
It reads the tracker into unit events ([](work-unit-stream.md)),
pushes Jam's transitions back,
and carries the comment relay's calls.
A `github` connection's adapter reads both the repo's issues and the units' pull requests:
the PR watcher is its pull request side.
Everything else in Jam reads the units' state,
except a raise, which reads the issue's comments through the adapter for the session's brief.
So each connection has one adapter, on one rate limit,
however many projects, people, and pages use it.

## The interface

```go
type Adapter interface {
	// Changes lists the issues in scope updated at or after the cursor, and the cursor to pass next.
	Changes(ctx context.Context, since Cursor) ([]Issue, Cursor, error)
	// Snapshot lists every open issue in scope, and those done since doneSince.
	Snapshot(ctx context.Context, doneSince time.Time) ([]Issue, error)
	// Issues reads the issues with these keys, in scope or not; archived ones only when archived is true.
	// An issue in the Linear trash is returned with Trashed set.
	Issues(ctx context.Context, keys []string, archived bool) ([]Issue, error)
	// Comments lists an issue's comments, for a ticket session's brief.
	Comments(ctx context.Context, key string) ([]scheduler.Comment, error)
	// Push makes one change to an issue: a transition or a comment.
	Push(ctx context.Context, op Op) error
}
```

`tracker.Issue` is an issue normalized for `issue.observed`:
its key, the tracker's id, and the event's fields,
with `status` mapped from the block's `states` and blockers as keys,
and `Trashed` set for a Linear issue in the trash.
The Linear, GitHub Issues, and GitLab Issues clients implement it,
and the comment relay's calls (`CommentFeed`, `CommentFeedCursor`, `Viewer`) stay on the same client.
The PR watcher is the pull request side of a `github` connection's adapter
([work-units](work-units.md#the-pr-watcher)):
it appends `pr.observed` and `pr.reviewed` events,
and posts its work-log entries from them, with the same ids.

The scope is the connection's tracker scope in each project that uses it:
the Linear `team`, the GitHub `repo`, or the GitLab `project`.

## Import

* **When.** An adapter MUST read `Changes` when a signal arrives on its connection,
coalescing a burst into one read,
and at the connection's poll interval:
`runtime.dispatch.backstop-interval` while its signals are healthy, else the shortest `poll-interval` of the blocks that name it.
* **What it appends.** For each issue `Changes` returns,
the adapter MUST find the unit by its `ref` (`UnitStore.UnitByRef`), creating it when it has none,
and MUST append `issue.observed` with the fields that changed in the tracker
since the adapter's previous observation of the issue (the unit's `observed` fields),
and only when some field other than `updated` did.
So a comment that bumps an issue's `updated` appends nothing,
and a read that finds the status unchanged carries no `status`,
so it can't undo one of Jam's moves.
Whether an observed status moves the unit, or is Jam's own move coming back, is the projection's ([the state](work-unit-stream.md#the-state)).
* **Blockers.** Before it appends an issue's `blockers`,
the adapter MUST make sure each blocker has a unit,
reading any that has none with `Issues`, archived issues included, and observing it, in scope or not ([reference units](#reference-units)),
so a completed blocker that Linear archived on its own still satisfies its dependents, as today.
An issue with more relations than the adapter reads (50 on Linear) MUST be observed with `held` true,
so the Requisitioner holds it, as dispatch does today,
and the status view shows it waiting on `more relations than read` ([status-view](status-view.md)).
* **The cursor.** It MUST persist its cursor, the latest `updated` it has read, whether or not it appended anything, in `adapter_cursors`,
and re-read from it after a restart;
re-reading an issue appends nothing, by the event's id.
* **Calls.** Linear reads the team's issues filtered by `updatedAt`, 50 a page;
GitHub, the repo's issues with `since`, 100 a page, skipping pull requests;
GitLab, the project's issues with `updated_after`, 100 a page.
A quiet poll costs one call.

### The resync

`Changes` doesn't see an issue that was deleted or moved out of scope.
So at start, and every `runtime.dispatch.resync-interval` (default `6h`),
the adapter MUST read `Snapshot` for the last 48 hours,
observe each issue as `Changes` does,
then read with `Issues`, archived issues left out,
each unit of the connection that isn't a reference unit, is missing from the snapshot,
and is open or `gone` for a reason other than `deleted`.
Then, for every unit it read, from the snapshot or with `Issues`, the adapter MUST:

* append `issue.gone` with `out-of-scope` when the issue is outside every scope that the connection's projects use;
* append `issue.gone` with `deleted` when `Issues` returns it `Trashed`, or the tracker says it was deleted;
* append `issue.gone` with `unreadable` when `Issues` doesn't return it otherwise;
* append `issue.back` when the issue is in scope again and the unit is `gone`;
* append `unit.moved` when the project whose scope holds the issue isn't the unit's project,
so a team handed from one project to another takes its units, and their work logs, with it;
* observe it as `Changes` does.

`issue.gone` and `issue.back` leave `status` as it is, so a unit that comes back has the status it had,
and the observation after it carries whatever changed meanwhile.
A unit already `gone` for the same reason since its last observation appends nothing, by the event's id.
A `gone` unit is never dispatched, and its outbox rows are dropped.
A trashed blocker with no unit gets one, `gone` as `deleted`.

`unit.moved` sets the unit's work log channel's project to the new one,
so the log is read and reached through the new project ([intercom](intercom.md));
its key, `<connection>/<key>`, stays as it was.
A block's change of scope or connection MUST start a resync at once, on each connection it named before and after the change,
and an adapter whose connection no block names any longer MUST run one last resync before it stops.
The Requisitioner lists only units on its block's connection and in its scope ([requisitioner](requisitioner.md#the-flow-per-poll)),
so no unit left behind by a change is raised, even before the resync has run.

### Reference units

When an issue's blocker is outside every scope that the connection's projects use,
the adapter reads it as any blocker,
and keeps it as a **reference** unit of the connection, with no project:
it is observed like any other unit, never dispatched, and shown only as a blocker,
and one reference unit serves every project whose units it blocks.
The adapter MUST refresh reference units at each resync,
and when it observes a unit that they block.
A blocker the token can't read is a reference unit with `status` `unmapped` and the key as its title.

## The outbox

Each Jam event that the tracker must reflect adds its rows to `unit_outbox`,
in the same transaction as the event, one row for each change:

| Event | Rows |
| --- | --- |
| `unit.claimed` | move the issue to `in-progress` |
| `raise.failed` | a comment with the error, the unit's project, and the event's `role`; then a move to `needs-input` |
| `unit.reported` | move the issue to the reported state |
| `unit.blocked` | a comment saying why; then a move to `blocked` |

A native unit has no ref, so its events add no row.

* **Order.** The adapter MUST push a unit's rows in order, one at a time,
and MAY push different units' rows at once.
* **Started.** Before it first tries a row, the adapter MUST make the superseded check below
and append `push.started`, naming the row, in one step:
`UnitStore.AppendAt` at the `seq` the check read, checking again when the unit has moved.
So the move's echo is recorded whether or not the tracker answers ([the state](work-unit-stream.md#the-state)),
and no observation comes between the check and the echo.
A retry of the row appends nothing more, by the event's id.
* **Retries.** A failed push MUST be retried with backoff, from 2 s doubling to 5 min,
and after 24 hours it MUST be marked failed, appending `push.failed`, which drops the row's echo,
with an entry in the unit's work log that says so.
If the tracker did apply a push that Jam counted as failed, such as one that timed out,
the next read counts its status as a person's move and clears the newer echoes;
the unit then holds the status the tracker holds, so the two still agree.
* **Superseded.** Before it pushes a move,
the adapter MUST skip it when an `issue.observed` after the row's event set the unit's `status`.
A skipped row appends no `push.started`, so it leaves no echo.
Only a status that changed in the tracker, and isn't Jam's own move coming back, sets it:
so a person's move in the tracker wins over an older one of Jam's,
and a stale or out-of-date read never does.
* **Callers don't wait.** `POST /report`, a raise failure, and a teardown return once the event is appended,
whether or not the tracker has the change yet ([turn-end](turn-end.md#reporting-a-ticket)).

The work-log entries that the comment relay mirrors to the issue keep the relay's own delivery queue ([intercom](intercom.md#enabling-it)).

Migration `0033_units.sql` adds `unit_outbox`, one row per push
(`id`, a sequence, which orders a unit's rows; `unit_id`, `seq`, `connection`, the `op`, `attempts`, `next_at`, `done_at`, `failed_at`, `error`),
and `adapter_cursors`, which holds each connection's cursors.

## Rate limits

A `tracker.RateLimitError` MUST stop every call on the connection,
import, resync, pushes, the PR watcher's reads, the relay's, and a raise's read of comments,
until its `RetryAfter` has passed.
Pushes come first when it lifts, then import, then the PR watcher, then the relay.

## Status

The Requisitioner's status shows each adapter of its project:
its cursor, its last read and its error, the time a rate limit lifts,
and its outbox's pending and failed rows.
