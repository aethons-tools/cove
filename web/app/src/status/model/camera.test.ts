// @vitest-environment node
import { describe, expect, it } from "vitest";
import { jamMap } from "./fixture";
import { overview, projector, type Vec3, type View, zoomed } from "./camera";
import { sceneOf } from "./scene";

const sub = (a: Vec3, b: Vec3): Vec3 => [a[0] - b[0], a[1] - b[1], a[2] - b[2]];
const dot = (a: Vec3, b: Vec3) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2];
const cross = (a: Vec3, b: Vec3): Vec3 => [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]];
const unit = (a: Vec3): Vec3 => { const n = Math.hypot(...a); return [a[0] / n, a[1] / n, a[2] / n]; };

// ndc is point p in normalized device coordinates, as a three.js
// PerspectiveCamera at view v (up +y) would put it.
function ndc(v: View, aspect: number, fovDeg: number, p: Vec3): [number, number] {
  const f = unit(sub(v.target, v.position));
  const r = unit(cross(f, [0, 1, 0]));
  const u = cross(r, f);
  const d = sub(p, v.position);
  const t = Math.tan((fovDeg * Math.PI) / 360) * dot(d, f);
  return [dot(d, r) / (t * aspect), dot(d, u) / t];
}

const scene = sceneOf(jamMap.districts, jamMap.links);

describe("overview", () => {
  it("looks down at 55° from the +x +y side, at the map's middle", () => {
    const v = overview(scene, 1.6, 35);
    const [dx, dy, dz] = sub(v.position, v.target);
    expect((Math.atan2(dy, Math.hypot(dx, dz)) * 180) / Math.PI).toBeCloseTo(55);
    expect(dx).toBeCloseTo(dz);
    expect(dx).toBeGreaterThan(0);
    expect(v.target).toEqual(scene.middle);
  });

  for (const aspect of [0.8, 1.6, 2.4]) {
    it(`frames the whole ground at aspect ${aspect}`, () => {
      const v = overview(scene, aspect, 35);
      const [cx, , cz] = scene.ground.center;
      const [w, d] = scene.ground.size;
      const corners: Vec3[] = [[cx - w / 2, 0, cz - d / 2], [cx + w / 2, 0, cz - d / 2], [cx + w / 2, 0, cz + d / 2], [cx - w / 2, 0, cz + d / 2]];
      const ps = corners.map((c) => ndc(v, aspect, 35, c));
      for (const [x, y] of ps) {
        expect(Math.abs(x)).toBeLessThanOrEqual(1);
        expect(Math.abs(y)).toBeLessThanOrEqual(1);
      }
      // and fills it: some corner is near an edge, within the 8% margin
      expect(Math.max(...ps.flatMap(([x, y]) => [Math.abs(x), Math.abs(y)]))).toBeGreaterThan(0.85);
    });
  }
});

describe("zoomed", () => {
  const v = overview(scene, 1.6, 35);
  const dist = (w: View) => Math.hypot(...sub(w.position, w.target));
  it("moves the camera along its line of sight", () => {
    const z = zoomed(v, 2);
    expect(z.target).toEqual(v.target);
    expect(dist(z)).toBeCloseTo(dist(v) / 2);
  });
  it("clamps zoom to 0.6× and 3×", () => {
    expect(zoomed(v, 10)).toEqual(zoomed(v, 3));
    expect(zoomed(v, 0.1)).toEqual(zoomed(v, 0.6));
  });
});

describe("projector", () => {
  it("puts points where three's perspective camera does, in pixels", () => {
    const v = zoomed(overview(scene, 1.6, 35), 1.7);
    const at = projector(v, 1600, 1000, 35);
    for (const p of [[0, 0, 0], [11.6, 1, 11], [-4.6, 0.3, 7], [5.5, 0, 5.5]] as Vec3[]) {
      const [x, y] = ndc(v, 1.6, 35, p);
      expect(at(p).x).toBeCloseTo((x + 1) * 800, 6);
      expect(at(p).y).toBeCloseTo((1 - y) * 500, 6);
    }
  });

  it("spans more pixels per unit nearer the camera", () => {
    const at = projector(overview(scene, 1.6, 35), 1600, 1000, 35);
    expect(at([11, 0, 11]).scale).toBeGreaterThan(at([0, 0, 0]).scale);
    expect(at([11, 0, 11]).depth).toBeLessThan(at([0, 0, 0]).depth);
  });
});
