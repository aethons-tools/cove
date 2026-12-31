import { Button, Group, SimpleGrid, Text, UnstyledButton } from "@mantine/core";
import { useRef, useState, type KeyboardEvent, type PointerEvent, type ReactNode } from "react";
import { Link, useNavigate } from "react-router";
import type { AgentItem } from "../api/types";
import { useConversation } from "../conversation/useConversation";
import { useRail } from "../rail/useRail";
import { SessionCard } from "../session/card/SessionCard";
import { sessionPath } from "../paths";
import "../rail/rail.css";

// Session info is Comms' panel under the conversation (the architecture
// book's The member tabs, pl5s): the status card of each session in it that
// the viewer may see, that is, the rail's Agents cards whose session is a
// member of the channel. A card links to the session view.

const border = "1px solid var(--mantine-color-default-border)";
// The layout the browser keeps: {h, hidden}. The server keeps none.
const STORE = "jam-session-info";
const MIN_INFO = 80;
const MIN_CONVERSATION = 240;
const DEFAULT_INFO = 180;
const KEY_STEP = 24;
const GROW: Record<string, number> = { ArrowUp: 1, ArrowDown: -1 };

interface Layout { h: number; hidden: boolean }

function load(): Layout {
  try {
    const v = JSON.parse(localStorage.getItem(STORE) ?? "null") as Partial<Layout> | null;
    const h = typeof v?.h === "number" && Number.isFinite(v.h) && v.h > 0 ? Math.round(v.h) : DEFAULT_INFO;
    return { h, hidden: v?.hidden === true };
  } catch {
    return { h: DEFAULT_INFO, hidden: false };
  }
}

function save(l: Layout) {
  try { localStorage.setItem(STORE, JSON.stringify(l)); } catch { /* storage off: the layout lasts the page */ }
}

const clamp = (px: number, total: number) => Math.round(Math.max(MIN_INFO, Math.min(total - MIN_CONVERSATION, px)));

// sessionsIn is the rail's Agents cards whose session is in ids, the
// channel's sessions.
const sessionsIn = (agents: AgentItem[], ids: string[]) => agents.filter((a) => ids.includes(a.session));

// useSessionCards is the rail's Agents cards of the sessions in channel.
export function useSessionCards(channel: string): AgentItem[] {
  const conv = useConversation(channel);
  const rail = useRail(channel);
  return sessionsIn(rail.data?.agents ?? [], conv.data?.pages[0]?.sessionIds ?? []);
}

// CardGrid is the cards, each linking to its session's view.
function CardGrid({ cards }: { cards: AgentItem[] }) {
  return (
    <SimpleGrid cols={{ base: 1, sm: 2, lg: 3 }} spacing="xs" p="xs" style={{ overflowY: "auto" }}>
      {cards.map((a) => (
        <UnstyledButton key={a.session} component={Link} to={sessionPath(a.session, a.short_session)} aria-label={a.card.name} className="rail-card">
          <SessionCard card={a.card} compact />
        </UnstyledButton>
      ))}
    </SimpleGrid>
  );
}

// Pick makes the cards pick a session (the stage's Session status, pl5s): a
// click on a card picks its session, its name opens the session's view, and
// under shows under the picked card, across the grid.
export interface Pick { picked: string | null; onPick(session: string): void; under?: ReactNode }

// PickGrid is the cards of a Pick.
function PickGrid({ cards, pick }: { cards: AgentItem[]; pick: Pick }) {
  const navigate = useNavigate();
  return (
    <SimpleGrid cols={{ base: 1, sm: 2, lg: 3 }} spacing="xs" p="xs" style={{ overflowY: "auto" }}>
      {cards.flatMap((a) => {
        const on = a.session === pick.picked;
        const card = (
          <UnstyledButton key={a.session} aria-label={a.card.name} aria-pressed={on} data-picked={on || undefined} className="rail-card"
            onClick={() => pick.onPick(a.session)}>
            <SessionCard card={a.card} compact onName={() => void navigate(sessionPath(a.session, a.short_session))} />
          </UnstyledButton>
        );
        return on && pick.under ? [card, <div key="under" style={{ gridColumn: "1 / -1" }}>{pick.under}</div>] : [card];
      })}
    </SimpleGrid>
  );
}

