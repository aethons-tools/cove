---
summary: "The Jam admin console's per-entity pages outside a project—a user's page (/app/admin/config/users/<id>), an agent's page (/app/admin/agents/<id>: identity, grants, studio, access, session, squawks, setup), a destination's (/app/admin/config/destinations/<name>), a model-spec's (/app/admin/config/model-specs/<name>) and a kit's (/app/admin/config/kits/<name>, detailed in ui-kit-pages.md)—what each shows and how editing them works."
read_when: You are viewing or editing a user, agent, destination, model-spec or kit in the Jam admin UI—a user's logins, OIDC identities or accounts; an agent's grants, studio runtime, waiting/escalation state, who can reach its studio (the Access card, Unshare), session streams or squawks; a destination's client env/connector; or who uses any of them—or wondering why the list pages only create.
owns: the user, agent, destination and model-spec detail pages (what they show, their edit forms, the users list, create-only list forms, connector-conflict flags); the kit page is ui-kit-pages.md's
prereqs: ui-console.md for the Config tree and URLs; ui-editing.md for the gate/CSRF/audit rules; projects.md for the project lifecycle; roster.md for roles; connector.md for destination env/git; kits.md for the StudioKit schema and versioning
tier: leaf
updated: 2026-11-14
---

# Admin UI entity pages

Entity names across the [admin console](ui-console.md) link to a page that shows the whole
object and edits it in place. The list pages' forms only **create** (an
existing name is refused with "edit it on its page") and then open the new
object's page, where every field is pre-filled—so an edit can't silently drop
a field the form didn't show.

Config forms and buttons (create, edit, delete, push, pin) appear only on a
branch of the config repo, where each save is a commit
([config-branches](config-branches.md)); elsewhere these pages are
read-only. Live state stays editable anywhere: a user's OIDC identities,
accounts and app tokens, an agent's grants, and a kit's import, track, sync, and untrack.

## Project and role pages

A project's pages (and its role and member pages) are in
[](ui-projects.md).

## User pages

`/app/admin/config/users` lists and (on a branch) creates users; `/app/admin/config/users/<id>` renames one, replaces its
logins and removes it (on a branch; rename and
remove are refused only while the user owns a live personal session—`RemoveUserChecked`;
a removal's other refusals ([project-members](project-members.md)) apply when the config repo's removal is applied, such as at Merge).
It also replaces the user's OIDC identities and adds or removes linked accounts: live edits, not branch commits.
The page lists the user's [app tokens](app-tokens.md) (label, created, last used, expiry,
operator standing) and revokes one.

## Agent pages

