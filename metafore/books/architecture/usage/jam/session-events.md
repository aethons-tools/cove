---
summary: Session events — Jam's capture of a managed studio agent's Claude Code stream-json output; how it is captured, buffered, redacted, stored (Postgres), retained, exported (NDJSON), and who may see its content (operators; the people who may open the session's view, in the Thinking tab).
read_when: You want to watch, audit, or export what a managed studio's agent did — the captured Claude Code event stream — or you are configuring its storage/retention, wondering what is redacted or lost, or deciding who may see it.
owns: the session-event capture pipeline (cove side and Jam side), its storage backends + config keys, the raw/raw_text encoding guarantee, retention, the export API, and the sensitivity stance (operator-only storage and export; content visible to the people who may open a session's view, in the Thinking tab)
prereqs: coves.md for the Attach stream and managed studios; serve.md for the serve config and store-postgres; ui-console.md#session-timeline for the browser view
tier: leaf
updated: 2026-12-10
---

# Session events

Jam records every `stream-json` stdout line of a managed studio's agent
(`claude -p --output-format stream-json --verbose`) as an ordered, per-stream
event log that operators can watch live, audit, and export. This includes hook
events and `system`/`thinking_tokens` progress events. Storage and export are
**operator-only**; the content is also shown to the people who may open the session's view
([session-view](session-view.md#who-may-open-it)), in the Thinking tab. It carries agent output by design (see [Sensitivity](#sensitivity)).

## Cove side (jam-studio-agent)

* `internal/agentrun` writes the agent's stdout to the VM-local
  `/agent-data/agent-stream.jsonl` (append, 0600; never `jam-studio-agent.log`, which
  Jam reads on teardown) and to a line splitter; each line goes to `studioagent` as an event tagged with its
  **turn** (the episode—claude process—number, from 1; one episode can answer several prompts, see [coves](coves.md)).
* **Wake events:** before it hands a Wake's resume prompt to the agent,
  `studioagent` records an event of its own, `{"type":"cove","subtype":"wake","reasons":[...]}`,
  carrying the Wake's reason kinds
  ([wake reasons](turn-end.md#wake-reasons)),
  so a turn can be told apart by what woke it.
* **Cost is cumulative per `claude` session.** A `result` line's `total_cost_usd`
  (and `modelUsage`) is the running total of its `session_id`, carried across
  `--continue` episodes; `usage` is per result. New spend is a result's increase
  over the previous result of the same `session_id` (a Clear starts a new one).
  Summing each episode's last total counts earlier episodes again.
* **Truncation:** a line over 1 MiB is cut; `truncated_bytes` counts the rest.
  The full line stays in `/agent-data/agent-stream.jsonl`.
* **Redaction:** exact occurrences of the cove's own identity token and launch
  secret become `«redacted»` before buffering. Edge case: a secret straddling
  the 1 MiB cut can leave a prefix behind. Redaction is exact-match, so it
  relies on the secrets being long and random (a hardening follow-up is deferred).
* **Buffer:** 10 000 events or 64 MiB, in memory. Overflow drops the oldest;
  Jam records a **gap row** ("⚠ N events lost"). After a reconnect the cove
  replays from the last acknowledgment.
* **Stream id:** 32 lowercase hex, random per jam-studio-agent process; Jam drops
  events with an invalid one.
* **Done** waits up to 5 s for the final acknowledgment. An old Jam never acknowledges, so the cove
  still reaches Done after the 5 s delay.

## Jam side

The Attach server dedupes replays, turns a reported gap into a gap row
(`seq` \= the gap's end), **persists, then publishes** to the live hub, and acknowledges
per stream on a 250 ms tick, only after persistence. See
[jam-studio-agent/attach](../jam-studio-agent/attach.md#the-attach-stream) for the stream itself.

### The Jam stream

A cove numbers the events of its own streams, so Jam records its own events about a session,
such as its [assistant's calls](session-assistant.md#cost-and-audit),
in one more stream of the session: its **Jam stream**,
whose id is derived from the session's actor id (`sessionevents.JamStreamID`; `Ingest.Record`).
Its events have turn 0, and the Attach server refuses a cove's event that names it.
It is never the session's newest stream: the Thinking tab follows the newest cove stream
and shows the Jam stream's events beside it
([session-view](session-view.md#thinking)),
and the session's activity shows no turns from it.

## Storage and config

Session events are always stored in the Postgres table `session_events` (own migrations table `session_events_schema_migrations`, shared pool); `store-postgres` is required by `serve`.

| Key | Meaning |
| - | - |
| `session-events-retention` | `<N>d` or a Go duration; empty keeps forever. |

## Encoding guarantee

Each event stores `raw` (when the line is valid JSON) or `raw_text` (anything
else). The guarantee is **content-equal, not byte-exact**: `jsonb` normalizes; `raw_text` is
UTF-8-normalized (invalid bytes become U+FFFD) and, in Postgres, NUL becomes
U+FFFD (the derived index text columns are sanitized the same way). Any Postgres data exception (SQLSTATE class 22, for example, a `\u0000` escape,
lone surrogate, or invalid UTF-8) falls back to sanitized `raw_text`. Exact
bytes remain in the cove's `/agent-data/agent-stream.jsonl`.

## Retention

A sweeper runs at start, then every 24 h. Rows are deleted by `received_at`.

## Export API

`GET /admin/sessions/{actor_id}/events` (behind the `/admin` operator auth)
returns `application/x-ndjson`, one event per line.

| Param | Meaning |
| - | - |
| `stream` | Stream id; default is the newest stream. |
| `after_seq` | Return only events after this sequence number. |
| `limit` | Default 1000, max 10000. |

Errors: 400 for a bad param or stream id; 404 when there are no events.

Fields: `actor_id`, `stream_id`, `seq`, `kind`, `gap_from`, `gap_to`, `turn`,
`observed_at`, `received_at`, `truncated_bytes`, `project`, `role`, `unit`,
`owner`, `session_kind`, `raised_at` (`project` and `owner` are names, as
labels; `project_id` and `owner_id` are their ids, filled in at startup for events
recorded before they existed), and the extracted `type`, `subtype`,
`tool_name`, `claude_session_id`, `cost_usd`, `input_tokens`, `output_tokens`,
`duration_ms`, `is_error`, plus `raw` or `raw_text`.

## UI

The browser timeline lives at `/app/admin/agents/{id}/session`; see
[Session timeline](ui-console.md#session-timeline). The studio's page lists its streams
([Agent pages](ui-pages.md#agent-pages)). `/app/user` shows a conversation's members the status strip of its sessions,
and the people who may open a session's view its aggregates and the Thinking tab—see [intercom-ui](intercom-ui.md#session-status)
and [Thinking](session-view.md#thinking).

## Sensitivity

Events carry tool inputs and outputs: file contents, command output, possibly
secrets the agent read. Anyone who may open a session's view (its operators, and a
personal session's starter) sees
them in `/app/user`'s Thinking tab ([Thinking](session-view.md#thinking)). The admin timeline and the
NDJSON export stay operator-only; a role granted `scope.observe` also reads events, read-only ([session-observe](session-observe.md)). jam-studio-agent's redaction applies (exact match of the
cove's own secrets only). Raw agent output otherwise stays inside the
studio; this audit channel is the deliberate exception.
