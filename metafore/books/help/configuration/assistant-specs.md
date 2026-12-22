---
id: ROOT/configuration/assistant-specs
conventions: [labels-are-in-sentence-case]
---

# Configuring an assistant spec

You see the assistant specs under **Config › Assistant Specs**.
For what a session assistant does,
see [](../concepts/session-assistant.md).
You change assistant specs on a branch of the config repo;
saving is a commit to that branch
([](config-branches.md)).

## The list

The **Assistant specs** list shows each spec's model,
its provider,
its duties,
and the model specs that name it.

On a branch,
**New assistant spec** opens the same form as a spec's page, with a **Name**.
**Create assistant spec** makes the spec and opens its page.
**Delete** on a row deletes the spec after you confirm.
Jam refuses to delete a spec that a model spec names,
and names the model spec.

## Editing

On a branch,
open **Edit assistant spec** at the bottom of a spec's page.
The form starts with the spec's current values.
**Save assistant spec** saves it.

![Editing the haiku-assistant spec](../images/assistant-spec-edit.png)

Model id
: The model Jam calls,
such as `claude-haiku-4-5-20251001`.
Pick a small, fast model:
the assistant answers before a message wakes a session.

Principal credential
: A credential name from the Jam's configuration.
The subscription pool and its credential aren't offered,
because Jam calls the model's API directly.

Provider
: `anthropic`, `vertex` or `bedrock`.

`Provider env`
: One `KEY=VALUE` per line,
such as the Vertex region.
Do not put credentials here.

Duties
: **Triage**, **Focus**, and **Links**.
At least one must be on.

Triage, Focus, and Links timeouts
: Optional; how long Jam waits for the assistant,
from `500ms` to `10s`.
Empty is `3s` for triage and links, and `10s` for focus.
Past it, the message wakes the session,
the focus line stays as it was,
or the message goes out without links.

Note
: A hint for other operators, up to 300 bytes.

If Jam refuses the spec,
the form shows why,
keeps what you typed,
and saves nothing.

## Giving a role an assistant

A role's sessions get an assistant through the role's model spec.
On the model spec's form,
set **Assistant** to the assistant spec
([Editing a model spec](model-specs.md#editing)).
**None** turns the assistant off.

A saved change applies to the next message each session gets or sends.
A change to **Focus** also changes what the session is told to do,
at the start of its next turn.

:::internal
## Notes for the team

* The spec is the `assistant-spec` entity: `assistant-specs/<name>.yml` in the config repo,
  the `assistant_specs` table,
  and `GET /admin/assistant-specs`.
* `jam assistant-spec list` and `jam assistant-spec show <name>` read specs from the command line.
* Depth: `metafore/books/architecture/usage/jam/assistant-specs.md`.
:::
