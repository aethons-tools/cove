---
summary: How Jam's own operations append a unit of work's events—a worker swap, a session's end, a report, an unfinished session's block—the PR watcher that appends a unit's pull request events and posts them to its work log, `GET /app/user/api/work/\{key}`, and the unit's page in the Jam app (`/app/user/w/<key>`).
read_when: You are changing which events Jam's own operations append to a unit (the worker swap in `ownTicketChannel`, `Intercom.Ended`, the report handler, wake-on's block), the PR watcher that posts reviews, merges, and closes to the work log (`prWatcher`, `runtime.requisitioner.pull-requests`), the work API (`userui.apiWork`), the unit's page (`web/app/src/work/`), or the rail's `WorkRow.state`.
owns: when Jam's own operations append a unit's events, the PR watcher, `GET /app/user/api/work/\{key}`, and the unit's page in the Jam app (`/app/user/w/<key>`). Does NOT own the unit's events, its state, `jam.UnitStore` or its tables (work-unit-stream.md), the work log and its current worker (intercom.md), the `report` tool (turn-end.md), the rail (rail-api.md), or who may open a session view (session-view.md).
prereqs: intercom.md for the work log and its worker; turn-end.md for `report`
tier: leaf
updated: 2026-12-14
normative: true
---
# Units of work: the record, its API, and its page

