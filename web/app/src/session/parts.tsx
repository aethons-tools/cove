import { Group, Loader, Stack, Text } from "@mantine/core";
import type { ReactNode } from "react";
import type { DockviewApi } from "dockview-react";
import type { Part, PartProps } from "../dock/kinds";
import { SessionActivity } from "./SessionPage";
import { SessionHeader } from "./SessionHeader";
import { EndedBar, PaneBox, useLiveHead } from "./SessionView";
import { useSessionHead } from "./useSession";
import { TAB_LABEL, type PaneTab } from "./layout";
import { bringForward, partOf, useConversationSession, useRoutePart, useShownTab } from "./stage";

// The session's parts of a stage tab (the architecture book's stage page,
// Tab kinds): activity, a session tab's header and activity, whose header's
// buttons bring the session's other parts forward; and thinking, timeline,
// previews and artifacts, each the session pane's tab of that name, for the
// tab's session (a conversation tab's: the one its session-status picked).
// Once the session ends, only timeline still shows it, and a Timeline button
// takes the header's place.

const border = "1px solid var(--mantine-color-default-border)";

// ActivityPart is the session's header and activity, with its composer.
export function ActivityPart({ param, peek, dock }: PartProps) {
  useRoutePart("session", param, peek, dock, "activity");
  return (
    <SessionActivity id={param} h="100%" frame={(_, body) => <ActivityFrame sid={param} dock={dock}>{body}</ActivityFrame>} />
  );
}

function ActivityFrame({ sid, dock, children }: { sid: string; dock?: DockviewApi; children: ReactNode }) {
  const h = useLiveHead(sid);
  const ended = useSessionHead(sid).error?.code === "not_found";
  const shown = useShownTab(dock);
  const onTab = dock ? (t: PaneTab) => bringForward(dock, partOf(t), "activity") : undefined;
  return (
    <>
      {h && <SessionHeader key={h.id} head={h} tab={shown} onTab={onTab} />}
      {!h && ended && onTab && <EndedBar tab={shown} onTab={onTab} />}
      <div style={{ flex: 1, minWidth: 0, minHeight: 0, display: "flex", flexDirection: "column" }}>{children}</div>
    </>
  );
}

// panePart is the part of the session pane's tab: a session tab's session,
// or the session a conversation tab picked.
const panePart = (tab: Exclude<PaneTab, "status">) => {
  const P = ({ kind, param, dock }: PartProps) => kind === "session"
    ? <SessionTab sid={param} tab={tab} dock={dock} main="activity" />
    : <ConversationTab channel={param} tab={tab} dock={dock} />;
  P.displayName = `${TAB_LABEL[tab]}Part`;
  return P;
};

function ConversationTab({ channel, tab, dock }: { channel: string; tab: PaneTab; dock?: DockviewApi }) {
  const { sid, ready } = useConversationSession(channel);
  if (!ready) return <Loader size="sm" m="sm" />;
  if (!sid) return <Text size="sm" c="dimmed" p="sm">No session you may see is in this conversation.</Text>;
  return <SessionTab key={sid} sid={sid} tab={tab} dock={dock} main="conversation" />;
}

// SessionTab is session sid's tab of the session pane, under its name. An
// ask jumps to the tab's main part, where it is.
function SessionTab({ sid, tab, dock, main }: { sid: string; tab: PaneTab; dock?: DockviewApi; main: Part }) {
  const q = useSessionHead(sid);
  const h = useLiveHead(sid);
  if (!h) {
    if (q.isPending) return <Loader size="sm" m="sm" />;
    if (q.error?.code === "not_found" && tab === "timeline") return <PaneBox sid={sid} tab={tab} busy={false} ended onAsk={() => {}} />;
    if (q.error?.code === "not_found") return <Text size="sm" c="dimmed" p="sm">That session has ended.</Text>;
    return <Text size="sm" c="red" p="sm">{q.error?.message}</Text>;
  }
  const onAsk = (ask: string) => {
    dock?.getPanel(main)?.api.setActive();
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

export const ThinkingPart = panePart("thinking");
export const TimelinePart = panePart("timeline");
export const PreviewsPart = panePart("previews");
export const ArtifactsPart = panePart("artifacts");
