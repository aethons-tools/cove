---
summary: "Where a Jam's credential values come from: the ordered `secret-stores:` list in the serve config, the `file` and `gcp` (Google Secret Manager) kinds, how Jam looks a credential up and reads it again without a restart, and the store interface a new kind implements."
read_when: You are choosing where a Jam's secrets live, setting up Google Secret Manager for a Jam, or adding a kind of store.
owns: the `secret-stores:` serve-config key, the store kinds and their settings, the lookup order, the refresh rules, the `secret-store:<store>` condition, the store interface (internal/secretstore), and how the console may write a store (ui-credentials.md has the page and its API). Does NOT own the credentials file's format and sources (credentials.md), which names are demanded (credentials.md#demand-and-supply), or the `gcp` exchange of a Google credentials JSON (credentials.md).
prereqs: credentials.md for the credentials file and demands; serve.md for the serve config
tier: leaf
updated: 2026-12-13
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
| - | - | - |
| `name` | all | Required and unique: lowercase letters, digits and `-`, up to 32 characters. The Credentials page and the conditions show it. |
| `kind` | all | Required: `file` or `gcp`. Serve refuses an unknown kind. |
| `path` | `file` | The credentials file. Default `${XDG_CONFIG_HOME:-~/.config}/jam/credentials.yml`. |
| `project` | `gcp` | Required: the Google Cloud project id. |
| `prefix` | `gcp` | Required: 1 to 64 letters, digits, `-` and `_`. A credential's secret id is the prefix and its name, so the stores' access can be limited to the prefix. |
| `cred` | `gcp` | Optional: a credential holding a Google credentials JSON (a service account key, or another type that [`exchange: gcp`](credentials.md#demand-and-supply) takes), which a `file` store MUST supply. Unset: Application Default Credentials, such as the service account attached to the VM. |
| `writable` | `gcp` | Default `false`. `true` lets console admins add and rotate this store's secrets ([the Credentials page](ui-credentials.md)). |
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
  A missing file is not a load error: it is an empty store,
  so while the file is missing a later store can supply the names it held,
  and it raises nothing.
  The [Credentials page](ui-credentials.md) shows that the store's file was not found.
  A `command:` source runs on each use, as before.
* **A `gcp` store** keeps each value it read,
  and reads the latest version again every `refresh`.
  A failed read keeps the value it has.
  A name it didn't have is looked up again on its next use,
  at most every 10 seconds.
  The config plan's credential check only asks whether the secret's latest version exists and is enabled:
  it reads the version's metadata, never its value, and the store keeps nothing from it,
  so a config branch that is planned but never applied leaves no value held or read again,
  and a name the check missed is read at its first use.

These consumers read the current value at each use,
so a new or rotated credential reaches them without a restart:
the broker (destinations, role credentials, model and assistant specs),
and the git fetches of the config repo and kits.
A connection reads its `cred` and `webhook-cred` when Jam opens it,
so a tracker connection the config repo adds works without a restart,
and an open connection keeps the value it read until Jam opens it again.
The credentials that keys of the [serve config](serve.md#the-serve-config) name
are read once at startup, and keep that value until Jam restarts:
the database password, the SSH CA key, the blobs keys,
the push and metrics keys, the signal hub's key,
and the credentials of the connections serve opens at startup:
the Discord connection's token,
and the `runtime.requisitioner` tracker connection's `cred` and `webhook-cred`.

Jam raises the `secret-store:<store>` warning when a `gcp` store fails 3 reads in a row,
or a `file` store's file doesn't load, and clears it at the next good read or load.
A `file` store's failed read is one entry's source failing, such as a `command:` that exits non-zero, not the store's:
it raises that credential's `cred.unavailable`, not the store's warning.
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

// Prober is a Store the config plan asks whether it has a name,
// without reading or keeping the value.
type Prober interface {
	Store
	Exists(ctx context.Context, name string) (bool, error)
}
```

A store that isn't a `Prober` is asked with `Lookup`.

Jam looks up only the names it needs, so a store never lists its names,
and a `gcp` store's account needs no permission to list secrets.

## Setting up Google Secret Manager

1. Enable Secret Manager: `gcloud services enable secretmanager.googleapis.com --project acme-jam`.
2. Give the Jam's service account `roles/secretmanager.secretAccessor`,
   limited to the prefix by the IAM condition
   `resource.name.startsWith("projects/<project-number>/secrets/jam-")`.
   Also give it a custom role with `secretmanager.versions.get`, with the same condition,
   so the config plan can check that a secret exists without reading it.
   Without it, the plan refuses every name the store would supply
   with the store's `PERMISSION_DENIED`.
3. Optional: for a `writable` store,
   also give it `roles/secretmanager.secretVersionAdder` with the same condition.
   To let the console add a credential that has no secret yet,
   give it a custom role with `secretmanager.secrets.create` on the project too:
   Google checks that permission on the project,
   so a condition on the secret's name doesn't limit it.
4. On a Google Cloud VM, attach the service account to the VM;
   elsewhere, put its key in the `file` store and name it in `cred`.
5. Allow Jam's egress to `secretmanager.googleapis.com`,
   with a service account key to `oauth2.googleapis.com`,
   with an `external_account` to `sts.googleapis.com` and its token source,
   and with impersonation to `iamcredentials.googleapis.com`.

To audit reads, turn on Data Access audit logs for Secret Manager:
each read Jam makes is then logged with the Jam's service account.
