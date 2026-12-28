import { Anchor, Badge, Button, Group, Loader, Menu, Stack, Tabs, Text, Title } from "@mantine/core";
import { useDisclosure, useMediaQuery } from "@mantine/hooks";
import { notifications } from "@mantine/notifications";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { useLocation } from "react-router";
import { apiGet, apiPost, POLL_MS, type ApiError } from "../api/client";
import type { Conversation, WorkMove, WorkUnit } from "../api/types";
import { ConversationActions } from "../conversation/ConversationHeader";
import { ConversationView } from "../conversation/ConversationView";
import { Problem } from "../Problem";
import { useRail } from "../rail/useRail";
import { NotFound } from "../routes/NotFound";
import { NARROW } from "../session/layout";
import { EditItem } from "./EditItem";
import { ItemPanel, UNIT_STATUS_COLOR, WorkPanel } from "./WorkPanel";

// useWork is GET api/work/{key}: the unit of work's record.
export const useWork = (key: string) => useQuery<WorkUnit, ApiError>({
  queryKey: ["work", key],
  queryFn: () => apiGet<WorkUnit>(`work/${encodeURIComponent(key)}`),
  refetchInterval: POLL_MS,
});

// WorkPage is a unit of work's page (/app/user/w/<key>,
// manual concepts/work.md#seeing-the-work): its header, its work log with
// a composer posting to it (with no log yet, a note saying so), and the panel of its item, agents and pull
// requests, which Hide folds away. On a narrow screen the log, the item, and
// the agents and pull requests are three tabs. A unit the viewer may not
// read is not found.
export function WorkPage({ unitKey }: { unitKey: string }) {
  const q = useWork(unitKey);
  const rail = useRail();
  const here = useLocation();
  const narrow = useMediaQuery(NARROW) ?? false;
  const [tab, setTab] = useState<string | null>("log");
  const [open, setOpen] = useState(true);
  const client = useQueryClient();
  // took is a write's answer: the unit as it left it.
  const took = (u: WorkUnit) => client.setQueryData(["work", unitKey], u);
  if (q.isPending) return <Loader m="md" size="sm" />;
  if (!q.data) return q.error?.status === 404 ? <NotFound /> : <Problem error={q.error!} here={here.pathname + here.search} />;
  const u = q.data;
  // The current worker's status is the rail's (a unit's record has none).
  const row = rail.data?.work.find((w) => w.key === u.key);
  const item = <ItemPanel unit={u} />;
  const panel = <WorkPanel unit={u} status={row?.worker} />;
  // page is the page around the log pane, under a header with c's actions.
  const page = (log: ReactNode, c?: Conversation) => (
    <Stack gap={0} h="calc(100dvh - var(--app-shell-header-height, 0px) - 2 * var(--app-shell-padding, 0px))">
      <WorkHeader u={u} c={c} took={took} />
      {narrow
        ? (
          <Tabs value={tab} onChange={setTab} flex={1} mih={0} display="flex" style={{ flexDirection: "column" }}>
            <Tabs.List grow>
              <Tabs.Tab value="log">Log</Tabs.Tab>
              <Tabs.Tab value="item">Item</Tabs.Tab>
              <Tabs.Tab value="panel">Agents &amp; pull requests</Tabs.Tab>
            </Tabs.List>
            {tab === "log" && <Stack gap={0} flex={1} mih={0}>{log}</Stack>}
            {tab === "item" && <Stack component="aside" aria-label="Item" gap={0} p="sm" style={{ overflow: "auto" }}>{item}</Stack>}
            {tab === "panel" && <Stack component="aside" aria-label="Agents and pull requests" gap={0} p="sm" style={{ overflow: "auto" }}>{panel}</Stack>}
          </Tabs>
        )
        : (
          <Group gap={0} flex={1} mih={0} wrap="nowrap" align="stretch">
            <Stack gap={0} flex={1} miw={0}>{log}</Stack>
            <Stack component="aside" aria-label="Item, agents and pull requests" gap={0} px="sm" py={6} w={open ? 320 : 40}
              style={{ flex: "none", overflow: "auto", borderLeft: "1px solid var(--mantine-color-default-border)" }}>
              {open
                ? <>
                    <Anchor component="button" size="sm" c="dimmed" ta="left" onClick={() => setOpen(false)} title="Hide the panel"><span aria-hidden>⟩ </span>Hide</Anchor>
                    {item}
                    {panel}
                  </>
                : <Anchor component="button" size="sm" c="dimmed" onClick={() => setOpen(true)} aria-label="Show the panel" title="Show the panel">⟨</Anchor>}
            </Stack>
          </Group>
        )}
    </Stack>
  );
  // A unit has no work log until something posts to it (a new item has none).
  if (!u.log) return page(<Text c="dimmed" size="sm" p="md">No work log yet.</Text>);
  return <ConversationView id={u.log} withSession={false} frame={(c, log) => page(log, c)} />;
}

