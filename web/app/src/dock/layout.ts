import type { DockviewApi, SerializedDockview } from "dockview-react";

// The stage's saved layouts (the architecture book's stage page, The saved
// layouts): "jam-dock" holds the stage's {"v": 2, "layout": toJSON()}, without
// its peek, and "jam-dock:<kind>" each kind's arrangement of its parts, the
// inner dock's toJSON() from whichever tab of that kind changed last. A
// peek's arrangement is saved with its box under "jam-floats" (floatAt and
// saveFloat). Each is saved at most once every SAVE_MS. The server keeps no
// layout.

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

// resetLayout removes the saved layouts: the stage's, each kind's, the
// floating windows', and the flyout's width.
export function resetLayout(): void {
  generation++;
  try {
    const keys = Array.from({ length: localStorage.length }, (_, i) => localStorage.key(i));
    for (const k of keys) if (k === LAYOUT_KEY || k === FLOATS_KEY || k === FLYOUT_WIDTH_KEY || k?.startsWith(`${LAYOUT_KEY}:`)) localStorage.removeItem(k);
  } catch { /* no storage: nothing saved */ }
}

// Saver saves get() at most once every ms: schedule asks for a save, which
// happens ms after the first ask since the last save; flush saves a pending
// one now and cancel drops it. A save asked for before a reset is dropped.
export interface Saver { schedule(): void; flush(): void; cancel(): void }

