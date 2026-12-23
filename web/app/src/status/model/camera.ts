// The status map's camera: a high perspective view of the map, pitched down
// and turned to look from the grid's +x +y corner, the wheel's zoom along its
// line of sight, and its projection onto the screen. Plain tuples, so it
// tests in node.
import type { Scene, Vec3 } from "./scene";

export type { Vec3 } from "./scene";

// View is where the camera stands and what it looks at.
export type View = { position: Vec3; target: Vec3 };

export const PITCH_DEG = 55;
export const YAW_DEG = 45;
export const ZOOM_MIN = 0.6;
export const ZOOM_MAX = 3;
// MARGIN is the room left around the ground in the overview.
const MARGIN = 1.08;

const rad = (deg: number) => (deg * Math.PI) / 180;

// back is the unit vector from the target to the camera: up at PITCH_DEG,
// toward the grid's +x +y corner at YAW_DEG.
const back: Vec3 = [
  Math.cos(rad(PITCH_DEG)) * Math.sin(rad(YAW_DEG)),
  Math.sin(rad(PITCH_DEG)),
  Math.cos(rad(PITCH_DEG)) * Math.cos(rad(YAW_DEG)),
];

const at = (target: Vec3, dist: number): Vec3 => [target[0] + back[0] * dist, target[1] + back[1] * dist, target[2] + back[2] * dist];

// Basis is the camera's frame: forward f, right r and up u, unit vectors.
type Basis = { f: Vec3; r: Vec3; u: Vec3 };

const basis = ((): Basis => {
  const f: Vec3 = [-back[0], -back[1], -back[2]];
  const rn = Math.hypot(f[2], f[0]);
  const r: Vec3 = [-f[2] / rn, 0, f[0] / rn]; // f × up, normalized
  const u: Vec3 = [r[1] * f[2] - r[2] * f[1], r[2] * f[0] - r[0] * f[2], r[0] * f[1] - r[1] * f[0]];
  return { f, r, u };
})();

// toView is world point q from pos: its depth along the line of sight, and
// where it falls in normalized device coordinates (-1..1 across the view).
function toView(pos: Vec3, q: Vec3, aspect: number, tan: number): { depth: number; x: number; y: number } {
  const { f, r, u } = basis;
  const p: Vec3 = [q[0] - pos[0], q[1] - pos[1], q[2] - pos[2]];
  const depth = p[0] * f[0] + p[1] * f[1] + p[2] * f[2];
  return {
    depth,
    x: (p[0] * r[0] + p[1] * r[1] + p[2] * r[2]) / (depth * tan * aspect),
    y: (p[0] * u[0] + p[1] * u[1] + p[2] * u[2]) / (depth * tan),
  };
}

// fits reports whether every corner of the ground falls inside the view, with
// MARGIN to spare, from distance dist.
function fits(scene: Scene, aspect: number, fovDeg: number, dist: number): boolean {
  const pos = at(scene.middle, dist);
  const tan = Math.tan(rad(fovDeg) / 2);
  const [cx, , cz] = scene.ground.center;
  const [w, d] = scene.ground.size;
  for (const [x, z] of [[cx - w / 2, cz - d / 2], [cx + w / 2, cz - d / 2], [cx + w / 2, cz + d / 2], [cx - w / 2, cz + d / 2]] as [number, number][]) {
    const v = toView(pos, [x, 0, z], aspect, tan);
    if (v.depth <= 0) return false;
    if (Math.abs(v.x) * MARGIN > 1 || Math.abs(v.y) * MARGIN > 1) return false;
  }
  return true;
}

// Projector is where a world point falls on a width × height screen, in
// pixels from its top left, and how many pixels a world unit spans there.
export type Projector = (q: Vec3) => { x: number; y: number; depth: number; scale: number };

// projector is view's projection onto a width × height screen, through a
// perspective camera of vertical field of view fovDeg.
export function projector(view: View, width: number, height: number, fovDeg: number): Projector {
  const aspect = width / Math.max(1, height), tan = Math.tan(rad(fovDeg) / 2);
  return (q) => {
    const v = toView(view.position, q, aspect, tan);
    return { x: (v.x + 1) / 2 * width, y: (1 - v.y) / 2 * height, depth: v.depth, scale: height / (2 * tan * v.depth) };
  };
}

// overview is the view of the whole map: the camera as close as it can stand
// with the whole ground in frame.
export function overview(scene: Scene, aspect: number, fovDeg: number): View {
  let lo = 0.01, hi = 1e4;
  for (let i = 0; i < 60; i++) {
    const mid = (lo + hi) / 2;
    if (fits(scene, aspect, fovDeg, mid)) hi = mid;
    else lo = mid;
  }
  return { position: at(scene.middle, hi), target: scene.middle };
}

// zoomed is view zoomed by factor (clamped to ZOOM_MIN..ZOOM_MAX): the camera
// moved along its line of sight, factor times closer.
export function zoomed(view: View, factor: number): View {
  const k = 1 / Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, factor));
  const [t, p] = [view.target, view.position];
  return { target: t, position: [t[0] + (p[0] - t[0]) * k, t[1] + (p[1] - t[1]) * k, t[2] + (p[2] - t[2]) * k] };
}
