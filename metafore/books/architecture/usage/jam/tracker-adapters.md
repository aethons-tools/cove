---
summary: Tracker adapters—one per tracker connection, the only code that calls Linear, GitHub Issues, GitLab Issues, or GitHub or GitLab pull requests—how each imports its tracker as unit events (changes since a cursor, the resync, reference units), pushes Jam's transitions back through the outbox, carries the comment relay, and keeps to its connection's rate limit.
read_when: You are changing how Jam reads a tracker or writes to one, the `tracker.Adapter` interface or one of its implementations, the outbox (`unit_outbox`) and its retries, the adapter's cursor or resync, reference units, or what a tracker's rate limit holds up.
owns: "`tracker.Adapter` and its implementations, import (cursor, resync, reference units), the outbox and its push rules, the adapter's rate-limit handling, and its status. Does NOT own the events and the state they project (work-unit-stream.md), the Requisitioner (requisitioner.md), the webhook route and the backstop's health check (requisitioner.md#webhooks-and-the-backstop-poll), or the comment relay's mapping of comments to entries (intercom.md)."
prereqs: work-unit-stream.md for the events an adapter appends; requisitioner-config.md for the connections and state maps
tier: leaf
updated: 2026-12-22
normative: true
---

# Tracker adapters

A **tracker adapter** is the one piece of Jam that talks to a tracker.
`jam serve` runs one per connection that some project's `requisitioner` block names,
as its tracker or as its `pull-requests`.
It reads the tracker into unit events ([](work-unit-stream.md)),
pushes Jam's transitions back,
and carries the comment relay's calls.
A `github` or `gitlab` connection's adapter reads both its issues and the units' pull requests (on GitLab, merge requests):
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
its key, the tracker's id (unique within the connection: [identity](work-unit-stream.md#identity)), and the event's fields,
with `status` mapped from the block's `states`, and its blockers and parent as keys,
and `Trashed` set for a Linear issue in the trash.
The Linear, GitHub Issues, and GitLab Issues clients implement it,
and the comment relay's calls (`CommentFeed`, `CommentFeedCursor`, `Viewer`) stay on the same client.
The PR watcher is the pull request side of a `github` or `gitlab` connection's adapter
([](pr-watcher.md)):
it appends `pr.observed`, `pr.reviewed`, and `ci.changed` events,
and posts a work-log entry for each `pr.reviewed`, and for a `pr.observed` that merges or closes a PR, with the same id;
a `ci.changed` posts none.

The scope is the connection's tracker scope in each project that uses it:
the Linear `team`, the GitHub `repo`, or the GitLab `project`.

## Import

* **When.** An adapter MUST read `Changes` when a signal arrives on its connection,
  coalescing a burst into one read,
  and at the connection's poll interval:
  `runtime.dispatch.backstop-interval` while its signals are healthy, else the shortest `poll-interval` of the blocks that name it.
