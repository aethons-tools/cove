import { useCallback, useContext, useEffect, useState, useSyncExternalStore } from "react";
import { useLocation } from "react-router";
import type { DockviewApi } from "dockview-react";
import type { AgentItem } from "../api/types";
import { useConversation } from "../conversation/useConversation";
import type { Part, TabKind } from "../dock/kinds";
import { TabContext } from "../dock/tab";
import { useSessionCards } from "../panes/SessionInfo";
import { APP } from "../paths";
import { useRail } from "../rail/useRail";
import { isTab, PANE_TABS, type PaneTab } from "./layout";

// A stage tab's session parts (the architecture book's stage page, Tab kinds
// and Session status): which session they show, and bringing one forward in
// the tab's inner dock. A session tab's parts show its session; a
// conversation tab's show the session its session-status picked. Only types
// come from dock/: kinds.tsx imports the parts, so a value import would be a
// cycle.

export type SessionPart = "session-status" | "thinking" | "timeline" | "previews" | "artifacts";
export const SESSION_PARTS: readonly SessionPart[] = ["session-status", "thinking", "timeline", "previews", "artifacts"];
// The session pane's four, which open again in one group.
const PANE_PARTS: readonly string[] = ["thinking", "timeline", "previews", "artifacts"];
const TITLE: Record<SessionPart, string> = {
  "session-status": "Session status", thinking: "Thinking", timeline: "Timeline", previews: "Previews", artifacts: "Artifacts",
};

// partOf is the part of a session pane tab (the header's buttons, ?tab=):
// status is session-status. tabOf is its inverse.
export const partOf = (t: PaneTab): SessionPart => (t === "status" ? "session-status" : t);
export const tabOf = (p: SessionPart): PaneTab => (p === "session-status" ? "status" : p);

// pickedSession is the session a conversation's session parts show, of the
// sessions of its cards: the one the person picked, while it's still there;
// else home, the session the conversation is the DM of; else the first
// card. null with none.
export function pickedSession(cards: string[], home: string, picked?: string): string | null {
  if (picked && (cards.includes(picked) || picked === home)) return picked;
  return home || cards[0] || null;
}

// usePicked is the session the person picked in the tab, kept in its params
// (pick), so the tab's parts share it; outside a tab, the caller's own.
function usePicked(): [string | undefined, (sid: string) => void] {
  const tab = useContext(TabContext);
  const [own, setOwn] = useState<string>();
  const set = useCallback((sid: string) => (tab ? tab.setParams({ pick: sid }) : setOwn(sid)), [tab]);
  const pick = tab?.params.pick;
  return [tab ? (typeof pick === "string" ? pick : undefined) : own, set];
}

export interface ConversationSession {
  // sid is the session picked; null with none, or before the conversation
  // and the rail load (ready).
  sid: string | null;
  ready: boolean;
  cards: AgentItem[];
  pick(sid: string): void;
}

// useConversationSession is the session channel's tab shows.
export function useConversationSession(channel: string): ConversationSession {
  const c = useConversation(channel).data?.pages[0];
  const cards = useSessionCards(channel);
  const rail = useRail(channel);
  const [picked, pick] = usePicked();
  const ready = !!c && !rail.isPending;
  const sid = ready ? pickedSession(cards.map((a) => a.session), c.session, picked) : null;
  return { sid, ready, cards, pick };
}

// bringForward brings part forward in the inner dock, or opens it again when
// the person closed it: one of the pane's four with another of them open
// goes in its group; else beside main, the tab's main part (session-status
// below it, the others on its right).
export function bringForward(dock: DockviewApi, part: SessionPart, main: Part): void {
  const open = dock.getPanel(part);
  if (open) {
    open.api.setActive();
    return;
  }
  const sibling = PANE_PARTS.includes(part) ? dock.panels.find((p) => PANE_PARTS.includes(p.id)) : undefined;
  const ref = dock.getPanel(main) ?? dock.panels[0];
  dock.addPanel({
    id: part, component: part, title: TITLE[part], params: {},
    ...(sibling ? { position: { referenceGroup: sibling.group } } : ref ? { position: { referencePanel: ref, direction: part === "session-status" ? "below" : "right" } } : {}),
  });
}

