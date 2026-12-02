# jam-agent: a Jam agent on the Strands SDK (COV-465 spike)

This directory holds prototype code only. It isn't wired into `jam serve`, the Requisitioner, or any studio image.
For what the spike found and the recommendation, see [FINDINGS.md](FINDINGS.md).

## Layout

| Path | What it is |
|------|------------|
| `src/agent.ts` | The long-lived agent: stream-json on stdin and stdout, a turn queue, and interrupts |
| `src/intercom.ts` | The `send`, `read`, `commit`, and `turn_end` tools |
| `src/jam-storage.ts` | The Strands `Storage` backend that keeps the conversation in Jam |
| `src/policy.ts` | The before-tool hook that enforces `policy.allow` and `policy.deny` |
| `src/model.ts` | The model choice: a scripted stand-in, or Claude through Jam's broker |
| `stub/jam-stub.ts` | A stand-in for Jam: session-state store, `/squawks`, and the agent socket |
| `harness/` | A Go sketch of the `agentrun.Harness` that would run the agent, with a transcript test |
| `demo.sh` | The restart case end to end; `demo.out.txt` is one recorded run |

## Run it

Install the dependencies and check the code:

```sh
npm ci
npm run typecheck
npm test
```

To run the restart case against the stub with the scripted model, run the demo:

```sh
./demo.sh
```

To drive the agent by hand, start the stub, and then start the agent with the stub's address:

```sh
npm run stub &
JAM_STATE_URL=http://127.0.0.1:8765 JAM_INTERCOM_URL=http://127.0.0.1:8765 \
JAM_IDENTITY_TOKEN=stub-token JAM_AGENT_SESSION=s1 JAM_AGENT_MODEL=scripted npm run agent
```

Then type stream-json lines, for example `{"type":"user","message":{"role":"user","content":"remember heron"}}`.
For the scripted model's commands, see the `ScriptedModel` comment in `src/model.ts`.

## Environment

| Variable | Meaning |
|----------|---------|
| `JAM_STATE_URL` | Base URL of the session-state store; defaults to `JAM_BASE_URL` |
| `JAM_INTERCOM_URL` | Base URL for `/squawks`; defaults to `JAM_BASE_URL` |
| `JAM_IDENTITY_TOKEN` | The cove's bearer token for both |
| `JAM_AGENT_SOCKET` | The supervisor's socket that receives `turn_end` directives; unset keeps them in-process |
| `JAM_AGENT_SESSION` | The key that Jam holds the conversation under |
| `JAM_AGENT_MODEL` | `scripted`, or a Claude model ID served at `ANTHROPIC_BASE_URL` |
| `JAM_AGENT_POLICY` | The model-spec `policy` as JSON; defaults to the one in `JAM_CONNECTOR` |
| `JAM_AGENT_CONTEXT_FILE` | The session-context core to append to the system prompt |
| `NODE_USE_ENV_PROXY=1` | Required in a studio: without it, Node's `fetch` ignores the egress proxy |

The Go test runs with the module's `go test ./...`.
