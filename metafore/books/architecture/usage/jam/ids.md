---
summary: "Jam's ids (`internal/ident`): the kinds and their format; short ids (`blb_aa1032`) for the kinds without a unique name, how Jam assigns them and where they are accepted; and which of name, short id or full id Jam shows where, including the reply line sessions see."
read_when: You are adding a kind of id, showing an id or a name to a person or a session, taking an id as input in a route, tool or command, or a short id doesn't resolve.
owns: the id kinds and format (internal/ident), short ids (format, order, assignment, input), the rule for showing a name, a short id or a full id, and how each id input resolves a short id. Does NOT own the target space (comms-addressing.md), the inbox entry's header line (structured-turn-end.md), or each kind's own routes (attachments.md, whiteboards.md, app-tokens.md).
prereqs: comms-addressing.md for targets; serve-store.md for the store
tier: leaf
updated: 2026-12-18
---

# Ids and short ids

Each thing of a kind in [Kinds](#kinds) has an **id**:
its kind's prefix, `_`, and 26 characters of lowercase base32
(the digits and the letters except `i`, `l`, `o` and `u`),
such as `usr_01m4bc9ffp1qfb6n7etm099k4k`.
`internal/ident` mints it from the time and random bits,
so ids sort by creation time.
An id is never derived from a name and never reused;
its kind is the only thing code may read from it.
Messages and asks have ids of their own ([intercom](intercom.md)), with no short ids.

People and sessions rarely need to read or type a full id.
A thing with a unique name is shown and typed by its name.
A thing without one also has a **short id**, such as `blb_aa1032`,
that Jam assigns in creation order.
The full id stays the one reference that Jam stores, logs, and exports.

## Kinds

| Prefix | Names | What people use |
| - | - | - |
| `prj` | a project | its name |
| `usr` | a user | their name |
| `con` | a connection | its name |
| `chn` | a channel | a room's key; a `dm` or `group` has no name, so its short id |
| `ses` | a session | its label, with its short id: two sessions can share a label, and no label can look like a short id, such as `ses_aa0003` |
| `acc` | an account | its short id: its handle belongs to the service, and two services can share one |
| `blb` | an attachment | its short id |
| `brd` | a whiteboard | its short id: two boards can share a title |
| `apt` | an app token | its short id: two tokens can share a label |
| `wrk` | a unit of work | its issue's key, such as `COV-816` ([work-units](work-units.md)) |

A new kind is added to `internal/ident` and to this table.
A kind whose things have no unique name gets short ids.

## Short ids

A short id is the kind's prefix, `_`, two letters and four digits:
`chn_aa0001`, `chn_aa0002`, and so on to `chn_aa9999`, then `chn_ab0001`.
The letters are the 22 that full ids use,
`abcdefghjkmnpqrstvwxyz` (no `i`, `l`, `o` or `u`),
and the digits run from `0001` to `9999`,
so two letters give 4,839,516 short ids of a kind.
After `zz9999` comes `aaa0001`: three letters, then four, as needed.
Short ids of the same length sort by creation order as text;
a longer one is newer.

The _n_-th thing of a kind, counting from 1, gets the digits (_n_ − 1) mod 9999 + 1,
and letters for _k_ \= (_n_ − 1) / 9999, rounded down.
The letters write _k_ in base 22 over `abcdefghjkmnpqrstvwxyz`, with `a` as 0:
_k_ from 0 to 483 takes two letters (0 is `aa`, 1 is `ab`, 483 is `zz`);
past that, _k_ − 484 takes three letters (`aaa` to `zzz`), and so on.
`internal/ident` turns a number into its short id and back (`FormatShort`, `ParseShort`).

Jam's store assigns a short id when it inserts the thing,
from one counter for each kind (the `short_id_seq` table),
in the same transaction as the insert.
A short id is never reused, even after its thing is deleted.
The migration that adds short ids assigns them to the things already stored,
in the text order of their ids (`COLLATE "C"`).
For an id that `internal/ident` minted, that is its creation order;
a grandfathered session id, from before `internal/ident`, sorts by its text only.
The store keeps the number, and `internal/ident` writes it as the short id.
A channel's, a session's, or an account's is on its `participants` row,
because a session has no table of its own;
an app token's is on `app_tokens`.
The intercom's store numbers attachments and whiteboards (`blobs`, `boards`) the same way.

Jam shows a short id in lowercase.
It reads one in any case, and reads `0` for `o` and `1` for `i` or `l` in its digits.

A short id is not a secret, and doesn't grant anything.
Anyone can guess the next one,
and the numbers show roughly how many things of a kind exist.
Every lookup checks permission as it does for a full id:
a thing you may not see is `404`, the same as one that doesn't exist.
So no id, full or short, may ever serve as a capability, such as a share link.

## Where a short id works

Jam takes a short id anywhere it takes a full id:

* a target, such as `session:ses_aa1032` ([comms-addressing](comms-addressing.md));
* an id or ref in a route, such as `GET /squawks/blobs/{ref}` or `/app/user/c/{id}`;
* a tool's argument, such as `fetch`'s `ref` or `board_read`'s `board_id`;
* an alarm's `on` entry, such as `intercom:chn_aa0042` ([alarms](alarms.md));
* an argument or flag of `jam` that takes an id through the admin API
  (`jam ssh`, `ssh-config` and `ssh-proxy`, and `jam studio share`, `unshare` and `access` go to the participant plane,
  and take what they took before);
* the console's filters, such as the Channel log's **Participant** ([ui-console](ui-console.md#channel-log)).

Each input reads a short id as its full id before anything else:
a target or a tool's argument through `jam.ResolveID` (`Intercom.fullID`),
an `/app/user` route through `jam.ResolveID` too (`userui/shortids.go`),
and the others through `Store.ResolveID`, or the intercom's store for an attachment's ref.
A full id passes through as it is.
So a short id resolves before a session label, and Jam refuses a label that looks like a short id (`ident.IsShort`) with `400`.
An `/app/user` route, `/squawks/blobs/{ref}` and the observe routes answer `500`
when the lookup itself fails, such as on a store error,
because they can't say whether the thing exists;
they never answer that as a `404`.
The rail's `?c=` is the exception: the rail is polled, so it logs the failure,
ignores `?c=` and answers the rail ([rail-api.md](rail-api.md)).
The other `/squawks` routes, such as the boards routes, log the failure and look the short id up as written,
so they answer it as a short id no thing has.
A short id no thing has is answered as an id the caller may not use:
`404` in a route or a tool, as for a missing full id;
`403` for a send to a channel (`me_send.go`), as for a channel the sender may not post in;
`403` for a `session:` or `chat:session:` send unless the sender's addressing allows every session of the project
([comms-addressing](comms-addressing.md#the-comms-access-graph) says which globs do), and `404` when it does;
refused by the scope check in an alarm's `on` entry, which keeps it as written;
and no match in the console's **Participant** filter.
Jam then works with the full id only:
it stores, logs, and compares full ids.
The Channel log's **Participant** filter also takes a bare name, with no kind prefix.
Because it searches past messages, it doesn't resolve the name as a target does:
it matches messages from the person with that name
and from every session, live or ended, that had that label.

A full id still works everywhere, so links and references made before short ids keep working.
A policy glob, such as `session:ses_*` in `scope.addressing`, matches the full id only:
write a name, or the full id, in a policy file.

## Names on screen

Wherever Jam shows a thing to a person or a session, it shows, in this order of preference:

1. its name, when the thing has a unique name (the **What people use** column in [Kinds](#kinds));
2. otherwise its short id;
3. for a session, its label, with its short id beside it where sessions are listed
   (the console's agent rows, `jam`'s tables).

A thing that has no short id, such as an enrolled agent, shows its full id instead.
To a person, the Jam app shows a conversation, an attachment, a whiteboard, or an app token
by its title, label, or filename, and uses its short id in its links only.

It shows a full id only where the reader needs the stable reference:
in logs, in exports, and behind the console's **Copy id**.

So:

* The reply target on an inbox entry (`reply_to`) names people and sessions by name:
  `chat:user:alice`, `chat:user:alice,session:j.reviewer`.
  A session whose label another live session shares, or that has no label, is `session:ses_aa1032`;
  a session of another project carries its project ([comms-addressing](comms-addressing.md)).
  A `reply_to` that names a session by its label resolves when the reply is sent, not when the entry was read:
  after the session ends and another session of the same project takes the label,
  a reply to it reaches the new holder.
  A user without a name is their full id.
  The header line that carries it is in [structured-turn-end](structured-turn-end.md#delivery-messages-in-the-wake).
* An attachment's `ref`, a board's `board_id`, and a channel's `id` in a tool's output are short ids,
  and so is a `read` entry's `from.id`, except a user's, which has no short id.
  Its `from.label` is the author's name:
  a person's name, a session's label, or, for an account or a session without a label, its short id.
  The file names they lead to use them too: `~/attachments/<ref>-<name>`, `~/boards/<board_id>-<seq>.png`.
* The Jam app's links use short ids: `/app/user/c/chn_aa0042`, `/app/user/boards/brd_aa0007`.
  A thing without a short id, such as a History conversation, keeps its full id in its link.
  The app matches a route's id against both of a thing's ids,
  so it marks the open conversation however its link named it.
  The VS Code extension opens a conversation or a board by either id.
* A route's JSON keeps each `id` (and `ref`) as the full id, and adds `short_id` (and `short_ref`) beside it.
  Any other field that holds an id of a kind with short ids gets one too, its name with `short_` before it,
  such as `short_channel` beside `channel`.
  A short field is absent when its thing has no short id.
  In `/app/user/api`, a field tagged `short:"<Field>"` in `apitypes.go` is one,
  and the handler fills it as it writes the response.
* `jam`'s tables show names and short ids;
  `--full-ids` shows full ids instead.
  A table shows a full id for a thing with no short id, and every id when the Jam it talks to has no `/admin/ids` route.
  `jam session request` still prints the full id, because scripts read it.

## Interfaces

* `internal/ident`: `FormatShort(Kind, n uint64) string`, `ParseShort(string) (Kind, uint64, error)`, and `IsShort(string) bool`.
* The store: a `short_id` column, unique and required for each kind with short ids,
  on `participants` (channels, sessions and accounts), `app_tokens`, `blobs` and `boards`;
  a `short_id_seq (kind, next)` table;
  and migrations that fill both for the things already stored.
* `jam.ResolveID(ctx, store, log, s string) (ident.ID, error)`: a full id or a short id, of any kind, to the full id.
  It asks `Store.ResolveID` for the kinds Jam's store holds,
  and the intercom's store (`intercom.ShortIDs`) for attachments and whiteboards.
* `jam.ShortID(ctx, store, log, id ident.ID) (string, error)`: the other way, through `Store.ShortID` and `intercom.ShortIDs` alike.
* `jam.ShortIDs(ctx, store, log, ids []ident.ID) (map[ident.ID]string, error)`: `ShortID` of many ids at once,
  through `Store.ShortIDs` and the intercom store's `ShortIDs`: one query in each, on Postgres.
  An id with no short id is left out of the map.
* Where a response names many things, Jam looks their short ids up together, on the request's context:
  * a session's `read` and the activity a person observes prefetch every short id their entries name
    (authors, channels, attachments, the members `reply_to` names) in one `jam.ShortIDs`,
    and keep each short id they find for the rest of the request (`sessionIDs` in `session_ids.go`),
    so they look an id up again only when its lookup failed;
  * the console's Channel log, search and an agent's or project's squawks look up the short ids of the rows they show only,
    after filtering and capping, in one `Store.ShortIDs` (`nameRows` in `adminui/intercom.go`);
  * `/app/user` fills a response's short fields from one `jam.ShortIDs`,
    and keeps each short id it finds, and each short id it resolves, for as long as it runs,
    since neither changes; but it doesn't keep what an app token's short id resolves to, because that short id goes with the token.
* The admin API, for `jam`: `GET /admin/ids/{id}` resolves a full id or a short id to `{id, short_id}`
  (`404` for a short id no thing has),
  and `POST /admin/ids/short` takes `{ids}` and answers `{short_ids}`, a map from each id that has a short id to it.
  Both ask Jam's store only: `jam` shows no attachment or whiteboard.
