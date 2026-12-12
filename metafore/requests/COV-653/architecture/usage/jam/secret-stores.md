---
summary: "Where a Jam's credential values come from: the ordered `secret-stores:` list in the serve config, the `file` and `gcp` (Google Secret Manager) kinds, how Jam looks a credential up and reads it again without a restart, the store interface a new kind implements, and the Credentials page and its API."
read_when: You are choosing where a Jam's secrets live, setting up Google Secret Manager for a Jam, adding a kind of store, or working on the Credentials page or its API.
owns: the `secret-stores:` serve-config key, the store kinds and their settings, the lookup order, the refresh rules, the `secret-store:<store>` condition, the store interface (internal/secretstore), and the Credentials page (`/app/admin/config/credentials`) and its API. Does NOT own the credentials file's format and sources (credentials.md), which names are demanded (credentials.md#demand-and-supply), or the `gcp` exchange of a Google credentials JSON (credentials.md).
prereqs: credentials.md for the credentials file and demands; serve.md for the serve config
tier: leaf
updated: 2026-12-12
normative: true
---
# Secret stores

A **secret store** supplies credential values by name.
Jam asks its stores in order,
and the first store that has a credential supplies it.
There are two kinds:
`file`, the [credentials file](credentials.md),
and `gcp`, Google Secret Manager.

Jam keeps the values it reads in memory only:
it MUST NOT write one to its Postgres store or to disk,
put one on a command line, or log one.
Errors and conditions name credentials and stores, never values.

## The serve config

```yaml
secret-stores:              # optional; asked in this order
  - name: managed
    kind: gcp
    project: acme-jam       # the Google Cloud project that holds the secrets
    prefix: jam-            # credential `github-pat` is secret `jam-github-pat`
    writable: true          # admins can add and rotate from the console
  - name: local
    kind: file
    path: /home/jam/.config/jam/credentials.yml
```

