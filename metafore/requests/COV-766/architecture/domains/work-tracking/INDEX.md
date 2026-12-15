---
summary: Section index for work tracking—how Jam records a work item, its events and state, the PR watcher that observes its code, and the one-time import from the issue trackers Jam used before.
read_when: You are changing how Jam records, changes, or observes a work item, or need which page owns which part of it.
owns: the map of the work-tracking pages
prereqs: none
tier: section
updated: 2026-12-14
---
# Work Tracking

A **work item** is Jam's own record of one unit of work.
Any member or session can create and update its **spec** in Jam,
and everything that happens to it is an event in its stream:

* its spec (what needs to be done)
* state changes
* assigned session(s) and their reports
* code pushes
* CI checks
* code reviews
* merges
* process failures

Jam does not observe an external issue tracker: code hosts (GitHub, GitLab) are where its code lives, and their pull requests and CI are observed as events.

| Page | Read when |
| --- | --- |
| [](record.md) | You are changing which events Jam's own operations append, the work API, or the work item's page in the Jam app. |
| [](stream.md) | You are changing a work item's identity or keys, the event envelope, how the state is projected, `jam.UnitStore`, or its tables. |
| [](events.md) | You are appending, projecting, or matching a work item event, or adding or changing an event kind. |
| [](pr-watcher.md) | You are changing how Jam watches a work item's pull requests or merge requests, reads their CI, or posts their reviews, merges, and closes. |
| [](import.md) | You are moving a project's open issues from Linear, GitHub Issues, or GitLab Issues into Jam. |

The Requisitioner, which dispatches ready work items, is in [](../../usage/jam/requisitioner.md);
the status board, which lists them, in [](../../usage/jam/status-view.md).
