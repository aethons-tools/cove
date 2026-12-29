import { Group, Loader, Stack, Text } from "@mantine/core";
import { useQueryClient, type InfiniteData, type QueryClient } from "@tanstack/react-query";
import { useEffect, useState, useSyncExternalStore, type ComponentType, type ReactNode } from "react";
import type { DockviewApi } from "dockview-react";
import type { Conversation } from "../api/types";
import { useDock } from "../dock/Dock";
import { activated, emptyFollow, removed, type Follow } from "../dock/follow";
import { panelId, parsePanelId, type PanelProps } from "../dock/panels";
import { SessionActivity } from "./SessionPage";
import { SessionHeader } from "./SessionHeader";
import { PaneBox, useLiveHead } from "./SessionView";
import { useSessionHead } from "./useSession";
import { PANE_TABS, TAB_LABEL, type PaneTab } from "./layout";

// The session view's panels in the dock (the architecture book's
// member-tabs.md, Panels), which dock.tsx loads: session, a session's header and activity; and
// thinking, previews, artifacts and status, each a tab of the narrow
// layout's session pane (SessionView), which follow the session panel, or
// the conversation panel that is a session's home, that was active last.

const border = "1px solid var(--mantine-color-default-border)";

// seed is the follow of the dock as it is, for a panel that mounts after
// the dock's panels were active: the active panel, then the visible ones,
// then the rest.
function seed(api: DockviewApi | null): Follow {
  if (!api) return emptyFollow;
  const ids = [
    ...(api.activePanel ? [api.activePanel.id] : []),
    ...api.panels.filter((p) => p.api.isVisible).map((p) => p.id),
    ...api.panels.map((p) => p.id),
  ];
  return { ...emptyFollow, recent: ids.filter((id, i) => ids.indexOf(id) === i) };
}

// useFollow is the dock's follow, live (a panel draws once the dock has
// its api): each change of the active panel, a
// removed panel, or the layout (a group's tab switch) draws again.
function useFollow(api: DockviewApi | null): Follow {
  const [f, setF] = useState(() => seed(api));
  const [, setTick] = useState(0);
  useEffect(() => {
    if (!api) return;
    const subs = [
      api.onDidActivePanelChange((e) => {
        if (e.panel) {
          const id = e.panel.id;
          setF((f) => activated(f, id));
        }
        setTick((n) => n + 1);
      }),
      // A move removes a panel and adds it back: only one gone for good
      // counts.
      api.onDidRemovePanel((p) => queueMicrotask(() => { if (!api.getPanel(p.id)) setF((f) => removed(f, p.id, false)); })),
      api.onDidLayoutChange(() => setTick((n) => n + 1)),
    ];
    return () => { for (const s of subs) s.dispose(); };
  }, [api]);
  return f;
}

// followedKey is "<panel>\n<session>" for the panel the session's tabs
// follow: the last active session panel, or conversation panel whose
// conversation (as loaded) is a session's home; "" for none.
function followedKey(client: QueryClient, recent: string[]): string {
  for (const id of recent) {
    const ref = parsePanelId(id);
    if (ref?.kind === "session" && ref.param) return `${id}\n${ref.param}`;
    if (ref?.kind === "conversation" && ref.param) {
      const sid = client.getQueryData<InfiniteData<Conversation>>(["conversation", ref.param])?.pages[0]?.session;
      if (sid) return `${id}\n${sid}`;
    }
  }
  return "";
}

export interface Followed { panel: string; sid: string }

// useFollowed is the panel the session's tabs follow and its session; null
// for none.
export function useFollowed(): Followed | null {
  const { api } = useDock();
  const f = useFollow(api);
  const client = useQueryClient();
  const key = useSyncExternalStore((cb) => client.getQueryCache().subscribe(cb), () => followedKey(client, f.recent));
  if (!key) return null;
  const [panel, sid] = key.split("\n") as [string, string];
  return { panel, sid };
}

// DockSessionView is SessionView in the dock: the header of session sid
// (when it has one and lives), whose tabs open the session's panels, then
// header and children. panel is the id of the panel it's in, which the
// tabs make the session's panels follow.
export function DockSessionView({ sid, panel, header, children }: {
  sid: string | null; panel: string; header: ReactNode; children: ReactNode;
}) {
  const h = useLiveHead(sid);
  const dock = useDock();
  const followed = useFollowed();
  const shown = PANE_TABS.find((t) => dock.api?.getPanel(t)?.api.isVisible);
  const tab = followed?.panel === panel ? shown ?? null : null;
  const onTab = (t: PaneTab) => {
    dock.api?.getPanel(panel)?.api.setActive();
    dock.open(t);
  };
  return (
    <>
      {h && <SessionHeader key={h.id} head={h} tab={tab} onTab={onTab} linked={header != null} />}
      {header}
      <div style={{ flex: 1, minWidth: 0, minHeight: 0, display: "flex", flexDirection: "column" }}>{children}</div>
    </>
  );
}

// SessionPanel is the session panel: the session's header and activity.
export function SessionPanel({ param }: PanelProps) {
  if (!param) return null;
  return (
    <SessionActivity id={param} h="100%" frame={(_, body) => (
      <DockSessionView sid={param} panel={panelId("session", param)} header={null}>{body}</DockSessionView>
    )} />
  );
}

// Follower is the panel of one of the session's tabs, for the session it
// follows.
function Follower({ tab }: { tab: PaneTab }) {
  const followed = useFollowed();
  if (!followed) {
    return <Text size="sm" c="dimmed" p="sm">Open a session, or its conversation, to see its {TAB_LABEL[tab].toLowerCase()}.</Text>;
  }
  return <FollowedTab key={followed.sid} {...followed} tab={tab} />;
}

function FollowedTab({ panel, sid, tab }: Followed & { tab: PaneTab }) {
  const q = useSessionHead(sid);
  const h = useLiveHead(sid);
  const dock = useDock();
  if (!h) return q.isPending ? <Loader size="sm" m="sm" /> : <Text size="sm" c="dimmed" p="sm">That session has ended.</Text>;
  // An ask is in the leader's activity or conversation: bring it forward.
  const onAsk = (ask: string) => {
    dock.api?.getPanel(panel)?.api.setActive();
    document.getElementById(`ask-${ask}`)?.scrollIntoView({ behavior: "smooth", block: "center" });
  };
  return (
    <Stack gap={0} h="100%">
      <Group gap={6} px="sm" py={6} style={{ borderBottom: border }}>
        <Text fw={700} size="sm" truncate="end">{h.label}</Text>
      </Group>
      <PaneBox sid={h.id} tab={tab} busy={h.state.class === "busy"} onAsk={onAsk} />
    </Stack>
  );
}

const follower = (tab: PaneTab) => {
  const Panel: ComponentType<PanelProps> = () => <Follower tab={tab} />;
  Panel.displayName = `${TAB_LABEL[tab]}Panel`;
  return Panel;
};

export const ThinkingPanel = follower("thinking");
export const PreviewsPanel = follower("previews");
export const ArtifactsPanel = follower("artifacts");
export const StatusPanel = follower("status");