* **What it appends.** For each issue `Changes` returns,
  the adapter MUST find the unit by its `ref` (`UnitStore.UnitByRef`), or by the tracker's id (`UnitStore.UnitByIssue`),
  or, for a backfilled unit that no observation has given its tracker id yet, by a key the issue had before (`previousIdentifiers` on Linear),
  creating it when it has none of these,
  and MUST append `issue.observed` with the fields that changed in the tracker
  since the adapter's previous observation of the issue (the unit's `observed` fields),
  and only when some field other than `updated` did.
  When the issue's place differs from the unit's (it came back into scope, or another project's scope holds it),
  the adapter MUST apply the place rules of [the resync](#the-resync) to it at once, so a move or a return doesn't wait for the next resync.
  An issue that leaves every scope isn't in `Changes`, so only the resync finds it.
  So a comment that bumps an issue's `updated` appends nothing,
  and a read that finds the status unchanged carries no `status`,
  so it can't undo one of Jam's moves.
  Whether an observed status moves the unit, or is Jam's own move coming back, is the projection's ([the state](work-unit-stream.md#the-state)).
* **Blockers.** Before it appends an issue's `blockers`,
  the adapter MUST make sure each blocker has a unit,
  reading any that has none with `Issues`, archived issues included, and observing it, in scope or not ([reference units](#reference-units)),
  so a completed blocker that Linear archived on its own still satisfies its dependents, as today.
  An issue with more relations than the adapter reads (50 on Linear),
  or whose relations Linear answers with an error (a blocker the token can't read, say), MUST be observed with `held` true,
  and an error on one issue's relations MUST NOT fail the rest of the read,
  so the Requisitioner holds it, as dispatch does today,
  and the status view shows it waiting on `more relations than read` ([status-view](status-view.md)).
* **Parent.** An issue's `parent` is its parent issue's unit id,
  read with the issue's relations:
  Linear's `parent` (its id when the token can't read its key;
  none when Linear answers the parent with an error, which doesn't fail the read),
  and GitHub's sub-issue parent (`parent_issue_url`), in whichever repository holds it.
  GitLab gives none for now.
  Unlike a blocker, a parent with no unit isn't read:
  a parent that has no unit, or is outside every scope the connection's projects use
  (a [reference unit](#reference-units), or one `gone` as `out-of-scope`),
  MUST be observed as none.
  So that a parent read in the same `Changes` or `Snapshot` has its unit first,
  the adapter MUST observe a parent before its children in that read.
  A child keeps the `parent` it was last observed with until the tracker updates the child again.
* **The cursor.** It MUST keep one cursor for each tracker scope that its connection's blocks name
  (a Linear team, a GitHub repository, or a GitLab project).
  A `Cursor` holds them by scope (`Cursor.Scopes`).
  It MUST persist each scope's cursor (the latest `updated` it has read in that scope, but on GitLab as below), whether or not it appended anything,
  as one `adapter_cursors` row per connection and scope,
  and one row with an empty scope that holds the earliest of them,
  and re-read from them after a restart;
  re-reading an issue appends nothing, by the event's id.
  On GitLab, which pages by offset, a read of more than one page MUST move the cursor no further than the first page's latest `updated`,
  since an issue updated during the read shifts the later pages and one is skipped;
  the next read reads the later pages again.
  A cursor MUST NOT stick where it was while there are later updates:
  when every issue Linear or GitLab reads up to its page cap shares the cursor's `updated`, it MUST read on past the cap until a later one turns up or the pages run out,
  and return every issue it read;
  and when GitLab's whole first page does while it read a later one, or it read past the cap, the cursor MUST move one millisecond past it instead (GitLab's `updated_at` is in milliseconds), even when the pages ran out without a later one,
  so the next read reads every issue updated after the cursor's `updated` again.
  GitLab's read past the cap widens the offset-paging window: an issue updated during it can skip one that shares the cursor's `updated`, and the cursor then moves past it.
* **Calls.** Linear reads the team's issues filtered by `updatedAt`, 50 a page;
  GitHub, the repo's issues with `since`, 100 a page, skipping pull requests;
  GitLab, the project's issues with `updated_after`, 100 a page.
  A quiet poll costs one call.

### The resync

`Changes` doesn't see an issue that was deleted or moved out of scope.
So at start, and every `runtime.dispatch.resync-interval` (default `6h`),
the adapter MUST read `Snapshot` for the last 48 hours,
observe each issue as `Changes` does,
then read with `Issues`, archived issues included,
each unit of the connection that is missing from the snapshot and is open, `gone`, or a reference unit.
A resync that a block's change starts reads every unit of the connection, done ones included.

For every unit it read, from the snapshot or with `Issues`, the adapter MUST work out one place for it, the first that holds:

1. `deleted`: `Issues` returns it `Trashed`, or the tracker says it was deleted;
2. `unreadable`: it was read with `Issues`, and `Issues` doesn't return it;
3. in a project: a project on the connection whose scope holds the issue;
4. `out-of-scope`: none does; for a reference unit, that is where it belongs, so it isn't `gone`.

Then it MUST append, under `UnitStore.AppendAt`, only what differs from the unit's state:

* `issue.gone` with the reason, when the place is `deleted`, `unreadable`, or `out-of-scope` for a unit that isn't a reference unit, and the unit isn't already `gone` for that reason;
* `issue.back`, when the unit is `gone` and the place is a project, or `out-of-scope` for a reference unit;
* `unit.moved`, when the place is a project that isn't the unit's,
  so a team handed from one project to another takes its units, and their work logs, with it,
  and a reference unit whose issue a project's scope now holds becomes that project's unit;
* the issue's observation, as `Changes` makes it.

These events have fresh ids: what keeps a resync from repeating them is the comparison with the unit's state, not the id.
`issue.gone` and `issue.back` leave `status` as it is, so a unit that comes back has the status it had,
and the observation after it carries whatever changed meanwhile.
A `gone` unit is never dispatched, and the adapter holds its outbox rows, retrying none, until `issue.back`,
when it pushes them, superseded check first.
Releasing a row restarts its 24-hour failure clock:
`clock_from` is set to the release, so the row has a full 24 hours from then, however long it retried before it was held;
a row whose unit went and came back before the adapter held it counts its 24 hours from that `issue.back`.
A unit `gone` as `deleted` has its held rows marked failed, appending `push.failed`,
and so does a unit `gone` as `out-of-scope` or `unreadable`, 24 hours after its latest `issue.gone`.
A row dropped as superseded, or marked failed, drops its echo.
A trashed blocker with no unit gets one, `gone` as `deleted`.

`unit.moved` moves the unit's work log to the new project ([intercom](intercom.md#enabling-it)),
in the transaction that appends it:
the log is then read and reached through that project, its key stays as it was,
and its current worker stays its worker until the worker's session ends.

A Linear issue moved between teams keeps its Linear id and gets a new key:
the adapter MUST find its unit by the tracker's id (`UnitStore.UnitByIssue`) before it makes a new one,
and its observation carries the new `key`, which updates the unit's `ref` and re-keys and re-binds its log
([identity](work-unit-stream.md#identity)).

A block's change of scope or connection MUST start a resync at once, on each connection it named before and after the change,
and an adapter whose connection no block names any longer MUST run one last resync before it stops,
once the last ticket session of a removed block has ended ([how a change applies](requisitioner-config.md#how-a-change-applies)).
A last resync runs for at most 10 minutes.
Past that, the adapter stops it and logs `tracker adapter: last resync failed`:
the units it didn't reach stay as they were until a later resync,
and an adapter waiting to start on the connection starts, with its own resync.
An adapter that starts again on a connection MUST wait for that connection's pending last resync before it imports.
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
On GitLab, `Issues` leaves out a key answered 403 as one answered 404.
A token without the scope to read issues gets that 403 too, so it reads no blockers at all;
`Changes` still fails on the 403, so a connection with such a token still shows its error.

## The outbox

Each Jam event that the tracker must reflect adds its rows to `unit_outbox`,
in the same transaction as the event, one row for each change:

| Event | Rows |
| - | - |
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

Migration `0034_units.sql` adds `unit_outbox`, one row per push
(`id`, a sequence, which orders a unit's rows; `unit_id`, `seq`, `connection` by its id, the `op`, `attempts`, `clock_from`, `held`, `next_at`, `done_at`, `failed_at`, `error`),
`unit_aliases`, one row per key a unit's `ref` held before (`connection`, `key`, `unit_id`),
and `adapter_cursors`, one row per connection and tracker scope (`connection`, `scope`, the cursor), and one per connection with an empty `scope` that holds its earliest cursor.

## Rate limits

A `tracker.RateLimitError` MUST stop every call on the connection,
import, resync, pushes, the PR watcher's reads, the relay's, a raise's read of comments,
and the books' reads of a `repos:` entry on it (the import's and the merge check's, `GitHubCommits`),
until its `RetryAfter` has passed;
a rate limit that one of these reads meets closes it the same way.
The gate is the connection's, not its adapter's:
a `repos:` connection that no `requisitioner` block names has one too, which only the books' reads use.
While it is closed, a books read MUST NOT wait:
it answers the `tracker.RateLimitError` at once, with what is left of the `RetryAfter`,
so an import fails then with when the limit lifts,
and the merge check takes it as any failed GitHub read and retries on its own backoff ([](books-lifecycle.md#applying)).
On Linear, `RetryAfter` MUST be the reset of the limit used up,
else `Retry-After`,
else, when Linear refuses a costly query before either limit reaches 0, the complexity limit's reset.
Pushes come first when it lifts, then import, then the PR watcher, then the relay, then the books' reads.

## Status

The Requisitioner's status shows each adapter of its project:
its cursor for each scope, its last read and its error, the time a rate limit lifts,
and its outbox's pending, held, and failed rows.
