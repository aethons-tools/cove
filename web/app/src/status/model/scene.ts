// The status map's scene (docs/superpowers/specs/2026-12-23-status-map-3d-design.md):
// the map's districts as flat slabs, each with its name along its front
// edge, its links as strips on the ground, and where each marker stands, in
// world units. Grid (x, y) at height z is world (x, z, y): y is up. Plain
// tuples, so it tests in node.
import type { StatusDistrict } from "../../api/types";
import type { Marker } from "../map";
import { bounds, box, type Bounds, type Box } from "../iso";
import { BLOCKER_COLOR, MORNING, STATUS, statusOf } from "../statuses";

export type Vec3 = [number, number, number];

// Block is one district's slab: its centre, its size [w, h, d], and its tone (the
// project's own, or a system it talks to and the lot).
export type Block = { id: string; center: Vec3; size: Vec3; tone: "own" | "outside" };

// Label is a district's name, printed on its slab along the front edge
// (+x, nearest the camera's right): its centre, and the length it may run.
export type Label = { id: string; name: string; center: Vec3; length: number; tone: "own" | "outside" };

// Strip is one link, between two districts' centres, on the ground.
export type Strip = { from: string; to: string; start: Vec3; end: Vec3 };

export type Scene = {
  blocks: Block[];
  labels: Label[];
  strips: Strip[];
  ground: { center: Vec3; size: [number, number] };
  plinth: { center: Vec3; size: Vec3 } | null; // under the project's own districts
  middle: Vec3; // the ground's centre: where the camera rests
};

// GROUND_MARGIN and PLINTH_MARGIN are the room around the districts;
// PLINTH_HEIGHT is the plinth's height.
const GROUND_MARGIN = 0.8;
const PLINTH_MARGIN = 0.4;
const PLINTH_HEIGHT = 0.08;
// STRIP_Y is a strip's height: on top of the plinth.
const STRIP_Y = PLINTH_HEIGHT + 0.015;
// SLAB is every district's height: flat, a step above the plinth. The
// heights map.yml gives are not drawn.
export const SLAB = 0.16;
// BAND is the strip along a district's front edge its label takes; PAD the
// room between its other edges and its pins.
const BAND = 0.55;
const PAD = 0.25;

const centre = (d: StatusDistrict): [number, number] => {
  const b = box(d);
  return [b.x + b.w / 2, b.y + b.d / 2];
};

const slab = (b: Bounds, margin: number) => ({
  cx: (b.x0 + b.x1) / 2, cz: (b.y0 + b.y1) / 2, w: b.x1 - b.x0 + 2 * margin, d: b.y1 - b.y0 + 2 * margin,
});

export function sceneOf(districts: StatusDistrict[], links: string[][]): Scene {
  const byId = new Map(districts.map((d) => [d.id, d]));
  const tone = (d: StatusDistrict) => d.outside ? "outside" as const : "own" as const;
  const blocks = districts.map((d): Block => {
    const [x, z] = centre(d), b = box(d);
    return { id: d.id, center: [x, SLAB / 2, z], size: [b.w, SLAB, b.d], tone: tone(d) };
  });
  const labels = districts.map((d): Label => {
    const b = box(d);
    return { id: d.id, name: d.name, center: [b.x + b.w - BAND / 2, SLAB, b.y + b.d / 2], length: Math.max(0, b.d - 2 * PAD), tone: tone(d) };
  });
  const strips: Strip[] = [];
  for (const [a, z] of links) {
    const da = byId.get(a ?? ""), dz = byId.get(z ?? "");
    if (!da || !dz) continue;
    const [ax, az] = centre(da), [zx, zz] = centre(dz);
    strips.push({ from: da.id, to: dz.id, start: [ax, STRIP_Y, az], end: [zx, STRIP_Y, zz] });
  }
  const g = slab(bounds(districts), GROUND_MARGIN);
  const own = districts.filter((d) => !d.outside);
  const p = own.length > 0 ? slab(bounds(own), PLINTH_MARGIN) : null;
  const middle: Vec3 = [g.cx, 0, g.cz];
  return {
    blocks, labels, strips,
    ground: { center: middle, size: [g.w, g.d] },
    plinth: p && { center: [p.cx, PLINTH_HEIGHT / 2, p.cz], size: [p.w, PLINTH_HEIGHT, p.d] },
    middle,
  };
}

