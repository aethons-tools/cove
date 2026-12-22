---
summary: Discord delivery for a Project—a member's delivery profile (inbox channel) and Discord account, the per-project chat service, how dms, groups, and rooms are posted to Discord, the reply loop, and who a Discord reply is attributed to.
read_when: You are setting up a human's Discord inbox or binding them to their Discord user id (a member's `delivery` in the config repo, `account add --connection discord --uid`), setting a project's chat service, or a Discord reply was routed or attributed (to a member vs a display name) differently than you expected.
owns: "membership delivery profiles (a member's `delivery: [{service, address}]`), the Discord user-id binding and its Jam-wide uniqueness, Project.ChatService (`chat-service:` in project.yml) and the `project chat-service show` verbs, the Discord egress + reply loop (receipts), and the Discord reply attribution rules (bound id / unbound member's inbox / account)"
prereqs: comms-addressing.md for a Project's members and rooms and `send(to=…)` targets this delivers; intercom.md for the Discord relay engine; serve.md for `runtime.discord`
tier: leaf
updated: 2026-11-14
---

# Discord delivery & reply attribution

In a Project whose chat service is `discord`, Jam posts people's `dm` and `group` messages to their
Discord **inbox channels** and rooms to their bound Discord channels, and puts
Discord **replies** back into the conversation they answer. A reply is attributed
to a member **by Discord author id** once they are bound; unbound members by their
own inbox channel.

## Delivery profiles & chat service

A project **membership** carries `Delivery []{Service, Address}`—one entry
per non-tracker service the member can be reached on. For `Service: "discord"`, `Address` is the id of the **inbox channel** Jam posts that
member's DMs into. Their Discord user id is not a delivery field: it is their
**account** on the `discord` connection, which **binds** them to it (an id,
never a bot token or other secret—see [operators.md](operators.md) for where
credentials actually live).

A **Project** carries `ChatService string`—the service backing
that project's human DMs (for example `"discord"`); empty means tracker `@`-mentions
only, same as before this field existed.

Set a member's inbox as a `delivery` on their membership in the project's
`project.yml` in the config repo (one entry per service), and bind their
Discord user id as an **account** on the `discord` connection (live):

```yaml
# projects/<project>/project.yml
members: [{user: alice, delivery: [{service: discord, address: "<inbox-channel-id>"}]}]
```

```
jam account add --connection discord --uid <alice's-discord-user-id> --user alice
```

The service and address must be non-empty (a Discord user id is an account,
not a delivery). A Discord user id is a snowflake (all
digits). A Discord
user id binds **one person Jam-wide** (their Discord account in the
[identity registry](roster.md))—binding it to anyone else, in any project, is
**400**, like a duplicate login.
`account list --connection discord` shows a binding as `uid=<id>`. To find your id: Discord
→ Settings → Advanced → **Developer Mode** on, then right-click yourself →
**Copy User ID**.

A project's chat service is `chat-service: discord` in its `project.yml`
(absent \= none), committed to the config repo. `jam project chat-service show --project <project>` prints the configured service or `(none)`, with the same
admin-client flags as every other `jam` verb.

## Egress & the reply loop

**What's posted where.** The Discord relay renders the [channel log](intercom.md#enabling-it):

* a `dm` or a `group` onto the inbox channel of each person in it (but the post's
  author) in a project whose chat service is `discord`—a person with no
  Discord inbox is reached on Linear instead
  ([comms-addressing](comms-addressing.md), delivery and reply semantics);
* a **room** bound to a Discord channel onto that channel.

Nothing else is posted to Discord:
a work log goes to its tracker issue,
and an archived session channel an older Jam made goes nowhere.

Every post is prefixed `"<sender>: "` (a session's name, a person's name), and
nothing goes back to the inbox or channel it came from—so in a `group`,
a reply by `alice` from her inbox reaches the inbox of `bob`. Delivery is exactly once per
surface (the relay's own `EgressMark`, seeded to the log's tail on first
enable)—see [serve.md](serve.md) for the `runtime.discord.connection` config.

**The reply loop:** when a person **replies** (Discord's own message-reply
feature) to one of Jam's posts, Jam puts the reply in that post's conversation—
the `dm`, `group`, or room it was in—so the sessions in it hear it and a waiting
one [wakes](wake-on.md). Routing works by a
**receipt** recorded on every post (`discord-msg-id → {channel, squawk id, author}`); the reply's `reply_to` is the answered squawk's id, so it joins
that squawk's thread. A reply to a post from before the channel log (its receipt names no channel)
has no conversation to go to and is dropped. Who the
reply is _from_ is decided by [the attribution rules](#who-a-discord-reply-is-from).

* **In an inbox, only a reply routes.** A person's inbox is shared by all
  their `dm` and `group` conversations, so a bare post there belongs to none and is dropped (Jam's own
  posts, echoed back, are dropped the same way). A bare post in a **room's**
  channel goes to the room.
* **Bots are not routed.**
* **Receipts are currently unpruned**—one entry per post on local disk
  (a known follow-up, not a correctness issue).

## Who a Discord reply is from

Jam decides a reply's sender from Discord's immutable **author id**, never the
display name (which anyone can set), in order:

1. An author id **bound** to exactly one member of the project → that user, in
   **any** channel, shared inboxes included.
2. A channel that is the `discord` inbox of **exactly one** member (and not also
   a room's) → that user, **only while they are unbound**.
3. Otherwise → the **account** their author id is recorded as on the discord
   connection (labelled with their display name)—or, once an operator links
   it to a user who is a member (`jam account list --connection discord`,
   then `account link <account> <user>`), that user.

Rule 2 keeps unbound members working; once someone is bound, only their own
Discord account counts as them, so someone else posting in their inbox is
their own account. Binding is operator-asserted (like `--login`), not
verified. Jam logs at debug whether a reply was attributed `by=id` or
`by=channel` (never the message body).
