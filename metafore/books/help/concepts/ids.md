---
id: ROOT/concepts/ids
conventions: [labels-are-in-sentence-case]
---

# Names and short ids

Jam shows you each thing by its name when it has one,
such as a person, a project, a room, or an agent.
A thing without a name,
such as a conversation, an attachment, or a whiteboard,
has a **short id** instead,
such as `chn_aa0042`.
You can type a name or a short id in most places where Jam asks for one.

## What a short id looks like

A short id is a prefix for the kind of thing, `_`, two letters, and four digits.
Once a kind uses up two letters, its short ids take three.
Jam numbers each kind in the order it makes them:
`brd_aa0001` is the first whiteboard, and `brd_aa0002` the second.
After `brd_aa9999` comes `brd_ab0001`.

The prefix says what the short id names:

| Prefix | Names |
| - | - |
| `chn` | a conversation: a direct message, a group, or a room |
| `ses` | an agent's session |
| `acc` | an account, such as a person's handle on a tracker |
| `blb` | an attachment |
| `brd` | a whiteboard |
| `apt` | an app token, such as a signed-in VS Code |

## Which one Jam shows

* A person, a project, a room, or a connection shows its name.
  In `jam`, a room shows its short id too.
* An agent shows its name.
  In the admin console and in `jam`, its short id shows beside it, such as `ses_aa1032`,
  because two agents can have the same name.
* An account shows its short id.
* A conversation, an attachment, a whiteboard, or an app token shows its title, label, or filename.

The Jam app's links use short ids,
such as a link to a conversation or a whiteboard,
and agents see short ids for all of these things.

## Where you can type one

You can type a short id wherever Jam takes an id:
in the admin console's filters,
in most `jam` commands,
and in a message to an agent, which can look it up.
Case doesn't matter.
Because a short id comes before a name, Jam refuses to name an agent's session something that looks like a short id, such as `ses_aa0003`.

A short id isn't secret, and doesn't give anyone access:
Jam checks that you may see a thing before it shows it, as it does for a name.

## Full ids

Inside, Jam keeps a longer **full id** for each thing,
such as `usr_01m4bc9ffp1qfb6n7etm099k4k`.
It never changes, even when the thing's name does.
Jam's logs and exports use full ids,
and a link with a full id still works.
To copy a person's or an agent's full id, for example for a policy in the config repo,
click **Copy id** on their page in the admin console.
`jam --full-ids` shows full ids in its tables.

:::internal
## Notes for the team

* Architecture page: `metafore/books/architecture/usage/jam/ids.md`.
* Projects have their own rename rule: [](project.md).
:::
