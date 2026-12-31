import { parseTabId, tabId, type TabKind } from "./kinds";

// The stage's rules for opening, pinning, and peeking (the architecture
// book's stage page, Opening, peeking, and pinning), on a snapshot of the
// stage, so they're pure: Stage.tsx takes the snapshot and carries out the
// plan.

// PEEK is the id of the stage's one peek panel.
export const PEEK = "peek";

export interface TabSnap { id: string; pinned: boolean; group: string; index: number }
export interface GroupSnap { id: string; grid: boolean; area: number }

// StageSnap is the stage as the rules see it: its tabs (not the peek), its
// groups, and the tabs' ids in the order they were last active, the latest
// first.
export interface StageSnap { tabs: TabSnap[]; groups: GroupSnap[]; recent: string[]; peek?: string }

// OpenPlan is what opening a thing in a tab does: bring its tab forward;
// replace an unpinned tab of its kind (remove it, and add the new tab at
// its group and index); or add a new tab in group (none: the stage is
// empty, so anywhere).
export type OpenPlan =
  | { op: "front"; id: string }
  | { op: "replace"; id: string; old: string; group: string; index: number }
  | { op: "add"; id: string; group?: string };

// pinnedAt is whether a new tab of kind is pinned: a map tab always is.
export const pinnedAt = (kind: TabKind) => kind === "map";

// togglePin is a tab's pinned after its pin button: a map tab stays pinned.
export const togglePin = (kind: TabKind, pinned: boolean) => kind === "map" || !pinned;

// mainGroup is the group of the last active tab in a grid group, else the
// largest grid group.
export function mainGroup(s: StageSnap): string | undefined {
  const grid = new Set(s.groups.filter((g) => g.grid).map((g) => g.id));
  for (const id of s.recent) {
    const t = s.tabs.find((t) => t.id === id);
    if (t && grid.has(t.group)) return t.group;
  }
  return s.groups.filter((g) => g.grid).reduce<GroupSnap | undefined>((m, g) => (!m || g.area > m.area ? g : m), undefined)?.id;
}

// planOpen is how kind's param opens in a tab: its tab forward when open,
// pinned or not; else in place of the unpinned tab of its kind that was
// active last (else the first), or of the map tab for a map, which is
// always pinned; else a new tab in the main group.
export function planOpen(s: StageSnap, kind: TabKind, param: string): OpenPlan {
  const id = tabId(kind, param);
  if (s.tabs.some((t) => t.id === id)) return { op: "front", id };
  // The stage has one map tab, which shows another project in its place.
  const unpinned = s.tabs.filter((t) => (kind === "map" || !t.pinned) && parseTabId(t.id)?.kind === kind);
  const rank = (t: TabSnap) => { const i = s.recent.indexOf(t.id); return i < 0 ? Infinity : i; };
  const old = unpinned.reduce<TabSnap | undefined>((m, t) => (!m || rank(t) < rank(m) ? t : m), undefined);
  if (old) return { op: "replace", id, old: old.id, group: old.group, index: old.index };
  return { op: "add", id, group: mainGroup(s) };
}

// PeekPlan is what opening a thing in a peek does: nothing, when it's the
// peek already; else close the peek there is (close) and open this one.
export type PeekPlan = { op: "keep" } | { op: "show"; close?: string };

// planPeek is how kind's param opens in a peek: the stage has one peek, and
// a new one replaces it. s.peek is the open peek's thing, as its tab id.
export function planPeek(s: Pick<StageSnap, "peek">, kind: TabKind, param: string): PeekPlan {
  if (s.peek === tabId(kind, param)) return { op: "keep" };
  return s.peek ? { op: "show", close: PEEK } : { op: "show" };
}
