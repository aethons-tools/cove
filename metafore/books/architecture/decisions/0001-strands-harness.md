---
summary: "Decision record for running Jam sessions on a Strands Agents harness instead of Claude Code: it works, but only on API pricing, so it waits on Anthropic's pricing."
read_when: You are considering an agent harness other than Claude Code (Strands Agents, the Agent SDK), Jam-held session state, or running a role on the subscription pool outside Claude Code.
owns: the decision on a Strands harness and the condition that reopens it
prereqs: ../usage/jam/model-spec-harness.md for what a harness is
tier: leaf
updated: 2026-12-02
---

# ADR 0001: Strands Agents as a session harness

**Status:** deferred, December 2, 2026.
Jam keeps Claude Code as its only harness.
Whether to add Strands depends on Anthropic's pricing:
reopen this decision when the subscription pool may back a third-party harness,
or when API pricing makes a role's sessions affordable.

## Context

Every session runs Claude Code,
so a session's state lives in Claude's own files under `/agent-data`,
and Jam can restart a session only through `--continue`.
COV-464 asked whether the [Strands Agents](https://strandsagents.com/) library
could replace that,
to reduce Jam's dependence on Claude's filesystem and config layout
and to give Jam more control over sessions,
for example restarting one with its conversation intact.

The COV-465 spike built a Strands agent and tested it in a studio.
The full report is
[`experiments/jam-agent/FINDINGS.md`](https://github.com/aethons-tools/cove/blob/main/experiments/jam-agent/FINDINGS.md).
It found the following:

* **The harness fits.**
  A TypeScript agent of about 560 lines speaks the stream-json subset
  that `agentrun.Claude` parses,
  so a Strands `Harness` overrides only `Validate`, `Prepare`, and `Command`.
  Interrupts work,
  and the intercom tools are native.
* **Jam can hold the session.**
  A Strands `Storage` backed by a Jam endpoint restored the conversation
  after a `kill -9` and a fresh working directory.
* **The loop can enforce policy.**
  A before-tool hook applies a model-spec's `policy.allow` and `policy.deny`.
  Its matcher is weaker than Claude Code's:
  for example, `echo $(rm -rf x)` passes a `Bash(rm:*)` deny.
* **The pool is out.**
  Anthropic's terms allow OAuth tokens from Free, Pro, and Max accounts
  only in Claude Code and Claude.ai,
  and name the Agent SDK as a use they forbid.
  A Strands role must bind an API-key or Vertex principal
  and pay API prices.
* **Roles lose tooling.**
  Strands has no counterpart for subagent types, background agents and tasks,
  the LSP tool, plugins and marketplaces, managed settings, `Workflow`,
  or Jam's compact flow.
  Skills parse,
  but skills that use Claude-only tools don't carry over.

## Options

Replace Claude Code with Strands
: Not possible for pool roles, because of the terms.

Add Strands as a second harness for API-key and Vertex principals
: What the spike recommends,
starting with roles that need little tooling.
Every role that moves pays API prices instead of the subscription.

Keep Claude Code only
: No new work.
Session state stays in Claude's files.

## Decision

Keep Claude Code only, for now.
At API prices,
running roles on Strands costs too much compared with the subscription pool,
and the gain,
Jam-held state and restarts,
doesn't cover that cost.
The spike didn't run a live model,
so the spike has no measured cost per session.

The final decision depends on Anthropic's pricing.
Reopen this decision if either of the following happens:

* Anthropic allows subscription-pool credentials in a third-party harness
  or in the Agent SDK.
* API pricing,
  or a plan built for agent SDKs,
  brings a role's sessions close to what the pool costs.

## Work to do when reopened

The spike lists the prerequisites,
in its _Recommendation_ section:

1. A live run on an API-key principal,
   to measure cost per session and check prompt caching through the broker.
2. An append-only session-state endpoint in Jam,
   scoped to the session's identity,
   with retention that matches the session sweep.
3. A `type: strands` model-spec body that refuses pool principals at validation.
4. A policy matcher that follows Claude Code's rule semantics,
   installed root-owned so that the model can't edit it.
5. A per-role check of the tooling gap.
