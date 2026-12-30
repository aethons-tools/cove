import { Loader, Stack, Text } from "@mantine/core";
import { lazy, Suspense, useEffect, useMemo } from "react";
import { useDock } from "../dock/Dock";
import { leaderOf, type Follow } from "../dock/follow";
import { panelId, parsePanelId, type Kind, type PanelProps } from "../dock/panels";
import { ConversationHeader } from "../conversation/ConversationHeader";
import { useConversation } from "../conversation/useConversation";
import { Seen } from "../conversation/seen";
import { usePanelSeen } from "../dock/DockRoute";
import { ConversationPane } from "../panes/ConversationPane";
import { SessionInfoCards } from "../panes/SessionInfo";
import { Rail } from "./Rail";
import type { RailOpen } from "./open";

// The rail's panels in the dock (the architecture book's member-tabs.md,
// Panels): the rail, one conversation per panel, and Session info, which
// follows the last active conversation.

// DockSessionView is the session's header in the dock, whose tabs open the
// session's panels. It loads with the session's panels (session/dock.tsx):
// a static import would be a cycle.
const DockSessionView = lazy(() => import("../session/DockPanels").then((m) => ({ default: m.DockSessionView })));

// lastOf is the param of the last active panel of kind (the dock's follow
// state).
const lastOf = (f: Follow, kind: Kind) => {
  for (const id of f.recent) {
    const p = parsePanelId(id);
    if (p?.kind === kind) return p.param;
  }
  return undefined;
};

// RailPanel is the rail, whose rows and cards open their conversation's or
// session's panel, marking the last active ones.
export function RailPanel() {
  const { open, follow: f } = useDock();
  const opener = useMemo<RailOpen>(() => ({
    conversation: (id) => open("conversation", id),
    session: (id) => open("session", id),
  }), [open]);
  return (
    <div style={{ height: "100%", overflowY: "auto" }}>
      <Rail open={opener} active={lastOf(f, "conversation")} activeSession={lastOf(f, "session")} />
    </div>
  );
}

// ConversationPanel is one channel's conversation, under the session's
// header when it's a session's home; the session pane's tabs are panels of
// their own. Behind another tab, it isn't seen: it doesn't mark itself
// read. A work log opens with its unit, in the work-item panel, as its
// route redirects there.
export function ConversationPanel({ param = "" }: PanelProps) {
  const { open, api } = useDock();
  const seen = usePanelSeen(panelId("conversation", param));
  const c = useConversation(param).data?.pages[0];
  const unit = c?.kind === "work" ? c.label : undefined;
  useEffect(() => {
    if (!unit) return;
    open("work-item", unit);
    api?.getPanel(panelId("conversation", param))?.api.close();
  }, [unit, param, open, api]);
  if (unit) return null;
  return (
    <Seen value={seen}>
      <Stack gap={0} h="100%">
        <ConversationPane channel={param} frame={(c, log) => (
          <Suspense fallback={<Loader size="sm" m="sm" />}>
            <DockSessionView sid={c.session || null} panel={panelId("conversation", param)} header={<ConversationHeader c={c} />}>{log}</DockSessionView>
          </Suspense>
        )} />
      </Stack>
    </Seen>
  );
}

// SessionInfoPanel is the Session info of the conversation it follows.
export function SessionInfoPanel() {
  const id = leaderOf(useDock().follow, "session-info");
  const channel = id ? parsePanelId(id)?.param : undefined;
  if (!channel) return <Text c="dimmed" size="sm" p="sm">Open a conversation to see its sessions.</Text>;
  return <SessionInfoCards key={channel} channel={channel} />;
}