// pinsOf is where each district's markers stand on its slab: like a column
// chart, a column per status running back from the label, in timeline order
// from the left of the view (the camera looks from the +x +z corner, so its
// left is high z): done, in review, in progress and on in MORNING's order,
// then outside blockers. Markers on a district the map lacks are left out.
export function pinsOf(districts: StatusDistrict[], markers: Map<string, Marker[]>): Pin[] {
  return districts.flatMap((d) => {
    const groups = new Map<number, Marker[]>();
    for (const m of markers.get(d.id) ?? []) {
      const g = groups.get(rank(m)) ?? [];
      g.push(m);
      groups.set(rank(m), g);
    }
    const cols = [...groups].sort(([a], [b]) => a - b).map(([, ms]) => ms);
    const slots = columns(box(d), cols.map((ms) => ms.length));
    return cols.flatMap((ms, i) => ms.map((marker, j) => ({ marker, district: d.id, at: [slots[i]![j]![0], SLAB, slots[i]![j]![1]] as Vec3 })));
  });
}

// PITCH is the spacing of pins on an uncrowded district; GAP the space
// between columns, in pitches.
const PITCH = 0.4;
const GAP = 0.6;

// columns is where the pins of columns of counts stand on b, as grid (x, y):
// each column as many lanes wide as it needs to fit between the label and the
// back edge, filled a row at a time from the front, and the columns centred
// left to right. A crowded district packs them closer, and a district too
// small for its label keeps them on its slab all the same.
function columns(b: Box, counts: number[]): [number, number][][] {
  const long = Math.max(0, b.w - BAND - PAD), wide = Math.max(0, b.d - 2 * PAD);
  let p = PITCH, rows = 1, lanes: number[] = [], span = 0;
  for (; ; p *= 0.92) {
    rows = Math.max(1, Math.floor(long / p));
    lanes = counts.map((c) => Math.ceil(c / rows));
    span = (lanes.reduce((a, n) => a + n, 0) - 1 + GAP * (counts.length - 1)) * p;
    if (span <= wide || p < 0.02) break;
  }
  const front = b.x + b.w - BAND - p / 2;
  let z = b.y + b.d / 2 + span / 2;
  return counts.map((c, i) => {
    const n = lanes[i]!, left = z;
    z -= (n + GAP) * p;
    return Array.from({ length: c }, (_, j): [number, number] => [
      clamp(front - Math.floor(j / n) * p, b.x, b.x + b.w),
      clamp(left - (j % n) * p, b.y, b.y + b.d),
    ]);
  });
}

// clamp keeps a pin on its slab, however small the slab.
const clamp = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v));

// rank is a marker's place in a district's timeline.
const rank = (m: Marker) => m.kind === "blocker" ? MORNING.length : MORNING.indexOf(statusOf(m.t));

// markerId is a marker's ticket or blocker identifier.
export const markerId = (m: Marker) => m.kind === "ticket" ? m.t.identifier : m.b.identifier;

// Pin is one marker where it stands.
export type Pin = { marker: Marker; at: Vec3; district: string };

// R is a ball's radius on an uncrowded district; a crowded one shrinks its
// balls so they never touch.
export const R = 0.15;

export const colorOf = (m: Marker) => m.kind === "blocker" ? BLOCKER_COLOR : STATUS[statusOf(m.t)].color;

// radii is each district's ball radius: R, or less where its markers stand
// closer than 2.5 R.
export function radii(pins: Pin[]): Map<string, number> {
  const out = new Map<string, number>();
  for (const p of pins) {
    let r = out.get(p.district) ?? R;
    for (const q of pins) {
      if (q === p || q.district !== p.district) continue;
      r = Math.min(r, Math.hypot(p.at[0] - q.at[0], p.at[2] - q.at[2]) / 2.5);
    }
    out.set(p.district, r);
  }
  return out;
}
