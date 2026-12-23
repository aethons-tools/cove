// The 3D status map's camera: a high perspective view of the map, pitched
// down and turned so the map reads as IsoMap's does, and the wheel's zoom
// along its line of sight. Plain tuples, no three.js, so it tests in node.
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

// fits reports whether every corner of the ground falls inside the view, with
// MARGIN to spare, from distance dist.
function fits(scene: Scene, aspect: number, fovDeg: number, dist: number): boolean {
  const f: Vec3 = [-back[0], -back[1], -back[2]];
  const rn = Math.hypot(f[2], f[0]);
  const r: Vec3 = [-f[2] / rn, 0, f[0] / rn]; // f × up, normalized
  const u: Vec3 = [r[1] * f[2] - r[2] * f[1], r[2] * f[0] - r[0] * f[2], r[0] * f[1] - r[1] * f[0]];
  const pos = at(scene.middle, dist);
  const tan = Math.tan(rad(fovDeg) / 2);
  const [cx, , cz] = scene.ground.center;
  const [w, d] = scene.ground.size;
  for (const [x, z] of [[cx - w / 2, cz - d / 2], [cx + w / 2, cz - d / 2], [cx + w / 2, cz + d / 2], [cx - w / 2, cz + d / 2]] as [number, number][]) {
    const p: Vec3 = [x - pos[0], -pos[1], z - pos[2]];
    const depth = p[0] * f[0] + p[1] * f[1] + p[2] * f[2];
    if (depth <= 0) return false;
    const sx = (p[0] * r[0] + p[2] * r[2]) / (depth * tan * aspect);
    const sy = (p[0] * u[0] + p[1] * u[1] + p[2] * u[2]) / (depth * tan);
    if (Math.abs(sx) * MARGIN > 1 || Math.abs(sy) * MARGIN > 1) return false;
  }
  return true;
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

// focusOn is how far point lies from the camera along its line of sight: the
// depth of field's focus distance for it.
export function focusOn(view: View, point: Vec3): number {
  const [p, t] = [view.position, view.target];
  const f: Vec3 = [t[0] - p[0], t[1] - p[1], t[2] - p[2]];
  const n = Math.hypot(...f);
  return ((point[0] - p[0]) * f[0] + (point[1] - p[1]) * f[1] + (point[2] - p[2]) * f[2]) / n;
}
