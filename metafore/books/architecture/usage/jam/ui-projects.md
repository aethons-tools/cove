---
summary: The admin console's project pages under Config › Projects — the project list, a project's overview, its Members (and a member's page), Agents (roles and agents), Intercom, Escalation, Dispatch and Books pages at /app/admin/config/projects/<name>[/…], what each shows and edits, and the role page at …/agents/<role>.
read_when: You are viewing or editing one project in the Jam admin console — its members, agents, roles, rooms and recent messages, escalation chains, dispatch (its Requisitioner), who may import, write, review and approve its books and where its copies go, chat service or agent context — or a role's page (scope, egress, allocation, cache, standing agents), or you open Config › Projects.
owns: a project's pages (/app/admin/config/projects/<name>[/members[/<user>]|agents|intercom|escalation|dispatch|books]), creating a project and a role, the role page (/app/admin/config/projects/<project>/agents/<role>), and the project list (/app/admin/config/projects)
prereqs: ui-console.md for the Config tree and URLs; ui-attention.md for the badges; ui-editing.md for the write rules; projects.md for the project lifecycle; roster.md for roles and grants
tier: leaf
updated: 2026-12-21
---

# Admin console project pages

Everything scoped to one project lives under **Config › Projects** in the
[Config tree](ui-console.md#finding-a-page): the project's node opens its
overview, and under it sit **Members** (each member), **Agents** (each role),
**Intercom**, :mf-change[**Escalation** and **Dispatch**]{req=COV-938 id=3}, each its own page and URL under
`/app/admin/config/projects/<name>`. Roles sit under Agents because they are
what its agents are granted. The project list
(`/app/admin/config/projects`) shows every project (members, roles, rooms)
with **New project**, which creates one and opens it. The tree's nodes carry
the project's [attention badges](ui-attention.md).

## Sections

Each page's edits are in place: a write answers with the page's content
refreshed. Config edits (project, members, rooms, escalation, chat service,
requisitioner, roles, context:mf-insert{req=COV-938 id=5}) are offered only on a branch of the config repo, where each
save is a commit ([config-branches](config-branches.md)); a standing
reset or upgrade, and Request, stay live.

* **Overview** (`…/<name>`)—counts (members, agents live of all, roles,
  rooms, escalation chains:mf-insert{req=COV-938 id=6}), each linking to its page; the **chat service** (`none — tracker
  @-mentions only` or `discord`); the project's **Agent context** card
  ([Agent context cards](ui-pages.md#agent-context-cards)). **Rename** (except
  `default`) renames the project and opens its new URL; **Delete** is unavailable
  while a member, a role, a session not yet gone or an actor's grant still
  references the project, and names what does—the same rule as a project's
  delete in the config repo ([](projects.md)). Delete is also refused, when
  pressed, while a config-repo project's `accept-sessions-from` lists the project.
* **Members** (`…/members`)—the users agents here can address (with handle
  and delivery). **Add member** (a user, and delivery: one `service:address`
  per line); per member, **Edit** delivery and **Remove**. A member's page
  (`…/members/<user>`) shows their delivery here with _Remove from
  \<project>_, followed by the user's own page ([User pages](ui-pages.md#user-pages)).
* **Agents** (`…/agents`)—first the project's **Roles** (linked, with destinations, TTL and
  kit; with a runtime supervisor, a **Request** per role —
  [Runtime (studios)](ui-editing.md#runtime-studios)); **New role** creates one in
  this project and opens its page. Then one table of the project's agents: each
  running in it or holding a grant into it (one row per agent), with its kind,
  roles here, [status](ui-pages.md#agent-status), image and last seen; each opens its agent page.
* **Intercom** (`…/intercom`)—the project's rooms (service, ref), with **Add room** (name;
  connection: a connection name, or a service for its connection; ref; an
  existing name is rebound) and **Remove**. Then **Accepts sessions from**, the project's `accept-sessions-from` ([comms-addressing](comms-addressing.md#sessions-in-other-projects)): each project, or **Any project** for `*`, with **Add project** (a project of the Jam, or **Any project**) and **Remove**. The API is `PUT /app/admin/api/projects/{project}/accept-sessions-from` with the whole list (`{"projects": ["executive"]}`, or `["*"]`); only the entries a save adds must be projects of the Jam, so a removed project's entry (shown by id) doesn't block other edits. Like every config edit, it is offered only on a branch. Below them, the project's newest 50
  messages from the channel log, with **Full log** opening the
  [Channel log](ui-console.md#channel-log) filtered to the project.
* **Escalation** (`…/escalation`)—the default chain and each category's chain, as ordered
  tiers of targets with their wait ([escalation](escalation.md)). Edit a
  chain as one `targets@timeout` per line (the command-line tool's `--tier`; the first line is
  tier 0, the timeout a positive duration), add a category chain, or **Clear**
  one. A target that names nobody on this project's roster is flagged red—flagged,
  not blocked.
* **Dispatch** (`…/dispatch`)—the project's [Requisitioner](requisitioner.md):
  its tracker (connection, and Linear team or GitHub repo), role, caps (this project's ticket agents
  running of its cap, and the Jam-wide count of `runtime.dispatch.max-concurrent` when set),
  poll (the interval in use, the last poll's time and result,
  and the webhooks' state: `off`, `healthy` or `not heard from`),
  the state map and label prefixes,
  and the project's ticket agents now running (ticket, title, agent, since), each opening its agent page.
  Without a block it says Jam raises no agents for the project's tickets.
  On a branch, **Set up dispatch** or **Edit** writes the block
  (the same validation as the config plan, refused with the field named),
  and **Turn off** removes it, after a confirm.
  API: `GET|PUT|DELETE /app/admin/api/projects/<p>/requisitioner`
  (`internal/jam/adminui/api_dispatch.go`, writes through `jam.SetRequisitioner`);
  the GET answers `{config, status, tickets}`, `config` null without a block,
  `status` null while serve runs no Requisitioner for the project
  (its block not yet read, its tracker not opened, or the block removed),
  so the page shows those fields as not known;
  it also carries `jamWide` and the form's connections and roles.
  A PUT that leaves a field out keeps its saved value
  (setting dispatch up: its default—`dispatch:`, `class:`, the tracker kind's stock states);
  a field sent empty clears it.
* **Books** (`…/books`)—the project's `books` settings ([projects](projects.md)), one card:
  **Agents that import books** (`importers`), **Agents that write books** (`writers`),
  **Reviewer** (`reviewer`, a role or none), **Approvers** (`approvers`, members by name),
  and **Copies** (`copies`, a row per book: its folder, a repository of the project, and the folder in it).
  Each field shows its value in the place its input takes;
  on a branch, **Edit** turns them into inputs (checkboxes of the project's roles and members, a select, the copies' rows),
  and **Save** writes every field in one request.
  A stored role or approver the project no longer has stays listed, so a save can drop it.
  A copy with no book or folder, or a book listed twice, blocks the save at its field;
  a refusal shows each problem at its field.
  API: `PUT /app/admin/api/projects/{project}/books` with `ProjectBooksSave`
  (`{"importers": ["editor"], "writers": ["editor"], "reviewer": "reviewer", "approvers": ["you"], "copies": {"help": {"repo": "aethons-tools/cove", "path": "metafore/books/help"}}}`;
  `jam.Store.SetProjectBooks`, which refuses what the plan does);
  a refusal's `errors` name each problem's field: `importers`, `writers`, `reviewer`, `approvers`,
  `copies.<book>`, `copies.<book>.repo` or `copies.<book>.path`.
  The project's detail carries the settings and the page's options, `roleNames` and `repoNames` (and its `members`).

## Role pages

Each role name (in the tree, on a project's Agents page, a grant chip, or a
running-agent row) links to its page,
`/app/admin/config/projects/<project>/agents/<name>`, which shows and edits the whole
role, one section at a time—each with a pre-filled **Edit** form that saves
only that section:

* **Operator notes**—the role's [operator notes](operator-notes.md), first on the page.
* **Scope**—destinations with the credential the broker injects for each
  (the role's mapping, or the destination's default), addressing, TTL, kit and
  [model-spec](model-specs.md#binding-a-role) binding (blank \= `claude-default`,
  shown in the page head; the new-role form takes one too).
  The destinations field uses the `name=credential` syntax; a bare name uses
  the destination's default credential. Empty addressing means the role can't
  squawk anyone. The section also lists the role's `scope.rooms`, each with its wake mode
  (`RoleDetail.rooms`), and whether it observes sessions (`scope.observe`, `RoleDetail.observes`;
  [session-observe](session-observe.md)), which only the config repo sets.
* **Egress**—the role's domain list, or "kit default" when it sets none.
  Saving sets a policy (an empty list allows nothing beyond the sealed base and
  the kit's infra domains); **Reset to kit default** removes it. Running
  agents pick up the change on the supervisor's next reconcile.
* **Allocation**—session caps and the personal-session idle ladder.
  Durations take `30m`/`1h30m` (or bare seconds); a blank field is unset, and
  the page says what applies when unset.
  The section also shows the role's [turn-end](turn-end.md) settings
  (**Idle timeout**, **On idle**, and **Alarm time zone**),
  which its **Edit** form can't change.
* **Cache**—the role's [cache profile](prompt-cache.md)
  (**TTL**, **Keep warm**, and **Threshold**; `RoleDetail.cache`), read-only:
  only the config repo sets it.
* **Standing agents** ([standing sessions](standing-sessions.md))—declare, [upgrade](standing-upgrade.md), [reset](standing-sessions.md#reset) and dismiss;
  each shows its [status](ui-pages.md#agent-status), flagged **image stale** per [coves](coves.md#the-studio-verbs) (its Upgrade button highlighted) and any pending upgrade; a queued upgrade or pending reset flashes as accepted.
* **Holders** and **Running**—the agents granted the role (linked; marked where the
  grant overrides the scope; grants are managed on the agent's page) and the role's
  running agents.

**Request agent** and **Delete** (which returns to the project's Agents page) are on the page header.

The role's **Agent context** card is in
[Agent context cards](ui-pages.md#agent-context-cards). The page's **Setup** section, read
only when opened, shows what a studio of the role raised now would get—see
[inspect](inspect.md#in-the-admin-ui).
