---
summary: The intercom MCP — Jam-brokered read/commit/send/list_targets/escalate tools a managed studio's agent uses to converse in channels (its unit of work's log, a dm or a group, a room) on the channel log. Tokens stay in Jam; the endpoint is broker-authorized; the tools reach claude via a `jam-studio-agent mcp` stdio server.
read_when: You want a raised studio's agent to be able to read and post comments on the ticket it's working (ask a question, leave a status), or you're wiring/operating Jam `/squawks` endpoint and its cove-side MCP delivery, the relays, or running the intercom on a Jam with no Requisitioner.
owns: the operator-facing intercom-MCP story — the `/squawks` broker endpoint and its wire shapes, the `mission` and `focus` tools and their `PUT /mission` and `PUT /focus` endpoints, content types, the channel log and its cutover from the legacy log, channel membership (call-in, join, leave, sessions in rooms), the inbox as a queue, the relays, the `jam-studio-agent mcp` stdio delivery, and how it's enabled. Does NOT own the target space or access-graph rules — see comms-addressing.md. Does NOT own escalation-category semantics for the `escalate` tool — see escalation.md. Does NOT own wake-on — see wake-on.md.
prereqs: coves.md for the managed studio a squawk is scoped to; personal-sessions.md for a ticketless studio that talks to the person who started it; requisitioner.md for the tracker/Linear client this reuses; roster.md for the identity a squawk is attributed to; comms-addressing.md for addressing a target other than the studio's own ticket
tier: leaf
updated: 2026-12-22
---

# The intercom MCP