// STATE_COLOR is a unit state's chip colour.
const STATE_COLOR: Record<string, string> = { "in-progress": "green", "in-review": "blue", "needs-input": "orange", blocked: "red", done: "violet" };

// trackerName is the tracker an issue URL is on, for the header's link.
export function trackerName(url: string): string {
  try {
    const host = new URL(url).hostname;
    if (host.endsWith("linear.app")) return "Linear";
    if (host.endsWith("github.com")) return "GitHub";
    return host;
  } catch {
    return "Tracker";
  }
}

// UNIT_STATUSES are the statuses a unit of Jam's own moves to: keep them
// in step with jam.UnitStatuses (internal/jam/units.go).
const UNIT_STATUSES = ["backlog", "todo", "in-progress", "in-review", "needs-input", "blocked", "done", "canceled"];

// WorkHeader is the page's header: the unit's key and title (linked to its
// issue, for a unit its tracker backs); for a unit of Jam's own, its status
// as a menu that moves it (item_move) and Edit; its state; the tracker's
// issue, for a unit its tracker backs or one imported from it; and the
// actions of its log c, when it has one (Join, Leave, Call in). took has a
// write's answer.
function WorkHeader({ u, c, took }: { u: WorkUnit; c?: Conversation; took: (u: WorkUnit) => void }) {
  const [editing, edit] = useDisclosure(false);
  const issue = (text: string, fw?: number) => (u.url
    ? <Anchor href={u.url} target="_blank" rel="noreferrer" c="inherit" underline="hover" fw={fw} title="Open the issue on the tracker">{text}</Anchor>
    : <Text span fw={fw} inherit>{text}</Text>);
  const tracker = u.url || u.imported?.url || "";
  return (
    <Group component="header" aria-label="Unit of work" justify="space-between" gap="sm" px="sm" py="xs" wrap="wrap"
      style={{ borderBottom: "1px solid var(--mantine-color-default-border)" }}>
      <Title order={2} size="h4" fw={400} style={{ flex: 1, minWidth: 0 }}>
        {issue(u.key, 700)}{u.title && <> {issue(u.title)}</>}
      </Title>
      <Group gap="xs" wrap="nowrap">
        {u.own && <StatusMenu u={u} took={took} />}
        {u.state && <Badge variant="light" tt="none" color={STATE_COLOR[u.state] ?? "gray"}>{u.state.replace("-", " ")}</Badge>}
        {tracker && (
          <Anchor href={tracker} target="_blank" rel="noreferrer" size="xs" c="dimmed"
            title={u.url ? "Open the issue on the tracker" : "Open the issue it came from, for its history"}>{trackerName(tracker)} ↗</Anchor>
        )}
        {u.own && <Button size="compact-xs" variant="default" onClick={edit.open}>Edit</Button>}
        {c && <ConversationActions c={c} />}
      </Group>
      {u.own && <EditItem unit={u} project={u.project} opened={editing} onClose={edit.close} onSaved={took} />}
    </Group>
  );
}

// StatusMenu is a unit's status as a menu: picking another moves it there.
function StatusMenu({ u, took }: { u: WorkUnit; took: (u: WorkUnit) => void }) {
  const [busy, setBusy] = useState(false);
  const move = async (status: string) => {
    if (status === u.status) return;
    setBusy(true);
    try {
      const req: WorkMove = { status };
      took(await apiPost<WorkUnit>(`work/${encodeURIComponent(u.key)}/status`, req));
    } catch (e) {
      notifications.show({ color: "red", message: (e as ApiError).message });
    } finally {
      setBusy(false);
    }
  };
  return (
    <Menu position="bottom-end" withinPortal>
      <Menu.Target>
        <Button size="compact-xs" variant="light" color={UNIT_STATUS_COLOR[u.status] ?? "gray"} loading={busy}
          aria-label={`Status: ${u.status.replace("-", " ")}`} rightSection={<span aria-hidden>▾</span>}>
          {u.status.replace("-", " ")}
        </Button>
      </Menu.Target>
      <Menu.Dropdown aria-label="Move to">
        {UNIT_STATUSES.map((st) => (
          <Menu.Item key={st} onClick={() => void move(st)} disabled={st === u.status}>{st.replace("-", " ")}</Menu.Item>
        ))}
      </Menu.Dropdown>
    </Menu>
  );
}
