---
summary: 'The signal hub — the one path every "something changed" signal takes through Jam: tracker and GitHub webhooks, channel-log appends, studio transitions, whiteboard changes, appends to a unit''s event stream, and changes to a project''s books, published to a durable queue (Google Cloud Pub/Sub, or in memory when none is set) that Jam subscribes to; the `runtime.signal-hub` serve config, what publishes a signal, what each consumer does with it, the backstops, and health.'
read_when: You are running Jam where GitHub or a tracker can't reach it (a local machine, behind NAT), setting up or debugging the signal hub, changing a component that publishes or consumes signals, or asking why an alarm, a wake, the live refresh, a notify event, or a dispatch was slow.
owns: the signal hub model — the bus every signal takes, the `runtime.signal-hub` serve config, what publishes a signal, the consumers and what each does with a signal, delivery semantics, the backstops, and the hub's health. Does NOT own the signal format (signal-format.md), the receiver's routes (jam-hub/receiver.adoc), setting up the hub on Google Cloud (jam-hub/gcp.adoc), or why Pub/Sub (../../decisions/0002-signal-hub.md).
prereqs: requisitioner.md for webhooks today; turn-end.md for alarms; wake-on.md for how a session wakes; intercom-ui.md for the live refresh
tier: leaf
updated: 2026-12-22
---

# The signal hub

The **signal hub** is the one path a "something changed" signal takes through Jam.
A signal is a small record of metadata,
such as a review submitted on `aethons-tools/cove#812`
or a message appended to channel `chn_…`,
and never the content itself:
the channel log, the work units, and the tracker stay the sources of truth,
and every consumer reads them again before it acts.

The hub lets Jam run where GitHub and the trackers can't reach it,
such as a machine behind NAT:
the webhooks go to a small receiver at a well-known address,
which publishes them to a durable queue,
and Jam reads that queue over an outbound connection only.

## The bus

Jam publishes and consumes every signal through one interface, the **bus**
(`internal/signal`, `signal.Bus`).
The bus is a topic Jam publishes to
and a subscription Jam reads from,
opened by URL with `gocloud.dev/pubsub`:

* **No hub configured:** an in-memory topic (`mem://`).
  A signal Jam publishes reaches its own subscribers in-process.