A managed studio's agent gets **Jam-brokered** tools—`read`, `send`,
`list_targets`, and `escalate`—over Jam's **channel log**: every squawk is in
one channel (a unit of work's log, a `dm` or `group` with people and sessions, a room) and reaches that channel's members.
A session has no channel of its own. Jam holds the tracker token, does the platform I/O, and attributes the sender; the studio never holds a channel token, exactly as it is for the Anthropic and git connectors. This is the imperative foundation of the comms hub (slice A of A→B→C).

## What the tools do

* **`send(text, to?, content_type?, mentions?)`**—posts the squawk to a channel of the channel log and returns its id and channel (`200 {"id", "channel": {id, kind, label}}`; a studio on an older image just sees success); the relays render it onto Linear/Discord shortly after (see [Enabling it](#enabling-it)). With no `to`, a session on the turn-end rule sends where its last `send` this turn went, and a turn's first `send` needs a `to` (`400` without one; see [structured-turn-end](structured-turn-end.md#send-without-to)). For a session on an older turn protocol, no `to` goes to its **default conversation** ([below](#the-default-conversation)). With a `to` (`user:`, `session:`, `chat:`, `channel:`, `work:` or its alias `ticket:`, `worker:`) it goes to that channel instead—see [comms-addressing](comms-addressing.md) for the target space, authorization, and delivery/reply rules (single source; not duplicated here). The author is Jam's brokered identity (the agent can't spoof it). The body is markdown unless `content_type` opts out; see [Media type](#media-type-markdown-or-plain-text). `mentions` is a list of `session:<label|id>` targets naming session members of the conversation, which a room's message wakes ([wake-on](wake-on.md#who-wakes-depends-on-the-conversations-kind)). For a session with a session assistant, Jam marks up the references in a markdown body as links before it appends it ([session-assistant-links](session-assistant-links.md)).
* **`read(anchor?, channel?, id?, dir?, limit?)`**—reads the studio's inbox **as a queue**: the squawks delivered to it (others' posts in its channels), by default the next unprocessed ones after its durable commit cursor, oldest-first. Seek with `anchor` (`cursor` default / `start` / `end` / `id`) × `dir` (`forward` default / `backward`) × `limit` (default 50); the response also carries `committed_cursor` / `page_first` / `page_last`. Each entry has `channel` (`{id, kind, label}`; absent on a squawk from before the cutover) `from` (`{id, kind: session|user|account, label}`), and `reply_to`, the `send` address that replies in that conversation ([comms-addressing](comms-addressing.md)), and keeps `author` (the sender's label) for older clients. A leading `!!` and one space after it are stripped from `body` ([structured-turn-end](structured-turn-end.md#delivery-messages-in-the-wake)). **Reading never advances the cursor.** Self-scoped: `read` takes no target. See [The inbox as a durable queue](#the-inbox-as-a-durable-queue) below. With `channel`, it reads its unit's work log instead—see [work-log-history](work-log-history.md).
* **`commit(up_to)`**—confirms the studio has processed its inbox up to a squawk id, advancing its durable commit cursor (monotonic, forward-only) so those squawks aren't handed to it again. Separate from `read`—reads don't commit. Self-scoped (the cursor is the caller's own; identity comes from the token, never the body).
* **`list_targets()`**—lists the people, rooms and sessions this studio is currently authorized to `send(to=…)`; see [comms-addressing](comms-addressing.md#discovering-targets-get-squawkstargets--list_targets).
* **`mission(text)`**—sets the session's **mission**: one line naming its end goal or standing order (what it was started for; it changes rarely), shown beside its name in the [inbox](intercom-ui.md), in the [session header](session-view.md#header) and on its [status card](intercom-ui.md) (`PUT /mission` `{"text"}` → `204`; `400` malformed JSON, `401` unknown or missing identity, `403` no instance, `413` body over 2 KiB, `405` other methods). Jam drops control and Unicode format characters (for example NUL, bidi overrides), trims the text, collapses every whitespace run (newlines too) to one space, and cuts anything over 120 runes to 119 plus `…`; empty text clears it. Self-scoped: it sets the caller's own session, there is no target. A ticket session starts with its [ticket's title](requisitioner.md#the-flow-per-poll); a Clear resets it ([session-view.md](session-view.md#session-controls)); a restarted standing session is told to set it again. It shows on the next rail or header refresh (up to 30 seconds), not instantly. The session context tells agents to set it ([session-context.md](session-context.md)).
* **`focus(text)`**—sets the session's **focus**: one line saying what it is on right now, changing with each step; carried on its [status card](intercom-ui.md) (`card.focus`). It works exactly like `mission`—`PUT /focus` `{"text"}`, the same responses, normalisation, 2 KiB cap and self-scoping—except that a session starts with none. A change pushes a live card update (the `presence` signal, [intercom-ui](intercom-ui.md)); a Clear resets it too, and a restarted standing session is told to set it again (unless its assistant sets it); the session context tells agents to set it whenever their focus changes. A session assistant with the focus duty also sets it, and the context doesn't ask the agent to ([session-assistant](session-assistant.md#focus)).
* **`call_in(who, channel?)`** and **`leave(channel)`**—membership (`POST /squawks/call-in` → `200 {channel, member}`, `POST /squawks/leave` → `204`); see [Channel membership](#channel-membership).
* **`report(state, summary, pr?)`**, **`end(reason)`**, **`idle_timeout(duration, scope)`** and **`alarm_set` / `alarm_clear` / `alarm_list`**—report a ticket's state, end the session at turn end, tune how long it may sit idle after one, or set named alarms that wake it; see [turn-end.md](turn-end.md) and [alarms](alarms.md).
* **`expose(port, name)`**, **`unexpose(name)`** and **`exposures()`**—publish a port the session serves as a named [studio preview](previews.md) and get its URL to post in the channel (`PUT`/`DELETE /exposures/{name}`, `GET /exposures`); answer 409 until the Jam has a preview domain configured. Listed in the session context only when previews are enabled; see [session-context.md](session-context.md).
* **`observe_sessions`**, **`observe_activity`**, **`observe_streams`** and **`observe_events`**—read other sessions, read-only (`GET /squawks/observe/…`); offered only to a session whose role has `scope.observe`. See [session-observe](session-observe.md).
* **`send(…, attach?)`** and **`fetch(ref, path?)`**—attach files from the studio to a message, and download one into it; see [attachments](attachments.md).
* **`board_create`**, **`boards`**, **`board_read`**, **`board_apply`**, **`board_snapshot`**—sketch with people on a conversation's whiteboard; see [whiteboards.md](whiteboards.md).
* **`book_pages`**, **`book_read`**, **`request_read`**, **`map_read`** and **`book_import`**—read the session's project's books, requests, and map from Jam (`GET /squawks/books/…`), or import a checkout's `metafore/` (`POST /squawks/books/import`); see [books](books.md).
* **`request_create`**, **`request_edit`**, **`request_propose`**, **`request_remove`**, **`map_edit`** and **`book_export`**—write the project's requests (`POST /squawks/books/requests…`) and its map (`POST /squawks/books/map`), and write a request's changes into a checkout's generated copy (`GET /squawks/books/export`), for a role in the project's `books.writers`; see [books-lifecycle](books-lifecycle.md#editing-a-request), [books-map](books-map.md#reading-and-changing-it), and [books-copy](books-copy.md#the-export).
* **`ask(question, options, to?, of?)`**, **`amend`**, **`withdraw`** and **`asks`**—ask people a question with answers to pick from; the answer arrives through `read` as an entry carrying its ask part (`parts`). See [asks](asks.md).
* **`escalate(category)`**—asks for a person: declares the block's category (picking the escalation tier chain) and, until the session is next woken, opens an escalation once it waits—each tier gets a dm or group with the session; see [escalation](escalation.md#when-it-opens-waiting-and-asking-for-a-person).

The agent blends these with its work inside a turn—for example, leave a status, read the next unprocessed replies, handle them, `commit` up to the last one it handled. See [Waiting for a reply](wake-on.md) for suspending until a reply arrives.

## Media type: markdown or plain text

Every squawk carries a `content_type` (a MIME type) saying how its body is meant
to be read:

* **`text/markdown`**: the **default**. A send that omits `content_type`, a
  Linear comment, and a Discord message are all markdown. Squawks logged before
  the field existed read back as markdown too.
* **`text/plain`**: the **opt-out**, for text that would render badly as
  markdown (logs, ASCII art, stray `*` and `_`). Every surface shows it
  literally, never interpreted as markdown.

Each side can opt out:

* an agent passes `content_type: "text/plain"` to `send` (`POST /squawks` takes
  the same optional field);
* a human ticks **Plain text** in the [`/app/user` composer](intercom-composer.md)
  (`POST /app/user/send` takes the same field).

Anything else is a `400`, and nothing is appended. `read` (`GET /squawks`)
returns each squawk's `content_type`, so an agent knows when a reply is meant
literally.

**Rendering:**

* The [`/app/user` inbox](intercom-ui.md) and the [admin Channel log](ui-console.md#channel-log)
  render markdown as sanitized HTML: raw HTML is omitted, `javascript:`-style
  link targets are dropped, and links open in a new tab. Plain text is shown
  as-is.
* On the relays, markdown is posted byte-for-byte. Plain text is
  backslash-escaped for the surface's markdown flavor, so Linear and Discord
  display it literally. For Linear, newlines also become hard breaks and
  leading indentation is kept, so neither collapses nor turns into a code block.

## How it's brokered and scoped

* **Endpoint:** Jam serves `/squawks` on its cove-facing `:443` mux. A request carries the studio's identity token (`Authorization: Bearer`); Jam resolves the session from it—never from the body.
* **`read` is self-scoped by construction:** it carries no target, so it can only ever return the caller's own inbox—or, with `channel`, the work log of the caller's own unit, while the caller is that unit's current worker. **`send` is authorized:** the default conversation is always allowed; a `to` is checked against the role's addressing before anything else—see [comms-addressing](comms-addressing.md).
* **Tokens stay in Jam:** the Linear token lives in Jam's `SecretResolver`; the studio holds only its identity token. Nothing is logged that could leak either.

## Delivery to the agent

The studio's `claude` is pointed at a stdio MCP server named `messaging` in the per-run `--mcp-config` that jam-studio-agent's harness generates (alongside any kit [`mcp-servers`](kits-mcp-servers.md), which can never replace it), which launches `jam-studio-agent mcp`. That subcommand exposes `read`/`send`/`list_targets` and forwards them to Jam `/squawks` (and `/squawks/targets`) over TLS through the studio's squid proxy, using the identity token + Jam address already in the studio's environment. No new binary, no new secret in the studio.

## The default conversation

A session has no channel of its own.
On the turn-end rule, a `send`, an `ask`, or a whiteboard with no `to`
goes where the turn's last `send` went:
`jam-studio-agent` fills in that `to`,
and a turn's first post without one is refused (`400` from Jam too).
Jam never picks it from where messages arrived, since they can arrive in any order.

A studio on an older turn protocol (2) posts its final text with no `to`,
and its asks and whiteboards may name none.
Until it is upgraded, those go to its **default conversation**:
the live conversation it was last delivered a message in, if it may still post there;
else its unit's log;
else, for a personal session, its `dm` with the person who started it.
A session with none of these gets `400` and must name the conversation.
With two conversations active, this can pick the wrong one,
so upgrade the standing sessions right after a release that starts this Jam:
upgrading moves them to the turn-end rule.

Jam's notices about a session (the idle ladder's nags, "connected over SSH," why it ended)
go to its `dm` with the person who started it, else to its unit's log.
A session with neither, such as a standing session, gets no notice.

## Channel membership

Who hears a channel is its members. A member **calls someone in** (`call_in`, or **Call in…** in [`/app/user`](intercom-ui.md)): `who` is `user:<name|id>` or `session:<label|id>` of the channel's project, and a session inviter's addressing must allow it, as for a send (`403` before `404`); a person may call in only a session they could message themselves (never someone else's personal session). The invitee joins from now on and hears the inviter's "called in" notice, which reaches people's inboxes but is never posted onto a ticket's issue or a room's surface. A `dm` or `group` never takes new members (`409`), and calling in a member does nothing. With no `channel`, a session calls someone into its unit's log (`400` for a session with no unit). People also **join** a channel they can see (a work log or a room) by posting or with **Join**. Anyone **leaves** (`leave`, **Leave**) except a session from the log it works (`403`) or a room its role lists (`409`), and nobody leaves a `dm` or `group`; what was delivered stays.
Each membership stores a **wake mode**, `named` (the default) or `all`;
in a room, a session member whose mode is `all` wakes for every message
([wake-on](wake-on.md#who-wakes-depends-on-the-conversations-kind)).

### Sessions in rooms

A session is a member of a room in two ways:

* Its role lists the room in `scope.rooms`
  ([roster](roster.md)).
  `Intercom.SetUp` joins it to each listed live room,
  with the listed wake mode,
  when the session is raised,
  and `Intercom.Reconcile` does the same for running sessions at serve start.
  A listed room that was archived since is skipped.
  The session can't leave such a room.
* A member calls it in.
  It joins with wake mode `named`,
  and it may leave again.

A room's member list in the Inbox marks its sessions as agents
([intercom-ui](intercom-ui.md#membership-controls)).

## Enabling it

`/squawks` (and `/escalate`) are always mounted: the intercom is always on, backed by the Postgres channel log (`store-postgres` is required—[serve.md](serve.md#the-serve-config)), with or without a [Requisitioner](requisitioner.md), so a [personal session](personal-sessions.md) can converse on a Jam with none. The tracker relay (Linear, GitHub Issues or GitLab Issues) needs the Requisitioner's tracker; the Discord relay and wake-on do not.

**The channel log.** Each squawk is in one channel, from one participant (a session, a user, or an _account_—an unlinked sender on Linear or Discord), and its audience—the channel's members but the author, at that moment—is recorded with it. A unit of work's **log** (kind `work`) is created when a session is set up on a ticket (or at serve startup for one already running), bound to the issue. It belongs to its unit's project: when the unit moves to another project ([`unit.moved`](work-unit-stream.md#events)), Jam moves the log's channel to that project in the transaction that appends the event, its key (`channels_live_key`) included, so the log is read and reached through the new project from then on; its members, its history, and its current worker stay. When the issue's key changes, Jam re-keys the log and re-binds it to the new key ([identity](work-unit-stream.md#identity)), and Jam finds a log through its unit, not by its key.
The log records its **current worker**:
the session set up on the unit becomes it and joins the log,
and a re-dispatched ticket's new session takes the old one's place in the members (with an empty inbox; it reads what came before with [`read` and `channel`](work-log-history.md)),
unless the current worker is live and was raised after it.
When the worker ends, it leaves the log, and the unit has no worker until the next dispatch.
A log takes its issue's binding when it is made (or at serve startup, for a log an older Jam left unbound):
a room bound to the same issue keeps posting to it (post-only) and keeps its history, and the log gets the issue's comments.
A [personal session](personal-sessions.md)'s starter gets a `dm` with it when it is set up.
Sessions have no channel of their own:
at serve startup, Jam archives each **session channel** an older Jam made (kind `session`);
its members still read its history, nobody posts in it, and it is never made again.
A `dm` (two members) or `group` (three or more) is a fixed set of people and sessions, one for each set; a **room** is a project's named channel ([project-members](project-members.md)).

**The cutover.** Upgrading to the channel log freezes the earlier log as **legacy history**, read-only: the admin view's Legacy tab and `/app/user`'s History show it, and `seq` values carry on from its tail. A session already running at the upgrade still reads (and commits past) the legacy replies to it that it hadn't processed, ahead of new ones. Squawks the relays hadn't yet delivered at the upgrade are not delivered. Stop every older Jam before starting this one, and don't roll back past it.

**Outbound is log→egress (asynchronous, at-least-once).** A `send` appends to the log and returns; a resident egress loop per relay then renders it onto its channel's surfaces (≈ the egress poll interval later). An append failure returns `502`. Every author's squawks are rendered—a person's `/app/user` post too—but never back onto the surface it came from.

**Relays.** When a Requisitioner is configured, the **tracker relay** (over its tracker, Linear, GitHub Issues or GitLab Issues) posts a work log as comments on its issue (a person's prefixed `pass:c[<name>: ]`, a session's as written), renders a room bound to an issue the same way, and @-mentions a `dm`'s or `group`'s people who have no Discord inbox on the ticket of a session in it (not for an escalation notice, whose copy in the work log is the issue's comment). Inbound, it polls the tracker's comments feed (the team feed in Linear; GitHub's repo issue comments; GitLab's notes on the project's issues updated since its last poll) and posts each comment on an issue a channel is bound to into that channel (idempotently); a comment on any other issue is dropped, and so are Jam's own comments (by its tracker identity: on Linear the token's user id, matched against each comment's author id, so a person who shares Jam's display name is still heard; on GitHub its login; on GitLab its username). On GitHub it also drops any Bot account's comment and skips pull-request comments; on GitLab it drops any bot user's note and skips system and internal notes; on both it starts once Jam's login or username is known (a failed lookup is retried; a GitHub App token, which has none, relies on dropping bots); after a rate limit it makes no calls until `Retry-After` has passed, warning once per wait; and a delivery that can never land (an issue on another repo or project, or one that is missing or deleted) is skipped with one warning instead of holding the relay behind it. With the tracker adapters runs the **PR watcher**, one per `github` or `gitlab` connection ([tracker-adapters](tracker-adapters.md)), which posts a unit's pull request reviews, merge, and close to its work log, once each ([](pr-watcher.md)). The **Discord relay** (when `runtime.discord` names its connection, with or without a Requisitioner) renders `dm`s and `group`s onto their people's inbox channels and rooms onto their bound channels, and routes replies back into the conversation of the post they answer—see [discord](discord.md). The **push relay** (when `runtime.push` is set; egress only) sends Web Push notifications to the people a squawk is for—see [push-delivery.md](push-delivery.md#how-jam-sends). The relays share the cursors/markers files in [`state-dir`](serve.md#the-serve-config), keyed by Service; a tracker relay's mark is keyed `<kind>/<connection id>/<project id>`, since each project's Requisitioner brings its own ([requisitioner](requisitioner.md#what-each-projects-requisitioner-owns)), and the first start after an upgrade moves an older Jam's mark, kept by kind, onto it, so nothing is re-posted or dropped. A first-enabled relay's mark is seeded to the log's tail, so it never redelivers the backlog. Wake-on reads what they post.

> **Before relying on inbound (reply) delivery, confirm the Linear `comments` feed schema against your live Linear workspace**—specifically the `$since` scalar (`DateTimeOrDuration` vs `DateTime`) and the `issue → team → key` filter path. If it differs, the ingress `Poll` errors and its cursor holds (no data loss, inbound stalls) while **egress is unaffected**.
>
> An inbound author is recorded as an **account** on its connection by their
> service user id only (labelled with their display name—never matched by it).
> Once an operator links that account to a user (`jam account list --connection linear`, then `account link`), a post in a project the user is a
> member of is theirs; until then it's the account's.

## The inbox as a durable queue

A studio's inbox is a **durable, acknowledged queue** over the log—the squawks
delivered to it, a conversation to process in order, not an email list.

> **Ordering is by a monotonic append sequence, not by squawk id.** Every squawk
> carries an internal append `seq` (continuing across the cutover);
> "oldest-first," `forward`, "tail," and the commit/wake cursors are all defined
> by it. Squawk **ids are identifiers, not ordering keys**—ingress ids
> (`in:linear:<uuid>`, `in:discord:<snowflake>`) are deterministic for idempotent
> dedup and don't sort against generated ids. The wire stays in ids
> (`committed_cursor`/`page_first`/`page_last`/`up_to`); Jam resolves id↔seq.

* **Commit cursor.** Each studio has a durable commit cursor (its last
  _processed_ squawk id), **initialized at raise to the log's tail**, so a
  freshly raised studio consumes what reaches it from then on. It is _separate
  from the wake-on `WaitSeq`_ ([wake-on](wake-on.md)).
* **Seekable reads that never commit.** `anchor` × `dir` × `limit` page anywhere—
  re-read processed history, jump to the start/end, walk from an id.
* **Explicit commit.** `commit(up_to)` advances the cursor (monotonic,
  forward-only, idempotent); a studio that restarts before committing
  re-consumes (at-least-once). Under the [structured turn end](structured-turn-end.md)
  the studio commits what a wake showed when the turn ends.
* **Nothing is pruned**—backward/`start` reads always work.

Waiting for a reply—how a waiting studio is paused and woken, and `runtime.wake`: [wake-on](wake-on.md).

## Not yet (later comms slices)

* **Explicit `wake-on` triggers:** `exit { wake-on: squawks | ticket-event | timer(n) }` (timer + ticket-event beyond the implicit "a reply arrived").
* **Discord receipt pruning:** see [discord](discord.md#egress--the-reply-loop)—the discord-msg-id→studio receipt store the reply loop uses is currently not pruned.
