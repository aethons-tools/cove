// The 3D status map's scene (docs/superpowers/specs/2026-12-23-status-map-3d-design.md):
// the map's districts as blocks, its links as strips on the ground, and
// where each marker stands, in world units. Grid (x, y) at height z is world
// (x, z, y): three's y is up. Plain tuples, no three.js, so it tests in node.
import type { StatusDistrict } from "../../api/types";
import type { Marker } from "../IsoMap";
import { bounds, box, markerSlots, type Bounds } from "../iso";
import { MORNING, statusOf } from "../statuses";

export type Vec3 = [number, number, number];

// Block is one district: its centre, its size [w, h, d], and its tone (the
// project's own, or a system it talks to and the lot).
export type Block = { id: string; center: Vec3; size: Vec3; tone: "own" | "outside" };

// Strip is one link, between two districts' centres, on the ground.
export type Strip = { from: string; to: string; start: Vec3; end: Vec3 };

export type Scene = {
  blocks: Block[];
  strips: Strip[];
  ground: { center: Vec3; size: [number, number] };
  plinth: { center: Vec3; size: Vec3 } | null; // under the project's own districts
  middle: Vec3; // the ground's centre: where the camera and the focus rest
};

// GROUND_MARGIN and PLINTH_MARGIN are the room around the districts, as
// IsoMap draws its ground and Region; PLINTH_HEIGHT is the plinth's.
const GROUND_MARGIN = 0.8;
const PLINTH_MARGIN = 0.4;
const PLINTH_HEIGHT = 0.08;
// STRIP_Y is a strip's height: on top of the plinth.
const STRIP_Y = PLINTH_HEIGHT + 0.015;

const top = (d: StatusDistrict): Vec3 => {
  const b = box(d);
  return [b.x + b.w / 2, b.h, b.y + b.d / 2];
};

const slab = (b: Bounds, margin: number) => ({
  cx: (b.x0 + b.x1) / 2, cz: (b.y0 + b.y1) / 2, w: b.x1 - b.x0 + 2 * margin, d: b.y1 - b.y0 + 2 * margin,
});

export function sceneOf(districts: StatusDistrict[], links: string[][]): Scene {
  const byId = new Map(districts.map((d) => [d.id, d]));
  const blocks = districts.map((d): Block => {
    const [x, h, z] = top(d);
    const b = box(d);
    return { id: d.id, center: [x, h / 2, z], size: [b.w, b.h, b.d], tone: d.outside ? "outside" : "own" };
  });
  const strips: Strip[] = [];
  for (const [a, z] of links) {
    const da = byId.get(a ?? ""), dz = byId.get(z ?? "");
    if (!da || !dz) continue;
    const [ax, , az] = top(da), [zx, , zz] = top(dz);
    strips.push({ from: da.id, to: dz.id, start: [ax, STRIP_Y, az], end: [zx, STRIP_Y, zz] });
  }
  const g = slab(bounds(districts), GROUND_MARGIN);
  const own = districts.filter((d) => !d.outside);
  const p = own.length > 0 ? slab(bounds(own), PLINTH_MARGIN) : null;
  const middle: Vec3 = [g.cx, 0, g.cz];
  return {
    blocks, strips,
    ground: { center: middle, size: [g.w, g.d] },
    plinth: p && { center: [p.cx, PLINTH_HEIGHT / 2, p.cz], size: [p.w, PLINTH_HEIGHT, p.d] },
    middle,
  };
}

// pinsOf is where each district's markers stand on its top face, in the
// slots IsoMap gives them, read as a timeline from the left of the view
// (the camera looks from the +x +z corner, so its left is low x - z): done,
// in review, in progress and on in MORNING's order, then outside blockers.
// Markers on a district the map lacks are left out.
export function pinsOf(districts: StatusDistrict[], markers: Map<string, Marker[]>): { marker: Marker; at: Vec3; district: string }[] {
  return districts.flatMap((d) => {
    const ms = [...(markers.get(d.id) ?? [])].sort((a, b) => rank(a) - rank(b));
    const slots = markerSlots(d, ms.length).sort((a, b) => (a.x - a.y) - (b.x - b.y) || (b.x + b.y) - (a.x + a.y));
    return ms.map((marker, i) => ({ marker, district: d.id, at: [slots[i]!.x, d.height, slots[i]!.y] as Vec3 }));
  });
}

// rank is a marker's place in a district's timeline.
const rank = (m: Marker) => m.kind === "blocker" ? MORNING.length : MORNING.indexOf(statusOf(m.t));
