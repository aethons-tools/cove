// The status view's map grid (metafore/books/architecture/usage/jam/status-view.md):
// a district's footprint, the lot for tickets no district covers, and the
// rectangle the districts cover, and a colour shade.
import type { StatusDistrict } from "../api/types";

// UNPLACED is the lot of the tickets no district covers; the view draws it
// whether or not the map has one.
export const UNPLACED = "_unplaced";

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
