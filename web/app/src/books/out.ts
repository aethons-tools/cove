import { createContext } from "react";
import type { DockviewApi } from "dockview-react";

// The page details in the dock (the architecture book's member-tabs.md,
// Panels): the page-details panel follows the books panel that was active
// last. Out tracks that panel and the page-details panel's element, which
// the leader's page details are portaled into (PageSplit). There is one Out
// per dock.

export interface OutState {
  // leader is the id of the open books panel that was active last.
  leader?: string;
  // target is the page-details panel's element; null while it's closed.
  target: HTMLElement | null;
}

export class Out {
  // recent holds the open books panels' ids, the last active first.
  private recent: string[] = [];
  private state: OutState = { target: null };
  private subs = new Set<() => void>();

  constructor(private api: DockviewApi) {
    api.onDidActivePanelChange((e) => { if (e.panel) this.activate(e.panel.id); });
  }

  subscribe = (fn: () => void) => {
    this.subs.add(fn);
    return () => { this.subs.delete(fn); };
  };

  get = () => this.state;

  // open notes that the books panel id is open; it leads at once when it's
  // the active panel. It returns what notes that it closed.
  open(id: string): () => void {
    this.recent = this.api.activePanel?.id === id ? [id, ...this.recent.filter((r) => r !== id)] : [...this.recent.filter((r) => r !== id), id];
    this.update({ leader: this.recent[0] });
    return () => {
      this.recent = this.recent.filter((r) => r !== id);
      this.update({ leader: this.recent[0] });
    };
  }

  // activate notes that the panel id became active.
  private activate(id: string) {
    if (!id.startsWith("books:") || !this.recent.includes(id) || this.recent[0] === id) return;
    this.recent = [id, ...this.recent.filter((r) => r !== id)];
    this.update({ leader: id });
  }

  setTarget = (target: HTMLElement | null) => this.update({ target });

  private update(next: Partial<OutState>) {
    const s = { ...this.state, ...next };
    if (s.leader === this.state.leader && s.target === this.state.target) return;
    this.state = s;
    for (const fn of this.subs) fn();
  }
}

const outs = new WeakMap<DockviewApi, Out>();

// outOf is the dock's Out.
export function outOf(api: DockviewApi): Out {
  let o = outs.get(api);
  if (!o) {
    o = new Out(api);
    outs.set(api, o);
  }
  return o;
}

// DetailsOut is what a books panel tells the page it shows: that it is in
// the dock, and where its page details go, the page-details panel's element
// while the panel leads, else null (they show nowhere). Outside the dock,
// it's null and the details show under the page.
export const DetailsOut = createContext<{ target: HTMLElement | null } | null>(null);
