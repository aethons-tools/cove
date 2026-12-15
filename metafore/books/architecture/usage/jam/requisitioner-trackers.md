---
summary: The deprecated `runtime.requisitioner` serve-config block and what each tracker a Requisitioner reads needs and how Jam treats it—Linear, GitHub Issues (status labels, `Depends on #N` blockers, `owner/repo#<n>` keys, the token), GitLab Issues (scoped status labels, blockers, `group/project#<iid>` keys, the token, notes)—the PR watcher's token, the role's destinations, and the per-ticket dispatch opt-in.
read_when: You are pointing a Requisitioner at a Linear team, a GitHub repository, or a GitLab project and need what its block, states, blockers, keys, and token look like, still run the old `runtime.requisitioner` serve block, or wonder why a READY issue without a `dispatch:` label wasn't raised.
owns: the `runtime.requisitioner` serve-config block's fields and fallbacks, each tracker's states, blockers, ticket keys, token scopes, and relay notes, and the dispatch-label opt-in. Does NOT own the Requisitioner's flow and cap (requisitioner.md), a project's `requisitioner` block or the connections (requisitioner-config.md), or the adapters that read and write the trackers (tracker-adapters.md).
prereqs: requisitioner.md for what the Requisitioner does; requisitioner-config.md for a project's block and its connections
tier: leaf
updated: 2026-12-14
---
# The Requisitioner's config and trackers

