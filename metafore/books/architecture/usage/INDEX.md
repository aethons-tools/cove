---
summary: Section index for the usage and reference docs of the executables this repo ships—one section per executable (`jam`, `jam-studio-agent`, `jam-colima`, `jam-hub`) and one for the build tools.
read_when: "You need how one of the executables works: its configuration, its I/O contract, or its implementation."
owns: the map of the per-executable sections
prereqs: none—see OVERVIEW for what the project is
tier: section
updated: 2026-12-10
---
# Usage reference

Each executable has a section about how it works.
The command syntax of each executable is in the manual's **Command-line tools** part (`metafore/books/help/commands/`).
For _why_ it is built this way, see [](../OVERVIEW.md).

| Section | What it covers | Read when |
| --- | --- | --- |
| [jam/](jam/INDEX.md) | The Jam service and its command line: running it (`serve`, the broker, destinations, TLS), signing operators in, the roster, the kit registry, studios, the Requisitioner, the intercom, and the signal hub. | You are running or administering a Jam. |
| [jam-studio-agent/](jam-studio-agent/INDEX.md) | The process in every studio: the Attach stream, agent episodes, and the `messaging` MCP server. | You are configuring or debugging the Jam side of a running studio. |
| [jam-colima/](jam-colima/INDEX.md) | The Studio Manager for a Colima host: install, config, capacity, disk cleanup, Docker inside studios, and the live test. | You are setting up, running, or debugging a Studio Manager host. |
| [jam-hub/](jam-hub/INDEX.md) | The signal hub's webhook receiver on Cloud Run, and setting up the hub on Google Cloud. | You are deploying or debugging the receiver. |
| [build-tools/](build-tools/INDEX.md) | `adopt-base`, `gen-blessed`, and `gen-icons`. | You are building or releasing Jam. |
