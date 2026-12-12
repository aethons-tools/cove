// The status view's isometric drawing (metafore/books/architecture/usage/jam/status-view.md):
// the projection of the map's grid onto the screen, the lot for tickets no
// district covers, and where a district's markers stand on its top face.
import type { StatusDistrict } from "../api/types";

// UNPLACED is the lot of the tickets no district covers; the view draws it
// whether or not the map has one.
export const UNPLACED = "_unplaced";

// SCALE is one grid unit's length on screen, in pixels.
export const SCALE = 34;
const COS = Math.cos(Math.PI / 6);
const SIN = Math.sin(Math.PI / 6);

// project is grid point (x, y) at height z on screen: x runs right and
// down, y left and down, and z straight up.
export const project = (x: number, y: number, z = 0): [number, number] =>
  [(x - y) * COS * SCALE, (x + y) * SIN * SCALE - z * SCALE];

// points is an SVG points attribute.
export const points = (ps: [number, number][]) => ps.map((p) => p.join(",")).join(" ");

// shade is colour hex (#rrggbb) darkened to f of its brightness.
export function shade(hex: string, f: number): string {
  const n = parseInt(hex.slice(1), 16);
  return `rgb(${((n >> 16) * f) | 0},${(((n >> 8) & 255) * f) | 0},${((n & 255) * f) | 0})`;
}

// Box is a district's footprint: its back corner, width, depth and height.
export type Box = { x: number; y: number; w: number; d: number; h: number };

export const box = (d: StatusDistrict): Box =>
  ({ x: d.at[0] ?? 0, y: d.at[1] ?? 0, w: d.size[0] ?? 1, d: d.size[1] ?? 1, h: d.height });

// layoutDistricts is the map's districts with the Not on any page lot,
// right of the rest and level with their front (alone when there are none).
export function layoutDistricts(ds: StatusDistrict[]): StatusDistrict[] {
  const lot: StatusDistrict = { id: UNPLACED, name: "Not on any page", at: [0, 0], size: [3, 4], height: 0.15, outside: true, teams: [], pages: [] };
  const rest = ds.filter((d) => d.id !== UNPLACED);
  if (rest.length > 0) {
    const right = Math.max(...rest.map((d) => box(d).x + box(d).w));
    const front = Math.max(...rest.map((d) => box(d).y + box(d).d));
    lot.at = [right + 1, Math.max(0, front - 4)];
  }
  return [...rest, lot];
}

// Bounds is the grid rectangle the districts cover.
export type Bounds = { x0: number; y0: number; x1: number; y1: number };

export function bounds(ds: StatusDistrict[]): Bounds {
  const bs = ds.map(box);
  return {
    x0: Math.min(...bs.map((b) => b.x)), y0: Math.min(...bs.map((b) => b.y)),
    x1: Math.max(...bs.map((b) => b.x + b.w)), y1: Math.max(...bs.map((b) => b.y + b.d)),
  };
}

// SPACING is the grid distance between markers on an uncrowded district.
const SPACING = 0.55;
// MIN_SPACING is the closest markers pack.
const MIN_SPACING = 0.01;

// markerSlots is where n markers stand on district's top face, in grid
// units: rows from the back corner, inset from the edges. A crowded district
// packs them closer, so they never stand outside its face. A district with
// no width or depth (map.json checks only that size is finite) stacks them
// at its corner rather than looping for ever.
export function markerSlots(district: StatusDistrict, n: number): { x: number; y: number }[] {
  if (n <= 0) return [];
  const b = box(district);
  const inset = Math.max(0, Math.min(0.45, b.w / 4, b.d / 4));
  const w = Math.max(0, b.w - 2 * inset), d = Math.max(0, b.d - 2 * inset);
  let s = SPACING;
  const fits = (s: number) => (Math.floor(w / s) + 1) * (Math.floor(d / s) + 1) >= n;
  while (!fits(s) && s > MIN_SPACING) s *= 0.9;
  const cols = Math.floor(w / s) + 1;
  return Array.from({ length: n }, (_, i) => ({ x: b.x + inset + (i % cols) * s, y: b.y + inset + Math.floor(i / cols) * s }));
}
