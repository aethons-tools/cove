import { ActionIcon, Anchor, Badge, Button, Group, Indicator, Loader, Menu, Modal, Stack, Text } from "@mantine/core";
import { notifications } from "@mantine/notifications";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { Link } from "react-router";
import { apiPost, type ApiError } from "../api/client";
import type { SessionActionResult, SessionHead } from "../api/types";
import { copyText } from "../conversation/copy";
import { workPath, sessionPath } from "../paths";
import { PANE_TABS, TAB_LABEL, type PaneTab } from "./layout";
import { vscodeLink, vscodiumLink } from "./vscode";

type Action = "interrupt" | "compact" | "clear" | "release" | "restart" | "end" | "upgrade";
const STATE_COLOR: Record<string, string | undefined> = { wait: "yellow.8", dim: "dimmed" };

// confirmText is the question an ending (or forgetting) action asks first,
// as the old header's hx-confirm did; null = run at once. A Restart that
// moves the session to another manager says it drops its stored state
// (move: the head's warning, or the server's when the head was stale).
function confirmText(a: Action, h: SessionHead, move: string): string | null {
  switch (a) {
    case "clear": return "Clear this session's conversation? The agent keeps its files and memory but forgets the conversation.";
    case "release": return "Release this session? It ends now.";
    case "restart": return move
      ? `Restart ${h.label}? ${move}`
      : `Restart ${h.label}? Its studio restarts; the session and its work are kept.`;
    case "end": return `End ${h.label}? It ends now, for good.`;
    case "upgrade": return `Upgrade ${h.label} to the current image?`;
    default: return null;
  }
}
const actionLabel = (a: Action) => a[0]!.toUpperCase() + a.slice(1);

