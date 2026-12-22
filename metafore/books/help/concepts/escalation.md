---
id: ROOT/concepts/escalation
conventions: [labels-are-in-sentence-case]
---

# Escalation

When an agent needs a person,
it does not have to wait until someone happens to look.
**Escalation** calls people in,
one group after another,
until someone answers.
Each [project](project.md) sets its own escalation;
a project that sets none does not escalate.
To set it up, see [Configuring a project](../configuration/projects.md#escalation).

## When an agent asks for a person

Every agent's turn ends in **waiting**
([Waiting and waking](agent.md#waiting-and-waking)).
Most waiting needs nobody.
Jam escalates only while a waiting session has asked for a person.
A session asks for a person when:

* it has an open [ask](../inbox/asks.md);
* a ticket session reports that it **needs input**;
* it asks for a person with its `escalate` tool.

This works for every kind of session:
standing, ticket, personal, and manual.
A session that asked to end,
or that is ending or gone,
is never escalated.

## Tiers and chains

A **chain** is an ordered list of **tiers**.
Each tier names one or more people,
and how long to wait for them.

```
user:alice,user:bob@15m
user:carol@1h
```

Here `alice` and `bob` are tier 0.
If nobody answers within 15 minutes,
carol is tier 1.

A tier names people by `user:` and the user's name or id.
They must be members of the project.
Jam skips a name that is not a member,
and anything that is not a person, such as a room.
A tier that names nobody Jam can call in calls no one,
but its wait still runs,
so a mistake in one tier never stops the chain.

## Categories

A project has a **default chain**,
and can have more chains, one for each **category**.
A category is a word that says what kind of help is needed,
such as `infra` or `code-review`.
You choose the categories.

An agent names a category when it asks for a person with its `escalate` tool.
Jam then uses that category's chain.
If the agent names no category,
or one the project has no chain for,
Jam uses the default chain.
The category stays until the agent names another one,
or the session ends.

## Who gets called in, and when

When a session that asked for a person starts to wait:

1. Jam calls in tier 0 at once.
   Jam checks every 30 seconds,
   so this can take up to half a minute.
2. If the tier's wait passes and the session still waits,
   Jam calls in the next tier.
3. After the last tier, Jam stops.
   It does not start again from tier 0,
   and it never ends the session.

To be **called in** means that Jam opens a DM between you and the session,
or a group DM when the tier has several people
([Intercom](intercom.md)).
Jam posts a note in it, such as:

```
Needs input from acme-42 on ACME-42 — called in alice, bob (escalation tier 0).
```

The note reaches each person like any other DM:
in the Inbox,
and on Discord when the project uses it.
When the session works on a unit of work,
the note is also posted to its work log
([Work](work.md)).

## Answering

Answer in that DM or group DM, as you would any message.
Your answer wakes the session.
Escalation does not watch for answers itself:
it stops because the session is no longer waiting.
The next time the session asks for a person and waits,
escalation starts again from tier 0.

On an agent's page,
**Waiting and escalation** shows the open escalation:
the tier called in last, when, and on which chain
([](../configuration/agents.md)).

:::internal
## Notes for the team

* The engine is `internal/escalate` (`escalate.go`).
  It polls every `runtime.escalation-poll-interval` (default `30s`).
  "Asked for a person" is `jam.AskedForPerson`:
  `EscalationAsked` (the `escalate` tool, cleared on the next wake),
  open asks, or a `needs-input` report.
* A tier's state (`EscalationTier`, `TierPingedAt`) resets each time the session enters Waiting.
* The DM or group and the notice are `Intercom.Escalate` (`internal/jam/intercom_escalate.go`);
  Jam acts on the operator's policy, so the role's addressing is not checked.
  The work log's copy names nobody in its id, so push notifies each person once, in the DM.
* The chains are `escalation` and `escalation-by-category` in `projects/<p>/project.yml`;
  `jam project escalation list <project>` prints them.
* Not built: Jam choosing a category itself, tiers that call in a session or post to a room, showing the tier in `jam studio list`.
* Depth: `metafore/books/architecture/usage/jam/escalation.md`.
:::
