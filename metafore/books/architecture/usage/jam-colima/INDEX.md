---
summary: Section index for `jam-colima`, the Studio Manager that runs on a Colima host, dials Jam, and raises and tends studios in the host's Colima VM.
read_when: You are setting up, running, or debugging a Studio Manager host and need the map of the `jam-colima` docs.
owns: the map of the `jam-colima` docs
prereqs: none
tier: section
updated: 2026-12-04
---
# `jam-colima`—the Studio Manager for a Colima host

`jam-colima` runs on each host that holds studios.
`install.sh` and `jam update` install it next to `jam`.
Its command syntax is in the manual (`metafore/books/help/commands/jam-colima/command-syntax.md`).
On the Jam side, you register a manager with `jam manager`: see [](../jam/studio-managers.md).

| Doc | Read when |
| --- | --- |
| [host](host.md) | You are installing, configuring, or running `jam-colima` on a host, or debugging why it doesn't connect, declines raises, or cleans up images. |
| [docker-in-sandbox](docker-in-sandbox.md) | You are turning on Docker inside studios, installing Sysbox in the Colima VM, allow-listing a registry, or debugging a nested container's network. |
| [live-test](live-test.md) | You are validating a new Studio Manager build or host end to end. |
