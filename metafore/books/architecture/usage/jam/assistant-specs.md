---
summary: "Assistant specs—named descriptions of a session assistant (the small model Jam runs beside a session): the YAML schema, validation, how a model-spec names one, its file in the config repo, the `jam assistant-spec` verb and the admin API."
read_when: You are authoring, listing, changing or deleting an assistant spec, naming one from a model-spec, or an assistant-spec write or delete was refused.
owns: the assistant-spec entity—its schema, validation rules, the model-spec's `assistant` field, its `assistant-specs/<name>.yml` file, the `jam assistant-spec` verb and the `/admin/assistant-specs` admin API. Does NOT own what the assistant does at run time—see session-assistant.md.
prereqs: model-specs.md for the model-spec it hangs off; serve.md for serve-config `credentials:`
tier: leaf
updated: 2026-12-10
---
# Assistant specs

An **assistant spec** is a named, stored description of a [session assistant](session-assistant.md):
which model Jam calls for it,
which credential and provider Jam calls it with,
and which of its duties are on.
A [model-spec](model-specs.md) names at most one,
and every session whose role resolves to that model-spec gets the assistant.
A model-spec that names none gives its sessions no assistant,
and they behave exactly as before assistants existed.

The assistant runs in Jam, never in the studio,
so an assistant spec builds nothing into the studio image
and needs no studio egress.

## Schema

```yaml
name: haiku-assistant
model:
  id: claude-haiku-4-5-20251001   # required
principal:
  credential: anthropic           # a serve-config credential NAME (required)
provider: anthropic               # anthropic | vertex | bedrock (required)
provider-env: {}                  # non-secret settings, e.g. the Vertex region
duties:
  triage: true                    # decide whether an inbound message wakes the session
  focus: true                     # keep the session's focus line current
  links: true                     # mark up references in the session's outbound messages
timeouts:
  triage: 3s                      # past this, the message wakes the session
  focus: 10s                      # past this, the focus line stays as it was
  links: 3s                       # past this, the message goes out unchanged
note: ""                          # operator hint, ≤ 300 bytes
```

A model-spec names it with one optional top-level field:

```yaml
assistant: haiku-assistant   # optional; empty = no assistant
```

## Validation

Every write (a config plan, a branch save, a snapshot [import](backup.md)) is checked;
a refusal names the field, and nothing is stored.

| Field | Rule |
| --- | --- |
| `name` | Required; in the config repo, the filename. It is the key. |
| `model.id` | Required; a non-empty model id. Jam doesn't check it against the provider's list at write; a model the provider refuses makes every call fail, which fails open ([session-assistant](session-assistant.md#failing-open)). |
| `principal.credential` | Required; a [`credentials:`](serve.md#the-serve-config) name. Neither `pool` nor the pool's `cred-name` is accepted (a snapshot import checks only `pool`): the pool holds Claude Code subscriptions, not API keys. |
| `provider` | Required; `anthropic`, `vertex` or `bedrock`. |
| `provider-env` | The same rules as a model-spec's `claude.provider-env` ([model-specs](model-specs.md#validation)). |
| `duties` | At least one duty is `true`; an assistant with none is refused. |
| `timeouts.*` | Optional; a duration from `500ms` to `10s`. Empty is `3s` for `triage` and `links`, and `10s` for `focus`. |
| `note` | ≤ 300 bytes. |
| model-spec `assistant` | Empty, or the name of an assistant spec that exists. |

An assistant spec that a model-spec names can't be deleted;
the refusal names the model-spec.

The credential appears by name only, never as a secret,
and a refusal doesn't echo an environment value.

## When a change takes effect

Jam reads a session's assistant spec each time it calls the assistant,
so an edit, or a model-spec that names a different spec,
applies to the next message the session gets or sends.
No studio restarts and no image rebuilds.

Turning `focus` on or off also changes the session's
[session context](session-context.md):
a session with the focus duty isn't told to set its own focus
([session-assistant](session-assistant.md#focus)),
so that change reaches the agent at its next context refresh.

## The `jam assistant-spec` verb

Both subcommands read through the [admin API](serve.md#exposing-the-admin-api-fail-closed),
with the admin-client flags in [](operators.md).

```
jam assistant-spec show <name>      # print as YAML
jam assistant-spec list             # name, model, provider, duties, used by
```

You add, change, or delete an assistant spec with a commit to the config repo:
`assistant-specs/<name>.yml` ([config-git](config-git.md#layout))
carries the preceding schema with `kind: assistant-spec` and `version: 1` on top,
and no `name:` (the filename is it).
Jam refuses a spec file with an unknown key.

## In the admin UI

The [admin console](ui-console.md) lists assistant specs at `/app/admin/config/assistant-specs`
and, on a branch, creates, edits and deletes them through the same validation
(its JSON API, `/app/admin/api/assistant-specs`, is a branch path).
The model-spec form gains an **Assistant** select listing them, with **None** first.

## Admin API

| Method + path | Effect |
| --- | --- |
| `GET /admin/assistant-specs` | List (sorted by name), each with the model-specs that name it. |
| `GET /admin/assistant-specs/{name}` | Show—404 if absent. |

Assistant specs persist in the Postgres `assistant_specs` table (one `jsonb` doc per name)
and `jam export` writes them in [config backups](backup.md).