// showSessionParts shows or hides the groups of the inner dock that hold
// session parts only: a conversation with no session shows none. The
// layout saved keeps them hidden, so useSessionParts shows them again when
// the conversation closes.
export function showSessionParts(dock: DockviewApi, on: boolean): void {
  for (const g of dock.groups) {
    if (g.panels.length === 0 || !g.panels.every((p) => (SESSION_PARTS as readonly string[]).includes(p.id))) continue;
    if (g.api.isVisible !== on) g.api.setVisible(on);
  }
}

// useSessionParts shows the inner dock's session parts while the
// conversation has a session (on, once ready), and all of them again when
// the person closes the conversation, which alone would show them.
export function useSessionParts(dock: DockviewApi | undefined, ready: boolean, on: boolean): void {
  useEffect(() => {
    if (dock && ready) showSessionParts(dock, on);
  }, [dock, ready, on]);
  useEffect(() => {
    if (!dock) return;
    const sub = dock.onDidRemovePanel((p) => { if (p.id === "conversation") showSessionParts(dock, true); });
    return () => sub.dispose();
  }, [dock]);
}

// routePart is the session part a location's ?tab= brings forward in
// kind's tab for param: the location must be that tab's route.
export function routePart(pathname: string, search: string, kind: TabKind, param: string): SessionPart | null {
  const base = `${APP}${kind === "conversation" ? "c" : "s"}/`;
  if ((kind !== "conversation" && kind !== "session") || !pathname.startsWith(base)) return null;
  let seg: string;
  try {
    seg = decodeURIComponent(pathname.slice(base.length).replace(/\/$/, ""));
  } catch {
    return null;
  }
  const t = new URLSearchParams(search).get("tab");
  return seg === param && isTab(t) ? partOf(t) : null;
}

// useRoutePart brings forward the part the location's ?tab= names, when the
// location is the tab's route; a peek doesn't follow the address. The
// tab's main part (main) calls it.
export function useRoutePart(kind: TabKind, param: string, peek: boolean, dock: DockviewApi | undefined, main: Part): void {
  const { pathname, search } = useLocation();
  useEffect(() => {
    if (peek || !dock) return;
    const part = routePart(pathname, search, kind, param);
    if (part) bringForward(dock, part, main);
  }, [pathname, search, kind, param, peek, dock, main]);
}

// subscribe is a useSyncExternalStore subscription to the inner dock's
// changes of layout and of its active part.
const subscriber = (dock: DockviewApi | undefined) => (f: () => void) => {
  if (!dock) return () => {};
  const subs = [dock.onDidLayoutChange(f), dock.onDidActivePanelChange(f), dock.onDidAddPanel(f), dock.onDidRemovePanel(f)];
  return () => { for (const s of subs) s.dispose(); };
};

// usePartSeen says whether part is on screen: in front of its group in the
// inner dock (true outside one), with its stage tab in front of its own.
export function usePartSeen(dock: DockviewApi | undefined, part: Part): boolean {
  const tab = useContext(TabContext);
  const subscribe = useCallback((f: () => void) => subscriber(dock)(f), [dock]);
  const front = useSyncExternalStore(subscribe, () => (dock ? dock.getPanel(part)?.api.isVisible ?? false : true));
  return front && (tab?.visible ?? true);
}

// useShownTab is the session pane tab whose part is in front, the first of
// them in the header's order; null with none.
export function useShownTab(dock: DockviewApi | undefined): PaneTab | null {
  const subscribe = useCallback((f: () => void) => subscriber(dock)(f), [dock]);
  return useSyncExternalStore(subscribe, () => PANE_TABS.find((t) => dock?.getPanel(partOf(t))?.api.isVisible) ?? null);
}
