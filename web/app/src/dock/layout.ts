import type { DockviewApi, SerializedDockview } from "dockview-react";

// The dock's saved layout (the architecture book's member-tabs.md, The saved
// layout): localStorage "jam-dock" holds {"v": 1, "layout": toJSON()}, saved
// at most once every SAVE_MS. The server keeps no layout.

export const LAYOUT_KEY = "jam-dock";
export const LAYOUT_V = 1;
export const SAVE_MS = 500;

// loadLayout is the saved layout; null when there is none, or it's
// unparsable or another version's.
export const loadLayout = (): SerializedDockview | null => loadAt(LAYOUT_KEY, LAYOUT_V);

// loadAt is the layout of version v saved under key; null when there is
// none, or it's unparsable or another version's.
export function loadAt(key: string, v: number): SerializedDockview | null {
  let saved: unknown;
  try {
    saved = JSON.parse(localStorage.getItem(key) ?? "null");
  } catch {
    return null;
  }
  if (!saved || typeof saved !== "object") return null;
  const { v: version, layout } = saved as { v?: unknown; layout?: unknown };
  return version === v && layout && typeof layout === "object" ? (layout as SerializedDockview) : null;
}

// saveLayout saves layout now (a full or refused store is no matter: the
// default layout is the fallback).
export function saveLayout(layout: SerializedDockview): void {
  try {
    localStorage.setItem(LAYOUT_KEY, JSON.stringify({ v: LAYOUT_V, layout }));
  } catch { /* not saved */ }
}

// resetLayout removes the saved layouts: the dock's (the stage's) and each
// stage kind's.
export function resetLayout(): void {
  try {
    const keys = Array.from({ length: localStorage.length }, (_, i) => localStorage.key(i));
    for (const k of keys) if (k === LAYOUT_KEY || k?.startsWith(`${LAYOUT_KEY}:`)) localStorage.removeItem(k);
  } catch { /* no storage: nothing saved */ }
}

// Saver saves get() at most once every ms: schedule asks for a save, which
// happens ms after the first ask since the last save; flush saves a pending
// one now and cancel drops it.
export interface Saver { schedule(): void; flush(): void; cancel(): void }

export function saver(get: () => SerializedDockview, ms = SAVE_MS, save: (l: SerializedDockview) => void = saveLayout): Saver {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const flush = () => {
    if (timer === undefined) return;
    clearTimeout(timer);
    timer = undefined;
    save(get());
  };
  return {
    schedule: () => { timer ??= setTimeout(flush, ms); },
    flush,
    cancel: () => { clearTimeout(timer); timer = undefined; },
  };
}

// restoreLayout lays api out from the saved layout, else (none, or one
// fromJSON refuses) with fallback; it reports whether the saved one stood.
export const restoreLayout = (api: DockviewApi, fallback: (api: DockviewApi) => void): boolean =>
  restoreFrom(api, loadLayout(), fallback);

// restoreFrom lays api out from saved, else (null, or one fromJSON refuses)
// with fallback; it reports whether saved stood.
export function restoreFrom(api: DockviewApi, saved: SerializedDockview | null, fallback: (api: DockviewApi) => void): boolean {
  if (saved) {
    try {
      api.fromJSON(saved);
      return true;
    } catch {
      api.clear();
    }
  }
  fallback(api);
  return false;
}

// The stage's saved layouts (the architecture book's stage page, The saved
// layouts): "jam-dock" holds the stage's {"v": 2, "layout": toJSON()}, without
// its peek, and "jam-dock:<kind>" each kind's arrangement of its parts, the
// inner dock's toJSON() from whichever tab of that kind changed last. A
// peek's arrangement isn't saved. Each is saved at most once every SAVE_MS.

export const STAGE_V = 2;

// kindLayoutKey is the key of kind's arrangement.
export const kindLayoutKey = (kind: string) => `${LAYOUT_KEY}:${kind}`;

// loadStage is the stage's saved layout, and loadKind kind's arrangement;
// null when there is none, or it's unparsable or another version's.
export const loadStage = () => loadAt(LAYOUT_KEY, STAGE_V);
export const loadKind = (kind: string) => loadAt(kindLayoutKey(kind), STAGE_V);

// saveAt saves layout under key now.
export function saveAt(key: string, layout: SerializedDockview): void {
  try {
    localStorage.setItem(key, JSON.stringify({ v: STAGE_V, layout }));
  } catch { /* not saved */ }
}

// withoutPeek is the stage's layout without the floating group of the panel
// with id peek.
export function withoutPeek(layout: SerializedDockview, peek: string): SerializedDockview {
  const floating = layout.floatingGroups?.find((f) => f.data?.views.includes(peek));
  if (!floating && !(peek in layout.panels)) return layout;
  const panels = { ...layout.panels };
  delete panels[peek];
  const out: SerializedDockview = { ...layout, panels };
  if (floating) {
    out.floatingGroups = layout.floatingGroups!.filter((f) => f !== floating);
    if (out.activeGroup === floating.data?.id) delete out.activeGroup;
  }
  return out;
}

const noSave: Saver = { schedule() {}, flush() {}, cancel() {} };

// stageSaver saves the stage's layout, without its peek.
export const stageSaver = (get: () => SerializedDockview, peek: string, ms = SAVE_MS): Saver =>
  saver(() => withoutPeek(get(), peek), ms, (l) => saveAt(LAYOUT_KEY, l));

// kindSaver saves kind's arrangement from an inner dock; a peek's saves
// nothing, and neither does an arrangement with no parts, which would leave
// every later tab of the kind empty.
export const kindSaver = (kind: string, get: () => SerializedDockview, peek = false, ms = SAVE_MS): Saver =>
  peek ? noSave : saver(get, ms, (l) => { if (Object.keys(l.panels ?? {}).length) saveAt(kindLayoutKey(kind), l); });
