# COV-465 findings: a Jam agent on the Strands SDK

**Question:** can an agent built on [Strands Agents](https://strandsagents.com/latest/documentation/docs/) replace Claude Code as a session's harness, with Jam holding the session state?

**Short answer:** mechanically, yes. The loop, the intercom, Jam-held state, restarts, interrupts, and a policy hook take about 560 lines of TypeScript.
It can't replace Claude Code for the roles that run on the subscription pool, because Anthropic's terms don't allow a pool credential outside Claude Code.
It also gives up most of the tooling our roles use.
The recommendation is **go with changes**: build it as a second harness type for API-key and Vertex principals, not as a replacement.
For the reasons, see [Recommendation](#recommendation).

All runs were in a `jam-editor@v1` studio on 2026-12-02, with `@strands-agents/sdk` 1.27.0 on Node 22.23.
None of the runs called a live model.
For why, see the [pool question](#6-the-subscription-pool).
The scripted model in `src/model.ts` answers from the conversation it's given, so the loop, tools, interrupts, and restored history are real; only the model's replies are scripted.

## 1. A long-lived agent with stdin, interrupts, and stdout events

**Built:** `src/agent.ts`.
I picked TypeScript over Python for three reasons:

- The studio's egress allows `registry.npmjs.org` but not PyPI, so `pip install strands-agents` can't run in a studio without a kit change.
- Node 22 is already in the kit image.
- The TypeScript SDK has everything the spike needs: a pluggable `Storage`, hooks with `cancel`, `agent.cancel()`, an MCP client, and a skills plugin.

The Python SDK is the older, reference one, so its features land there first.
If we go further, recheck the choice once PyPI can be on the allow-list.

The agent speaks the subset of Claude Code's stream-json that `internal/agentrun/harness_claude.go` already encodes and parses:

- **Input:** `{"type":"user",...}` messages and `{"type":"control_request",...,"request":{"subtype":"interrupt"}}`.
- **Output:** `system/init` at each turn start, `assistant` and `user` (tool-result) events, `result` with `subtype`, `is_error`, `result`, and `queued_turn_count`, and `control_response`.
- **Extras:** `result` also carries `jam_directives` (what `turn_end` set) and `jam_sent`.

A message that arrives mid-turn queues and runs as the next turn.

**Ran:** `demo.sh` (a recorded run is in `demo.out.txt`) and `harness/strands_test.go`.
The Go sketch `harness.Strands` embeds `agentrun.Claude` for `EncodeInput`, `EncodeInterrupt`, and `ParseEvent`, and overrides only `Validate`, `Prepare`, and `Command`.
The test replays a recorded six-turn transcript through `ParseEvent` and gets six `EventTurnEnd`s, one with `OK=false` (the interrupted turn), plus turn starts and replies.

**Saw:**

- An interrupt during a streaming reply stops the turn at the next cancellation point. The agent answers `control_response`, ends the turn with `error_during_execution`, and takes the next message in the same process.
- A Strands Harness needs no change to the `Harness` interface or to `ParseEvent`. It needs a different `Command`, a `Validate` that refuses the pool, and `NODE_USE_ENV_PROXY=1` in its env (see the following item).
- Node's `fetch` ignores `https_proxy`. A first call to the real Jam timed out until I set `NODE_USE_ENV_PROXY=1`. Go's default transport honors the proxy, so `jam-studio-agent` never hit this.
- There's no equivalent of Claude's background-task events (`background_tasks_changed`, `task_notification`). Strands has a background-tasks module, but the agent doesn't map it.

## 2. The intercom as native tools

**Built:** `src/intercom.ts` defines `send`, `read`, `commit`, and `turn_end` as Strands Zod tools.
The first three call the same endpoints `jam-studio-agent mcp` calls (`POST /squawks`, `GET /squawks`, and `POST /squawks/commit`) with the cove's `JAM_IDENTITY_TOKEN`.
`turn_end` sends `PUT /turn-end` with the `agentrun.Directives` body to the supervisor's unix socket, as the MCP tool does, and echoes the directives on the `result` event.
`send` also reports `POST /turn/sent` to the socket.
A `send` without `to` goes where this turn last sent, and the first `send` of a turn without one fails.
The agent tracks that itself, because it owns the turn; `jam-studio-agent mcp` instead retries with the supervisor's `GET /turn`.

**Ran and saw:**

- Against the stub, `send` posted, the stub's socket received `POST /turn/sent` and `PUT /turn-end {"next":"end",...}`, and the `result` event carried the directives (`demo.out.txt`).
  The stub's socket answers 204, as `jam-studio-agent`'s does. The first version of `turn_end` treated 204 as a failure (`status / 100 !== 2` is float division in JavaScript), and a stub answering 200 hid it; `src/intercom.test.ts` covers both.
- Against the real Jam, `read` returned this session's inbox (`squawks`, `committed_cursor`, `page_first`, and `page_last`). I didn't run `send` or `commit` against the real Jam, because they post or move the cursor as this session.
- An alternative to native tools is Strands' `McpClient` running `jam-studio-agent mcp` over stdio, which gives every intercom tool (`ask`, `report`, alarms, boards) at no cost. Native tools matter only where the harness must observe them, as with `turn_end` and `send`.

## 3. A session repository that reaches Jam

**Built:** `src/jam-storage.ts`, a Strands `Storage` (`write`, `read`, `delete`, `list` over opaque keys) backed by HTTP:
`PUT`, `GET`, and `DELETE <base>/session-state/<key>`, and `GET <base>/session-state?prefix=`.
Strands' `SessionManager` wraps it in its snapshot layout (`<session>/scopes/agent/<id>/snapshots/snapshot_latest.json`).
Jam has no such endpoint, so `stub/jam-stub.ts` serves it from a directory outside the agent's working directory.

**Saw:**

- The storage interface is small; the whole backend is about 50 lines.
- With `saveLatestOn: 'message'` the agent rewrites the *whole* conversation after every message: 25 writes in the short demo, each a full snapshot. Write volume grows with the square of the conversation's length. A real Jam endpoint needs either an append-only transcript or `saveLatestOn: 'invocation'`, which loses the in-flight turn on a crash.
- Strands appends a tool call and its result together, after the tool runs. After a crash, the history is always valid, but the model doesn't remember a tool call that ran just before the crash, and it might repeat it.

## 4. The restart case

**Ran:** `demo.sh`.
Run one holds a conversation ("remember the codeword is heron", a denied `rm`, then a slow reply) and is killed with `kill -9` mid-turn.
Its copy of the agent and its `HOME` are in a temporary directory that the script deletes.
Run two starts a fresh copy, in a fresh directory, on the same `JAM_AGENT_SESSION`.

**Saw:** run two logs `restored 7 messages from Jam` and answers `recall` with "I hold 8 messages; you asked me to remember: the codeword is heron".
The in-flight reply from the killed turn is lost; the user message that started it survives.

**Not done:** I didn't re-raise a studio, because re-raising this studio would end the session running the spike.
The demo removes everything a studio restart removes from the agent's side—the process and its local files—while the state lives in a separate service, as Jam would hold it.
A real re-raise adds a new container, which changes nothing the agent depends on: it reads only `JAM_AGENT_SESSION` and the store's URL.

## 5. A before-tool hook for policy.allow and policy.deny

**Built:** `src/policy.ts`, registered on `BeforeToolCallEvent`. It sets `event.cancel` to a reason, which Strands returns to the model as the tool's error result.
It reads the model-spec's rules in Claude Code's syntax, so a spec carries over unchanged.
Native tools are matched by their Claude names (`bash` as `Bash`, `send` as `mcp__messaging__send`), and the semantics follow `modelspec.ClaudePolicyArgs`:

- Deny wins in every mode.
- `bypassPermissions`, or an empty mode, allows anything not denied.
- Any other mode allows only what an allow rule or `mcp__messaging` matches, because the agent runs headless and has nobody to ask.

**Ran:** `npm test` (the policy tests) and the demo, where `Bash(rm:*)` refused `rm -rf /tmp/nothing` and the model received `denied by policy.deny rule "Bash(rm:*)"`.

**Saw:**

- The hook is the right seam: about 100 lines, and it runs before every tool, including MCP tools.
- Claude Code's rule matching is richer than a reimplementation is likely to be. The first version let `ls && rm -rf x` through a `Bash(rm:*)` deny. Splitting on `;`, `&&`, `||`, and `|` fixed that case, but `echo $(rm -rf x)` still passes (a test records the gap). Path rules such as `Read(./src/**)` and `WebFetch(domain:...)` aren't implemented.
  The legacy `Bash(cmd:*)` prefix form ends at a word boundary, so `Bash(rm:*)` doesn't match `rmdir`; any other difference from Claude Code's matcher is a gap that no one has found yet.
- The hook runs inside the process the model drives. Claude Code's managed settings, which the hardening layer sets image-wide, have no Strands counterpart, so the agent and its policy code would have to be root-owned in the image so that the model's `bash` can't edit them before the next spawn.

## 6. The subscription pool

**Question:** can the agent reach Claude through `principal.credential: pool` and the broker, and is that allowed?

**Mechanically, probably yes.** A pool cove holds only its Jam identity token as `ANTHROPIC_AUTH_TOKEN`, with `ANTHROPIC_BASE_URL=<jam>/anthropic`.
The broker swaps in a pool account's OAuth token and adds `anthropic-beta: oauth-2025-04-20` (`metafore/books/architecture/usage/jam/pool.md`, `internal/jam/proxy.go`).
It doesn't check which client sent the request, and `src/model.ts` builds exactly such a client.

**It isn't allowed, so I didn't send any.**
Claude Code's [legal and compliance page](https://code.claude.com/docs/en/legal-and-compliance) says that OAuth tokens from Free, Pro, or Max accounts are for Claude Code and Claude.ai only.
Using them in any other product, tool, or service, *including the Agent SDK*, violates the Consumer Terms of Service.
Anthropic clarified this in February 2026 ([The Register](https://assets.theregister.com/2026/02/20/anthropic_clarifies_ban_third_party_claude_access/)).
News reports say that Anthropic has rejected subscription tokens from clients that impersonate Claude Code since January 2026.
A Strands agent is a third-party harness, so pool-backed roles can't move to it.
The prototype refuses it in two places: `makeModel` throws on a pool principal, and the Go sketch's `Validate` refuses one.

**The following principals work:**

- **An API key (Claude Console):** this is what Anthropic tells Agent SDK builders to use. Through the broker, the agent needs no change: it sends the identity token and the broker applies the key. The cost is API pricing instead of the subscription.
- **Vertex:** Jam already brokers Vertex (`metafore/books/architecture/usage/jam/vertex.md`). The agent needs the Anthropic Vertex client, passed to `AnthropicModel({client})`, pointed at the broker's Vertex base URL with client-side Google auth skipped, as `CLAUDE_CODE_SKIP_VERTEX_AUTH` does for Claude Code. I didn't build or run this.
- **Bedrock:** Strands' default provider is `BedrockModel`, but Jam has no brokered Bedrock destination. AWS SigV4 signing is client-side, so the broker would need to sign requests (an `exchange`), or the cove would hold AWS credentials, which the no-secrets-in-studio rule forbids.

I asked the project contact whether to bind an API-key or Vertex principal for a live run. At the time of writing, there's no answer, so no live-model run is in this report.

## What Strands lacks that our roles use

These are the Claude Code tools, skills, and subagents that this session's role (`coder` with the `jam-editor` kit) uses, against what Strands 1.27 ships.

| Claude Code | Strands 1.27 | Gap |
|-------------|--------------|-----|
| `Bash`, including background runs that notify the agent when they finish | `bash` and `shell` vended tools | No background notification wiring; no `run_in_background` |
| `Read`, `Write`, `Edit` (exact-match edit with a read-before-edit check), `NotebookEdit` | `read`, `write`, `edit`, `file-editor`, and `notebook` vended tools | Different semantics; prompts and skills that name Claude's tools need rewording |
| `Glob`, `Grep` | None (use `bash`) | Minor |
| `WebFetch`, `WebSearch` | `web-fetch` and `http-request`; Anthropic's server-side web search through `anthropicTools` | `WebFetch`'s small-model summary is missing |
| `LSP` tool and the gopls plugin (`ENABLE_LSP_TOOL`) | None; gopls MCP through `McpClient` | The LSP tool is missing |
| `Agent` subagents (`Explore`, `Plan`, `general-purpose`), background agents, `SendMessage` | `subagent`, `swarm`, and `graph` | No named agent types with their own tool sets, no background subagents, no messaging between agents |
| `Skill` and 127 installed skills (`superpowers`, `golang-*`, `docs-*`, `board-*`) | `AgentSkills` plugin | All 127 `SKILL.md` files parse with `Skill.fromFile`. Missing: slash invocation, `allowed-tools`, and skills that tell the agent to use Claude-only tools (`Agent`, `TodoWrite`, `Workflow`) |
| Plugins and marketplaces (`superpowers@claude-plugins-official`, `gopls-lsp`), with their hooks (`SessionStart`) | Its own plugin API | No marketplace installs; the model-spec's `claude.plugins` has nothing to install into |
| MCP servers (`messaging`, Linear, gopls) | `McpClient` | Works; the intercom can also stay MCP |
| `CLAUDE.md` and `@` imports, auto memory, `settings.json`, and managed policy settings | System prompt only | The context core, memory, and managed policy need reimplementing |
| Compaction (`turn_end next: compact`), prompt-cache TTL, effort, and extended thinking | `SummarizingConversationManager`; `cacheConfig.ttl`; thinking through `params` | Behavior differs; Jam's compact and resume flow needs a new implementation |
| `TodoWrite` and task lists, `Workflow`, `CronCreate`, `ScheduleWakeup`, `EnterWorktree` | `todos` plugin; nothing for the others | Jam alarms cover scheduling; workflows and worktrees are missing |
| Claude Code's telemetry and Anthropic's support for harness traffic | OpenTelemetry | Anthropic can't debug our traffic the way it can Claude Code's |

## Recommendation

**Go with changes.** Don't replace Claude Code. Add Strands as a second harness type, only for principals that may use it.

Reasons to go:

- The harness seam already fits it. The Strands agent can speak the stream-json subset that `agentrun.Claude` parses, so a `Harness` is a small `Command` and `Validate`.
- Jam-held session state works and is portable. It makes a conversation independent of the studio's volumes, which `--continue` and `/agent-data` can't.
- The policy hook enforces a model-spec's rules from inside the loop, with no settings files.

Changes needed before building it for real:

1. **The pool is out.** A Strands role must bind an API-key or Vertex principal and pay API prices. Jam must refuse pool for it in model-spec validation, not only in the harness. That means a new `type: strands` body in the model-spec schema, which this spike didn't change.
2. **Session state needs a real Jam endpoint.** Store it append-only, or by message, instead of whole snapshots per message. Scope it to the session's identity, and give it retention that matches the session sweep.
3. **The policy hook must be hardened.** Match Claude Code's rule semantics, including subcommands, substitutions, and path rules, or narrow the rule set a Strands spec accepts. Install the agent root-owned so that the model can't edit it.
4. **The tool gap must be closed per role.** Start with roles that need little: intercom, `bash`, and file tools, with skills that don't depend on Claude-only tools. Leave `coder`, which uses subagents, the LSP tool, plugins, and workflows, on Claude Code.
5. **Run a live model before deciding further.** Do it with an API-key principal, to measure cost per session against the pool and to check prompt caching through the broker.

Stop instead if the point was to keep pool economics with Jam-held state. That combination isn't allowed.
