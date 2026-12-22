---
summary: How a Jam session learns its context — the layered bundle compiled at raise and refreshed while it runs (GET /context), its always-on core and on-demand leaves, and how jam-studio-agent delivers it.
read_when: You are writing a kit prompt, debugging what a session was told (or why an edit did or did not reach it), or changing how session context is compiled, delivered or refreshed.
owns: session-context layers, delivery order and precedence, the SANDBOX.md vs context precedence, core budgets, the /agent-data/context layout, the JAM_AGENT_CONTEXT_FILE handoff, GET /context and the refresh notices
prereqs: coves.md
tier: leaf
updated: 2026-12-10
---

# Session context

At raise Jam compiles a **session context bundle** (`internal/jam/sessionctx`) from
layers, in delivery order:

| Layer | Source | Core budget |
| - | - | - |
| Boilerplate | built in, per session kind (ephemeral / personal / standing): the sandbox rules (persistence, the egress proxy, human-gated kit changes—leaves `boilerplate/changing-the-kit.md` and `boilerplate/hardening-limits.md`), turn model, intercom rules (the default recipient, if any), for ticket sessions how they finish (`report`, `end`), a Status line (set [`mission`](intercom.md#what-the-tools-do) to the end goal on getting a task, and `focus` to what it is on now whenever that changes; with a [session assistant](session-assistant.md#focus) that sets focus, only `mission`), and—when studio previews are enabled on the Jam—a Previews line: `expose(port, name)` publishes a served port to collaborators at a URL to post in the channel; `unexpose`/`exposures` manage them; a studio restart clears them; and—when the role has `scope.observe`—an Observing line naming the `observe_*` tools ([session-observe](session-observe.md#tools)) | 2400 B |
| Kit | the studio kit's `prompt` as the core, its `notes` as leaves, and a generated `kit/tools.md` from its `build-args` ([kits](kits.md)) | 800 B—a version with more is refused; a kit stored before the budget is truncated at raise, its full text kept as `kit/CORE-full.md` |
| Studio | generated at raise: granted destinations (upstream, environment keys, git routing, each destination's [note](connector.md#notes-for-sessions)), effective egress (the role's policy, else the kit ceiling), message targets | 1600 B—never truncated: long lists move to `studio/destinations.md`, `egress.md`, `targets.md` |
| Project | authored: the project's goals and [resources](session-context-authoring.md) | 1200 B |
| Role | authored: rules for the role | 1200 B |
| Jam | authored: Jam-wide standing rules | 800 B |

Every layer follows edits while a session runs ([Refresh](#refresh)). The kit layer
keeps the image the session was raised with—its build-args (`kit/tools.md`) and
egress ceiling—while a newer kit version's `prompt` and `notes` do reach it; a
new image needs a re-raise; for a chained kit, which chain feeds which fact is in
[kits-inheritance](kits-inheritance.md#staleness-and-running-studios).

Raise logs a warning when the kit prompt restates an egress host or a message
target—those belong to the Studio layer.

The authored layers are written with `jam context`—see [](session-context-authoring.md). Design: [the spec](https://github.com/aethons-tools/cove/blob/main/docs/superpowers/specs/2026-10-02-session-context-layers-design.md).

The **core** (`CORE.md`) states precedence once—hardening is absolute; otherwise
later layers win—then each non-empty layer's core and a one-line pointer to each of
its leaves. **Leaves** and `INDEX.md` hold the detail. An empty layer emits nothing.

## Delivery

1. `Supervisor.Raise` compiles the bundle; the launch prompt (task, brief, standing or
   personal prompt) stays the agent's first stdin message on its own.
2. The launcher stages the bundle JSON at `/dev/shm/jam-agent-context` and exports
   `JAM_AGENT_CONTEXT_FILE`.
3. jam-studio-agent writes it to `/agent-data/context.d/<first 12 hex of the fingerprint>/` and points the
   symlink `/agent-data/context` at it in one rename (older versions are then
   removed, so a reader always sees one complete tree), and starts every episode
   (`claude` process) with
   `--append-system-prompt-file /agent-data/context/CORE.md --system-prompt-snapshot off`.
   `off` matters: by default `claude` replays the first turn's system prompt on every
   `--continue`. Within one episode the system prompt is fixed; see [coves](coves.md).
4. Every live refresh asks for `?turn-protocol=3`; a Jam that honors it compiles the
   [structured turn end](structured-turn-end.md)'s guidance for the turn-end rule
   (text is thinking unless it's sent; `send` names its conversation)
   and marks the bundle `turn_protocol: 3`.
   An older studio's `?turn-protocol=2` still gets that protocol's guidance, marked `turn_protocol: 2`.
5. No file or malformed JSON → the agent runs without context, exactly as before
   (`jam-studio-agent.log` then has no `session context applied` line). A directory it can't write
   is warned in `jam-studio-agent.log` and also runs without it. Either way any
   earlier bundle in `/agent-data/context/` is removed.

### The sandbox rules: context over `SANDBOX.md`

A session without a bundle (no `CORE.md`) learns the minimum rules from the
image's fallback `SANDBOX.md`, which the seeded `CLAUDE.md` imports.
With a bundle the Boilerplate layer owns them (kit-change path included), and they take precedence: the base image's `SANDBOX.md` opens with a two-line
guard—if `/agent-data/context/CORE.md` exists this is a Jam session, its context
governs, ignore the rest of the file. Nothing rewrites the file (it is the kit's,
overridable), so the guard is the session's only cost; a kit that overrides
`SANDBOX.md` should keep it. A session running without a bundle has no `CORE.md`
(jam-studio-agent removes any stale one), so the file applies in full.

## Refresh

Jam serves a running session's bundle, recompiled from the current config, at
`GET /context` (the identity bearer, like `/connector`; 401 for an unknown
identity, 404 without a registered instance). jam-studio-agent fetches it:

* **before every later episode**—that episode's system prompt is current, and its
  first message gains: `Session context changed (role, studio) since your last turn — your
  system prompt is current; re-open any leaf you rely on.`
* **before every wake it writes into a live episode**—the files are current but the
  system prompt is fixed for the episode, so the wake text gains: `Session context
  changed (role) — re-read /agent-data/context/CORE.md now; your system prompt
  catches up at your next episode.` A burst of coalesced wakes carries it once.

Only changed layers are named (a leaf edit counts). The first episode refreshes
too (after a jam-studio-agent restart, say), without a notice. Every fetch—at a
spawn or a wake—is bounded at 3 s, so a slow Jam never stalls the session. An unreachable Jam keeps the last
bundle (logged in `jam-studio-agent.log`); a 404 without Jam's `X-Jam-Context` marker
(an older Jam with no `/context`) stops refreshing for the run, logged once, while a
marked 404 (the session isn't registered yet, for example, right after raise) is retried.
Never failing the episode either way.

To see the files a studio was last delivered—or what a raise would deliver now, and the difference—use [`studio inspect` / `role inspect`](inspect.md).

Studio rendering: admin-authored names are flattened to one line, and a wildcard
egress entry such as `.github.com` reads `*.github.com (and github.com)`. The
restated-fact warning matches whole hosts (any case, with or without a port)
and whole targets; sentence punctuation after one doesn't hide it.

The bundle never carries secrets: only names of environment keys and routes.
