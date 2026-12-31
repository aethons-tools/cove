import type { DockviewApi, SerializedDockview } from "dockview-react";

// The stage's saved layouts (the architecture book's stage page, The saved
// layouts): "jam-dock" holds the stage's {"v": 2, "layout": toJSON()}, without
// its peek, and "jam-dock:<kind>" each kind's arrangement of its parts, the
// inner dock's toJSON() from whichever tab of that kind changed last. A
// peek's arrangement isn't saved. Each is saved at most once every SAVE_MS.
// The server keeps no layout.

export const LAYOUT_KEY = "jam-dock";
export const STAGE_V = 2;
export const SAVE_MS = 500;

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

// generation counts the resets: a save asked for before the last one is
// dropped, so a dock torn down by Reset layout doesn't save its old
// arrangement again.
let generation = 0;

// resetLayout removes the saved layouts: the stage's and each kind's.
export function resetLayout(): void {
  generation++;
  try {
    const keys = Array.from({ length: localStorage.length }, (_, i) => localStorage.key(i));
    for (const k of keys) if (k === LAYOUT_KEY || k?.startsWith(`${LAYOUT_KEY}:`)) localStorage.removeItem(k);
  } catch { /* no storage: nothing saved */ }
}

// Saver saves get() at most once every ms: schedule asks for a save, which
// happens ms after the first ask since the last save; flush saves a pending
// one now and cancel drops it. A save asked for before a reset is dropped.
export interface Saver { schedule(): void; flush(): void; cancel(): void }

export function saver(get: () => SerializedDockview, save: (l: SerializedDockview) => void, ms = SAVE_MS): Saver {
  let timer: ReturnType<typeof setTimeout> | undefined;
  let asked = generation;
  const flush = () => {
    if (timer === undefined) return;
    clearTimeout(timer);
    timer = undefined;
    if (asked === generation) save(get());
  };
  return {
    schedule: () => {
      if (asked !== generation) {
        clearTimeout(timer);
        timer = undefined;
        asked = generation;
      }
      timer ??= setTimeout(flush, ms);
    },
    flush,
    cancel: () => { clearTimeout(timer); timer = undefined; },
  };
}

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
  saver(() => withoutPeek(get(), peek), (l) => saveAt(LAYOUT_KEY, l), ms);

// kindSaver saves kind's arrangement from an inner dock; a peek's saves
// nothing, and neither does an arrangement with no parts, which would leave
// every later tab of the kind empty.
export const kindSaver = (kind: string, get: () => SerializedDockview, peek = false, ms = SAVE_MS): Saver =>
  peek ? noSave : saver(get, (l) => { if (Object.keys(l.panels ?? {}).length) saveAt(kindLayoutKey(kind), l); }, ms);
