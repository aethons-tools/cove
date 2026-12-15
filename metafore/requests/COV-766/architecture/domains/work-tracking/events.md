---
summary: The events of a work item—one section each, with its data, what it means, and when it can occur—in the order a work item's work usually takes, from `created` to `completed`, `canceled`, or `reopened`—and the status and blockers Jam derives from them.
read_when: You are appending a work item event, projecting one into the work item's state, matching one in an alarm or a view, or adding or changing an event kind.
owns: each work item event kind, its data, its meaning, when it can occur, and what it sets in the work item's state; the work item's status and its blocker kinds. Does NOT own the event envelope, the store, or the projection rules (stream.md), or the PR watcher that observes the code host (pr-watcher.md).
prereqs: stream.md for the envelope every event has
tier: leaf
updated: 2026-12-14
normative: true
---
# Work item events

Every event has the envelope in [the work item's stream](stream.md#events):
its `unit`, `seq`, `id`, `kind`, `actor`, `at`, `recorded`, and `data`.
`actor` is the member, the session, or `jam` that appended it,
and the work log shows each event with its actor.
Any member of the work item's project, and any session in it, MAY append any event that an actor appends.
Each section below gives one `kind`: its `data`, what it means, when it can occur, and what it sets.

A work item's events usually come in the order of the sections,
but work loops: a `changes_requested` leads to another `pushed`, and a `merge_failed` to another check.

## Status and blockers

Nothing sets a work item's status directly.
Jam derives it from the work item's last event of these kinds:

| Status | Last of these events |
| --- | --- |
| **Waiting** | `created`, `claim_released`, or `reopened` |
| **Working** | `claimed` |
| **Done** | `completed` |
| **Canceled** | `canceled` |

A work item also holds a list of blockers, which layer onto its status:
a Waiting work item with blockers is not dispatched, and a Working one with blockers shows them,
such as "Working, needs input".
`blockers_added` and `blockers_removed` are the only events that change the list.
Each blocker has an `id`, unique within the work item, and one of these kinds:

| Kind | Data | Means |
| --- | --- | --- |
| `depends-on` | `item`: a work item's id | That work item must be Done first. |
| `needs-input` | `question` | A person must answer the question. |
| `hold` | `reason` | A person holds the work item back. |
| `needs-planning` | none | The work item's spec isn't ready to work on. |
| `broken` | `reason` | Its work stopped and a person must look at it. |

A work item is *ready*—the Requisitioner can claim it—when it is Waiting, has `dispatch`, and has no blockers.

## `created`

| Data | Holds |
| --- | --- |
| `project` | The project the work item belongs to. |
| `key` | Its key: the project's prefix and the next number (`COV-812`), or an imported issue's key. |
| `spec` | Its spec, as `spec_set` sets it. |

A member, a session, or the import creates a work item.
It is always the work item's first event, and no other can come before it.
It sets the work item's identity and spec, and its status Waiting.
A work item whose spec isn't ready is created with a `needs-planning` blocker:
the `created` and a `blockers_added` in one append.

## `spec_set`

| Data | Holds |
| --- | --- |
| `title`, `body`, `priority`, `labels`, `dispatch`, `class` | The fields that changed, and only those. |

What the work item asks for changed.
One save appends one `spec_set`, whatever it changed.
It can occur at any time after `created`, while the work item is open.
It sets those fields.

## `blockers_added`

| Data | Holds |
| --- | --- |
| `blockers` | The blockers added, each with its `id`, its `kind`, and its kind's data ([status and blockers](#status-and-blockers)). |

Something now stands in the way of the work item's work.
It can occur at any time after `created`, while the work item is Waiting or Working.
It adds the blockers to `blockers`.
A `depends-on` blocker MUST name another work item of the same project,
and MUST NOT make a work item depend on itself through its blockers.

## `blockers_removed`

| Data | Holds |
| --- | --- |
| `blockers` | The ids of the blockers removed. |
| `note` | Why, in a line, when the actor gives one: the answer to a `needs-input` question, say. |

What stood in the way is gone.
It can occur whenever the work item has those blockers.
It removes them from `blockers`.
When a work item becomes Done, Jam MUST append `blockers_removed` to each work item with a `depends-on` blocker that names it.
A Canceled work item still blocks: a person removes the blocker or cancels its dependents.

## `reported`

| Data | Holds |
| --- | --- |
| `state` | `in-progress`, `in-review`, `needs-input`, `blocked`, or `done`. |
| `summary` | What changed, as the session wrote it. |
| `pr` | A pull request URL, when the report names one. |

The work item's worker reported its progress (the `report` tool, [turn-end](../../usage/jam/turn-end.md#reporting-a-ticket)).
It can occur while the work item has a worker.
It sets `reported`, and adds `pr` as an `open` PR when the work item has none with its URL.
It doesn't set the status. In the same append, Jam MUST add the event that `state` stands for:

| `state` | Also appends |
| --- | --- |
| `in-progress`, `in-review` | Nothing. |
| `needs-input` | `blockers_added`, a `needs-input` blocker whose `question` is the summary. |
| `blocked` | `blockers_added`, a `hold` blocker whose `reason` is the summary. |
| `done` | `completed`. |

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
| `session` | The session the Requisitioner is raising for the work item. |
| `role` | Its role. |

The Requisitioner took a ready work item to raise a ticket session on it.
It can occur while the work item is ready ([status and blockers](#status-and-blockers)) and has no claim, at the `seq` the Requisitioner read,
so two claims of one work item can't both succeed.
It sets `claim`, and the status Working.

## `session_assigned`

| Data | Holds |
| --- | --- |
| `session` | The session that is the work item's worker now. |
| `label` | Its label. |

A session became the work item's worker, at its raise or when it starts serving.
It can occur after `claimed`, or when a member gives the work item to a session.
It starts that worker, and stops the one before it.

## `claim_released`

| Data | Holds |
| --- | --- |
| `session` | The session whose claim ends. |
| `reason` | `ended` (its session ended), `lost` (the Requisitioner found no session), or `failed` (the raise failed, with its `error`). |

It can occur while that session holds the claim, and the work item is Working.
It clears `claim`, and sets the status Waiting.
In the same append, Jam MUST add a `broken` blocker whose `reason` is the claim's reason (and a `failed` one's `error`),
so the work item isn't dispatched again until a person removes it.

## `pushed`

| Data | Holds |
| --- | --- |
| `repo` | The repository or project on the code host. |
| `branch` | The branch pushed to. |
| `before`, `after` | The branch's head commit before and after the push; `before` is empty for a new branch. |
| `commits` | How many commits the push added. |

Commits reached one of the work item's branches in source control.
A branch is the work item's when a session of the work item pushed it, or one of its PRs has it as its head.
It can occur at any time while the work item is open, and again after `changes_requested` or `merge_failed`.
It sets the branch's head; for each open PR on that branch, the PR's head commit, and clears its checks.

## `push_failed`

| Data | Holds |
| --- | --- |
| `repo`, `branch` | As in `pushed`. |
| `error` | Why the code host refused the push. |

A session's push to one of the work item's branches was refused.
Only a session that pushed can see it, so its worker appends it.
It sets nothing but the branch's last push error.

## `pr_opened`

| Data | Holds |
| --- | --- |
| `pr` | The pull request or merge request: its URL, number, and title. |
| `branch`, `base` | The branch it merges, and the branch it merges into. |

A pull request (on GitLab, a merge request) for the work item was opened, by a session's report or on the code host.
It can occur after a `pushed` to its branch.
It adds the PR, `open`, to the work item's `prs`.

## `pr_closed`

| Data | Holds |
| --- | --- |
| `pr` | The pull request. |

The PR was closed without merging.
It can occur while the PR is open.
It sets the PR `closed`.

## `check_started`

| Data | Holds |
| --- | --- |
| `sha` | The commit it checks. |
| `check` | The check: its `name`, its `type` (`check-run` or `status` on GitHub, `job` on GitLab), its `group` (a GitHub check suite's app, or a GitLab pipeline and stage), whether it is `required` (a failure fails the PR; GitLab's `allow_failure` makes a job not required), and its `link`. |

CI started a check on one of the work item's commits.
A GitHub commit status has no start: its first `pending` state is its start.
It can occur after the `pushed` that brought the commit.
It sets the check `running` on that commit.

## `check_ended`

| Data | Holds |
| --- | --- |
| `sha`, `check` | As in `check_started`. |
| `result` | `passed`, `failed`, `waiting` (for a person to act), or `skipped`. |
| `summary` | The check's own one-line summary, when it gives one (a check run's output title, a status's description). |

A check on one of the work item's commits ended.
It can occur after that check's `check_started`, and again when the check runs again.
It sets the check's result.
A PR's checks pass when every `required` check of its head commit `passed` or was `skipped`.

## `review_requested`

| Data | Holds |
| --- | --- |
| `pr` | The pull request. |
| `reviewer` | Who is asked: a member, a session, or a code host account. |

Someone was asked to review the work item's work.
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

The work item's pull request merged.
It can occur after `work_approved`.
It sets the PR `merged`.

## `merge_failed`

| Data | Holds |
| --- | --- |
| `pr` | The pull request. |
| `reason` | Why it didn't merge: a conflict, a failed check in the merge queue, or a removal from the queue. |

It can occur after `work_approved`; a `pushed` or another check usually follows.

## `completed`

| Data | Holds |
| --- | --- |
| `note` | What was done, in a line, when the actor gives one. |

The work item's work is done.
It can occur while the work item is Waiting or Working, and is its last event: Done is final.
It sets the status Done, `done_at`, and clears `claim`.

## `canceled`

| Data | Holds |
| --- | --- |
| `reason` | Why, in a line. |

The work item's work won't be done.
It can occur while the work item is Waiting or Working.
It sets the status Canceled, `done_at`, and clears `claim`.
Only a `reopened` can follow it.

## `reopened`

| Data | Holds |
| --- | --- |
| `reason` | Why, in a line. |

The work item's work is wanted again after all.
It can occur while the work item is Canceled.
It sets the status Waiting, and clears `done_at`; its blockers are as they were when it was canceled.
A Done work item can't be reopened: its dependents' blockers are already removed, so new work is a new work item.
