---
id: ROOT/configuration/destination
conventions: [labels-are-in-sentence-case, short-lists-are-quiet-grids, long-items-are-collapsible-rows, add-from-the-bottom-of-the-list, limits-show-as-thermometers, one-layout-for-viewing-and-editing, errors-show-at-the-field]
---

# Configuring a destination

You see and edit a [destination](../concepts/destination.md) on its page,
under **Config › Destinations › _name_**.
You edit it on a branch of the config repo;
saving is a commit to that branch.

The **Destinations** list shows each destination's endpoints by their addresses,
the services they go on to,
its default credential,
what agents set to use it,
and how many roles list it.
**New destination** there makes a destination with one endpoint;
you add the rest on its page.
Its **Identity in** and **Apply as** offer the same choices as the endpoints grid;
choosing **expression** opens the same fields,
starting from the preset it replaces
(see [Identity in and apply as](#identity-in-and-apply-as)).

![The GitHub destination](../images/destination-view.png)

## Viewing and editing

The **Destination** card always has the same layout.
Normally it is read-only.
Click **Edit** to make the whole card editable;
**Cancel** drops your changes,
**Save destination** keeps them.

![The GitHub destination](../images/destination-edit.png)

The card shows the destination's **Default credential**,
the secret Jam applies upstream unless a role maps the destination to another,
and an optional **Note** for agents,
up to 300 bytes.

Below the card,
**Used by** lists the roles that may use the destination,
and the credential each one gets.

## Endpoints

Each endpoint is a row in the **Endpoints** grid:

Name
: Unique in this destination.
The agent connector uses it to point at the endpoint.

Subdomain
: The endpoint is reached at `<subdomain>.<domain>`,
when the Jam has a domain for subdomains.
Leave it empty to stay on the Jam host itself.
Sessions that are running when you add an endpoint on a new subdomain
reach it once they restart
([Addresses](../concepts/destination.md#addresses)).

Route
: The path the endpoint answers on, such as `/api/v3/`.
Leave it empty to take every path on the endpoint's subdomain.

Upstream
: The service's address that requests go on to.

Identity in
: Where the agent presents its Jam identity.

Apply as
: How Jam sends the real credential upstream.

Allowed paths
: Optional; only these upstream paths are let through,
separated by spaces.

Route git
: Whether agents' git for the upstream's host goes through this endpoint.

The grid looks like a plain table:
click a cell to edit it,
press Tab or Enter to move on,
and Esc to leave the cell.
To add an endpoint, click **+ new endpoint…** at the bottom of the grid;
✕ removes one.
A destination can have up to 10;
the thermometer below the grid shows how many it has.

## Identity in and apply as

**Identity in** and **Apply as** each offer four presets
(`bearer`, `basic-password`, `x-api-key`, `raw`)
and **expression**.

Click **▸** on a row to expand it and **▾** to collapse it.
Expanded, the row shows what its choices mean.
For a preset these fields are read-only.
For **expression** you edit them;
choosing **expression** opens the row,
starting from the preset it replaces:

* **Identity in**: the header the identity arrives in,
  the prefixes to cut from it (comma-separated),
  and its encoding (`raw` or `basic`).
* **Apply as**: the header to set,
  a template with `{cred}` exactly once,
  its encoding,
  and, for `basic`, the user to send.

## Header logging

Also in the expanded row,
**Log incoming headers** (`none`, `examined`, `all`)
and **Log outgoing headers** (`none`, `changed`, `all`)
turn on header logs for that endpoint alone,
for debugging.
Credentials are never logged in clear.
An endpoint that logs shows a **logging** tag in its row,
so one left on is easy to spot.

## Agent connector

The **Agent connector** lists the environment variables agents set to use the destination.
It is set once for the whole destination.
A value can use these placeholders:

* `{host:<endpoint>}`: the endpoint's host, such as `gh.jam.example.com`.
* `{url:<endpoint>}`: the endpoint's host and route, such as `https://gh.jam.example.com/api/v3`.
* `{token}`: the agent's Jam identity.

For example, `gh` needs `GH_HOST` set to `{host:rest}`;
it adds `/api/v3/` and `/api/graphql` itself.
A destination that sets no variables gets its route's older default,
which the card names.

## Saving

A problem shows on the field that has it:
a missing or repeated name,
an endpoint with neither subdomain nor route,
a subdomain and route another endpoint has,
a route Jam uses itself,
a subdomain on a Jam with no domain for them,
a template without `{cred}`,
or a placeholder that names no endpoint.
The footer counts problems,
and **Save destination** stays off until there are none.
Jam checks the whole destination again when you save;
a problem it finds shows on its field the same way,
and nothing is saved.

:::internal
## Notes for the team

* Shipped by COV-315: the **Destination** card with the endpoints grid,
  view-then-edit, and errors at each field (the admin API's per-field refusals, COV-314).
* The connector's placeholders keep `{url}`, `{base}` and `{host}` for one-endpoint destinations.
* Studios reach subdomains (COV-312); a session started before an endpoint was added needs a restart.
* A subdomain on a Jam with no domain, a reserved route and a clash with another destination are checked by the server only;
  they show at the field after **Save destination**.
:::
