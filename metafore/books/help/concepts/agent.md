---
id: ROOT/concepts/agent
conventions: [labels-are-in-sentence-case]
---

# Roles, agents, and sessions

An **agent** is an AI worker that Jam runs for a [project](project.md).
What an agent may do comes from its **role**.
Each agent that Jam runs is a **session**:
one conversation,
in its own **studio**,
that waits between turns and wakes when there is something to do.

To set up roles and raise agents,
see [](../configuration/roles.md).
To look at one agent,
see [](../configuration/agents.md).

## Roles

A **role** belongs to one project.
It is the set of rules for every agent that holds it:

* the [destinations](destination.md) its agents may reach,
  and the credential Jam adds for each;
* who its agents may send messages to (its **addressing**),
  such as `user:*` for every member of the project;
* how long an agent's identity lasts (its **TTL**);
* the [kit](kit.md) its studios are built from,
  the [model spec](model-spec.md) that runs the agent,
  and the outside domains its studios may reach beyond the kit's (its **egress**);
* how many agents of each kind it may have at once (its **allocation**);
* its **standing agents**, if any;
* its **agent context**: instructions every agent of the role is given.

A role is part of the [config repo](config-repo.md).
You change it only on a branch,
and each save is a commit.

## Grants

A **grant** gives an agent one role in one project.
An agent can hold several grants;
it may then reach every destination that any of its roles allows.
If two of its grants send the same destination different credentials,
Jam refuses that request rather than pick one.

A grant can also **override** the role's destinations for that one agent,
for example to map `git` to another credential.

Every agent Jam raises gets a grant of its role.
You can also **enroll** an agent by hand:
an identity, with a token,
for something Jam does not run itself, such as a CI bot.
An enrolled agent has no studio;
it shows as **pending**.

## Kinds of session

| Kind | What it is |
| - | - |
| **Standing** | A named teammate declared on a role, such as `reviewer-bot`. Jam keeps exactly one running for each name. If its studio stops, Jam raises it again, and it carries on with the same conversation and files. |
| **Ticket** | Raised by Jam for one ticket that is ready on the project's tracker. It works the ticket through to a merged pull request, keeps the ticket's state up to date, and then ends itself. |
| **Personal** | Your own agent of a role. Only you can talk to it, and it stays until you release it. |
| **Manual** | Raised by an operator with **Raise agent**, which takes a label and an optional first prompt. |

## Studios

A **studio** is the sandbox an agent runs in:
an isolated machine built from the role's kit.
It reaches the outside world only through Jam
and the few domains its kit and role allow.
The agent never holds a real credential:
Jam adds it on the way out.

A studio keeps its files while its session lives.
People can look into a running studio,
over SSH or a **preview** of a web app the agent serves,
when the role or a share allows it.

## Waiting and waking

An agent works in **turns**.
When a turn ends, the session does not stop:
it **waits**.
After about a minute of waiting,
Jam pauses the studio, so it uses almost nothing.
The session wakes, and its studio resumes, when:

* someone sends it a message
  ([](intercom.md));
* one of its alarms goes off;
* its role's idle timeout passes, if the role sets one.

Jam never ends a session only because it is waiting.
A session that needs a person can ask for one;
Jam then calls people in by the project's
[escalation](escalation.md) rules.

If a studio stops by accident,
Jam raises the session again under the same id,
and it picks up its conversation where it left off.

### Personal agents that sit idle

A personal agent that has waited on you for a while
sends you a reminder in your DM with it:
after 4 hours by default,
then once a day.
Reply to carry on.
To the reminder only,
you can also reply `keep` (wait longer; the reminders start over)
or `release` (end it).
A role can change these times,
and can make Jam end a personal agent
that has waited too long.

## Status

Every list and page gives an agent one **status**:

| Status | Meaning |
| - | - |
| pending | No studio: enrolled only, or not raised yet. |
| setting up | Its studio is being raised. |
| recovering | Its studio died; Jam is raising it again, with its work kept. |
| orienting | Its studio is up, but the agent has not reported yet. |
| running | In a turn. |
| holding | Its turn is over, but background tasks still run. |
| waiting | Its turn is over; it waits for its next message. |
| blocked | It says it cannot go on. |
| idled | Paused while it waits. |
| done | It has finished; its studio goes next. |
| terminating, lost, gone | Being torn down, lost, or torn down. |

## Raising and tearing down

* **Standing** agents are raised by Jam
  as soon as a role declares them.
  Remove the name from the role to stop one for good.
* **Ticket** agents are raised by Jam's requisitioner
  when a ticket is ready and marked for dispatch.
  Each project has a limit on how many run at once,
  and Jam can have one across every project too.
  When Jam's limit is reached, every project's tickets wait,
  and the next free place goes to whichever project asks first.
* **Personal** agents are raised when a member asks for one:
  **New session** in the Inbox,
  or **Request** on a role in the admin console.
  The role must allow personal agents,
  and has a limit for all owners and for each owner.
* **Manual** agents are raised with **Raise agent** on the **Agents** tab.

An operator can **tear down** any running agent.
A ticket or personal agent then ends.
A standing agent is raised again by Jam,
and resumes its work,
until its name is removed from the role.

:::internal
## Notes for the team

* Kinds come from the Instance's `session_kind`
  (`standing`, `personal`, else ephemeral);
  the UI shows an ephemeral session with a unit as `ticket`, without one as `manual`,
  and an actor with no studio as `enrolled`
  (`internal/jam/adminui/agents.go`, `agentKind`).
* Status is `jam.StatusOf` (`internal/jam/agentstatus.go`).
  A `recovering` phase shows as `recovering`, whatever the agent's last activity.
* The pause is the wake-on engine's `warm-timeout` (default `60s`, `runtime.wake`).
  Reminders are the idle ladder (`idle-after`, `nag-every`, `reclaim-after`);
  the nags are posted in the owner's DM with the session through the intercom (`intercomNagger`, `Intercom.Notify`).
* Depth: `metafore/books/architecture/usage/jam/roster.md`,
  `standing-sessions.md`, `personal-sessions.md`, `requisitioner.md`,
  `coves.md`, `turn-end.md`.
:::
