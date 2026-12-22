---
summary: Operator attention—the conditions Jam raises about itself (lapsed credentials, failing pool refreshes, …), where they show (admin UI Health tab + title-bar badge, `jam attention list`, `/metrics`), and the shipped Prometheus + Alertmanager bundle that pushes them to Discord.
read_when: You want to be alerted when Jam needs a human, are setting up `metrics:` or the deploy/monitoring bundle, see a condition on the Health tab and want to know what it means, or a Discord alert from Jam arrived.
owns: the condition model (keys, severities, lifecycle), the v1 condition kinds, the `/metrics` exposition and its scrape token, the Health tab, `jam attention list`, and the deploy/monitoring bundle
prereqs: serve.md for the serve config and credentials
tier: leaf
updated: 2026-12-12
---

# Operator attention

Jam turns problems it detects in itself into **conditions**—a key, a
severity, a one-line summary and a **fix**—and shows them in three places:
the admin UI (Health and Dashboard tab badges, `Needs attention`, **Health** tab), `jam attention list`, and `/metrics` for Prometheus. Delivery (Discord, reminders, ack) is
Alertmanager's job, via the bundle in `deploy/monitoring/`.

## Severities and lifecycle

| Severity | Meaning | Pushed |
| - | - | - |
| `critical` | agents are failing now | yes, re-sent hourly |
| `warning` | degraded, or about to fail | yes, re-sent every 12 hours |
| `info` | shown on Health only | never |

A condition is **open** until its producer sees success, then **resolved** (kept
7 days on Health). The same problem recurring later opens a new occurrence.
Conditions survive a Jam restart and keep their original start time.
**Ack** \= an Alertmanager silence (its UI, or the Health tab's "Silences" link).

## v1 conditions

| Key | Severity | Raised when | Cleared when |
| - | - | - | - |
| `cred.unavailable:<cred>` | critical | 3 consecutive failures resolving a brokered credential | the next successful resolve, or at startup if the credential is no longer configured |
| `secret-store:<store>` | warning | a [secret store](secret-stores.md#reading-again-without-a-restart) fails 3 reads in a row, or its file doesn't load (Jam keeps its last contents). Fix: the store's settings; for `gcp`, the roles in [Setting up Google Secret Manager](secret-stores.md#setting-up-google-secret-manager) | the store's next good read or load |
| `pool.account.refresh:<account>` | warning; critical while every account fails | 2 consecutive failed refresh passes | the next successful refresh, a fresh token (`pool add`), or removal of the account |
| `push:relay` | warning | 5 consecutive transient [push](push-delivery.md#how-jam-sends) send failures (network error, 429 or 5xx from a push service) | the next send a push service answers with anything but 429 or 5xx |
| `signal-hub:bus` | warning | the [signal hub](signal-hub.md#health) has failed to publish or receive for over a minute; consumers fall back to their backstops meanwhile. Fix: check the subscription, the `cred` service account's roles, and egress to `pubsub.googleapis.com` and, with a key, `oauth2.googleapis.com` | a publish and a receive succeed |
| `manager.disk:<name>` | warning at ≥90% disk used; critical at ≥95% (back to warning below 95%) | a [Studio Manager](studio-managers.md#status-reports)'s report shows its studio disk that full (detail: what is reclaimable). Fix: free disk in the manager's VM (jam-colima cleans up automatically past its high mark), or grow the VM disk (`colima stop; colima start --disk <GiB>`) | a report below 88% (between 88% and 90% an open condition stays open, a closed one stays closed, so it does not flap), or the manager is revoked (also at serve start for a manager no longer registered); left open while the manager is disconnected |
| `kit.migrate:<kit>` | warning | the kit's current version could not be migrated to a tree at the upgrade, or at the import of a pre-tree backup ([kits-directory](kits-directory.md#stored-as-trees)); or its current version still uses a pre-rename name, or pins a parent version that does ([renamed-from-at](renamed-from-at.md)) | its current version is not broken and uses no pre-rename name (a new push or a pin), or the kit is removed; checked at serve start, after the import and every minute (a pin back onto a broken version reopens it) |
| `config.follow:jam` | info while the config repo's first apply waits to be confirmed; warning when the follower can't check or apply the repo | the [config follower](config-git-sources.md)'s check finds the first apply unconfirmed (fix: **Diff** then **Apply this plan** on Config › Tracking, or `jam config sync`), or fails (fix: fix the repo or the credential and push; the Jam retries every minute) | the followed head is applied (in sync) |
| `destination.env:<destination>` | warning | the destination's stored `env` has a key under the reserved `JAM_*` prefix, which Jam drops from every connector (fix: rename the key) | no reserved key is left, or the destination is removed; checked at serve start and every minute |

Each carries its fix (for example `gcloud auth application-default login` for a
gcp-exchange ADC). Conditions name things only—never secret values.

## `/metrics`

Enable with the serve config `metrics: { token-cred: <name> }` (the name must be
under `credentials:`; its value—the scrape token—comes from the credentials
file). Jam then serves `/metrics` on the **broker listener** (the TLS port
studios use), requiring `Authorization: Bearer <scrape token>`; studio identity
tokens are refused. Series: `jam_up`, `jam_attention_condition{key,kind,severity,summary,fix}`
(one per open condition), `jam_attention_open{severity}`, `jam_studios`, and—
with `runtime.studio-managers` on—`jam_managers` ([Studio
Managers](studio-managers.md) registered) and
`jam_managers_connected`, plus for each connected manager that reports host stats
`jam_manager_memory_bytes{manager,kind="used"|"total"}`, `jam_manager_disk_bytes{manager,kind="used"|"total"}`
and `jam_manager_reclaimable_bytes{manager,kind="images"|"build_cache"|"volumes"}`.
Unset ⇒ no `/metrics`.

* `token-cred` must be a plain credential: not `exchange: gcp`, not the pool's `cred-name` (serve refuses it).
* The scrape token is read once at startup; after rotating it, restart
  `jam serve` (and update `scrape-token` for the bundle).

## The local bundle

1. Put three files in `deploy/monitoring/.local/` (gitignored): `scrape-token`
   (the token's value), `jam-ca.pem` (the CA that signed Jam's `tls:` cert) and
   `discord-webhook` (a Discord channel webhook URL).
2. `just monitoring-up <jam-host>`—starts Prometheus (`127.0.0.1:9090`) and
   Alertmanager (`127.0.0.1:9093`), reaching Jam the way studios do
   (`<jam-host>` → `host-gateway`). The recipe `chmod 644`s the three files, because
   the containers run as `nobody` and could not read 0600 files; the directory is local and gitignored.
3. Set `metrics.alertmanager-url: http://localhost:9093` to link silences from Health.

The bundle also alerts `JamDown` (critical) when Prometheus cannot scrape Jam
for 2 minutes. `just monitoring-down` stops it. In other environments, point
your own Prometheus at the same endpoint and load `deploy/monitoring/jam-rules.yml`.
