---
summary: The PR watcher—the pull request side of a `github` or `gitlab` connection's tracker adapter—which reads a unit's pull requests (GitLab merge requests), their reviews or approvals, and the CI of their head commit, appends `pr.observed`, `pr.reviewed`, and `ci.changed`, and posts reviews, merges, and closes to the unit's work log.
read_when: You are changing how Jam watches a unit's pull requests or merge requests, how it reads their CI and reduces it to one result, what it posts to the work log, or what it costs a connection's rate limit (`prWatcher`, `cmd/jam/relay_prs.go`).
owns: the PR watcher, its reads, the CI result and its reduction, its work-log entries and their ids, and its calls. Does NOT own the events and the state they project (work-unit-stream.md), the tracker adapter it belongs to (tracker-adapters.md), the `pull-requests` setting (requisitioner-config.md), or the signals that trigger a read (signal-format.md).
prereqs: work-unit-stream.md for the events it appends; tracker-adapters.md for the adapter it is part of
tier: leaf
updated: 2026-12-22
normative: true
---

# The PR watcher

The PR watcher (`cmd/jam/relay_prs.go`) is the pull request side of a `github` or `gitlab` connection's tracker adapter
([](tracker-adapters.md)).
It appends a unit's pull request reviews, merge, close, and CI result as events
([work-unit-stream](work-unit-stream.md#events)),
and posts each review, merge, and close to the unit's work log.
On GitLab, a pull request is a merge request, and a review is an approval.
Each `github` or `gitlab` connection that a project names as its `pull-requests`, or as its tracker without a `pull-requests`, has one,
which polls at the shortest `poll-interval` of those projects' blocks (a minute when none is set).

## When it reads

* **On a signal.**
  A [signal](signal-format.md) on its connection that names an open PR the watcher reads
  MUST make the watcher read that PR at once,
  coalescing a burst into one read.
  A `github` signal names one by its `repo` and its `number` or `numbers`;
  a `gitlab` signal, by its `mr`.
  A CI signal (`check_suite`, `check_run`, or `status` from GitHub; `pipeline` from GitLab)
  also names each open PR whose head commit is its `sha`:
  a GitLab branch pipeline names no merge request, so the watcher MUST match it by `sha`.
* **The poll.**
  While the signals of its connection are healthy
  ([webhooks](requisitioner.md#webhooks-and-the-backstop-poll)),
  the full poll MUST run every `runtime.dispatch.backstop-interval` instead of its `poll-interval`.

## What it reads

Each poll, it MUST read every `open` PR of every unit in the projects that read pull requests with its connection,
and of no other unit,
whose URL is a pull request on its connection's host:
the pull request, its reviews, and the CI of its head commit.
On GitHub, that is `PullRequest`, `PullReviews`, and the head commit's check runs and commit statuses;
on GitLab, the merge request, its approvals, its head pipeline, and that pipeline's jobs when it failed.
A `merged` or `closed` PR MUST NOT be read again.
A PR on another host, or one the token can't read, is skipped with one warning per serve.
A PR whose head commit's CI read fails, for any reason but a rate limit, is still watched:
its reviews, merge, and close are still read, and its `ci` is left as it was.
On GitHub, that includes a 404 or a 403 on the check runs or commit statuses (a token without Checks or Commit statuses read),
or more of either than 10 pages of 100, where one on a page it didn't read could have failed;
on GitLab, a pipeline the token can't read (a fork's).
The watcher MUST warn once per PR, not each poll:
it warns the first time the PR's CI read fails, then again only once the error or the PR's head commit changes,
or after a CI read of the PR succeeds.
It keeps this in memory, so a restart can warn once more.

A `github` connection's host is `github.com`.
A `gitlab` connection's is set by its blocks' `gitlab.url`
([requisitioner-config](requisitioner-config.md#a-connections-webhook-cred)).

## The CI result

The watcher MUST reduce a head commit's CI to one `result`.
Each check run, commit status, or pipeline counts as one of these:

| Counts as | GitHub check run | GitHub commit status | GitLab pipeline |
| - | - | - | - |
| failed | `failure`, `timed_out`, `cancelled`, `startup_failure`, `stale` | `failure`, `error` | `failed`, `canceling`, `canceled` |
| waiting | `action_required` | | `manual`, `blocked` |
| running | not `completed` | `pending` | `created`, `waiting_for_resource`, `waiting_for_callback`, `preparing`, `pending`, `running`, `scheduled` |
| passed | `success` | `success` | `success` |
| neither | `neutral`, `skipped` | | `skipped` |

The `result` is the first of these that holds:

| `result` | When |
| - | - |
| `failing` | Any failed. |
| `waiting` | Any waits for a person to act. |
| `pending` | Any is running. |
| `passing` | At least one passed. |
| `none` | Nothing ran, or everything was neither. |

`failed` names the checks, statuses, or jobs that failed.
The watcher MUST append `ci.changed` when the `sha`, the `result`, or `failed` differs from the PR's `ci`,
and only then,
so a burst of check runs that changes nothing appends nothing,
and a re-poll or a restart that finds the same result appends nothing either.
It appends at the `seq` it read (`UnitStore.AppendAt`);
when the unit has moved on (`ErrUnitMoved`), it MUST read the unit again and compare its `ci` again,
appending nothing when that now matches,
up to 5 times,
then leave it to the next read.
CI run again on the same commit appends each result that a read finds,
so a commit that was `passing` and fails on a re-run appends `failing`,
and `pending` first when a read finds it running.
It MUST append each of its events on its own, not with other events,
so the `unit` signal of each append names that event's kind ([signal-format](signal-format.md#the-blocks)),
and a `unit:` alarm on `pr.reviewed` or `ci.changed` wakes on every one.
A `ci.changed` posts nothing to the work log:
a session wakes on it through a `unit:` alarm ([alarm signals](alarms.md#alarm-signals-on)).

## What it posts

For each submitted review (approved, changes requested, commented, or dismissed; never pending),
each GitLab approval and each removal of one,
then for a merge or a close,
it MUST post one entry to the work log:
the outcome, and a markdown link to the review or the pull request,
for example `approved pull request [#744: Title](…#pullrequestreview-1)`.
On GitLab, the outcome is `approved merge request` or `removed approval of merge request`, and the link is the merge request.
The watcher learns a GitLab approval or its removal by comparing the merge request's approvers with the unit's `pr.reviewed` events for it:
a user (named in the event's `review` id, `…:approval:<user id>:<k>` or `…:approval-removed:<user id>:<k>`) whose last is an approval has approved, so a restart finds the same approvers and posts nothing again.
The entry's author is the account that reviewed, approved, merged, or closed it,
recorded as the tracker relay records a comment's author (`directory.author`):
the member linked to that account, else the account
(GitHub's `ghost` when GitHub names nobody).

* **Like any entry.**
  The entry has no origin,
  so the tracker relay MUST mirror it onto the issue (as `pass:c[<account>: ]`, a person's prefix),
  and it wakes the unit's worker as a person's post does ([wake-on](wake-on.md)).
* **The event.**
  A review, an approval, or its removal is a `pr.reviewed`:
  `review` is the entry's id, `outcome` is `approved`, `changes-requested`, `commented`, `dismissed`, or `approval-removed`,
  and `link` is the entry's link.
  A change of the PR's title or state is a `pr.observed`;
  only one that merges or closes the PR posts an entry.
  The `pr.observed` of a merge carries `merge_commit`, the PR's `merge_commit_sha` read with the merge
  (before the merge, that SHA names a test merge, so it isn't read);
  on a GitLab merge request, it carries none for now.
  Once it has recorded a GitHub merge with its merge commit,
  the watcher hands the PR and the commit to `BookRequests.PRMerged` (`internal/jam/books_apply_merge.go`),
  which applies the book requests the PR built (request COV-899's `books-lifecycle.md`, "Applying").
* **Once.**
  The entry's id names the event:
  `pr:<owner/repo>#<n>:review:<review id>`, `pr:<owner/repo>#<n>:merged`, or `pr:<owner/repo>#<n>:closed`;
  on GitLab, `mr:<group/project>!<iid>:approval:<user id>:<k>`, `mr:<group/project>!<iid>:approval-removed:<user id>:<k>`,
  `mr:<group/project>!<iid>:merged`, or `mr:<group/project>!<iid>:closed`,
  where `<k>` is 1 for that user's first approval of the merge request in the unit's events, 2 for the next, and so on, and a removal takes the `<k>` of the approval it removes,
  so an approval given again after its removal posts again.
  The event appended for it has the same id.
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

## Its token and its calls

Its project's `pull-requests` names a `github` or `gitlab` connection to read with
([requisitioner-config](requisitioner-config.md));
unset, a GitHub Issues or GitLab Issues tracker reads with its own connection,
and a Linear tracker has no PR watcher.
A GitHub token needs Pull requests and Checks read, and Commit statuses read, on the repositories the pull requests are in;
a GitLab token, the `read_api` scope on the projects the merge requests are in.
A rate limit ends the poll, and the watcher makes no calls until the tracker's `Retry-After` has passed.

Each open PR costs, a poll:

* On GitHub, four calls (five when it's closed): the PR, its reviews, its check runs, and its statuses.
* On GitLab, three: the merge request, its approvals, and its head pipeline;
  and a fourth, the pipeline's jobs, when the pipeline failed.

They come out of that token's budget,
which an Issues tracker on the same connection shares with its own polls.
