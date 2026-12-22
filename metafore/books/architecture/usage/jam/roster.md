---
summary: The roster/RBAC operator guide—projects, roles, grants, and enrollment; a role's file in the config repo, the `role list`/`grant`/`ungrant`/`actors`/`enroll`/`revoke` verbs and how a Role's scope authorizes a studio at the broker.
read_when: You are deciding who can reach what on a Jam—adding or changing a role (its scope, kit, allocation, raw egress), granting roles to actors, enrolling a studio, viewing the roster, or revoking an identity.
owns: the operator-facing RBAC story—Project/Role/Actor/Grant in practice, the role file's fields (`scope`, `kit`, `model-spec`, the `allocation` policy and the personal idle-ladder fields, `turn-end`, `collaborate`), the grant/ungrant/actors/enroll/revoke verbs, the enrollment snippet, and the in-progress identity registry (project ids, users, memberships, connections, accounts)
prereqs: INDEX.md for the service overview; operators.md for the admin-client flags; destinations.md for destinations (what a role's scope points at); kits.md for binding a kit to a role
tier: leaf
updated: 2026-11-30
---

# Roles, grants & enrollment (RBAC)

Jam authorizes every brokered request against a **role-based** model:

* **Actor**—one enrolled identity (an `id` + a minted token). A studio or a
  standing teammate is an Actor. Jam stores only the token _hash_.
* **Role**—a named, reusable security class within a **Project** (which must
  exist first, except `default`—see [](projects.md)).
  A Role owns the **scope**: which `destinations` it may reach, the
  **credential** the broker injects for each (`credentials`; a destination
  without one uses its own default `cred-name`—see
  [Destinations](destinations.md)), which comms `addressing` targets it may
  message (globs, for example `user:*`; comms plane—see
  [comms-addressing](comms-addressing.md)), a default token `ttl`, and
  optionally a bound **kit** (see [kits](kits.md)).
* **Grant**—assigns a Role (within a Project) to an Actor. An Actor may hold
  several grants (for example, a human or a standing manager across projects).

At request time the broker resolves an Actor's scope _additively across its
grants_: a request for a destination is allowed if and only if _some_ grant lists it, and
the injected credential is that grant's mapping. Two grants that allow the same
destination but map it to **different** credentials deny the request rather than
pick one. Jam does no per-repo policy: what a credential can reach is the
credential's own scope (for example, a fine-grained PAT per project). Everything is
**fail-closed**: an unknown actor, a grant whose role was deleted, a credential
conflict, or a request outside scope is denied. A verb's missing `--project`
defaults to the `default` project.

All verbs below take the admin-client flags (`--app`/`--admin-url`/`--token`); see
[](operators.md).

## Roles

A role is a file in the config repo, `projects/<project>/roles/<name>.yml`
([config-git](config-git.md#layout)), and changes only by a commit: by
hand, or on a branch in the admin console ([config-branches](config-branches.md);
for the role page, see [Role pages](ui-projects.md#role-pages)). Editing a role
re-scopes every actor granted it on the next request.

```yaml
# projects/acme/roles/pair.yml
kind: role
version: 1
scope:
  destinations: [anthropic, git]
  credentials: {git: git-pat-acme}   # optional per-destination credential
  addressing: ["user:*", "channel:eng-help"]
  rooms: [{name: eng-help, wake: all}, {name: ops}]   # optional; wake defaults to named
  ttl: 24h
kit: review-kit                      # optional; unset = the default kit
model-spec: fast                     # optional; unset = claude-default
allocation: {max-ephemeral: 4, max-personal: 3, max-personal-per-owner: 1}
```

`jam role list [--project acme]` prints the roles; `role inspect` shows what a raise would get ([inspect](inspect.md)).

* `scope.destinations` names destinations (each uses its default `cred-name`);
  `scope.credentials` maps a destination to another credential
  (`{git: git-pat-acme}`). `role list` and `actors` print them as
  `name` or `name=credential`. On the admin API a role's map is `credentials`
  on role list, on each roster grant, and on a grant/enroll `overrides`
  (which **replaces** the role's map). A mapping that names a destination the
  scope doesn't allow, or a credential the serve config doesn't declare, is refused.
* `scope.addressing` (comms target globs, for example `user:*`, `channel:eng-help`)
  scopes which comms targets the role's actors may `send(to=…)`. This is a
  separate plane from `destinations`; see
  [comms-addressing](comms-addressing.md) for the target space and the
  Project's roster of humans/channels the globs resolve against.
* `scope.rooms` lists the project's rooms the role's sessions are members of:
  each entry is a `name` and a `wake`, `named` (the default, left out of the canonical file) or `all`.
  Each room must be a live room of the role's project in the planned state,
  so a project file can't drop a room a role still lists;
  a room listed twice or an unknown `wake` is refused.
  How sessions join, and why they can't leave:
  [sessions in rooms](intercom.md#sessions-in-rooms).
  `role list` (the admin API's `rooms`) and the role page show them;
  only the config repo sets them.
* `scope.observe: all` lets the role's sessions read every other session, read-only: [session-observe](session-observe.md).
* `scope.ttl` is the default identity lifetime applied at enrollment (unset \=
  no expiry). **A role with no `ttl` mints non-expiring tokens**—set one for
  ephemeral studios.
* `kit` binds a kit by name ([kits](kits.md#binding-a-kit-to-a-role)); `model-spec` binds a [model-spec](model-specs.md#binding-a-role) by name (must exist; unset \= `claude-default`); `role list` shows `model-spec=…`.
* `allocation.max-ephemeral` is the role's **allocation policy**: the cap on its
  concurrent ephemeral sessions—Requisitioner-raised and manual
  (`studio raise`, the admin UI) alike. Jam's Allocator reads it
  live on each grant, so an applied change counts on the next grant. Unset \= the `max-concurrent` of the project's requisitioner block, when the block's role is this one
  ([requisitioner-config](requisitioner-config.md#the-requisitioner-block-in-projectyml)).
* `allocation.max-personal` caps the role's concurrent **personal sessions** across all
  owners (the pool); `max-personal-per-owner` caps one owner's share (unset \=
  the pool cap only). An unset `max-personal` means the role
  admits no personal sessions. Both are read live, like `max-ephemeral`.
  What a personal session is: [](personal-sessions.md).
* `allocation.idle-after`, `nag-every`, `reclaim-after` (durations, for example `4h`)
  set the role's personal-session **idle ladder**: nag the owner once a session
  has waited on them `idle-after` (unset \= `4h`), then every `nag-every`
  (unset \= `24h`), and reclaim it after `reclaim-after` (unset \= never).
  Negative values are refused. API: `idle_after_seconds`/`nag_every_seconds`/`reclaim_after_seconds`. For what the ladder
  does, see [The idle ladder](personal-idle-ladder.md). (Not to be confused with `turn-end: {idle-timeout, on-idle: wake|teardown, time-zone}`, API `idle_timeout_seconds`/`on_idle`/`time_zone`: the role's [turn-end policy](turn-end.md#idle-timeout).)
* A role's **collaboration policy** says which rights the project's members get
  on its studios: `collaborate: {preview: members|none, ssh: members|none}`
  (defaults `members` and `none`); other values are refused. API: `collaborate_preview`/`collaborate_ssh`. Per-session share grants are
  removed when the session ends. How access is decided:
  [collaboration](collaboration.md).
* A role's **standing sessions** (named, always-running teammates) are
  `allocation.standing` (`[{name, prompt}]`); `jam standing list|reset|upgrade`
  operates them. See [](standing-sessions.md).
* A role's **egress policy** is `scope.egress`: see [](role-egress.md).
* A role's **cache profile** is `cache: {ttl, keep-warm, threshold}`: [](prompt-cache.md).
* A role's session context is its `context:` ([](session-context-authoring.md)).

### Role egress

A role can set the raw egress of its studios, within the kit's ceiling: [](role-egress.md).

## Grants

```
jam grant   --id spider-18 --project beta --role reviewer
jam ungrant --id spider-18 --project beta --role reviewer
```

Grants extend an existing Actor; the Actor's token stays stable as grants come and
go—which is how a standing teammate or a human accretes access over time.

## Enrollment

`enroll` creates an Actor with its first grant and mints its token once. Scope
comes from the **role** (enrollment is role-required—there are no inline
destination/ttl flags):

```
jam enroll --id spider-18 --project acme --role guest        # prints the connector snippet
jam enroll --id spider-18 --role guest --json                # prints {"id","token","connector"} (for tooling)
jam revoke --id spider-18                                    # removes the whole Actor
```

The snippet is the identity's [connector](connector.md) (also in `--json` as
`connector`); a conflict among the role's destinations fails the enrollment (409).

* The role must already exist (else `enroll` fails closed).
* Without `--json`, `enroll` prints a shell **connector snippet** the Guest studio
  sources. The token is exported once as `JAM_IDENTITY_TOKEN`; everything else references
  it ([connector](connector.md)), and it never lands in gitconfig on disk.
* `--base-url` (or the app profile's `base-url`) sets the broker base in the
  printed snippet; `--json` needs no base URL.

## The actors

```
jam actors
```

Lists every Actor with its grants and each grant's **effective** destinations
(role scope, after any per-grant overrides). Never prints a token or hash.

Design rationale (the one fault line, the additive/per-grant model) lives in
[`../../superpowers/specs/2026-09-12-harbor-actor-roster.md`](https://github.com/aethons-tools/cove/blob/main/docs/superpowers/specs/2026-09-12-harbor-actor-roster.md). The roster is moving to a Jam-wide identity registry (surrogate ids for projects, users, connections and accounts, plus project memberships; removing a user is a tombstone); a project's people are its members—users with a membership (see [project-members](project-members.md))—see [`../../superpowers/specs/2026-10-06-intercom-slice1-identity-registry-design.md`](https://github.com/aethons-tools/cove/blob/main/docs/superpowers/specs/2026-10-06-intercom-slice1-identity-registry-design.md).
