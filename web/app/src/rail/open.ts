import type { ElementType, MouseEvent } from "react";

// RailOpen opens a row's conversation or a card's session in place of
// following its link: the dock's rail panel brings forward, or adds, that
// conversation's or session's panel (the architecture book's member-tabs.md,
// Opening a panel). Ids are full ids.
export interface RailOpen {
  conversation(id: string): void;
  session(id: string): void;
}

// linkProps make an item a link to to, drawn as component; with open, a plain click calls open
// instead of following it, and a click with a modifier (a new tab) still
// follows it.
export function linkProps(component: ElementType, to: string, open?: () => void): Record<string, unknown> {
  if (!open) return { component, to };
  return {
    component, to,
    onClick: (e: MouseEvent) => {
      if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      e.preventDefault();
      open();
    },
  };
}