A unit of work is Jam's own record of one piece of work:
an issue in the project's tracker, or a native unit with none
(the Jam manual's **Units of work**).
Its events and the state Jam projects from them are in [](work-unit-stream.md).
Its log is a `work` channel, and the channel holds only its current worker
([intercom](intercom.md)).
:mf-change[This page is how Jam's own operations append the unit's events, the PR watcher, and the unit's API and page.]{req=COV-744 id=34}
The unit's state holds:

* **The issue:** its key, title, and URL, as the unit's tracker adapter last observed them, and the unit's projected status
([](tracker-adapters.md)).
* **Workers:** every session that has been the unit's worker,
in the order they started, with its label, when it started, and when it stopped.
* **Pull requests:** every PR reported for the unit,
:mf-change[in the order first reported: URL, number, title, state (`open`, `merged`, or `closed`), and when it was first reported.]{req=COV-744 id=1}
* **Reported state:** the unit's state as last reported
(`in-progress`, `in-review`, `needs-input`, `blocked`, or `done`), and when.

The API below, the rail's `WorkRow.state`, the Requisitioner, and the [PR watcher](#the-pr-watcher) read it.

## Writes

* **A worker swap.**
When a session becomes the unit's worker (`Intercom.ownTicketChannel`, at raise and at serve start),
Jam MUST append `worker.started`, which stops the previous worker at the same time.
The event's id is `start:<session>`,
so recording the current worker again is a no-op,
and a restart or an upgrade doesn't add a turn.
* **A session ends** (`Intercom.Ended`):
Jam MUST append `worker.stopped` when it's the current worker,
and `claim.released` when it holds the unit's claim.
* **A report** (the `POST /report` handler, before it posts the report's entry to the log):
Jam MUST append `unit.reported` with the state, the summary, and the `pr` URL
([turn-end](turn-end.md#reporting-a-ticket)),
except when the unit's last event that set its status is a `unit.reported` from the same session with the same state, summary, and `pr`:
that is a retry, and Jam posts that event's entry again.
The number is parsed from the URL's `/pull/<n>` (or `/merge_requests/<n>`); `0` when it has none.
* **An unfinished session ends** (wake-on's `blocked`, for a session that ended without a final report):
Jam MUST append `unit.blocked`.
* :mf-change[**The PR watcher** ([below](#the-pr-watcher)):
it MUST append `pr.observed` when a PR's title or state changes.]{req=COV-744 id=32}

A failed append of a worker's start or stop is logged and MUST NOT fail the swap or the end.
A failed append of a report fails the `report` ([turn-end](turn-end.md#reporting-a-ticket)).
A unit exists before its first worker:
its adapter creates it when it first observes the issue.

## The PR watcher

:::mf-change{req=COV-744 id=2}

The PR watcher (`cmd/jam/relay_prs.go`) is the pull request side of a `github` connection's adapter ([](tracker-adapters.md)).
It appends a unit's pull request reviews, merge, and close as events,
and posts each to the unit's work log.
Each `github` connection that a project names as its `pull-requests`, or as its tracker without a `pull-requests`, has one,
which polls at the shortest `poll-interval` of those projects' blocks (a minute when none is set).

* **On a signal.**
A `github` [signal](signal-format.md) that names an open PR the watcher reads
(its `repo`, and its `number` or `numbers`)
MUST make the watcher read that PR at once,
coalescing a burst into one read.
While the signals of its `pull-requests` connection are healthy
([webhooks](requisitioner.md#webhooks-and-the-backstop-poll)),
the full poll MUST run every `runtime.dispatch.backstop-interval` instead of its `poll-interval`.
* **What it reads.**
Each poll, it MUST read every `open` PR of every unit in the projects that read pull requests with its connection,
and of no other unit,
whose URL is a github.com pull request:
the pull request, then its reviews (`githubissues.Client.PullRequest`, `PullReviews`).
A `merged` or `closed` PR MUST NOT be read again.
A PR on another host, or one the token can't read, is skipped with one warning per serve.
* **What it posts.**
For each submitted review (approved, changes requested, commented, or dismissed; never pending),
then for a merge or a close,
it MUST post one entry to the work log:
the outcome, and a markdown link to the review or the pull request,
for example `approved pull request [#744: Title](…#pullrequestreview-1)`.
The entry's author is the GitHub account that reviewed, merged, or closed it,
recorded as the tracker relay records a comment's author (`directory.author`):
the member linked to that account, else the account
(GitHub's `ghost` when GitHub names nobody).
* **Like any entry.**
The entry has no origin,
so the tracker relay MUST mirror it onto the issue (as `pass:c[<account>: ]`, a person's prefix),
and it wakes the unit's worker as a person's post does ([wake-on](wake-on.md)).
* **Once.**
The entry's id names the event:
`pr:<owner/repo>#<n>:review:<review id>`, `pr:<owner/repo>#<n>:merged`, or `pr:<owner/repo>#<n>:closed`.
The channel log refuses an id it already holds (`intercom.ErrDuplicateID`),
and the watcher MUST treat that as posted,
so a re-poll or a restart MUST NOT post an event twice,
even when a restart comes between the post and recording the PR's state.
The watcher MUST offer every submitted review of an open PR,
not only those past a mark:
GitHub gives a review its id when it's started,
so a review left pending can be submitted after a later one.
It remembers the ids it posted while it runs,
so only the first poll after a restart offers the log a review again.
* **Its token.**
Its project's `pull-requests` (`runtime.requisitioner.pull-requests`) names a `github` connection to read with
([requisitioner](requisitioner.md));
unset, a GitHub Issues tracker reads with its own connection,
and a Linear tracker has no PR watcher.
A rate limit ends the poll, and the watcher makes no calls until GitHub's `Retry-After` has passed.
Each open PR costs two calls a poll (three when it's closed) on that token's hourly budget,
which a GitHub Issues tracker shares with its own polls.

:::
## Storage

A unit's events and its state are in the `units`, `unit_events`, and `unit_state` tables,
and their migration backfills them from the `work_units` tables that came before
([work-unit-stream](work-unit-stream.md#storage)).

## API

`GET /app/user/api/work/{key}` (`userui.WorkUnit`) returns the live unit with key `{key}`:
its issue's key (a Linear key, or a GitHub `owner/repo#<n>` with `#` escaped),
or its `wrk_` id,
in the caller's projects.

* Access MUST follow the work log's when the unit has one:
someone who may read the log (a project member, or a member of the log) may read the unit.
A unit with no log yet MAY be read by its project's members.
Anyone else, and a key with no live unit, MUST get `404` with `code: "not_found"`, the same answer.
* A unit with no workers or pull requests yet MUST return empty `workers` and `pullRequests`,
and a unit with no log an empty `log`.

| Field | Holds |
| --- | --- |
| `key`, `title`, `url` | The issue key, title, and page. `title` falls back to the current worker's `UnitTitle`; empty when not known. |
| `log` | The work log's channel id. |
| `state` | The last reported state; empty when none. |
| `workers` | Each turn: `session`, `label`, `started` and `stopped` (absent when not known, or `stopped` while current), `current`, and `view`: the session view's path (`/app/user/s/<session>`) when the caller may open it ([session-view](session-view.md)), else empty. |
| `pullRequests` | :mf-change[Each PR: `url`, `number`, `title`, `state`, `reportedAt`.]{req=COV-744 id=3} |

The answer also has `id`, the unit's `wrk_` id,
`status`, its projected status, and `gone`, the reason its issue can't be read in scope, empty when it can ([work-unit-stream](work-unit-stream.md#the-state)).
A native unit's `key` is its id, and its `url` is empty.
The unit's events are `GET /app/user/api/work/{key}/events` ([work-unit-stream](work-unit-stream.md#events-api)).

The [unit's page](#the-page) reads it.
The rail's `WorkRow` carries the same `state`
([rail-api](rail-api.md#sections)).

## The page

`/app/user/w/<key>` (`web/app/src/work/`) shows a unit of work
from [its API](#api), in the [Jam app](intercom-ui.md).
A Work row in the rail and a ticket session's ticket in the session header open it.

* **Header:** the key and title, each linking to the issue's `url`;
the state as a chip (`in-progress`, `in-review`, `needs-input`, `blocked`, `done`; none when empty);
the tracker's name (**Linear**, **GitHub**, else the URL's host) linking to the issue;
and the work log's **Needs you**, **Call in**, **Join**, and **Leave**, as a conversation header's.
* **The log:** the work log as the conversation view shows it (`ConversationView` with a `frame`):
its messages, open asks, status strip, and a composer posting to the log; it marks the log read.
* **The panel** (`WorkPanel`), folded to a strip by **Hide** and back by its **⟨** (in the page only, not remembered):
**Agents** lists the current worker first, then the past ones, newest first,
each with when it worked as far as the record knows;
the current worker's status is the rail's `WorkRow.worker.state` (a `UnitWorker` has none),
shown when the rail's worker is that session.
A worker links to its `view` when set, otherwise its label is plain text.
:mf-change[**Pull requests** lists each with its `#<n>` (the URL when `0`) linking to it, its title, and its state as a chip.]{req=COV-744 id=33}
* **Narrow screens** (`(max-width: 900px)`, the session pane's breakpoint):
the log and the panel are two tabs, **Log** and **Agents & pull requests**.
* **Not found:** a `404` from the API (no such unit, or one the viewer may not read) MUST show the app's "Nothing here." page.
The page refreshes with the `work` query on every `changed` signal and the 30 s poll.
