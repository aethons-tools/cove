---
summary: Section index for `jam-studio-agent`, the process in every managed studio that holds the studio's Attach stream to Jam, runs the agent in episodes, and serves the agent's `messaging` MCP tools.
read_when: You are configuring or debugging the Jam side of a running studio and need the map of the `jam-studio-agent` docs.
owns: the map of the `jam-studio-agent` docs
prereqs: none
tier: section
updated: 2026-12-04
---
# `jam-studio-agent`—the process in a studio

`jam-studio-agent` ships in every studio image.
A studio's launcher starts it, and it reads its configuration from the environment.
Nobody runs it by hand.
Its two forms, `jam-studio-agent` and `jam-studio-agent mcp`, are in the manual (`metafore/books/help/commands/jam-studio-agent/command-syntax.md`).

| Doc | Read when |
| --- | --- |
| [attach](attach.md) | You are configuring or debugging `jam-studio-agent`, or need how an agent episode is run, woken, interrupted, compacted, or cleared. |
| [open-episode](open-episode.md) | You need why an agent's process stays alive between turns, or what closes it. |

The `messaging` MCP tools that `jam-studio-agent mcp` serves are part of the intercom, in the `jam` section: [](../jam/comms-index.md).
