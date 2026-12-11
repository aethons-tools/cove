---
summary: "The session assistant—a small model Jam runs beside a session, acting with it as one, and its client (`internal/jam/assistant`): it triages the session's inbound messages (detail in session-assistant-triage.md), keeps its focus line current, and marks up references in its outbound messages as links (detail in session-assistant-links.md); the client, the assistant's context, the focus duty, the marks it leaves, its `cove` session event and cost record, and how it fails open."
read_when: A session's cost or Thinking tab shows an assistant call and you want to know what it was, a focus line came from a session's assistant, or you are changing the assistant's client, its context, the focus duty, its event, or how a call fails.
owns: the session assistant's client (`internal/jam/assistant`, `jam.AssistantSpecFor`), the focus duty at run time (`jam.FocusDuty`), the assistant's context, the `by` message part, the assistant's `cove` session event, and failing open. Does NOT own triage—see session-assistant-triage.md; nor outbound linking—see session-assistant-links.md; nor the assistant spec—see assistant-specs.md; nor the Jam stream that holds the event—see session-events.md.
prereqs: wake-on.md for who wakes; intercom.md for the tools and the squawk path; assistant-specs.md for the spec; session-events.md for session events
tier: leaf
updated: 2026-12-10
---
# The session assistant

A session whose model-spec names an [assistant spec](assistant-specs.md) has a **session assistant**:
a small model that Jam calls for routine intercom work,
so that the session's own model spends its turns on the task.
The assistant and the session act as one:
it speaks with the session's identity,
and everything it does reaches the session's next prompt.
Each duty is on only when the spec turns it on.

The assistant runs in Jam.
A paused studio stays paused while its assistant works,
and the studio and `jam-studio-agent` don't take part.
Jam calls the spec's model directly on its provider's API, with the spec's credential.
That provider and credential can differ from the model-spec's,
so a session's messages and events then also go to a second provider or account.

## The client

`internal/jam/assistant` makes each call.
At each call it resolves the session's assistant spec through its role's model-spec
(`jam.AssistantSpecFor`), so an edit to either spec applies to the next call.
Jam makes no call and records no event for a session without one, or whose spec turns the duty off.

It calls the spec's `model.id` on the spec's `provider`,
with the value of the spec's `principal.credential` from Jam's
[`credentials:`](serve.md#the-serve-config),
and stops waiting after the duty's `timeouts` entry.

| Provider | Request | Credential | `provider-env` |
| --- | --- | --- | --- |
| `anthropic` | `POST https://api.anthropic.com/v1/messages` | An API key (`x-api-key`), or an OAuth token (`sk-ant-oat…`, as a bearer token) | None |
| `vertex` | `…/publishers/anthropic/models/{model}:rawPredict` on Vertex AI | A GCP access token (a `gcp-exchange` credential) | `CLOUD_ML_REGION`, `ANTHROPIC_VERTEX_PROJECT_ID` |
| `bedrock` | `POST https://bedrock-runtime.{region}.amazonaws.com/model/{model}/invoke` | A Bedrock API key | `AWS_REGION` |

## The assistant's context

The assistant keeps no conversation of its own.
Each call is one request that Jam builds from what it already stores,
so nothing grows, nothing needs compacting,
and a Jam restart loses nothing.
A request has two parts:

* A fixed instruction for the duty, the same for every session,
which the provider can cache.
* The call's input, named in each duty's section,
which Jam reads from the channel log, the session record, and the session events.

The assistant's own earlier replies and focus lines are in that input
(the conversation's messages, the session's focus),
so it sees what it said before.

## Triage

Triage decides whether an inbound message wakes the session,
in the [wake-on](wake-on.md) check:
[](session-assistant-triage.md).

## Focus

The assistant keeps the session's [focus](intercom.md#what-the-tools-do) line current.
While the session runs,
Jam sends it the turn's latest [session events](session-events.md),
at most once a minute and once at the end of each turn.
It sends only the agent's own text and the names of the tools it called,
never a tool's input or output, at most 16 KiB.
The assistant answers with one line within `timeouts.focus`,
and Jam sets it as with `PUT /focus`, with the same normalization.

A focus the session set itself during a turn stays until the session's next turn starts:
the assistant's lines for that turn, including the one at its end, are dropped.
The session's context doesn't ask it to set its focus
([session-context](session-context.md)).
The mission is always the session's own.

`jam.FocusDuty` (`internal/jam/assistant_focus.go`) watches every session event as Jam stores it.
A `result` event ends a turn, and the session's next event starts the next one.
An event's turn number counts the agent's processes, not its turns:
a parked process runs many turns under one number,
so a new stream or turn number also starts a turn.
From the main thread's `assistant` events it keeps each text block and `[tool: <name>]` for each tool call,
the latest 16 KiB of them, in memory;
thinking, prompts, tool results, and subagents' events are never read.
The input is the session's current focus line, then those lines, oldest first, 16 KiB in all.
A call starts at the first new line a minute after the last call, or at the turn's end;
there is one call at a time.
The session set its own focus when its `PUT /focus` arrives or its events show the `focus` tool's call,
whichever comes first;
a `PUT /focus` between turns counts for the next one.
For a session without the duty, Jam finds that out at the first call of a turn and keeps no lines for the rest of it.
Jam keeps the turn's lines in memory only, and drops a session's state once its turn has ended,
so a Jam restart loses the lines of a running turn.
A restarted session whose assistant has the focus duty is asked to set only its mission again.

## Links

The assistant also finds the references in the session's markdown posts,
and Jam turns them into links;
see [](session-assistant-links.md).

## The marks it leaves

A message the assistant writes carries a `by` part
(`application/vnd.jam.by+json`, `{"by": "assistant"}`),
and a focus line it sets is stored with `by: assistant`.
The Jam app shows both with a small `✻`
([intercom-ui](intercom-ui.md)).
`read` returns the part, so agents can tell an assistant's reply too.

## Cost and audit

Each call is a session event of the session,
`{"type": "cove", "subtype": "assistant", "duty": "triage|focus|links", "result": …, "usage": {…}, "cost_usd": …, "ms": …}`,
so it shows in the Thinking tab,
and its `cost_usd` adds to the session's total
([session-view](session-view.md)).
Jam records it in the session's Jam stream
([session-events](session-events.md#the-jam-stream)).

`usage` is the provider's token counts.
`cost_usd` prices them at the Claude API's list prices (`internal/jam/assistant/cost.go`);
Vertex and Bedrock bill at their own rates, and a model the table doesn't list costs 0.
`result` is the duty's reading of the answer; triage's is `"wake"` or `"quiet"`.

## Failing open

Every failure leaves the session as it would be without an assistant:

* A triage call that fails, times out, or answers anything but a result wakes the session.
* A focus call that fails or times out leaves the focus line as it was.
* A links call that fails or times out sends the message unchanged.

The client returns an error, never a guess,
on a timeout, a transport error, a provider error, a refused or cut-off answer,
or an answer the duty can't parse.
Each failure is logged at WARN with the session and the duty,
and recorded as an assistant event with an `error` and no `result`.
Neither the log nor the event holds a credential or a message body:
a provider error names only its HTTP status and error type.
