---
summary: A StudioKit's `mcp-servers` field — extra MCP servers for a session's agent beside the reserved `messaging` server, their shape, the env-reference rule for headers, egress, and how they reach the agent.
read_when: You are giving a kit's sessions extra MCP servers, a kit's `mcp-servers` entry was refused, or a kit's MCP server did not load in a session.
owns: the StudioKit `mcp-servers` field — its shape, the reserved `messaging` name, the no-secret-values rule, egress, and its build-time delivery
prereqs: kits.md for the StudioKit
tier: leaf
updated: 2026-11-13
---

# Kit MCP servers (`mcp-servers`, COV-240)

A kit's `mcp-servers` field (in its [`kit.yml`](kits.md#the-studiokit)) gives its sessions' agent extra MCP servers. It is a map of server name → `{type, url, headers}` (`type: http`) or
`{type, command, args}` (`type: stdio`)—Claude Code's `--mcp-config` entry
shape. Before the agent's first turn, jam-studio-agent's `claude` harness generates **one** config holding
the cove's own **`messaging`** server (`jam-studio-agent mcp`, the
[intercom](intercom.md#delivery-to-the-agent)) plus these, and runs `claude` with
`--strict-mcp-config`, so exactly messaging + the kit's servers load.

* **`messaging` is reserved**—a kit can neither declare nor override it.
* **No secret values.** Every header value must be an environment reference `${VAR}`,
  optionally after one scheme word (`Bearer ${VAR}`); a literal is rejected
  when the version is stored (and again by the harness). Claude Code expands `${VAR}` from the
  agent's environment at start; a server whose variable is unset fails to load
  without affecting the others. (Per-demand `secrets` injection is not wired yet—
  see the table—so today a variable must come from the image or connector.)
* **Egress is separate:** an `http` server's host must also be in `egress`.
* **Delivery:** `mcp-servers` is baked (non-secret JSON) into the image at
  `/etc/jam/mcp-servers.json`, the same build-time path as the egress lists,
  so it is **build-affecting** (part of the build-digest). jam-studio-agent refuses to
  start the agent if that file is missing or the generated config can't be written.
