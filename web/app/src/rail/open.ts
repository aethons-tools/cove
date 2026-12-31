import type { ElementType, MouseEvent } from "react";
import type { ChannelRow } from "../api/types";

// RailOpen opens a row's conversation or a card's session in place of
// following its link: the dock's rail panel brings forward, or adds, that
// conversation's or session's panel (the architecture book's member-tabs.md,
// Opening a panel). Ids are full ids; session is whether the conversation
// has a session. twice, when given, is what a double-click does: the
// stage's flyout peeks on a click and opens a tab on a double-click (the
// architecture book's stage page, The flyout).
export interface RailOpen {
  conversation(id: string, session?: boolean): void;
  session(id: string): void;
  twice?: Pick<RailOpen, "conversation" | "session">;
}

// hasSession is whether a row's conversation has a session: it's a
// session's conversation, or a dm with an active one.
export const hasSession = (r: ChannelRow) => !!(r.session || r.card);

// linkProps make an item a link to to, drawn as component; with open, a plain click calls open
// instead of following it, and a click with a modifier (a new tab) still
// follows it. With twice, a double-click calls twice.
export function linkProps(component: ElementType, to: string, open?: () => void, twice?: () => void): Record<string, unknown> {
  if (!open) return { component, to };
  return {
    component, to,
    onClick: (e: MouseEvent) => {
      if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      e.preventDefault();
      open();
    },
    ...(twice ? {
      onDoubleClick: (e: MouseEvent) => {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        e.preventDefault();
        twice();
      },
    } : {}),
  };
}
