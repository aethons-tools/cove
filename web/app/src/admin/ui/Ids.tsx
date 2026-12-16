import { Anchor, Button, CopyButton, Group, Text } from "@mantine/core";
import type { ReactNode } from "react";
import { Link } from "react-router";
import { nodeHref } from "../paths";

const enc = encodeURIComponent;

// CopyId copies a thing's full id: the console shows names and short ids, and
// the full id only behind this button (ids.md#names-on-screen).
export function CopyId({ id }: { id: string }) {
  return (
    <CopyButton value={id}>
      {({ copied, copy }) => <Button size="compact-xs" variant="default" title={id} onClick={copy}>{copied ? "Copied" : "Copy id"}</Button>}
    </CopyButton>
  );
}

// AgentName is an agent's row cell: its name linking its page, with its short
// id beside it; an agent without a name is shown by its short id, and one
// without a short id (an enrolled identity) by its id.
export function AgentName({ a, children }: { a: { id: string; shortId: string; name: string }; children?: ReactNode }) {
  const short = a.shortId || a.id;
  return (
    <Group gap={6} wrap="nowrap">
      <Anchor component={Link} to={nodeHref("agents/" + enc(a.id))} fw={600} ff="monospace" size="sm">{a.name || short}</Anchor>
      {a.name && <Text size="xs" c="dimmed" ff="monospace">{short}</Text>}
      {children}
    </Group>
  );
}