export function saver<T = SerializedDockview>(get: () => T, save: (l: T) => void, ms = SAVE_MS): Saver {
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
// nothing (peekSaver saves it), and neither does an arrangement with no
// parts, which would leave every later tab of the kind empty.
export const kindSaver = (kind: string, get: () => SerializedDockview, peek = false, ms = SAVE_MS): Saver =>
  peek ? noSave : saver(get, (l) => { if (hasParts(l)) saveAt(kindLayoutKey(kind), l); }, ms);

// peekSaver saves the arrangement of the peek of the thing with tab id id,
// unless it has no parts.
export const peekSaver = (id: string, get: () => SerializedDockview, ms = SAVE_MS): Saver =>
  saver(get, (l) => { if (hasParts(l)) saveFloat(id, { layout: l }); }, ms);

const hasParts = (l: SerializedDockview) => Object.keys(l.panels ?? {}).length > 0;

// The floating windows' boxes (the architecture book's stage page, The saved
// layouts): "jam-floats" holds {"v": 1, "floats": {"<id>": {"box", "layout",
// "at"}}}, by a peek's thing's tab id or a floating window's id; layout only
// for a peek, and at the time it was last saved. It keeps the FLOATS_MAX
// most recently saved.

export const FLOATS_KEY = "jam-floats";
export const FLOATS_V = 1;
export const FLOATS_MAX = 100;

// Box is a floating window's place and size on the stage, in pixels.
export interface Box { x: number; y: number; width: number; height: number }

// SavedFloat is what's saved of one floating window.
export interface SavedFloat { box?: Box; layout?: SerializedDockview; at: number }

const isBox = (b: unknown): b is Box => !!b && typeof b === "object" &&
  (["x", "y", "width", "height"] as const).every((k) => Number.isFinite((b as Record<string, unknown>)[k])) &&
  (b as Box).width > 0 && (b as Box).height > 0;

// loadFloats is every floating window's saved box and layout, without the
// ones it can't read; empty when there are none, or "jam-floats" is
// unparsable or another version's.
function loadFloats(): Record<string, SavedFloat> {
  let saved: unknown;
  try {
    saved = JSON.parse(localStorage.getItem(FLOATS_KEY) ?? "null");
  } catch {
    return {};
  }
  const { v, floats } = (saved && typeof saved === "object" ? saved : {}) as { v?: unknown; floats?: unknown };
  if (v !== FLOATS_V || !floats || typeof floats !== "object") return {};
  const out: Record<string, SavedFloat> = {};
  for (const [id, f] of Object.entries(floats as Record<string, unknown>)) {
    if (!f || typeof f !== "object") continue;
    const { box, layout, at } = f as { box?: unknown; layout?: unknown; at?: unknown };
    const one: SavedFloat = { at: typeof at === "number" ? at : 0 };
    if (isBox(box)) one.box = box;
    if (layout && typeof layout === "object") one.layout = layout as SerializedDockview;
    if (one.box || one.layout) out[id] = one;
  }
  return out;
}

// floatAt is what's saved of the floating window id: its box and, for a
// peek, its layout; null when nothing readable is.
export const floatAt = (id: string): SavedFloat | null => loadFloats()[id] ?? null;

// saveFloat saves the floating window id's box or layout now, keeping what's
// saved of the other, and drops the least recently saved beyond FLOATS_MAX.
export function saveFloat(id: string, patch: { box: Box } | { layout: SerializedDockview }, now = Date.now()): void {
  const floats = loadFloats();
  floats[id] = { ...floats[id], ...patch, at: now };
  const kept = Object.entries(floats).sort(([, a], [, b]) => b.at - a.at).slice(0, FLOATS_MAX);
  try {
    localStorage.setItem(FLOATS_KEY, JSON.stringify({ v: FLOATS_V, floats: Object.fromEntries(kept) }));
  } catch { /* not saved */ }
}

// fitBox is box moved, and shrunk when it must be, to lie inside a stage of
// size; as it is when the stage has no size yet.
export function fitBox(box: Box, size: { width: number; height: number }): Box {
  if (!(size.width > 0 && size.height > 0)) return box;
  const width = Math.min(box.width, size.width);
  const height = Math.min(box.height, size.height);
  const x = Math.min(Math.max(box.x, 0), size.width - width);
  const y = Math.min(Math.max(box.y, 0), size.height - height);
  return { x, y, width, height };
}

type Anchored = { left?: number; right?: number; top?: number; bottom?: number; width: number; height: number };

// floatBoxes is the box of each panel in a floating group of a stage layout
// of size, by the panel's id.
export function floatBoxes(layout: SerializedDockview, size: { width: number; height: number }): Map<string, Box> {
  const out = new Map<string, Box>();
  for (const f of layout.floatingGroups ?? []) {
    const p = f.position as Anchored;
    const box = {
      x: p.left ?? size.width - (p.right ?? 0) - p.width,
      y: p.top ?? size.height - (p.bottom ?? 0) - p.height,
      width: p.width, height: p.height,
    };
    for (const v of viewsOf(f)) out.set(v, box);
  }
  return out;
}

// viewsOf is the panels of a floating group, of one group or a nested grid.
function viewsOf(f: unknown): string[] {
  const { data, grid } = f as { data?: { views?: string[] }; grid?: { root?: unknown } };
  if (data) return data.views ?? [];
  const out: string[] = [];
  const walk = (n: unknown) => {
    const node = n as { type?: string; data?: unknown } | undefined;
    if (node?.type === "leaf") out.push(...((node.data as { views?: string[] } | undefined)?.views ?? []));
    else if (Array.isArray(node?.data)) node.data.forEach(walk);
  };
  walk(grid?.root);
  return out;
}

// The flyout's width (the architecture book's stage page, The flyout):
// "jam-flyout-width" holds it in pixels, one for all three lists, from
// FLYOUT_MIN to half the window's width; FLYOUT_WIDTH when nothing readable
// is saved.

export const FLYOUT_WIDTH_KEY = "jam-flyout-width";
export const FLYOUT_WIDTH = 340;
export const FLYOUT_MIN = 240;

// clampFlyout is width within the flyout's bounds in a window innerWidth
// wide.
export const clampFlyout = (width: number, innerWidth = window.innerWidth): number =>
  Math.round(Math.max(FLYOUT_MIN, Math.min(width, innerWidth / 2)));

// loadFlyoutWidth is the saved width, clamped; FLYOUT_WIDTH when there is
// none, or it isn't a number.
export function loadFlyoutWidth(innerWidth = window.innerWidth): number {
  let saved: unknown;
  try {
    saved = JSON.parse(localStorage.getItem(FLYOUT_WIDTH_KEY) ?? "null");
  } catch {
    saved = null;
  }
  return clampFlyout(typeof saved === "number" && Number.isFinite(saved) ? saved : FLYOUT_WIDTH, innerWidth);
}

// saveFlyoutWidth saves width now.
export function saveFlyoutWidth(width: number): void {
  try {
    localStorage.setItem(FLYOUT_WIDTH_KEY, String(width));
  } catch { /* not saved */ }
}