| Key | Kind | Value |
| --- | --- | --- |
| `name` | all | Required and unique: lowercase letters, digits and `-`, up to 32 characters. The Credentials page and the conditions show it. |
| `kind` | all | Required: `file` or `gcp`. Serve refuses an unknown kind. |
| `path` | `file` | The credentials file. Default `${XDG_CONFIG_HOME:-~/.config}/jam/credentials.yml`. |
| `project` | `gcp` | Required: the Google Cloud project id. |
| `prefix` | `gcp` | Required: 1 to 64 letters, digits, `-` and `_`. A credential's secret id is the prefix and its name, so the stores' access can be limited to the prefix. |
| `cred` | `gcp` | Optional: a credential holding a Google credentials JSON (a service account key, or another type that [`exchange: gcp`](credentials.md#demand-and-supply) takes), which a `file` store MUST supply. Unset: Application Default Credentials, such as the service account attached to the VM. |
| `writable` | `gcp` | Default `false`. `true` lets console admins add and rotate this store's secrets ([The Credentials page](#the-credentials-page)). |
| `refresh` | `gcp` | How often Jam reads the latest version of a secret it holds again: a Go duration from `1m` to `1h`, default `5m`. |

Without `secret-stores`,
Jam has one `file` store, named `local`,
at `credentials-file`.
With `secret-stores` set,
serve refuses `credentials-file`,
and the error points at the `file` store's `path`.
A list with no `file` store is allowed.

## Looking a credential up

For each demanded credential,
Jam asks the stores in list order:

* A `file` store has the name when its `credentials:` holds it,
and resolves it from that entry's [source](credentials.md#sources).
* A `gcp` store has the name when the secret `<prefix><name>` exists,
and reads its `latest` version.
A name with a character other than letters, digits, `-` and `_`,
or one that makes the secret id longer than 255 characters,
is never in a `gcp` store.
It trims one trailing newline from the value,
as a `command:` source does.

The first store that has the name supplies it.
A store that fails for any other reason
(it can't be reached, refuses access, or the latest version isn't enabled)
ends the lookup for that name:
Jam MUST NOT go on to a later store,
so an outage never lets a local value stand in for a managed one.
The credential is then unavailable,
and its use fails as when no store has it
([`cred.unavailable`](monitoring.md#v1-conditions)).

A demand's `exchange: gcp` applies to the value,
whichever store supplies it.

## Reading again without a restart

* **A `file` store** checks its file's modification time and size every 10 seconds,
and loads it again when either changes.
A file that doesn't load keeps the last contents that did,
and raises `secret-store:<store>` with the load error.
A `command:` source runs on each use, as before.
* **A `gcp` store** keeps each value it read,
and reads the latest version again every `refresh`.
A failed read keeps the value it has.
A name it didn't have is looked up again on its next use,
at most every 10 seconds.

These consumers read the current value at each use,
so a new or rotated credential reaches them without a restart:
the broker (destinations, role credentials, model and assistant specs),
and the git fetches of the config repo and kits.
The consumers that [serve](serve.md#the-serve-config) resolves once at startup
keep the value they read until Jam restarts:
the database password, the SSH CA key, the blobs keys,
the push and metrics keys, the signal hub's key,
and the credentials of the connections serve starts.

Jam raises the `secret-store:<store>` warning when a store fails 3 reads in a row,
or its file doesn't load, and clears it at the next good read or load.
Its fix names the store's settings,
and for `gcp`, the roles in [Setting up Google Secret Manager](#setting-up-google-secret-manager).

## The store interface

A kind of store is a Go type in `internal/secretstore`
that implements `Store`,
and `Writer` too when it can be `writable`:

```go
type Secret struct {
	Value   []byte
	Version string    // the store's version, such as a gcp version number
	Updated time.Time // when that version was made, or the file changed
}

type Store interface {
	Name() string
	Kind() string
	// Lookup returns ok false, and no error, when the store doesn't have name.
	Lookup(ctx context.Context, name string) (s Secret, ok bool, err error)
}

type Writer interface {
	Store
	// Put adds a version, creating the secret if it doesn't exist.
	Put(ctx context.Context, name string, value []byte) (version string, err error)
}
```

Jam looks up only the names it needs, so a store never lists its names,
and a `gcp` store's account needs no permission to list secrets.

## Setting up Google Secret Manager

1. Enable Secret Manager: `gcloud services enable secretmanager.googleapis.com --project acme-jam`.
2. Give the Jam's service account `roles/secretmanager.secretAccessor`,
limited to the prefix by the IAM condition
`resource.name.startsWith("projects/<project-number>/secrets/jam-")`.
3. Optional: for a `writable` store,
also give it `roles/secretmanager.secretVersionAdder`
and a custom role with `secretmanager.secrets.create`,
both with the same condition.
4. On a Google Cloud VM, attach the service account to the VM;
elsewhere, put its key in the `file` store and name it in `cred`.
5. Allow Jam's egress to `secretmanager.googleapis.com`,
and with a key, to `oauth2.googleapis.com`.

To audit reads, turn on Data Access audit logs for Secret Manager:
each read Jam makes is then logged with the Jam's service account.

## The Credentials page

The **Credentials** page (`/app/admin/config/credentials`,
the **Credentials** node of the [Config tree](ui-console.md#finding-a-page))
lists every demanded credential, and where its value comes from.
It never shows a value, and no route returns one.

`GET /app/admin/api/credentials` returns one entry per demanded name,
and one per name added from the page that nothing demands yet,
sorted by name.
Jam keeps the names added from the page in its Postgres store, never their values.

```json
{"name": "github-pat", "store": "managed", "status": "ok", "version": "4",
 "updated": "2026-12-12T09:14:03Z", "since_start": false, "exchange": "",
 "used_by": [{"kind": "destination", "name": "github"}, {"kind": "role", "name": "jam/editor"}]}
```

`status` is `ok`, `missing` (no store has it), `failing` (a store failed),
or `unused` (a store has it, and nothing demands it),
and `store` is empty when no store supplies it.
`since_start` is `true` for a credential that a startup consumer holds,
which a new version reaches only after a restart.
`used_by` lists the serve-config keys
and the config objects that name it.
The response also lists the stores,
each with its `name`, `kind`, `writable`,
and its open `secret-store` condition, if any.

`POST /app/admin/api/credentials/<name>` with `{"store": "managed", "value": "…"}`
adds a version to a writable store,
and Jam reads the new version at its next use.
It answers `200` with the new `version`,
`400` for an empty value, a value over 64 KiB, or a name a `gcp` store can't hold,
`409` for a store that isn't writable, or that Jam asks after the store that supplies the name,
and `502` with the store's error.
The console's [write rules](ui-editing.md) apply,
and the audit log records the name, the store and the version, never the value.
There is no route to delete a secret:
delete it in Google Cloud.
