---
id: ROOT/configuration/projects
conventions: [labels-are-in-sentence-case]
---

# Configuring a project

You see and change a [project](../concepts/project.md) under **Config › Projects**.
Each project has an overview page,
and below it, in the tree,
**Members**, **Agents**, **Intercom**, :mf-change[**Escalation**, and **Dispatch**.]{req=COV-938 id=4}
To change a project you must be on a branch of the config repo
([](config-branches.md));
each save is a commit to that branch.
On the followed branch the pages are read-only.

The **Agents** page,
with the project's roles and agents,
has its own page in this manual:
[](roles.md).

## The project list

![The project list](../images/projects-list.png)

**Projects** lists every project,
with how many members, roles and rooms it has.
Click a name to open the project.

On a branch, **New project** takes a **Name**.
**Create project** makes the project and opens it.

## The overview

![The acme project's overview](../images/project-overview.png)

The heading shows the project's name
and its chat service,
or **tracker @-mentions only** when it has none.

On a branch, the heading also has:

**Rename**
: Type the new name and click **Rename**.
The page opens at the new name.
You cannot rename `default`.
Jam treats a renamed project as a new project
([Names and ids](../concepts/project.md#names-and-ids)).

**Delete**
: Asks you to confirm, then deletes the project
and returns to the project list.
While something still uses the project,
the button is off;
point at it to see what uses it, such as `3 member(s)`.
Remove that first.

**Operator notes** hold notes for operators only;
agents never see them.
On a branch, **Add notes** or **Edit** changes them.

:mf-change[Four]{req=COV-938 id=17} tiles count the project's members,
its agents (live of all) and roles,
its rooms,
:mf-change[and its escalation chains.]{req=COV-938 id=18}
Click a tile to open that page.

**Chat service** says where members get messages outside Jam:
`none — tracker @-mentions only`,
or a Discord connection.
On a branch, pick one and click **Save**.

Below is the project's **Agent context** card
([](../projects/agent-context.md)).

## Members

![The acme project's Members page](../images/project-members.png)

**Members** lists the users that agents in the project can send messages to.
For each one it shows:

* **User**: their name. Click it to open the member's page.
* **Handle**: their @-handle on the project's tracker,
  from their accounts ([Accounts](users.md#accounts)).
* **Delivery**: where Jam sends them messages outside Jam in this project,
  such as their own Discord channel.

On a branch:

* **Add member** takes a **User** (a user's name)
  and an optional **Delivery**:
  one `service:address` per line,
  such as `discord:<channel id>`.
  The user must already exist
  ([](users.md)).
* **Edit** on a member's row changes their delivery.
  Click **Save** with their name to keep it.
* **Remove** takes them out of the project,
  after you confirm.

### A member's page

![A member's page under the acme project](../images/project-member.png)

The member's page shows **Member of _project_**,
with their delivery in this project.
On a branch, **Remove from _project_** takes them out of the project
and returns to **Members**.
To change their delivery, use **Edit** on the **Members** page.

Below is the user's own page,
the same as under **Config › Users**
([A user's page](users.md#a-users-page)).

## Intercom

![The acme project's Intercom page](../images/project-intercom.png)

**Rooms** lists the project's rooms
([](../concepts/intercom.md)).
For each room it shows its **Name**,
the **Connection** it is bound to and that connection's service,
and its **Ref**:
the channel or issue on that service,
such as a Discord channel id or a tracker issue such as `ACME-1`.
A room marked **post-only** posts to its ref,
but replies there go to another room that has the same ref.

On a branch:

* **Add room** takes a **Name**,
  a **Connection** (a connection's name, or a service such as `discord` for its connection)
  and a **Ref**.
  If a room with that name exists,
  it is bound to the new connection and ref instead.
* **Remove** removes a room, after you confirm.

**Accepts sessions from** lists the other projects whose agents may message this project's agents,
or **Any project**.
With none listed, no other project's agent can start a conversation with them;
an agent of another project can still answer a conversation that an agent here started.

On a branch:

* **Add project** takes a project of this Jam, or **Any project**.
* **Remove** takes a project off the list, after you confirm.

**Recent messages** shows the newest 50 messages in the project's channels:
when, who from, in which channel, and the message.
**Full log** opens the channel log of the whole Jam,
filtered to this project.

## Escalation

![The acme project's Escalation page](../images/project-escalation.png)

**Chains** shows the project's [escalation chains](../concepts/escalation.md):
first the **default chain**,
then one for each **category**.
Each tier is a numbered line:
the people it calls in,
then how long Jam waits for them.
A target shown in red names nobody among the project's members:
Jam skips it.
It is a warning only;
you can save it.
**No escalation policy.** means the project has no chains.

On a branch, you change a chain as text, one tier per line:
targets separated by commas, `@`, then the wait.
The first line is tier 0.
The wait is a time such as `10m`, `1h` or `1h30m`.

![Editing the default chain](../images/project-escalation-edit.png)

* **Edit default chain** opens the default chain.
  **Save chain** keeps it;
  **Clear** removes it, after you confirm.
* **Edit**, under a category's chain, does the same for that chain.
* **Add category chain** takes a **Category** and its **Tiers**.
  If the category already has a chain,
  the new tiers replace it.

A chain needs at least one tier,
and each tier needs at least one target and a wait.
To remove a chain, use **Clear**.

## Dispatch

![The donuts project's Dispatch page](../images/project-dispatch.png)

**Dispatch** shows how Jam raises
[ticket agents](../concepts/agent.md)
for the project's tickets.
Each project that has it set up
has its own tracker, role, and limit,
so two projects can each dispatch their own tickets.
Without it, the page says
**Jam raises no agents for _project_'s tickets.**

**Tracker** shows:

* **Tracker**: the Linear team or GitHub repo,
  and the connection Jam reaches it through.
* **Role**: the role each ticket agent gets.
  Click it to open the role.
* **Running**: how many of the project's ticket agents are running,
  of its limit.
  When the whole Jam has a limit too,
  it is shown next to it,
  such as `Jam-wide 5 of 8`.
  A ready ticket waits while either limit is reached.
* **Poll**: how often Jam checks the tracker for ready tickets,
  when it last did,
  and what it found.
* **Webhooks**: `healthy` when the tracker tells Jam about changes as they happen,
  `not heard from` when it hasn't lately,
  or `off`.
  While webhooks are healthy,
  Jam checks the tracker less often,
  but still starts a ticket within seconds of it becoming ready.
* **Pull requests**: the GitHub or GitLab connection Jam watches ticket agents' pull requests or merge requests with,
  and their CI.
* **Labels**: the label prefix that marks a ticket for dispatch,
  and the one that gives it a class.

**States** maps each step of a ticket's life
to the tracker's state or label.
Jam raises an agent for a ticket
only when it is in the **ready** state
and carries a dispatch label.

**Ticket agents now** lists the project's ticket agents that are running:
the ticket,
its title,
the agent,
and how long it has run.
Click a ticket to open it on the tracker,
or an agent to open its page.

On a branch:

![Editing the donuts project's dispatch](../images/project-dispatch-edit.png)

* **Set up dispatch**, or **Edit**, opens the form.
  Pick a **Connection**,
  then type the Linear **Team**,
  or the GitHub **Repo** as `owner/name`.
  Pick the **Role** from the project's roles,
  and set **Max concurrent**:
  the project's limit.
  If the role has its own **Max ephemeral**
  ([](roles.md)),
  that wins.
  The rest have defaults.
  **Save** keeps it,
  or names the field that is wrong.
  Jam uses the change within a minute of the branch merging,
  with no restart.
  No other project may use the same team or repo.
* **Turn off** stops Jam from raising agents for the project's tickets,
  after you confirm.
  Ticket agents already running carry on.

## Books

A project's **Books** page says who may change its books, and where Jam keeps a copy of them
([Books](../concepts/books.md)).
Click **Edit**, change the fields, then click **Save**.
If Jam refuses a change, it shows every problem at its field at once, and keeps your changes.

**Agents that import books**
: The roles whose agents may copy the project's books into Jam from its repository,
before the project writes its books in Jam.

**Agents that write books**
: The roles whose agents may write requests and change the project's map.
Every member of the project can write requests in the **Books** tab.

**Reviewer**
: The role whose agent Jam asks for a review when a request is proposed.

**Approvers**
: The people who may approve, apply, and remove requests.

**Copies**
: For each book, the repository and the folder where Jam writes its copy.
The repository is one of the project's; Jam keeps the project's spelling of its name.
Once a book has a copy, the project writes its books only in Jam.

A project's `project.yml` can still name a team site (`team-site:`):
Jam ignores it, and the plan warns about it.

:::internal
## Notes for the team

* Pages: `web/app/src/admin/projects/` (`ProjectsPage`, `ProjectPage`, `MembersPage`, `MemberPage`, `IntercomPage`, `EscalationPage`, `DispatchPage`, `BooksPage`);
  API under `/app/admin/api/projects[/<project>[/…]]` (`internal/jam/adminui/api_projects.go`).
* Config: `projects/<p>/project.yml` (`members[].delivery`, `rooms`, `chat-service`, `accept-sessions-from` (`metafore/books/architecture/usage/jam/comms-addressing.md`, "Sessions in other projects"), `escalation`, `escalation-by-category`, `books`, `requisitioner`: each block runs its project's Requisitioner, followed with no restart; `metafore/books/architecture/usage/jam/requisitioner-config.md`).
* Dispatch is the project's Requisitioner;
  the Jam-wide limit is `runtime.dispatch.max-concurrent` in the serve config,
  and webhooks need `webhook-cred` on the connection (Jam's own route) or a Google Cloud signal hub.
  API `/app/admin/api/projects/<p>/requisitioner`.
  Prototype: [](../attachments/project-dispatch-prototype.html).
* The chain editor's hint shows `channel:eng` as a target, and a room's name is not flagged red,
  but the escalation engine calls in people only (`internal/escalate`, `resolveMembers`):
  a `channel:` target is skipped.
* A delivery line with a Discord user id (`discord:<channel>:<user id>`) is refused:
  the user id is an account, added on the user's page.
* **Delete** is off while `projectRef` finds a member, standing agent, role, session not yet gone, or grant.
* Depth: `metafore/books/architecture/usage/jam/ui-projects.md`, `projects.md`, `comms-addressing.md`, `escalation.md`, `requisitioner.md`.
:::
