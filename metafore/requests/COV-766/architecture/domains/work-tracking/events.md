---
summary: The events of a work item—one section each, with its data, what it means, and when it can occur—in the order a work item's work usually takes, from `created` to `work_ended`.
read_when: You are appending a work item event, projecting one into the work item's state, matching one in an alarm or a view, or adding or changing an event kind.
owns: each work item event kind, its data, its meaning, when it can occur, and what it sets in the work item's state. Does NOT own the event envelope, the store, or the projection rules (stream.md), or the PR watcher that observes the code host (pr-watcher.md).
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

## `created`

| Data | Holds |
| --- | --- |
| `project` | The project the work item belongs to. |
| `key` | Its key: the project's prefix and the next number (`COV-812`), or an imported issue's key. |
| `spec` | Its spec, as `spec_set` sets it. |

A member, a session, or the import creates a work item.
It is always the work item's first event, and no other can come before it.
It sets the work item's identity and spec, and its status `backlog`.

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
| `blockers` | The work items that now block this one, by id. |

Another work item must be done before this one can be dispatched.
It can occur at any time after `created`.
It adds the work items to `blockers`.

## `blocker_removed`

| Data | Holds |
| --- | --- |
| `blocker` | The work item that no longer blocks this one. |

It can occur whenever the work item has that blocker.
It removes it from `blockers`.

## `reported`

| Data | Holds |
| --- | --- |
| `state` | `in-progress`, `in-review`, `needs-input`, `blocked`, or `done`. |
| `summary` | What changed, as the session wrote it. |
| `pr` | A pull request URL, when the report names one. |

The work item's worker reported its progress (the `report` tool, [turn-end](../../usage/jam/turn-end.md#reporting-a-ticket)).
It can occur while the work item has a worker.
It sets `reported` and the work item's status to `state`, and adds `pr` as an `open` PR when the work item has none with its URL.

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
It can occur while the work item is `ready` and has no claim, at the `seq` the Requisitioner read,
so two claims of one work item can't both succeed.
It sets `claim`, and the status `in-progress`.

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

It can occur while that session holds the claim.
It clears `claim`; a `failed` one sets the status `needs-input`.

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

## `work_ended`

| Data | Holds |
| --- | --- |
| `outcome` | `done` or `canceled`. |
| `reason` | Why, in a line. |

The work item's work is over.
It can occur at any time after `created`, and is the last event of the work item until it is reopened.
It sets the status to `outcome`, and `done_at`.
