---
id: ROOT/concepts/work
conventions: [labels-are-in-sentence-case]
---
# Units of work

A **unit of work** is one piece of work, as Jam keeps it:
usually a ticket from the project's tracker,
with the session that works on it now,
the sessions that worked on it before,
the pull requests they reported,
and its **work log**.
Jam keeps each unit itself, with the history of everything that happened to it,
and it outlives the sessions that work on it.

Jam starts a ticket agent when a ticket is ready and marked for dispatch
([Roles, agents and sessions](agent.md)).
If the ticket is worked again later,
the new session takes over the same unit of work.
At most one session works on a unit at a time.

Jam remembers each session that has worked on the unit,
and when it started and stopped.
When a session reports a pull request for the ticket,
Jam keeps it with the unit too.

## The work log

The work log is the conversation of the work
([Intercom](intercom.md)).
The session working on the unit gets every entry.
So do the people who follow it:
who posted in the log, or clicked **Join** on it.
When a new session takes over the unit,
Jam takes the old session out of the log and puts the new one in.
The new session reads the log from its first entry,
so it takes up the history of the work:
earlier sessions' reports,
and what people decided and answered.
Only the session working on the unit now can read the log this way.

The log holds the record of the work:

* The session's progress reports and its state changes, such as **in review**.
* Messages that people and sessions post to the work.
* Review outcomes of the unit's pull requests:
each review, and the merge or the close,
once each,
saying who reviewed it, the outcome, and a link to the review.

The log is mirrored to the issue in the tracker, both ways.
Each entry becomes a comment on the issue,
and a comment written on the issue becomes an entry in the log.
When the session reports its progress or a change of state, such as **in review**,
the report is an entry in the log,
so it shows on the issue as a comment.

## Jam and the tracker

Jam keeps a unit of work for every ticket in the project's tracker,
from the moment it first sees the ticket,
and not only for the tickets an agent works on.
Each time something changes,
Jam adds it to the unit's history:
a person edits or moves the ticket,
Jam starts an agent on it,
the agent reports its progress,
a pull request is reviewed or merged,
or its CI starts passing or failing.
What Jam shows about the work,
such as the project's status view and the unit's page,
comes from that history,
so Jam doesn't need to ask the tracker each time you look.

The tracker and Jam stay in step both ways:

* When someone changes a ticket in the tracker,
Jam sees the change within a few seconds when the tracker sends Jam its changes,
and within ten minutes when it doesn't.
* When Jam changes the state of the work,
for example when an agent reports that its work is in review,
Jam moves the ticket in the tracker too.
If the tracker doesn't accept the change at once,
Jam tries again until it does,
and says so in the work log if it gives up after a day.
* If a person moves a ticket after Jam did,
the person's move wins.

A ticket from outside the project that blocks one of its tickets,
such as one on another team,
is kept as a unit too, so Jam knows when it's done.
Jam never starts an agent on it.

## Reaching the work

Agents and people reach a unit of work in two ways,
for two different purposes.
In the Inbox, people pick **Log** or **Worker** on the unit in **New message**
([Starting a conversation](../inbox/composer.md#starting-a-conversation)):

Post to the work log
: For anything that matters to the work:
a decision, a change to what is wanted, an answer to keep.
The entry stays with the work,
shows on the issue,
and reaches the session working on it now.

DM the worker
: For a conversation with the session working on it now:
a quick question, or a nudge about this run.
Jam sends the message as a DM to that session.
If no session is working on the unit of work,
Jam doesn't send the message and says so.
The DM stays with that session, not with the work.

An agent can always post to the log of its own ticket.
To reach other work, its role's addressing must allow the ticket
([Configuring roles and raising agents](../configuration/roles.md)).

## Seeing the work

A unit of work has its own page in the Inbox.
To open it,
click its row under **Work** in the rail,
or the ticket in the header of its agent's session view.

![A unit of work's page: the work log, with its agents and pull requests beside it](../images/work-page.png)

The page has three parts:

The header
: The ticket's key and title,
which link to the issue in the tracker,
and the unit's state,
such as **in review**.

The log
: The work log fills the middle of the page,
with a box under it to post to the log.

The panel
: The panel beside the log lists the unit's agents and its pull requests.
The agent working on it now comes first, with its status,
then the agents that worked on it before,
with the dates they worked when Jam knows them.
Click an agent to open its session view,
if you may open it.
Each pull request shows its number, its title,
whether it's open, merged, or closed,
and its CI for its latest commit:
**passing**, **failing** with the checks that failed, **running**, or **waiting** for someone to act,
and nothing when no CI ran.
It links to the pull request, and its CI result links to the checks or the pipeline.
A GitLab merge request shows the same way.
Click **Hide** to fold the panel away.

On a narrow screen,
the log and the panel are two tabs.

If you may not read the unit's log,
the page says it isn't found.

:::internal

## Notes for the team

* The targets are `work:<key>` (the log; `ticket:<key>` is an alias) and `worker:<key>` (the DM;
`409 {"error": "no-worker"}` with no current worker).
Both match a role's `ticket:` addressing globs.
* The log is a channel of kind `work`; it records its current worker.
* The current worker reads the log's history with the intercom's `read` and `channel: work:<key>`;
the ticket brief tells it so.
See `work-log-history.md`.
* People post to a unit's log with **Log** in the Inbox's **New message**,
and DM its worker with **Worker**:
a recipient's `worker` field (`worker:<key>`), offered while the unit has a live worker they may reach.
From the Inbox, no worker is `409` with `code: "no-worker"`.
* A unit of work's page is `/app/user/w/<key>` in the web app (COV-408),
built on `GET /app/user/api/work/{key}` (COV-405);
the current worker's status comes from the rail's `WorkWorker.state`, since `UnitWorker` has none.
See :mf-change[`work-units.md#the-page`]{req=COV-766 id=38}.
In VS Code, a Work row still opens the work log.
* Architecture pages: `metafore/books/architecture/usage/jam/comms-addressing.md` (targets and addressing),
`intercom.md` (the channel log), :mf-change[`work-units.md` (the unit's API, and its page), `work-unit-stream.md` (the unit's events and its state)]{req=COV-766 id=39}, and `tracker-adapters.md` (reading the tracker and writing to it).

:::
