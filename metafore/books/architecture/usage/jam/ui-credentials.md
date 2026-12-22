---
summary: "The admin console's Credentials page (Config › Credentials, /app/admin/config/credentials): the stores and every demanded credential with its store, status and uses, never a value; and its API, including the write-only save and which names the console may write."
read_when: You are building or reviewing the Credentials page, its `/app/admin/api/credentials` routes, or what the console may write to a secret store.
owns: the Credentials page and its API (the list's fields, the save route and its answers, the rules on which names and stores the console may write). Does NOT own the stores, the lookup or the refresh rules (secret-stores.md), or which names are demanded (credentials.md).
prereqs: secret-stores.md for the stores; ui-editing.md for the console's write rules
tier: leaf
updated: 2026-12-13
normative: true
---

# Credentials page

The **Credentials** page (`/app/admin/config/credentials`,
the **Credentials** node of the [Config tree](ui-console.md#finding-a-page))
lists every demanded credential, and where its value comes from.
It never shows a value, and no route returns one.

`GET /app/admin/api/credentials` returns one entry per demanded name,
and one per name added from the page that nothing demands yet,
sorted by name.
Jam keeps the names added from the page in its Postgres store, never their values:
the `added_credentials` table (`jam.AddedCredentialStore`).

```json
{"name": "github-pat", "store": "managed", "status": "ok", "version": "4",
 "updated": "2026-12-12T09:14:03Z", "since_start": false, "writable": true, "exchange": "",
 "used_by": [{"kind": "destination", "name": "github"}, {"kind": "role", "name": "jam/editor"}]}
```

`status` is `ok`, `missing` (no store has it), `failing` (a store failed),
or `unused` (a store has it, and nothing demands it),
and `store` is empty when no store supplies it.
A name listed under the serve config's `credentials:` is demanded,
so it is never `unused`, even when nothing else names it.
The pool's `cred-name` is `missing` unless a store has it,
though the [pool](pool.md) supplies it from its accounts
and the config plan counts it as supplied
([demand and supply](credentials.md#demand-and-supply)).
`since_start` is `true` for a credential that a startup consumer holds,
which a new version reaches only after a restart.
`used_by` lists the serve-config keys
and the config objects that name it.
One list's lookups share one 30-second deadline (`jam.StoreLookupTimeout`),
so a `gcp` store whose calls hang holds the page up for 30 seconds at most, not 30 seconds per name.
The deadline doesn't stop a [`command:` source](credentials.md#sources), which runs to its end:
one that hangs as a `gcp` store's `cred` holds the page up for as long as it hangs.
A `file` store is only planned here, so its `command:` sources don't run.
The response also lists the stores,
each with its `name`, `kind`, `writable`,
its open `secret-store` condition, if any,
and `file_missing: true` for a `file` store whose file was not found
(an empty store, [not a failure](secret-stores.md#reading-again-without-a-restart)).

`POST /app/admin/api/credentials/<name>` with `{"store": "managed", "value": "…"}`
adds a version to a writable store,
and Jam reads the new version at its next use.
The console MUST NOT change which store supplies a name,
and MUST NOT write a name that a key of the serve config names,
such as `store-postgres.password-cred` or `ssh.ca-cred`:
those stay with the person who runs the Jam.
So a save goes to the store that supplies the name,
and a name that no store has goes to any writable store.
`writable` in the response's entry says whether the console may write it.
It answers `200` with the new `version`,
`400` for an empty value, a value over 64 KiB, or a name a `gcp` store can't hold,
`409` for a store that isn't writable, a store other than the one that supplies the name, or a name the serve config names,
and `502` with the store's error.
The console's [write rules](ui-editing.md) apply,
and the audit log records the name, the store and the version, never the value.
There is no route to delete a secret:
delete it in Google Cloud.

The handlers are in `internal/jam/adminui` (`api_credentials.go`),
over an `adminui.CredentialSource`:
the stores, a lookup of the demanded names and the added ones, and `Put`.
Serve passes it with `adminui.WithCredentials`;
without one, the console has no Credentials node and no `credentials` routes,
and its credential suggestions are the serve config's `credentials:` names.
