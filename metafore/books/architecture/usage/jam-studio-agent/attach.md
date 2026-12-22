---
summary: "The managed studio's side of Jam—the Attach gRPC stream (its credentials, reports, control, `OpenTunnel` push and `Tunnel` RPC) and the in-cove `jam-studio-agent` client: its env, agent episodes (and open episodes between turns), wakes, session controls, connector and context refresh, teardown post-mortem and resident mode."
read_when: You are configuring or debugging `jam-studio-agent` in a studio, need to know how an agent episode is run, woken, interrupted, compacted or cleared, why a studio did not pick up a connector or model-spec change, or where a dead studio's reason was logged.
owns: the Attach stream (incl. its `OpenTunnel` push and the `Tunnel` RPC) and the `jam-studio-agent` client that dials it—its env, episodes, wake delivery, session controls, connector and context refresh, teardown post-mortem and resident mode
prereqs: ../jam/coves.md for the Instance registry, its phases and the `studio` verbs
tier: leaf
updated: 2026-11-18
---

# The Attach stream and jam-studio-agent

A managed studio talks to Jam over one stream, its **Attach** stream, and `jam-studio-agent` is the client in the studio that holds it and runs the agent.

## The `Attach` stream

A managed studio holds one bidirectional gRPC stream to Jam—its **Attach**
stream. It authenticates the stream with two credentials: its actor _identity
token_ (the same token the broker checks) **and** its _per-instance launch
secret_, minted at `raise` time. Over the stream the studio sends Activity
reports up, heartbeats to renew its lease, and the fingerprint of the connector its
latest agent turn applied (see [jam-studio-agent](#jam-studio-agent-the-in-cove-client)); Jam pushes lifecycle
**control** down—teardown or wake. Jam serves the Attach gRPC on its
cove-facing **\:443 TLS** endpoint, multiplexed with the broker by `content-type`
(`application/grpc`)—so the stream fits within a hardened studio's 443-only
egress, no separate port required (see [serve.md](../jam/serve.md)).
The stream also carries the agent's session events up and their acknowledgments down; see
[session-events.md](../jam/session-events.md).

For [studio collaboration](../jam/collaboration.md#how-it-works) Jam also pushes
`OpenTunnel{id, port}` down the stream; jam-studio-agent answers by dialing a separate
**`Tunnel`** RPC on the same `Runtime` service and connection (authenticated the
same way), claiming the id, and piping it to `127.0.0.1:<port>`—only ports on
its allow-list (`2222`, the studio's sshd, plus the studio's exposed
[previews](../jam/previews.md), which Jam pushes as `SetTunnelPorts{ports}`
at the start of every Attach stream and after each change; each push replaces the last).
An older jam-studio-agent ignores the push, so Jam's open times out (504).

## `jam-studio-agent` (the in-cove client)

`jam-studio-agent` is the studio's side of the Attach stream: the `internal/studioagent`
client library plus the `jam-studio-agent` binary (`cmd/jam-studio-agent`). It dials
`jam.host:443` over **TLS**—reaching it through the studio's squid `CONNECT`
proxy (grpc-go's built-in dialer honors the studio's `https_proxy`; Jam's cert
is validated against the system trust store)—authenticates the stream, reports
Activity up, and reacts to control (teardown, wake) pushed down—reconnecting
with backoff across transient drops. The client imports only the generated
`attachpb` types and gRPC, never `internal/jam`, so it stays a lean,
server-free dependency for whatever process embeds it.
For a [Jam in a container](../jam/container.md), `jam.host:443` is the host's published port.

It reads its configuration from the environment (no SSH, no host
orchestration):

```
JAM_RUNTIME_ADDR       Jam's cove-facing Attach address, jam.host:443 (TLS, via the cove's proxy)
JAM_IDENTITY_TOKEN     the cove's identity token
JAM_LAUNCH_SECRET      the per-instance launch secret, minted at raise time
JAM_WORKDIR            the agent's cwd (default /home/agent/workspace)
JAM_AGENT_PROMPT_FILE  path to the file holding the agent's prompt (required)
JAM_AGENT_CONTEXT_FILE path to the compiled session context JSON (optional; see session-context.md)
JAM_RESIDENT           "1"/"true" → resident mode (set by the launcher for personal and standing sessions only)
JAM_SESSION_KIND       ephemeral|personal|standing—picks the resume prompt (standing sessions have no owner)
JAM_BASE_URL           https://<jam host>; when set, the agent's connector is re-fetched (GET /connector) before every spawn, and—with a context file—the session context (GET /context) before every later spawn and wake
JAM_CONNECTOR          the raise-time connector (JSON, no token): fallback + owned env keys
```

There is no fallback to a pre-rename name—see [renamed-from-at.md](../jam/renamed-from-at.md).

jam-studio-agent runs the agent headless in **episodes** (`internal/agentrun`).
Everything specific to the agent's command-line tool—`argv`, stdin encoding, parsing stdout
into turn/background events, the pre-flight check—sits behind the `agentrun`
`Harness` interface; the only implementation, and the default, is Claude. An
episode is one `claude -p --input-format stream-json --output-format stream-json --verbose --dangerously-skip-permissions` process in `JAM_WORKDIR` (the
permission flags come from the role's [model-spec policy](../jam/model-spec-policy.md);
this is `claude-default`'s; plus
`--append-system-prompt-file /agent-data/context/CORE.md --system-prompt-snapshot off`
when a [session context](../jam/session-context.md) is in effect); the prompt
is its first stdin message. jam-studio-agent reports `running` and watches the
stream-json output: it closes stdin only when the agent's turn has ended **and**
no background task (`run_in_background` Bash, background subagents, Monitors) is
outstanding, so background tasks work; with an idle deadline armed, it keeps stdin open until the deadline (an [open episode](open-episode.md)). A turn that ends with tasks still running
holds stdin open for at most `BackgroundWait` (30m), then closes it and `claude`
stops the stragglers (logged at WARN). When the process exits, its turn is over—no result file is read on the Jam path. Every
episode also passes `--mcp-config /dev/shm/jam-agent-mcp.json --strict-mcp-config`:
before **every** spawn the harness **(re)generates** that one config—the guaranteed
`messaging` server plus the kit's [`mcp-servers`](../jam/kits-mcp-servers.md)—and
the spec's `--settings` file, since the agent shares the cove's filesystem and may
have deleted them (a missing `--settings` file fails every later `claude` at startup);
it **fails loud** if it can't (the baked kit file is missing—a stale image—or
invalid, or the config can't be written) rather than launch a silently
agent with no tools (COV-190). The same pre-flight checks `claude --version` against
the role's [model-spec](../jam/model-specs.md#what-a-cove-applies) (`claude-default` adds
no flags, so its coves launch with exactly the `argv` shown earlier). With the config written it proceeds:

Every episode then ends the same way, for every session kind: the client reports `waiting` and blocks on a **wake**, which resumes the agent with `claude --continue` and a prompt naming [why it woke](../jam/turn-end.md#wake-reasons). A turn that **exited non-zero** (a crashed or auth/model-failed `claude`) is logged at **WARN** and still waits—the cause is in the agent's own `jam-studio-agent.log` (stderr) or `agent-stream.jsonl` (stdout). The session ends only when Jam tears it down: [`end`](../jam/turn-end.md#ending-a-session), the role's [idle timeout](../jam/turn-end.md#idle-timeout), an operator, or a resident session's release/removal.

A Jam **teardown** cancels the run, which sends the agent `SIGTERM` and then
`SIGKILL` after a grace period. A `wake` that arrives while an episode is live goes **into** it: between turns it
is written to stdin as the resume prompt at once; mid-turn, any number of wakes are
coalesced into **one** resume prompt written when the turn ends. A wake that is still
owed when the process exits—coalesced but undelivered, or written but not yet
acted on (the write failed, or the agent exited before starting that turn)—is
kept, so the next wait resumes at once.

### Session controls (`Interrupt`, `Compact`, `Clear`)

The header buttons ([session-view.md](../jam/session-view.md#session-controls)) reach jam-studio-agent as
Attach-stream commands (not `ControlSink`); every press is recorded once as a `cove`/`command`
event line (`command`, `by`), plus `ignored: <reason>` when it was dropped.

* **Interrupt.** Sends Claude a `control_request` interrupt: the foreground tool is killed;
  background tasks keep running. Then one acknowledge turn runs, which folds in any coalesced
  wakes; the agent asks what to do and waits. Ignored when not in a turn, while compacting, or
  if it predates the episode. An interrupt racing the end of a turn may yield an acknowledge
  for a turn that had just finished (benign).
* **Compact.** Runs `/compact <instructions>`: at the turn boundary when running, at once when
  holding, and, when waiting, in a **maintenance episode** (`--continue`; no `running`/`waiting`
  report; wakes stay buffered; bounded by a 10m timeout), or in the open episode when one is open
  ([open-episode](open-episode.md#session-controls-on-an-open-episode)). Skipped when a clear is pending.
  It always runs before a pending wake's turn. A compaction written into a live episode is bounded
  by the same 10m timeout: past it the agent process is stopped, the session waits, and a wake that
  arrived meanwhile starts the next episode (`--continue`). The bound exists because every
  wake is coalesced into a compaction until its turn ends. The agent can ask for one too, with `turn_end`
  (`next: compact`); with a `resume` note, the session is woken once it's compacted
  ([structured-turn-end.md](../jam/structured-turn-end.md#turn_end)).
* **Clear.** Applies only while waiting: dropped during a running or holding episode (an open episode is closed first, [open-episode](open-episode.md#session-controls-on-an-open-episode)); one pressed during an idle compaction applies once it finishes.
  A Clear that races a wake (for example, pressed on a paused session whose resume delivers a wake first)
  reaches a live episode and is dropped, shown as ignored. It writes
  `/agent-data/.cove-clear-pending` (contents: who pressed). The next episode starts without
  `--continue`, with the starting prompt, a notice that the conversation was cleared, and the wake
  text. The marker beats the standing conversation marker on restart and is consumed on the
  agent's first reply.

**Connector refresh.** Before every episode (agent spawn)—the first, and each resume after the process exited—jam-studio-agent
re-fetches its connector (`GET /connector`, [connector](../jam/connector.md))
and starts that episode with the current environment and git routing, so a destination or grant
edit reaches a running studio at its next episode (never within one: a wake delivered into a live episode runs under the environment that episode started with, and an open episode whose connector changed is closed and restarted instead, [open-episode](open-episode.md#wakes-into-an-open-episode)). If the fetch fails it
keeps the last connector it applied and logs a warning; a failed git-route rewrite is likewise logged and retried every episode until it lands. It reports the applied
connector's fingerprint up the Attach stream; Jam compares it to the role's current
connector for the `connector` column ([verbs](../jam/coves.md#the-studio-verbs)).
The connector also carries the role's resolved [model-spec](../jam/model-specs.md#what-a-cove-applies):
an episode whose spec changed is re-checked by the harness first (command-line tool version; a
mismatch fails the run loud), then launched with the spec's model, effort,
provider environment and settings—a spec edit reaches a studio at its next episode too.

**Context refresh.** Beside the connector, jam-studio-agent re-fetches the session
context (`GET /context`) before every later episode _and_ before each wake it writes
into a live episode, swapping `/agent-data/context` and telling the agent which
layers changed—see [session-context.md](../jam/session-context.md#refresh).

**Post-mortem on teardown.** Just before the container is removed (only a
standing session's state volumes outlive it), the launcher grabs the **tail of `jam-studio-agent`'s log**
(`/agent-data/jam-studio-agent.log`, jam-studio-agent's own log plus `claude`'s stderr; the agent's stdout stream lives in `/agent-data/agent-stream.jsonl`, which is never read) over SSH and
records it at `WARN` (`cove agent log (tail, captured on teardown)`, keyed by
`id`). So a cove that died—a crash, a `claude` auth failure, an egress-blocked
model call, or a one-shot exit from a stale image—leaves its reason in Jam's
log instead of vanishing with the container. It is strictly best-effort: an
unreachable cove or a missing log never blocks the teardown. An **idled** cove is
`docker pause`d—SSH into a frozen container hangs—so teardown _unpauses it
first_ (idempotently) before the capture and removal. `Pause`/`Unpause` are
idempotent (pausing an already-paused cove, or unpausing a running one, is a
no-op success), so the idle ladder never fails a reconcile on a cove it already
paused.

**Resident mode (personal and standing sessions).** `JAM_RESIDENT=1`—which the launcher
sets only for a [personal](../jam/personal-sessions.md) or [standing](../jam/standing-sessions.md) session—now only picks the
resume prompt (every session waits after every episode, described earlier). While an episode is still live (its turn over but a
background task outstanding—[`holding`](../jam/turn-end.md#holding)), a wake is written into
it instead—see the earlier wake paragraph. A resident session ends only when a teardown cancels the
run: the owner's release for a personal session, or the name's removal for a
standing one. Jam's wake-on engine never tears any session down for
waiting; only the role's idle timeout and a personal session's optional [idle-ladder reclaim](../jam/personal-idle-ladder.md) does.
A restarted or [recovered](../jam/coves.md#recovery) session resumes its conversation, whatever its kind
([standing-state.md](../jam/standing-state.md)).

> **Still deferred:** jam-studio-agent becoming the image entrypoint under its own non-root account
> (collapsing the SSH/systemd boot).

Design rationale (the package boundary, the Workload seam, the reconnect model,
and the agent wrapper's lifecycle mapping) lives in
[`../../superpowers/specs/2026-09-13-cove-master-client.md`](https://github.com/aethons-tools/cove/blob/main/docs/superpowers/specs/2026-09-13-cove-master-client.md)
and [`../../superpowers/specs/2026-09-13-cove-agent-wrapper.md`](https://github.com/aethons-tools/cove/blob/main/docs/superpowers/specs/2026-09-13-cove-agent-wrapper.md).