A serve config's `runtime.requisitioner` block (see [](serve.md))
runs its project's Requisitioner, as a `project.yml` block does.
The block is deprecated:
serve warns that it is read as its project's `requisitioner` block,
and refuses to start when that project's `project.yml` sets one too
([the old block](requisitioner-config.md#the-old-runtimerequisitioner-block)). The Requisitioner needs a connected
[Studio Manager](studio-managers.md) to raise real studios
(without `runtime.studio-managers` it exercises intake only).

:::mf-change{req=COV-744 id=12}

```yaml
runtime:
  requisitioner:
    role: worker              # required—role raised coves get (must grant anthropic + git)
    project: acme             # optional
    max-concurrent: 5         # required, > 0—the backpressure cap (fallback: the role's roster max-ephemeral wins when set)
    poll-interval: 30s        # optional; defaults to 30s
    connection: linear-acme   # a connection of the tracker's kind, `linear`, `github` or `gitlab` (`connections/linear-acme.yml` in the config repo: `service: linear`, `cred: linear-bot`); its credential is demanded in credentials.adoc, never inline here
    pull-requests: gh-acme    # optional; a `github` connection the PR watcher reads units' pull requests with (unset: a GitHub tracker's own connection; a Linear or GitLab tracker has no PR watcher)
    linear:                   # the Linear team + lifecycle-state map
      team: AET
      class-label-prefix: "class:"
      dispatch-label-prefix: "dispatch:"   # only issues carrying a dispatch:* label are raised (default: dispatch:)
      states: { ready: "Ready", in-progress: "In Progress", in-review: "In Review", done: "Done", needs-input: "Needs Input", blocked: "Blocked" }
```

:::

Set **exactly one** of `linear:`, `github:` or `gitlab:`; serve refuses to start otherwise
(`runtime.requisitioner: set exactly one of linear, github or gitlab`). `poll-interval` falls back
to the tracker block's when unset (GitHub's; a Linear block's `poll-interval` is
not read).

The block also accepts `wake-poll-interval`, `wait-max` (deprecated and ignored),
and `warm-timeout` (the wake-on engine) and `escalation-poll-interval` (the escalation engine). These are now a
**fallback**: the matching `runtime.wake` field, or `runtime.escalation-poll-interval`,
wins when set—see [wake-on](wake-on.md) and
[escalation](escalation.md). The Requisitioner also brings the tracker relay (Linear or GitHub comments, GitLab notes), which
needs its tracker; the intercom itself (`/squawks`, wake-on, escalation, the Discord
relay) runs without a Requisitioner.
:mf-change[Its connections' tracker adapters bring the PR watcher, one per `github` connection, which posts the reviews, merge, and close of a unit's pull requests to its work log
([work-units](work-units.md#the-pr-watcher)).
Its token needs Pull requests read on the repos the units' pull requests are in.
Each open PR costs two GitHub calls a poll,
so many open PRs at a short `poll-interval` use a noticeable share of the token's hourly limit;
with a GitHub tracker, that's the tracker's own token.]{req=COV-744 id=14}

## GitHub Issues (`github:`)

```yaml
runtime:
  requisitioner:
    role: worker
    max-concurrent: 5
    connection: gh-acme       # connections/gh-acme.yml in the config repo: service: github, cred: github-bot
    github:
      repo: acme/board        # owner/name
      class-label-prefix: "class:"
      dispatch-label-prefix: "dispatch:"   # default dispatch:
      states: { ready: "status:ready", in-progress: "status:in-progress", in-review: "status:in-review", needs-input: "status:needs-input", blocked: "status:blocked" }
```

* **States are status labels.** Jam keeps exactly one on an issue, and done
closes the issue (`states.done` is unused).
* **Blockers.** Blockers are `Depends on #N` / `Blocked by #N` in the body, in the
same repo; a cross-repo blocker is ignored with a warning.
* **Ticket keys and the token.** Ticket keys are `owner/repo#<n>`, on the
tracker's repo: a session whose unit names another repo has no ticket,
and a delivery there is skipped. The token needs
Issues read/write and Metadata read on the repo (a fine-grained PAT).
`tracker-token-cred` is Linear-only.
* **The relay.** The tracker relay carries the issue's comments both ways; what it
drops and how it waits out rate limits is in [intercom](intercom.md#enabling-it).

## GitLab Issues (`gitlab:`)

:::mf-change{req=COV-744 id=13}

```yaml
runtime:
  requisitioner:
    role: worker
    max-concurrent: 5
    connection: gl-acme       # connections/gl-acme.yml in the config repo: service: gitlab, cred: gitlab-bot
    pull-requests: gh-acme    # optional; a github connection for the PR watcher (unset: none)
    gitlab:
      url: https://gitlab.example.com   # optional; default https://gitlab.com
      project: acme/sub/board # the project's full path
      class-label-prefix: "class:"
      dispatch-label-prefix: "dispatch:"   # default dispatch:
      states: { ready: "status::ready", in-progress: "status::in-progress", in-review: "status::in-review", needs-input: "status::needs-input", blocked: "status::blocked" }
```

:::

* **States are status labels**, as on GitHub. Jam moves an issue between them
in one edit, adding the new label and removing the others,
so an open issue never carries two. Done closes the issue (`states.done` is unused).
* **Blockers.** Blockers are `Depends on #N` / `Blocked by #N` in the description,
in the same project; a cross-project blocker is ignored with a warning.
* **Ticket keys and the token.** Ticket keys are the project's lowercased path and the issue's `iid`,
`acme/sub/board#12`, on the tracker's project:
a session whose unit names another project has no ticket,
and a delivery there is skipped.
The token (a project or group access token, or a personal one) needs the `api` scope,
and a role that can edit issues (Reporter or higher).
`tracker-token-cred` is Linear-only.
* **The relay.** The tracker relay carries the issue's notes both ways.
Inbound, it reads the notes on each issue updated since its last poll,
skips system notes (label and state changes) and internal notes,
and drops Jam's own notes (by its username) and any bot user's
(an access token's bot, or a user GitLab marks as a bot; Jam looks each author up once).
* :mf-change[**Pull requests.** GitLab merge requests aren't watched.
`pull-requests` may name a `github` connection whose pull requests the PR watcher reads;
unset, there's no PR watcher.]{req=COV-744 id=15}

The role must grant the `anthropic` and `git` destinations so the raised studio's
agent can reach them ([](roster.md)).

**Dispatch is opt-in per ticket.** Only issues in the READY state that _also_
carry a label matching `dispatch-label-prefix` (default `dispatch:`) are raised—
so pointing `states.ready` at a shared column (for example, `Todo`) does not sweep the
whole backlog into studios; tag the specific tickets with `dispatch:*`. The gate is
presence-only (any `dispatch:<anything>` counts). It is distinct from
`class-label-prefix`, which parses a handler _class_ but does not gate.