// SessionInfoCards is Session info without the split: the dock's
// session-info panel, which the person closes from its tab in place of
// Hide.
export function SessionInfoCards({ channel }: { channel: string }) {
  return <SessionCards cards={useSessionCards(channel)} />;
}

// SessionCards is cards as SessionInfoCards draws them, under label; with
// pick, they pick a session.
export function SessionCards({ cards, pick, label = "Session info" }: { cards: AgentItem[]; pick?: Pick; label?: string }) {
  if (cards.length === 0) return <Text c="dimmed" size="sm" p="sm">No session you may see is in this conversation.</Text>;
  return (
    <section aria-label={label} style={{ height: "100%", overflowY: "auto" }}>
      {pick ? <PickGrid cards={cards} pick={pick} /> : <CardGrid cards={cards} />}
    </section>
  );
}

// SessionInfo lays out the open conversation (children) over the channel's
// Session info, with a bar between them to drag (or move with ↑ and ↓) and
// Hide to fold the panel to its heading. With no session to show, the
// conversation has the whole height.
export function SessionInfo({ channel, children }: { channel: string; children: ReactNode }) {
  const cards = useSessionCards(channel);
  const [layout, setLayout] = useState(load);
  const latest = useRef(layout);
  const split = useRef<HTMLDivElement>(null);
  const update = (next: Layout, keep = true) => {
    latest.current = next;
    setLayout(next);
    if (keep) save(next);
  };
  const total = () => split.current!.getBoundingClientRect().height;
  const onKey = (e: KeyboardEvent) => {
    const grow = GROW[e.key];
    if (!grow) return;
    e.preventDefault();
    update({ ...layout, h: clamp(layout.h + grow * KEY_STEP, total()) });
  };
  const onDown = (e: PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    e.preventDefault();
    const div = e.currentTarget;
    div.setPointerCapture(e.pointerId);
    const move = (ev: globalThis.PointerEvent) => {
      const r = split.current!.getBoundingClientRect();
      update({ ...latest.current, h: clamp(r.bottom - ev.clientY, r.height) }, false);
    };
    const up = () => {
      div.removeEventListener("pointermove", move);
      div.removeEventListener("pointerup", up);
      div.removeEventListener("pointercancel", up);
      save(latest.current);
    };
    div.addEventListener("pointermove", move);
    div.addEventListener("pointerup", up);
    div.addEventListener("pointercancel", up);
  };
  const open = cards.length > 0 && !layout.hidden;
  return (
    <div ref={split} style={{ height: "100%", minHeight: 0, display: "flex", flexDirection: "column" }}>
      <div style={{ flex: 1, minHeight: 0, display: "flex", flexDirection: "column" }}>{children}</div>
      {open && (
        <div role="separator" tabIndex={0} aria-label="Resize Session info" aria-orientation="horizontal"
          onKeyDown={onKey} onPointerDown={onDown}
          style={{ flex: "0 0 5px", cursor: "row-resize", background: "var(--mantine-color-default-border)", touchAction: "none" }} />
      )}
      {cards.length > 0 && (
        <section aria-label="Session info" style={open
          // The height is clamped in CSS too, so a window smaller than when
          // it was kept still leaves the conversation room.
          ? { flex: `0 0 ${layout.h}px`, minHeight: MIN_INFO, maxHeight: `calc(100% - ${MIN_CONVERSATION}px)`, display: "flex", flexDirection: "column", overflow: "hidden" }
          : { flex: "0 0 auto", borderTop: border }}>
          <Group gap={6} px="sm" py={4} style={open ? { borderBottom: border } : undefined}>
            <Text fw={700} size="sm">Session info</Text>
            <span style={{ flex: 1 }} />
            <Button size="compact-xs" variant="subtle" onClick={() => update({ ...layout, hidden: !layout.hidden })}>
              {layout.hidden ? "Show" : "Hide"}
            </Button>
          </Group>
          {open && <CardGrid cards={cards} />}
        </section>
      )}
    </div>
  );
}
