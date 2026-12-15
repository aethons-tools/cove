---
summary: How Jam's own operations append a work item's events (a worker swap, a session's end, a report, an unfinished session's block), `GET /app/user/api/work/\{key}`, and the work item's page in the Jam app (`/app/user/w/<key>`).
read_when: You are changing which events Jam's own operations append to a work item (the worker swap in `ownTicketChannel`, `Intercom.Ended`, the report handler, wake-on's block), the work API (`userui.apiWork`), the work item's page (`web/app/src/work/`), or the rail's `WorkRow.state`.
owns: when Jam's own operations append a work item's events, `GET /app/user/api/work/\{key}`, and the work item's page in the Jam app (`/app/user/w/<key>`). Does NOT own the work item's events (events.md), its state, `jam.UnitStore` or its tables (stream.md), the PR watcher (pr-watcher.md), the work log and its current worker (intercom.md), the `report` tool (turn-end.md), the rail (rail-api.md), or who may open a session view (session-view.md).
prereqs: intercom.md for the work log and its worker; turn-end.md for `report`
tier: leaf
updated: 2026-12-14
normative: true
---
# The work item's record, its API, and its page

A work item is Jam's own record of one piece of work:
an issue in the project's tracker, or a native work item with none
(the Jam manual's **Work items**).
Its events and the state Jam projects from them are in [](stream.md).
Its log is a `work` channel, and the channel holds only its current worker
([intercom](../../usage/jam/intercom.md)).
This page is how Jam's own operations append the work item's events, and the work item's API and page;
the PR watcher has its own ([](pr-watcher.md)).
The work item's state holds:

* **The issue:** its key, title, and URL, as the work item's tracker adapter last observed them, and the work item's projected status
([](../../usage/jam/tracker-adapters.md)).
* **Workers:** every session that has been the work item's worker,
in the order they started, with its label, when it started, and when it stopped.
* **Pull requests:** every PR reported for the work item,
in the order first reported: URL, number, title, state (`open`, `merged`, or `closed`), its CI result ([pr-watcher](pr-watcher.md#the-ci-result)), and when it was first reported.
A PR is a GitHub pull request or a GitLab merge request.
* **Reported state:** the work item's state as last reported
(`in-progress`, `in-review`, `needs-input`, `blocked`, or `done`), and when.

The API below, the rail's `WorkRow.state`, the Requisitioner, and the [PR watcher](#the-pr-watcher) read it.

## Writes

* **A worker swap.**
When a session becomes the work item's worker (`Intercom.ownTicketChannel`, at raise and at serve start),
Jam MUST append `worker.started`, which stops the previous worker at the same time.
The event's id is `start:<session>`,
so recording the current worker again is a no-op,
and a restart or an upgrade doesn't add a turn.
* **A session ends** (`Intercom.Ended`):
Jam MUST append `worker.stopped` when it's the current worker,
and `claim.released` when it holds the work item's claim.
* **A report** (the `POST /report` handler, before it posts the report's entry to the log):
Jam MUST append `unit.reported` with the state, the summary, and the `pr` URL
([turn-end](../../usage/jam/turn-end.md#reporting-a-ticket)),
except when the work item's last event that set its status is a `unit.reported` from the same session with the same state, summary, and `pr`:
that is a retry, and Jam posts that event's entry again.
The number is parsed from the URL's `/pull/<n>` (or `/merge_requests/<n>`); `0` when it has none.
* **An unfinished session ends** (wake-on's `blocked`, for a session that ended without a final report):
Jam MUST append `unit.blocked`.
* **The PR watcher** appends a work item's pull request events.

A failed append of a worker's start or stop is logged and MUST NOT fail the swap or the end.
A failed append of a report fails the `report` ([turn-end](../../usage/jam/turn-end.md#reporting-a-ticket)).
A work item exists before its first worker:
its adapter creates it when it first observes the issue.

## The PR watcher

See [](pr-watcher.md).

## Storage

A work item's events and its state are in the `units`, `unit_events`, and `unit_state` tables,
and their migration backfills them from the `work_units` tables that came before
([stream](stream.md#storage)).

## API

`GET /app/user/api/work/{key}` (`userui.WorkUnit`) returns the live work item with key `{key}`:
its issue's key (a Linear key, or a GitHub `owner/repo#<n>` with `#` escaped),
or its `wrk_` id,
in the caller's projects.

* Access MUST follow the work log's when the work item has one:
someone who may read the log (a project member, or a member of the log) may read the work item.
A work item with no log yet MAY be read by its project's members.
Anyone else, and a key with no live work item, MUST get `404` with `code: "not_found"`, the same answer.
* A work item with no workers or pull requests yet MUST return empty `workers` and `pullRequests`,
and a work item with no log an empty `log`.

| Field | Holds |
| --- | --- |
| `key`, `title`, `url` | The issue key, title, and page. `title` falls back to the current worker's `UnitTitle`; empty when not known. |
| `log` | The work log's channel id. |
| `state` | The last reported state; empty when none. |
| `workers` | Each turn: `session`, `label`, `started` and `stopped` (absent when not known, or `stopped` while current), `current`, and `view`: the session view's path (`/app/user/s/<session>`) when the caller may open it ([session-view](../../usage/jam/session-view.md)), else empty. |
| `pullRequests` | Each PR: `url`, `number`, `title`, `state`, `reportedAt`, and `ci`: its `result`, `sha`, `failed`, `link`, and `changedAt` ([pr-watcher](pr-watcher.md#the-ci-result)); `ci` is absent before the watcher has read the PR. |

The answer also has `id`, the work item's `wrk_` id,
`status`, its projected status, and `gone`, the reason its issue can't be read in scope, empty when it can ([stream](stream.md#the-state)).
A native work item's `key` is its id, and its `url` is empty.
The work item's events are `GET /app/user/api/work/{key}/events` ([stream](stream.md#events-api)).

The [work item's page](#the-page) reads it.
The rail's `WorkRow` carries the same `state`
([rail-api](../../usage/jam/rail-api.md#sections)).

## The page

`/app/user/w/<key>` (`web/app/src/work/`) shows a work item
from [its API](#api), in the [Jam app](../../usage/jam/intercom-ui.md).
A Work row in the rail and a ticket session's ticket in the session header open it.

* **Header:** the key and title, each linking to the issue's `url`;
the status as a chip (**Waiting**, **Working**, **Done**, or **Canceled**), then one chip per blocker (**depends on COV-812**, **needs input**, **hold**, **needs planning**, **broken**) whose tooltip is its question or reason;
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
**Pull requests** lists each with its `#<n>` (the URL when `0`) linking to it, its title, its state as a chip,
and, when its `ci` has a `result` other than `none`, that result as a chip (**passing**, **failing**, **running** for `pending`, or **waiting**) linking to its `link`,
with a `failing` chip followed by the names in `failed`.
* **Narrow screens** (`(max-width: 900px)`, the session pane's breakpoint):
the log and the panel are two tabs, **Log** and **Agents & pull requests**.
* **Not found:** a `404` from the API (no such work item, or one the viewer may not read) MUST show the app's "Nothing here." page.
The page refreshes with the `work` query on every `changed` signal and the 30 s poll.
