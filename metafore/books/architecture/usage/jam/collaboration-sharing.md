---
summary: Share grants on a studio — `jam studio share|unshare|access`, who may grant what and for how long, and how open SSH and preview connections are revoked.
read_when: You want to let a teammate into an agent's studio (`studio share`), see who can reach it (`studio access`), remove a share, or an open SSH or preview connection was dropped.
owns: share grants (studio share/unshare/access) and their rules, and revocation of open connections
prereqs: collaboration.md for the access rules and the ssh commands
tier: leaf
updated: 2026-11-13
---
# Sharing a studio

A **share grant** lets one user reach one studio, with chosen rights (`ssh`, `preview`), for a limited time; it is the fourth of the [access rules](collaboration.md#who-may-connect).

| Command | What it does |
| --- | --- |
| `jam studio share <studio> --with user:<name> --rights preview,ssh [--for 8h]` | Grants the user those rights on the studio (`POST …/studios/<studio>/shares` `{user, rights, for}` → 201) until `--for` runs out: a Go duration (`4h`, `90m`) or whole days (`7d`); default 8 h, at most 7 d (longer → 400). Sharing again replaces the user's grant (dropping `ssh` closes all their open connections to the studio—SSH, IDE and previews—as unshare does). The grant is keyed to the session and removed when it ends. |
| `jam studio unshare <studio> --with user:<name>` | Removes the grant (`DELETE …/shares/<user>` → 204; none → 404; the user may also be a `usr_` id, or the name of a removed user with a leftover grant) and closes all the user's open connections to the studio (SSH, IDE and previews), unless they still hold `ssh` another way. |
| `jam studio access <studio>` | Who can reach it and why (`GET …/access` → `{requester, role, grants, live, previews_on, previews}`): operators, the requester, the role's policy for members, each grant (rights, expiry, granted by), the open connections (each with its right, `ssh` or `preview`) and a `PREVIEWS` section (name, port, URL). |

They pick the plane as the [ssh commands](collaboration.md#the-ssh-commands) do. An operator may share anything. A
participant must hold some right on the studio to use any of the three, may
grant only rights they hold—and one they hold only by a grant, for no longer
than that grant runs—never to themselves, and may remove (or share over) a
grant whose rights they all hold, or their own. A grant made by a grantee is
its own grant: it is bounded by the granting user's expiry when made, but it stays
if the granting user's grant is later removed. Each share and unshare is logged
(`studio shared` / `studio unshared`: `grantor`, `user`, `session`, `rights`, `expires`).

**Revocation.** Every minute Jam re-checks each open SSH and preview
connection (operators' excepted) against the [access rules](collaboration.md#who-may-connect), for the right it
uses, and drops those no longer allowed—the user was removed, the role's
policy or the user's membership changed, the grant expired—logging
`ssh tunnel revoked` / `preview connection revoked` (user, session, right,
reason). The
agent page's **Access** card shows the same, with an Unshare button
([ui-pages.md](ui-pages.md#agent-pages)).
