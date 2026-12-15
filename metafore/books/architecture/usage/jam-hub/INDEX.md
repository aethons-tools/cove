---
summary: Section index for `jam-hub`, the stateless receiver on Cloud Run that checks GitHub and Linear webhooks, reduces each to a signal, and publishes it to a Jam's signal hub.
read_when: You are deploying, configuring, or debugging `jam-hub`, and need the map of its docs.
owns: the map of the `jam-hub` docs
prereqs: ../jam/signal-index.md for the signal hub as a whole
tier: section
updated: 2026-12-04
---
# `jam-hub`—the signal hub's webhook receiver

`jam-hub` is released with `jam`, as the `ghcr.io/aethons-tools/jam-hub` image.
It runs on Cloud Run, where GitHub and Linear can reach it when they can't reach Jam.
Its command syntax is in the manual (`metafore/books/help/commands/jam-hub/command-syntax.md`).
The bus it publishes to and the signals it sends are in the `jam` section: [](../jam/signal-index.md).

| Doc | Read when |
| --- | --- |
| [receiver](receiver.md) | You are configuring or debugging the receiver: its routes, its answers, and its environment. |
| [Google Cloud setup](gcp.md) | You are setting up, moving, or tearing down a Jam's signal hub on Google Cloud, or rotating a webhook secret or the Jam's key. |