Each agent id (in the Agents list, a running-agents table, a role's holders, a
project's Agents page, or search) opens `/app/admin/agents/<id>`, the page for one
agent identity, under the Agents tab. While the agent runs, the header shows its [status](#agent-status),
its kind with its standing name or personal owner, project, role, and unit (linked); otherwise, only its kind.
The UI splits the session kinds (ephemeral, standing, and personal) into five:
`standing`, `personal`, `ticket` (an ephemeral session with a unit), `manual`
(one without), and `enrolled` (an identity with no studio). The header has **Open live timeline**
(the [session timeline](ui-console.md#session-timeline); shown when session capture is
configured), **Teardown** (returns to the Agents list) when it has a
studio and a runtime supervisor runs, and **Revoke** when it is enrolled.
While it has a studio, its **Setup** section (last, read only when opened) shows what the agent is set up with—see [inspect](inspect.md#in-the-admin-ui).

* **Identity**—its grants as `project/role` chips (× removes one; hover for
  the effective destinations), **+ Grant**, and its token expiry; or "not
  enrolled" for a studio whose identity is gone.
* **Runtime**—raised and last seen, lease holder, backend, and location.
* **Waiting & escalation**—whether it is waiting and since when (wake-on
  resumes it on a reply past its wait seq), the open escalation (which tier was
  pinged, when, and on which chain), a personal session's owner nags, and how far
  its inbox is committed.
* **Egress**—the fingerprint of the role egress policy it runs under, and
  consecutive re-apply failures, flagged (the supervisor tears the studio down
  at its limit—see [](roster.md)).
* **Access**—who can reach the running studio and why: operators always;
  a personal session's requester; project members as the role's collaboration
  policy says (`preview`/`ssh`: `members` or `none`); and each share grant
  (user, rights, expiry, granted by) with an **Unshare** button—a
  CSRF-guarded write that removes the grant and closes that user's open SSH
  connections unless they still hold `ssh` another way. Below, the open
  connections (who, right—`ssh` or `preview`—since when) and the
  **Previews** list: each exposed [preview](previews.md) as a link opening in a new tab
  (or "Previews are off on this Jam" without a [`previews:`](serve.md)
  domain). With neither SSH collaboration nor previews configured the card
  says so instead. Sharing itself is
  `jam studio share` ([collaboration-sharing](collaboration-sharing.md)).
* **Session**—its captured event streams (start, last event, count), each
  opening the timeline on that stream ([](session-events.md)).
* **Squawks**—the newest 50 squawks in its conversations (and, from before
  the channel log, to or from `actor:<id>`), rendered as on the Channel log,
  with a link to the Channel log filtered to its own posts.

A torn-down studio leaves the registry, but its session and squawks remain, so
its page still renders them under a "not running" banner. An id with no record,
session or squawks is a 404.

## Agent status

Everywhere the UI lists or shows an agent it gives one **status**, folding its
studio's phase (Jam's) and the agent's reported activity into one axis:

| Status | When |
| - | - |
| pending | no studio (enrolled only, or never raised) |
| setting up · orienting | its studio is being raised · is up, but the agent hasn't reported yet |
| running · holding | in a turn · turn over, background tasks still running |
| waiting · blocked | turn over, waiting for its next message (it may or may not have asked for a person) · says it can't proceed |
| idled · done | paused · reported done (teardown next) |
| terminating · lost · gone | being torn down · declared dead · torn down |

The Agents list's filters and the dashboard's tiles group them as **Running**
(running, holding), **Waiting** (waiting, blocked), **Setting up** (setting up,
orienting), **Idled**, and **Lost / terminating**. The API and the command-line tool keep phase and
activity as separate fields.

## Agent context cards

The [role page, the project overview](ui-projects.md) and the dashboard each carry an **Agent context**
card for that layer (role, project, Jam-wide; the concept is [session
context](session-context.md)). On screen the core is _Core instructions_ and
the leaves _Progressive instructions_. The card is read-only until **Edit**
(on a branch); then the whole card is editable—the core as markdown source,
the leaves as collapsible rows, a project's resources as a `QuietGrid`—and
**Save context** sends the structured save (core, leaves and, for a project,
resources together). The card checks the limits as the server does and shows
the server's `errors[]` at their fields; **View as YAML** shows the saved
layer in the [`jam context` format](session-context-authoring.md) and
**Clear context** removes it. The user-facing description is the manual's
`projects/agent-context` page.

## Destination pages

Each destination name in the Destinations table (`/app/admin/config/destinations`) links to
`/app/admin/config/destinations/<name>`. The table summarises its
[endpoints](destination-endpoints.md) (each one's address, the distinct upstreams),
the default credential, the studio-connector summary (environment keys, `git`) and how many roles list it.

The page shows:

* **Destination**—one card, read-only until **Edit** (on a branch); then the whole
  card is editable and **Save destination** sends every field in one update
  (`specs/DestinationPage.tsx`, its model `specs/destDraft.ts`, `ContextPanel`'s pattern).
  It holds the default credential and the note (the usage hint sessions see,
  [connector](connector.md#notes-for-sessions), with its 300-byte thermometer);
  the **Endpoints** `QuietGrid`—name, subdomain, route, upstream, identity in, apply as,
  allowed paths (space-separated), route git—with **+ new endpoint…** at the bottom and a
  thermometer for the 10-endpoint limit; and the **Agent connector** environment grid
  (variable, value with its placeholders). A row's ▸ expands it to what its identity-in
  and apply mean—the [header spec](header-specs.md) of a preset read-only,
  an `expression` (the API's `custom`) editable, seeded from the preset it replaces—and
  its two header-logging selects; a row that logs shows a **logging** tag.
  The card checks what it can as the server does (names, addresses, a template's
  `{cred}`, environment keys, and placeholders) and shows the server's `errors[]` at their
  fields (opening a row whose detail has one); the footer counts problems and
  **Save destination** stays off until there are none. A destination with no declared
  environment shows its route's legacy default, labeled as implied (see
  [connector](connector.md)).
* **Used by**—every role whose scope lists it, with the credential each
  injects there (the role's mapping or this default), linked to the role page.
* **Connector conflicts**—flagged, never blocked: if a role using this
  destination also lists one that sets an environment variable differently, or that
  also routes git, the page names both the role and the other destination. Agents
  holding that role can't assemble a connector (Jam fails closed with 409)
  until one side changes. The check is over each role's own scope; a grant
  override can still differ.

**New destination** on the list is a form for a destination with one endpoint
(client environment one `KEY=TEMPLATE` per line, empty \= the route's legacy default);
choosing `expression` for Identity in or Apply as opens the same fields as the grid's expanded row
(`ExprFields.tsx`, validated by `destDraft.ts` as the grid is);
subdomains and more endpoints are set on its page.
**Delete** is on the page header.

The user-facing description is the manual's `ROOT/configuration/destination` page.

The page reads and writes the destination through the structured
[destinations API](destination-api.md).

## Model-spec pages

Each model-spec name in the table on the **Model-specs** page (`/app/admin/config/model-specs`) links to
`/app/admin/config/model-specs/<name>`. The table shows type, version (with any constraint as a chip), principal,
model, policy mode, provider, and how many roles use it. The page shows the harness (type, version, constraint, principal
credential _name_ and header rules, model, effort, note), the policy (mode, allow/deny rules), the
roles that run it (**Used by**—for the default spec, also the roles bound to none) and the
`claude` body (provider, provider-env keys, plugins, settings keys).

**New model-spec** and **Edit model-spec** share one form: type and `claude`
provider are selects; principal is a select of the configured credential
names, plus `pool` when a [pool](pool.md) is configured (a stored principal no
longer configured stays selected); policy mode is a select (empty \= harness
default); version is the exact `X.Y.Z` the image installs, version-constraint the optional
runtime check; allow, deny, plugins, and [principal header rules](model-spec-headers.md#in-the-admin-ui)
take one entry per line; provider-env one `KEY=VALUE` per line; settings a JSON object. Writes go through the same
validation as `jam model-spec` ([Validation](model-specs.md#validation));
a refusal shows in the form and stores nothing. **Delete** (on the
page header and each table row) and the forms show only on a branch.

## Kit pages

A kit's page, its versions, source and push form: [](ui-kit-pages.md).
