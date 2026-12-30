import { createContext } from "react";
import type { DockviewApi } from "dockview-react";

// The page details in the dock (the architecture book's member-tabs.md,
// Panels): the page-details panel follows the books panel that was active
// last, its leader in the dock's follow state (useDock().follow). Out holds
// the page-details panel's element, which the leader's page details are
// portaled into (PageSplit). There is one Out per dock.

export class Out {
  // target is the page-details panel's element; null while it's closed.
  private target: HTMLElement | null = null;
  private subs = new Set<() => void>();

  subscribe = (fn: () => void) => {
    this.subs.add(fn);
    return () => { this.subs.delete(fn); };
  };

  get = () => this.target;

  setTarget = (target: HTMLElement | null) => {
    if (target === this.target) return;
    this.target = target;
    for (const fn of this.subs) fn();
  };
}

const outs = new WeakMap<DockviewApi, Out>();

// outOf is the dock's Out.
export function outOf(api: DockviewApi): Out {
  let o = outs.get(api);
  if (!o) {
    o = new Out();
    outs.set(api, o);
  }
  return o;
}

// DetailsOut is what a books panel tells the page it shows: that it is in
// the dock, and where its page details go, the page-details panel's element
// while the panel leads, else null (they show nowhere). Outside the dock,
// it's null and the details show under the page.
export const DetailsOut = createContext<{ target: HTMLElement | null } | null>(null);
