---
summary: Section index for the signal hub docs — the bus every "something changed" signal takes, the signal format and the `jam-hub` receiver, and setting the hub up on Google Cloud.
read_when: You are running Jam where GitHub or a tracker can't reach it, setting up the signal hub's receiver, or working on how signals reach Jam's consumers, and need the map of the signal hub docs.
owns: the map of the signal hub docs
prereqs: INDEX.md for the rest of the jam operator docs
tier: section
updated: 2026-12-09
---
# The signal hub—section index

Webhooks and Jam's own changes reach Jam's consumers as **signals**, through one bus.
The `jam-hub` receiver publishes GitHub, Linear and GitLab webhooks to the hub,
and Jam's own tracker webhook route publishes them to the bus;
each Requisitioner and tracker relay takes them from there
([webhooks](requisitioner.md#webhooks-and-the-backstop-poll)).
Jam's own changes reach its consumers on the same bus.
Why it's built on Google Cloud Pub/Sub: [ADR 0002](../../decisions/0002-signal-hub.md).

| Doc | Read when |
| --- | --- |
| [signal-hub.md](signal-hub.md) | You are running Jam where GitHub or a tracker can't reach it, setting up or debugging the signal hub, changing a component that publishes or consumes signals, or asking why an alarm, a wake, the live refresh, a notify event, or a dispatch was slow. |
| [signal-format.md](signal-format.md) | You are publishing or consuming a signal, writing an alarm's `on` filter, or changing how a webhook becomes a signal. |
| [receiver.md](../jam-hub/receiver.md) | You are building, deploying, or debugging the `jam-hub` receiver, or adding a source to it. |
| [gcp.md](../jam-hub/gcp.md) | You are setting up, moving, or tearing down a Jam's signal hub on Google Cloud, adding a source to it, or rotating a webhook secret or the Jam's key. |