// SessionHeader is a session's header: who it is, what it's doing, what it
// costs, its pane's tabs (when onTab is given), and its actions; linked makes
// the name a link to the session view, and a ticket opens its unit of work's
// page. The server re-checks every action; a refusal shows its message. A
// Restart says it accepts a move it warned of; one the server finds would
// move, unwarned (a stale head), asks again with the server's warning.
export function SessionHeader({ head: h, tab, onTab, linked }: { head: SessionHead; tab?: PaneTab | null; onTab?: (t: PaneTab) => void; linked?: boolean }) {
  const client = useQueryClient();
  const [asking, setAsking] = useState<Action | null>(null);
  const [moveWarning, setMoveWarning] = useState<string | null>(null);
  const move = moveWarning ?? h.restartWarning;
  // move: a Restart accepting the move it warned of.
  const run = useMutation<SessionActionResult | undefined, ApiError, { a: Action; move?: boolean }>({
    mutationFn: ({ a, move }) => apiPost<SessionActionResult | undefined>(`sessions/${encodeURIComponent(h.id)}/${a}`, move ? { move } : {}),
    onSuccess: (res) => {
      if (res?.warning) notifications.show({ color: "yellow", message: res.warning });
      // An ended session's head now 404s: the view drops it.
      for (const key of ["session", "rail", "conversation", "presence"]) void client.invalidateQueries({ queryKey: [key] });
    },
    onError: (e, { a }) => {
      if (a === "restart" && e.code === "would_move") {
        setMoveWarning(e.message);
        setAsking("restart");
        void client.invalidateQueries({ queryKey: ["session"] });
        return;
      }
      notifications.show({ color: "red", message: e.message });
    },
  });
  const press = (a: Action) => (confirmText(a, h, move) ? setAsking(a) : run.mutate({ a }));
  const close = () => { setAsking(null); setMoveWarning(null); };
  const tabs = PANE_TABS;
  const menu = h.ops || h.canRelease || h.canRestart || h.canEnd || h.canUpgrade;
  // A stale image highlights Upgrade, and dots the ⋯ menu that holds it.
  const stale = h.canUpgrade && h.imageStale;
  return (
    <Group component="section" aria-label="Session" gap="md" px="sm" py={6} wrap="wrap"
      style={{ borderBottom: "1px solid var(--mantine-color-default-border)" }}>
      <Stack gap={0} maw={360}>
        <Group gap={6} wrap="nowrap">
          {linked
            ? <Anchor component={Link} to={sessionPath(h.id, h.short_id)} fw={700} size="sm" c="inherit" underline="hover">{h.label}</Anchor>
            : <Text fw={700} size="sm">{h.label}</Text>}
          <Badge size="xs" variant="light">{h.kind}</Badge>
          {h.ticket && <Badge component={Link} to={workPath(h.ticket)} size="xs" variant="outline" style={{ cursor: "pointer" }}
            title="Open the unit of work's page">{h.ticket}</Badge>}
        </Group>
        <Text size="xs" c="dimmed">{h.role} · {h.project}{h.owner && ` · for ${h.owner}`}</Text>
        {h.mission && <Text size="xs" truncate="end" title={h.mission}>{h.mission}</Text>}
      </Stack>
      <Group gap={4} wrap="nowrap">
        <Text size="sm" c={STATE_COLOR[h.state.class]}>{h.state.text}{h.state.tool && <> <b>{h.state.tool}</b></>}</Text>
        {h.state.class === "busy" && <Loader type="dots" size="xs" aria-hidden />}
        {h.since && <Text size="xs" c="dimmed">· {h.since}</Text>}
        {h.openAsks > 0 && <Badge size="xs" color="yellow" title="open asks">?{h.openAsks}</Badge>}
      </Group>
      {h.cost && <Text size="sm" title={h.tokens}>{h.cost} <Text span size="xs" c="dimmed">· this turn {h.turnCost}</Text></Text>}
      {h.context && <Text size="xs" c="dimmed" title={h.contextTip}>{h.context}</Text>}
      {h.uptime && <Text size="xs" c="dimmed" title="since it started">up {h.uptime}</Text>}
      <Group gap={4} ml="auto" wrap="nowrap">
        {onTab && <Group gap={2} role="tablist" aria-label="Session pane">
          {tabs.map((t) => (
            <Button key={t} size="compact-xs" role="tab" data-tab={t} aria-selected={tab === t} aria-controls="session-pane-body"
              variant={tab === t ? "light" : "subtle"} onClick={() => onTab(t)}>{TAB_LABEL[t]}</Button>
          ))}
        </Group>}
        {h.ssh && <Button size="compact-xs" variant="default" title={h.ssh}
          onClick={() => void copyText(h.ssh).then((ok) => notifications.show({ message: ok ? "Copied the SSH command" : "Couldn't copy; the command is in the button's tooltip" }))}>Copy SSH</Button>}
        {h.ssh && <Button component="a" href={vscodeLink(h.id)} size="compact-xs" variant="default"
          title="Open this session's studio in VS Code (needs the Jam extension)">Open in VS Code</Button>}
        {h.ssh && <Button component="a" href={vscodiumLink(h.id)} size="compact-xs" variant="default"
          title="Open this session's studio in VSCodium (needs the Jam extension)">Open in VSCodium</Button>}
        {h.ops && <Button size="compact-xs" variant="default" title="Stop the agent's current turn" disabled={!h.canInterrupt}
          loading={run.isPending && run.variables?.a === "interrupt"} onClick={() => press("interrupt")}>Interrupt</Button>}
        {menu && (
          <Indicator disabled={!stale} color="yellow" size={8} offset={4}>
            <Menu position="bottom-end">
              <Menu.Target><ActionIcon variant="subtle" aria-label="More actions" title={stale ? "Its image is stale: Upgrade moves it to the current one" : undefined}>⋯</ActionIcon></Menu.Target>
              <Menu.Dropdown>
                {h.ops && <Menu.Item disabled={!h.canCompact} onClick={() => press("compact")}>Compact</Menu.Item>}
                {h.ops && <Menu.Item disabled={!h.canClear} onClick={() => press("clear")}>Clear</Menu.Item>}
                {h.canRelease && <Menu.Item onClick={() => press("release")}>Release</Menu.Item>}
                {h.canRestart && <Menu.Item onClick={() => press("restart")}>Restart</Menu.Item>}
                {h.canEnd && <Menu.Item onClick={() => press("end")}>End</Menu.Item>}
                {h.canUpgrade && <Menu.Item onClick={() => press("upgrade")} color={stale ? "yellow.8" : undefined}
                  title={stale ? "Its image is stale" : undefined} data-stale={stale || undefined}
                  rightSection={h.upgradeState && <Text size="xs" c="dimmed">{h.upgradeState}</Text>}>Upgrade</Menu.Item>}
              </Menu.Dropdown>
            </Menu>
          </Indicator>
        )}
      </Group>
      <Modal opened={asking !== null} onClose={close} title="Confirm" size="sm">
        {asking && (
          <Stack>
            <Text size="sm">{confirmText(asking, h, move)}</Text>
            <Group justify="flex-end">
              <Button variant="default" onClick={close}>Cancel</Button>
              <Button color={asking === "release" || asking === "restart" || asking === "end" ? "red" : undefined}
                onClick={() => { run.mutate({ a: asking, move: asking === "restart" && !!move }); close(); }}>{actionLabel(asking)}</Button>
            </Group>
          </Stack>
        )}
      </Modal>
    </Group>
  );
}
