---
conventions: []
---
# `jam-hub`

`jam-hub` receives webhooks from GitHub and Linear for a Jam that those services can't reach directly.
It checks each webhook, turns it into a short message about what changed, and passes that message on to your Jam.
It runs on Google Cloud Run and keeps no data of its own.

You deploy `jam-hub` once, when you set up a Jam's signal hub,
and you change it only to add a source or to rotate a webhook secret.

For how it starts, see [](command-syntax.md).

:::internal

**Notes for the team**

The Google Cloud setup and the receiver's environment are in the architecture book's `jam-hub` section (`usage/jam-hub/`).

:::
