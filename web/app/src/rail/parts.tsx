import { Loader, Stack } from "@mantine/core";
import { useEffect, useMemo, type ReactNode } from "react";
import type { AgentItem } from "../api/types";
import type { PartProps } from "../dock/kinds";
import { ConversationHeader } from "../conversation/ConversationHeader";
import { Seen } from "../conversation/seen";
import { ConversationPane } from "../panes/ConversationPane";
import { SessionCards, type Pick } from "../panes/SessionInfo";
import { PaneBox } from "../session/SessionView";
import { showSessionParts, useConversationSession, usePartSeen, useRoutePart } from "../session/stage";
import { useRail } from "./useRail";

// The rail's parts of a stage tab (the architecture book's stage page, Tab
// kinds and Session status): conversation, a ConversationPane; and
// session-status, the status cards of the tab's sessions, which pick the
// session the tab's session parts show, with the picked one's facts under
// its card.

// ConversationPart is the tab's conversation. It hides the tab's session
// parts while the conversation has no session, and marks itself read only
// while it's in front of its group.
export function ConversationPart({ param, peek, dock }: PartProps) {
  const { sid, ready } = useConversationSession(param);
  const seen = usePartSeen(dock, "conversation");
  useRoutePart("conversation", param, peek, dock, "conversation");
  useEffect(() => {
    if (dock && ready) showSessionParts(dock, !!sid);
  }, [dock, ready, sid]);
  return (
    <Seen value={seen}>
      <Stack gap={0} h="100%">
        <ConversationPane channel={param} h="100%" frame={(c, log) => <><ConversationHeader c={c} />{log}</>} />
      </Stack>
    </Seen>
  );
}

// SessionStatusPart is Session status: in a conversation tab, the cards of
// its sessions, which pick one; in a session tab, its session's card. The
// facts of the session pane's Status tab show under the picked card, or
// alone when the session has no card the person may see.
export function SessionStatusPart({ kind, param }: PartProps) {
  return kind === "session" ? <SessionStatus sid={param} /> : <ConversationStatus channel={param} />;
}

function ConversationStatus({ channel }: { channel: string }) {
  const { sid, ready, cards, pick } = useConversationSession(channel);
  const facts = useMemo(() => (sid ? <Facts sid={sid} /> : null), [sid]);
  const p = useMemo<Pick>(() => ({ picked: sid, onPick: pick, under: facts }), [sid, pick, facts]);
  if (!ready) return <Loader size="sm" m="sm" />;
  if (sid && !cards.some((a) => a.session === sid)) return <Alone cards={cards} pick={p}>{facts}</Alone>;
  return <SessionCards cards={cards} pick={p} label="Session status" />;
}

function SessionStatus({ sid }: { sid: string }) {
  const rail = useRail();
  const cards = useMemo(() => (rail.data?.agents ?? []).filter((a) => a.session === sid), [rail.data, sid]);
  const facts = useMemo(() => <Facts sid={sid} />, [sid]);
  const p = useMemo<Pick>(() => ({ picked: sid, onPick: () => {}, under: facts }), [sid, facts]);
  if (rail.isPending) return <Loader size="sm" m="sm" />;
  if (cards.length === 0) return <Alone cards={[]} pick={p}>{facts}</Alone>;
  return <SessionCards cards={cards} pick={p} label="Session status" />;
}

// Alone is the facts of a session with no card the person may see, after
// the other cards.
function Alone({ cards, pick, children }: { cards: AgentItem[]; pick: Pick; children: ReactNode }) {
  return (
    <section aria-label="Session status" style={{ height: "100%", overflowY: "auto" }}>
      {cards.length > 0 && <SessionCards cards={cards} pick={pick} label="Sessions" />}
      {children}
    </section>
  );
}

// Facts are the session pane's Status tab of session sid.
const Facts = ({ sid }: { sid: string }) => <PaneBox sid={sid} tab="status" busy={false} onAsk={() => {}} />;