* **A Google Cloud hub:** the in-memory topic, plus a Pub/Sub topic and this Jam's own subscription to it
  (`gcppubsub://`; setup in [jam-hub/gcp](../jam-hub/gcp.md)).
  A signal Jam publishes reaches its own subscribers in-process at once,
  exactly as with no hub,
  and also goes to Pub/Sub for any other Jam on the hub.
  What Jam reads from its subscription goes to its subscribers too,
  except a signal it published itself:
  Jam recognizes its own by `origin` ([the envelope](signal-format.md#the-envelope)) and acknowledges it unread.
  The receiver's webhooks arrive only this way.

Consumers see one interface either way;
the hub only adds the Pub/Sub half.
A Jam's own wakes and live refresh never wait on the network,
and keep working while the hub is down.
The format is in [signal-format](signal-format.md).

## What publishes a signal

| Source | Publishes when |
| - | - |
| `github` | the receiver, or Jam's own webhook route, verifies a GitHub webhook |
| `linear` | the receiver, or Jam's own webhook route, verifies a Linear webhook |
| `gitlab` | the receiver, or Jam's own webhook route, verifies a GitLab webhook (an issue, or a comment on one) |
| `intercom` | an append to the channel log succeeds (every writer: an agent's `send`, a relay, the user area, Jam's notices) |
| `studio` | anything a session's status card shows changes: its phase, its reported activity, its mission or focus, its open asks, its alarms, its previews, or its kept processes |
| `board` | a whiteboard changes |
| `unit` | an append to a unit's event stream succeeds ([work-unit-stream](work-unit-stream.md#the-store)) |
| `books` | a project's books, requests, or map change: an import (`book_import`), a `map_edit`, or a request's change, move, or apply ([books-lifecycle](books-lifecycle.md)) |

Session events (an agent's tool calls and text) are not signals:
they carry content and arrive many times a second,
so they stay on the in-process session-events hub
([session-events](session-events.md)).
The status strip's `presence` signal comes from them, and stays in-process too.

Jam's own webhook route, `POST /hooks/tracker/<connection>`,
publishes to the bus instead of nudging the polls directly,
so a Jam that tracker webhooks can reach
works the same with or without a hub
([webhooks](requisitioner.md#webhooks-and-the-backstop-poll)).

## What consumes a signal

| Consumer | Takes | Does |
| - | - | - |
| Tracker adapter | `github`, `linear`, `gitlab` on its connection | reads the tracker's changes at once ([import](tracker-adapters.md#import)) |
| Requisitioner | `unit` naming its project | makes a pass at once ([requisitioner](requisitioner.md#the-flow-per-poll)) |
| Tracker relay | `github`, `linear`, `gitlab` on its connection | reads the comment feed at once |
| PR watcher | `github` or `gitlab` naming a pull request it watches, or a CI signal on its head commit | reads that pull request at once ([PR watcher](pr-watcher.md#when-it-reads)) |
| Alarms | every source | an alarm whose `on` filter matches comes due at once, and Jam runs its gate ([alarm signals](alarms.md#alarm-signals-on)) |
| Wake-on engine | `intercom`, `studio` | runs its check about 200 ms later ([wake-on](wake-on.md)) |
| The app's live refresh | `intercom`, `studio`, `board`, `unit`, `books` | sends `changed`, `presence`, `board`, or `books` on `/app/user/events` ([refresh](intercom-ui.md#unread-and-refresh)) |
| Notify relay | `intercom` | publishes the recipient's `notify` event ([push-delivery](push-delivery.md)) |

A consumer never trusts a signal beyond "look now":
a forged or replayed signal costs one read, or one gate run, and nothing more.

## Delivery

* **At least once.**
  Jam acknowledges a signal once every consumer has taken it.
  A redelivered or duplicate signal repeats a read;
  consumers MUST be safe to run twice.
* **Not ordered.**
  A consumer MUST NOT depend on the order of signals.
* **Coalesced.**
  Each consumer coalesces a burst into one read,
  as the wake-on engine and the live refresh do today.
* **After a restart.**
  With a Google Cloud hub,
  the subscription keeps what arrived while Jam was down (up to its retention, 1 day),
  and Jam reads it on start.
  Every consumer also runs once on start,
  so nothing depends on that backlog.

## Backstops

Every consumer keeps a backstop that works with no signals at all,
so a hub that is down makes Jam slower,
never wrong:

* the tracker adapters, with their PR watchers, and the tracker relay read every `runtime.dispatch.backstop-interval` (default `10m`) while their connection's signals are healthy (a signal on it within the last `backstop-interval`); while they aren't, an adapter reads at its poll interval ([import](tracker-adapters.md#import)), and the tracker relay reads the comment feed every 15 s, as it does after a read that failed or while a rate limit is in force; the Requisitioner makes a pass every `poll-interval`, reading Jam's store;
* an alarm fires on its `schedule`;
* the wake-on engine sweeps every `runtime.wake.poll-interval`;
* the notify relay reads the log every 2 s;
* the app polls every 30 s.

## Config (`runtime.signal-hub`)

```yaml
runtime:
  signal-hub:
    topic: gcppubsub://projects/acme-jam/topics/jam-signals
    subscription: gcppubsub://projects/acme-jam/subscriptions/jam-main
    cred: jam-hub-reader   # optional: a Google service account key (JSON), demanded in credentials:
```

Omit the block for the in-memory bus.
Set `topic` and `subscription` together, or serve refuses to start
(`runtime.signal-hub: set topic and subscription`).
Without `cred`, Jam uses Application Default Credentials,
for example a VM's attached service account or Workload Identity;
a machine outside Google Cloud needs `cred`.
Serve resolves the credential when it starts the bus
and refuses to start if it can't;
it never logs the key.
The service account needs `roles/pubsub.publisher` on the topic
and `roles/pubsub.subscriber` on the subscription, and nothing else.
Each Jam MUST have its own subscription:
two Jams on one subscription would each miss half the signals.

## Health

Jam's status (`GET /admin/signal-hub` on the admin API) reports the bus as `memory`,
or, for a Google Cloud hub,
`healthy` (Jam is publishing and receiving without error)
or `failing`, with the last error.
While it is `failing` for longer than a minute,
Jam raises the `signal-hub:bus` condition
([monitoring](monitoring.md#v1-conditions)),
and the consumers of webhook signals fall back to their backstops;
Jam's own signals still reach its consumers in-process.
A connection's health is separate,
so a webhook that was never set up shows as `not heard from` on its own
(the Requisitioner's status, [webhooks](requisitioner.md#webhooks-and-the-backstop-poll)).

A publish that fails is logged and dropped,
and the writer carries on:
an append, a transition, or a webhook never fails because the hub did.

## Not yet

* **Several Jams on one hub** get every signal each (one subscription each),
  but the Requisitioner still runs on one Jam only;
  electing which one is a later decision.
* **Per-source topics or Pub/Sub filters**: one topic carries every source.
