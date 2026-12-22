---
summary: Decision record for routing every "something changed" signal in Jam through one bus — Google Cloud Pub/Sub with a Cloud Run webhook receiver, or in memory — opened with `gocloud.dev/pubsub`, so Jam can run where webhooks can't reach it and agents stop waiting out poll intervals.
read_when: You are about to move the signal hub off Google Cloud Pub/Sub, replace `gocloud.dev/pubsub`, put content in a signal, or bring back a separate in-process notifier.
owns: the decision on the signal hub's queue, receiver host, and library, the options weighed, and what would reopen it
prereqs: ../usage/jam/signal-hub.md for the hub itself
tier: leaf
updated: 2026-12-04
---

# ADR 0002: A signal hub on Google Cloud Pub/Sub

**Status:** proposed, December 3, 2026 (COV-470).

## Context

Jam learns that something changed in four separate ways.
Tracker webhooks reach `POST /hooks/tracker/<connection>`,
so the tracker must be able to reach Jam.
Channel-log appends, studio changes, and whiteboard changes each have their own in-process notifier,
correct only while one serve process writes the log.
The PR watcher polls every open pull request.
Agents waiting on GitHub set cron alarms with shell gates,
so they learn of a review, a CI result, or a merge up to one interval late,
and most gate runs find nothing.

That forces a choice between a dedicated cloud server with a public address,
which is expensive,
and a local machine,
where webhooks need a static address or a tunnel.

## Decision

Every signal takes one bus, `signal.Bus`
([signal-hub](../usage/jam/signal-hub.md)):

* **Google Cloud Pub/Sub** is the durable queue:
  one topic, one subscription per Jam, which Jam pulls over an outbound connection.
* **A small receiver on Cloud Run** (`jam-hub`) takes the GitHub and Linear webhooks,
  checks their signatures, and publishes them,
  scaling to zero between deliveries.
* **`gocloud.dev/pubsub`** opens the bus by URL:
  `mem://` always, and `gcppubsub://` added when a hub is configured.
  Jam's own signals reach its consumers in-process at once and also go to Pub/Sub;
  Jam drops its own when they come back.
  One interface either way, and a Jam's own wakes never wait on the network.
* **A signal carries metadata only**
  ([signal-format](../usage/jam/signal-format.md)),
  and every consumer reads its source of truth again,
  and keeps a backstop poll,
  so a lost, forged, or late signal costs a read, never a wrong action.
* **Alarms gain an `on` filter**
  ([alarm signals](../usage/jam/alarms.md#alarm-signals-on)),
  so a gated alarm comes due when its signal arrives.

## Options weighed

| Option | For | Against |
| - | - | - |
| **Google Cloud: Cloud Run and Pub/Sub** (chosen) | True fan-out (a copy per subscription); durable; free tier covers the volume; a `gocloud.dev` driver | A second cloud account and its credentials |
| AWS: Lambda, SNS, and SQS | Same model; a `gocloud.dev` driver | More pieces (API Gateway, a topic, a queue per Jam) for nothing more |
| Cloudflare: a Worker and Queues | Where the team site already runs | One consumer per queue, so fan-out needs Durable Objects; no Go library, so Jam would own the adapter and its in-memory twin |
| A self-hosted broker (NATS, Redis) | Full control | Brings back the always-on server the hub exists to avoid |
| Postgres `LISTEN/NOTIFY` | No new service | Doesn't take webhooks for a Jam no one can reach |

For the library, `gocloud.dev/pubsub` was preferred to Watermill:
it is smaller, is opened by URL,
and moving to another cloud's driver is a config change.

Sending Jam's own signals only through Pub/Sub, and reading them back,
was weighed too:
it is one path,
but every wake on a reply and every live refresh would wait on a cloud round trip,
and a network blip would drop them to their backstop polls.

## Consequences

* Jam runs on a machine nothing can reach;
  GitHub and Linear need only the receiver's public URL.
* An agent waiting on a pull request wakes within seconds of the event,
  and can set its alarm's schedule to an hour as a backstop.
* The separate in-process notifiers (`intercom.Notifier`, `InstanceChanges`, the boards' subscription)
  give way to the bus;
  session events stay on their own hub.
* A Jam with a hub depends on Google Cloud for speed, never for correctness:
  with the hub down, every consumer falls back to its poll.
* Several Jams on one hub each get every signal;
  electing which one runs a Requisitioner is a separate, later decision.

Reopen this decision if Pub/Sub's cost leaves the free tier by a wide margin,
if a Jam must run with no Google Cloud account,
or if `gocloud.dev/pubsub` stops being maintained.
