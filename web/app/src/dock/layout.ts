import type { DockviewApi, SerializedDockview } from "dockview-react";

// The dock's saved layout (the architecture book's member-tabs.md, The saved
// layout): localStorage "jam-dock" holds {"v": 1, "layout": toJSON()}, saved
// at most once every SAVE_MS. The server keeps no layout.

export const LAYOUT_KEY = "jam-dock";
export const LAYOUT_V = 1;
export const SAVE_MS = 500;

// loadLayout is the saved layout; null when there is none, or it's
// unparsable or another version's.
export function loadLayout(): SerializedDockview | null {
  let v: unknown;
  try {
    v = JSON.parse(localStorage.getItem(LAYOUT_KEY) ?? "null");
  } catch {
    return null;
  }
  if (!v || typeof v !== "object") return null;
  const { v: version, layout } = v as { v?: unknown; layout?: unknown };
  return version === LAYOUT_V && layout && typeof layout === "object" ? (layout as SerializedDockview) : null;
}

// saveLayout saves layout now (a full or refused store is no matter: the
// default layout is the fallback).
export function saveLayout(layout: SerializedDockview): void {
  try {
    localStorage.setItem(LAYOUT_KEY, JSON.stringify({ v: LAYOUT_V, layout }));
  } catch { /* not saved */ }
}

// resetLayout removes the saved layout.
export function resetLayout(): void {
  try {
    localStorage.removeItem(LAYOUT_KEY);
  } catch { /* no storage: nothing saved */ }
}

// Saver saves get() at most once every ms: schedule asks for a save, which
// happens ms after the first ask since the last save; flush saves a pending
// one now and cancel drops it.
export interface Saver { schedule(): void; flush(): void; cancel(): void }

export function saver(get: () => SerializedDockview, ms = SAVE_MS): Saver {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const flush = () => {
    if (timer === undefined) return;
    clearTimeout(timer);
    timer = undefined;
    saveLayout(get());
  };
  return {
    schedule: () => { timer ??= setTimeout(flush, ms); },
    flush,
    cancel: () => { clearTimeout(timer); timer = undefined; },
  };
}

// restoreLayout lays api out from the saved layout, else (none, or one
// fromJSON refuses) with fallback; it reports whether the saved one stood.
export function restoreLayout(api: DockviewApi, fallback: (api: DockviewApi) => void): boolean {
  const saved = loadLayout();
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
