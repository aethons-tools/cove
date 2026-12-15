---
summary: "The `jam-hub` receiver—the signal hub's webhook endpoint on Cloud Run: its routes, its answers to a webhook, and the environment it reads its sources and secrets from."
read_when: You are building, deploying, or debugging the `jam-hub` receiver, adding a source to it, or reading why GitHub, Linear or GitLab shows a failed delivery.
owns: the `jam-hub` receiver's routes, status codes, and environment (`JAM_HUB_TOPIC`, `JAM_HUB_SOURCES`, `JAM_HUB_SECRET_<NAME>`, `PORT`). Does NOT own the signal it publishes or how a webhook becomes one (jam/signal-format.adoc), the hub model (jam/signal-hub.adoc), or the Google Cloud setup (gcp.md).
prereqs: ../jam/signal-format.md for the signal record and the reduction
tier: leaf
updated: 2026-12-09
normative: true
---
# The `jam-hub` receiver

`jam-hub` is a small binary, released with `jam`,
that runs on Cloud Run ([](gcp.md)).
It has no store and no state.

| Route | Does |
| --- | --- |
| `POST /hooks/<source>` | checks, reduces, and publishes one webhook from the named source |
| `GET /healthz` | `200` once it has opened the topic |

Its answers to a webhook:
**200** once the signal is published (or there was nothing to publish),
**400** for a signed body that isn't the webhook it says it is,
**401** for a bad or missing signature or token,
**404** for an unknown source,
**413** for a body over 5 MiB,
and **503** when the publish fails,
so GitHub, Linear and GitLab show the failure and can redeliver it.

It reads its config from the environment:

| Variable | Value |
| --- | --- |
| `JAM_HUB_TOPIC` | the topic URL, `gcppubsub://projects/<p>/topics/<t>` |
| `JAM_HUB_SOURCES` | the sources, space-separated, each `<name>=<kind>` (`github`, `linear` or `gitlab`): `gh-acme=github linear-acme=linear gl-acme=gitlab` |
| `JAM_HUB_SECRET_<NAME>` | each source's webhook secret (GitLab's secret token), the name upper-cased with `-` as `_`; Cloud Run maps them from Secret Manager |
| `PORT` | the port to serve on, which Cloud Run sets; 8080 when unset |

A source's name MUST be the name of the Jam connection it stands for,
so a signal's `connection` matches the connection Jam's Requisitioner and relays run on.
The receiver refuses to start when a source has no secret or an unknown kind.
Otherwise it opens the topic and serves until `SIGINT` or `SIGTERM`.
