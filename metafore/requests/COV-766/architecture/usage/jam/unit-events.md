---
summary: The events of a unit of work—one section each, with its data, what it means, and when it can occur—in the order a unit's work usually takes, from `created` to `work_ended`.
read_when: You are appending a unit event, projecting one into the unit's state, matching one in an alarm or a view, or adding or changing an event kind.
owns: each unit event kind, its data, its meaning, when it can occur, and what it sets in the unit's state. Does NOT own the event envelope, the store, or the projection rules (work-unit-stream.md), or the PR watcher that observes the code host (pr-watcher.md).
prereqs: work-unit-stream.md for the envelope every event has
tier: leaf
updated: 2026-12-14
normative: true
---
# Unit events

Every event has the envelope in [the unit's stream](work-unit-stream.md#events):
its `unit`, `seq`, `id`, `kind`, `actor`, `at`, `recorded`, and `data`.
`actor` is the member, the session, or `jam` that appended it,
and the work log shows each event with its actor.
Any member of the unit's project, and any session in it, MAY append any event that an actor appends.
Each section below gives one `kind`: its `data`, what it means, when it can occur, and what it sets.

A unit's events usually come in the order of the sections,
but work loops: a `changes_requested` leads to another `pushed`, and a `merge_failed` to another check.

## `created`

| Data | Holds |
| --- | --- |
| `project` | The project the unit belongs to. |
| `key` | Its key: the project's prefix and the next number (`COV-812`), or an imported issue's key. |
| `spec` | Its spec, as `spec_set` sets it. |

A member, a session, or the import creates a unit.
It is always the unit's first event, and no other can come before it.
It sets the unit's identity and spec, and its status `backlog`.

## `spec_set`

| Data | Holds |
| --- | --- |
| `title`, `body`, `priority`, `labels`, `dispatch`, `class` | The fields that changed, and only those. |

What the unit asks for changed.
One save appends one `spec_set`, whatever it changed.
It can occur at any time after `created`, while the unit is open.
It sets those fields.

## `blockers_added`

| Data | Holds |
| --- | --- |
| `blockers` | The units that now block this one, by id. |

Another unit must be done before this one can be dispatched.
It can occur at any time after `created`.
It adds the units to `blockers`.

## `blocker_removed`

| Data | Holds |
| --- | --- |
| `blocker` | The unit that no longer blocks this one. |

It can occur whenever the unit has that blocker.
It removes it from `blockers`.

## `reported`

| Data | Holds |
| --- | --- |
| `state` | `in-progress`, `in-review`, `needs-input`, `blocked`, or `done`. |
| `summary` | What changed, as the session wrote it. |
| `pr` | A pull request URL, when the report names one. |

The unit's worker reported its progress (the `report` tool, [turn-end](turn-end.md#reporting-a-ticket)).
It can occur while the unit has a worker.
It sets `reported` and the unit's status to `state`, and adds `pr` as an `open` PR when the unit has none with its URL.

## `report_edited`

| Data | Holds |
| --- | --- |
| `report` | The `seq` of the `reported` event it edits. |
| `summary` | The new summary. |

A report's summary was corrected.
It can occur after that `reported`.
It sets that report's summary; the status stays.

## `claimed`

| Data | Holds |
| --- | --- |
| `session` | The session the Requisitioner is raising for the unit. |
| `role` | Its role. |

The Requisitioner took a ready unit to raise a ticket session on it.
It can occur while the unit is `ready` and has no claim, at the `seq` the Requisitioner read,
so two claims of one unit can't both succeed.
It sets `claim`, and the status `in-progress`.

## `session_assigned`

| Data | Holds |
| --- | --- |
| `session` | The session that is the unit's worker now. |
| `label` | Its label. |

A session became the unit's worker, at its raise or when it starts serving.
It can occur after `claimed`, or when a member gives the unit to a session.
It starts that worker, and stops the one before it.

## `claim_released`

| Data | Holds |
| --- | --- |
| `session` | The session whose claim ends. |
| `reason` | `ended` (its session ended), `lost` (the Requisitioner found no session), or `failed` (the raise failed, with its `error`). |

It can occur while that session holds the claim.
It clears `claim`; a `failed` one sets the status `needs-input`.

## `pushed`

| Data | Holds |
| --- | --- |
| `pr` | The pull request the commits are on. |
| `sha` | The head commit after the push. |

New commits reached the unit's pull request.
It can occur while the PR is open, and again after `changes_requested` or `merge_failed`.
It sets the PR's head commit, and clears its checks.

## `push_failed`

| Data | Holds |
| --- | --- |
| `pr` | The pull request. |
| `error` | Why the push was refused. |

A push to the unit's pull request was refused.
It can occur where `pushed` can.
It sets nothing but the PR's last push error.

## `check_started`

| Data | Holds |
| --- | --- |
| `pr`, `sha` | The pull request and the commit it checks. |
| `check` | The check's name (a check run, a commit status, or a pipeline job), and its `link`. |

CI started a check on the PR's head commit.
It can occur after `pushed`, for that commit.
It sets the check `running`.

## `check_ended`

| Data | Holds |
| --- | --- |
| `pr`, `sha`, `check` | As in `check_started`. |
| `result` | `passed`, `failed`, `waiting` (for a person to act), or `skipped`. |

A check on the PR's head commit ended.
It can occur after that check's `check_started`.
It sets the check's result.

## `review_requested`

| Data | Holds |
| --- | --- |
| `pr` | The pull request. |
| `reviewer` | Who is asked: a member, a session, or a code host account. |

Someone was asked to review the unit's work.
It can occur while the PR is open.

## `review_started`

| Data | Holds |
| --- | --- |
| `pr`, `reviewer` | As in `review_requested`. |

The reviewer began a review.
It can occur after `review_requested`, or without one.

## `work_approved`

| Data | Holds |
| --- | --- |
| `pr`, `reviewer` | As in `review_requested`. |
| `link` | The review. |

The reviewer approved the PR's head commit.
It can occur after `review_started`.

## `changes_requested`

| Data | Holds |
| --- | --- |
| `pr`, `reviewer`, `link` | As in `work_approved`. |

The reviewer asked for changes.
It can occur after `review_started`; a `pushed` usually follows.

## `merged`

| Data | Holds |
| --- | --- |
| `pr` | The pull request. |
| `sha` | The merge commit. |

The unit's pull request merged.
It can occur after `work_approved`.
It sets the PR `merged`.

## `merge_failed`

| Data | Holds |
| --- | --- |
| `pr` | The pull request. |
| `reason` | Why it didn't merge: a conflict, a failed check in the merge queue, or a removal from the queue. |

It can occur after `work_approved`; a `pushed` or another check usually follows.

## `work_ended`

| Data | Holds |
| --- | --- |
| `outcome` | `done` or `canceled`. |
| `reason` | Why, in a line. |

The unit's work is over.
It can occur at any time after `created`, and is the last event of the unit until it is reopened.
It sets the status to `outcome`, and `done_at`.
