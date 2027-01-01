import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode, type WheelEvent } from "react";
import { markersOf, type MapProps, type Marker } from "../map";
import { shade } from "../iso";
import { statusOf } from "../statuses";
import { overview, projector, zoomed, ZOOM_MAX, ZOOM_MIN, type Projector } from "./camera";
import { GREY, GROUND, INK, TEXT, WHITE } from "./palette";
import { colorOf, markerId, pinsOf, R, radii, sceneOf, type Label, type Pin, type Vec3 } from "./scene";

// FOV is the camera's vertical field of view, in degrees; EASE how long a
// zoom takes, in milliseconds.
const FOV = 35;
const EASE = 350;
// SUN is where a point's shadow falls per unit of its height, in grid (x, z):
// the key light shines from the back left.
const SUN = [1.1, 0.5];
// SIDE is the shade of a slab's two faces toward the camera: the +z one, on
// the view's left, and the +x one, on its right.
const SIDE = { z: 0.93, x: 0.85 };

const add = (a: Vec3, b: Vec3): Vec3 => [a[0] + b[0], a[1] + b[1], a[2] + b[2]];

const activate = (f: () => void) => ({
  role: "button", tabIndex: 0,
  onClick: (e: { stopPropagation: () => void }) => { e.stopPropagation(); f(); },
  onKeyDown: (e: KeyboardEvent) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); e.stopPropagation(); f(); } },
});

// ModelMap is the status view's map as a study model
// (docs/superpowers/specs/2026-12-23-status-map-3d-design.md), drawn in SVG:
// the scene (scene.ts) projected through a perspective camera (camera.ts) by
// hand, with soft shadows and shaded balls for lighting. It draws only when
// something changes.
export function ModelMap(p: MapProps) {
  const scene = useMemo(() => sceneOf(p.districts, p.links), [p.districts, p.links]);
  const { districts, tickets, outside } = p;
  const pins = useMemo(() => pinsOf(districts, markersOf({ districts, tickets, outside })), [districts, tickets, outside]);
  const shown = useMemo(() => pins.filter((q) => !(q.marker.kind === "ticket" && p.hidden.has(statusOf(q.marker.t)))), [pins, p.hidden]);
  const r = useMemo(() => radii(pins), [pins]);
  const [ref, size] = useSize();
  const zoom = useZoom();
  const P = useMemo(() => {
    if (size.w <= 0 || size.h <= 0) return null;
    return projector(zoomed(overview(scene, size.w / size.h, FOV), zoom.now), size.w, size.h, FOV);
  }, [scene, size, zoom.now]);
  const pts = (P: Projector, qs: Vec3[]) => qs.map((q) => { const s = P(q); return `${s.x.toFixed(1)},${s.y.toFixed(1)}`; }).join(" ");

  let body: ReactNode = null;
  if (P) {
    const blur = P(scene.middle).scale;
    const slabs = [...scene.blocks].sort((a, b) => P(b.center).depth - P(a.center).depth);
    const balls = [...shown].sort((a, b) => P(b.at).depth - P(a.at).depth);
    const ground = (x0: number, z0: number, x1: number, z1: number, y = 0, dx = 0, dz = 0): Vec3[] =>
      [[x0 + dx, y, z0 + dz], [x1 + dx, y, z0 + dz], [x1 + dx, y, z1 + dz], [x0 + dx, y, z1 + dz]];
    const faces = (c: Vec3, s: Vec3) => {
      const [x0, x1, z0, z1, y1] = [c[0] - s[0] / 2, c[0] + s[0] / 2, c[2] - s[2] / 2, c[2] + s[2] / 2, c[1] + s[1] / 2];
      return {
        top: ground(x0, z0, x1, z1, y1),
        z: [[x0, 0, z1], [x1, 0, z1], [x1, y1, z1], [x0, y1, z1]] as Vec3[],
        x: [[x1, 0, z0], [x1, 0, z1], [x1, y1, z1], [x1, y1, z0]] as Vec3[],
        shadow: ground(x0, z0, x1, z1, 0, SUN[0]! * y1, SUN[1]! * y1),
        foot: ground(x0 - 0.05, z0 - 0.05, x1 + 0.05, z1 + 0.05),
      };
    };
    const solid = (key: string, c: Vec3, s: Vec3, color: string, extra?: ReactNode) => {
      const f = faces(c, s);
      return (
        <g key={key}>
          <polygon points={pts(P, f.z)} style={{ fill: shade(color, SIDE.z) }} />
          <polygon points={pts(P, f.x)} style={{ fill: shade(color, SIDE.x) }} />
          <polygon className="top" points={pts(P, f.top)} style={{ fill: color }} />
          {extra}
        </g>
      );
    };
    body = (
      <>
        <defs>
          <filter id="model-soft" x="-20%" y="-20%" width="140%" height="140%"><feGaussianBlur stdDeviation={0.12 * blur} /></filter>
          <filter id="model-ao" x="-20%" y="-20%" width="140%" height="140%"><feGaussianBlur stdDeviation={0.05 * blur} /></filter>
          {[...new Set(shown.map((q) => colorOf(q.marker)))].map((c) => (
            <radialGradient key={c} id={gradientId(c)} cx="38%" cy="32%" r="70%">
              <stop offset="0" style={{ stopColor: tint(c, 0.55) }} /><stop offset="0.55" style={{ stopColor: c }} /><stop offset="1" style={{ stopColor: shade(c, 0.72) }} />
            </radialGradient>
          ))}
        </defs>
        <rect width={size.w} height={size.h} style={{ fill: GROUND }} onClick={() => { zoom.set(1); p.onGround(); }} />
        <g opacity={0.22} filter="url(#model-soft)">
          {scene.plinth && <polygon points={pts(P, faces(scene.plinth.center, scene.plinth.size).shadow)} />}
          {slabs.map((b) => <polygon key={b.id} points={pts(P, faces(b.center, b.size).shadow)} />)}
        </g>
        {scene.plinth && solid("plinth", scene.plinth.center, scene.plinth.size, WHITE)}
        {scene.strips.map((l) => <line key={`${l.from}-${l.to}`} {...line(P, l.start, l.end)} style={{ stroke: shade(WHITE, 0.9) }} strokeWidth={0.08 * blur} />)}
        <g opacity={0.3} filter="url(#model-ao)">
          {slabs.map((b) => <polygon key={b.id} points={pts(P, faces(b.center, b.size).foot)} transform={`translate(0 ${0.02 * blur})`} />)}
        </g>
        {slabs.map((b) => {
          const d = p.districts.find((x) => x.id === b.id);
          const label = scene.labels.find((l) => l.id === b.id);
          return (
            <g key={b.id} className={p.selected === b.id ? "slab sel" : "slab"} aria-label={d?.name ?? b.id} {...activate(() => d && p.onDistrict(d))}>
              {solid(b.id, b.center, b.size, b.tone === "own" ? WHITE : GREY, label && <Printed P={P} label={label} selected={p.selected === b.id} />)}
            </g>
          );
        })}
        <g opacity={0.25} filter="url(#model-ao)">
          {balls.filter((q) => !done(q.marker)).map((q) => {
            const rr = r.get(q.district) ?? R, s = P(add(q.at, [SUN[0]! * rr * 0.6, 0, SUN[1]! * rr * 0.6]));
            return <ellipse key={markerId(q.marker)} cx={s.x} cy={s.y} rx={rr * s.scale} ry={rr * s.scale * 0.8} />;
          })}
        </g>
        {balls.map((q) => <Ball key={`${q.marker.kind}:${markerId(q.marker)}`} P={P} pin={q} r={r.get(q.district) ?? R} highlight={p.highlight === markerId(q.marker)} onMarker={p.onMarker} />)}
      </>
    );
  }
  const onWheel = (e: WheelEvent) => zoom.set((z) => Math.max(ZOOM_MIN, Math.min(ZOOM_MAX, z * (e.deltaY < 0 ? 1.12 : 0.9))));
  return (
    <div className="model-map" ref={ref} onWheel={onWheel}>
      <svg width={size.w} height={size.h} role="group" aria-label={`${p.title} map`}>{body}</svg>
    </div>
  );
}

const done = (m: Marker) => m.kind === "ticket" && statusOf(m.t) === "done";

// tint is colour, a token's var() too, lightened toward white by f.
const tint = (colour: string, f: number): string => `color-mix(in srgb, ${colour} ${Math.round((1 - f) * 100)}%, white)`;

// gradientId is the id of the ball gradient in colour, a token's var().
const gradientId = (colour: string) => `model-${colour.replace(/[^\w-]+/g, "")}`;

const line = (P: Projector, a: Vec3, b: Vec3) => {
  const s = P(a), e = P(b);
  return { x1: s.x, y1: s.y, x2: e.x, y2: e.y };
};

// Printed is a district's name printed on its slab, reading left to right
// from the camera along the front edge, shrunk to fit it: SVG text mapped
// onto the slab's top by the projection's local affine at the label's centre.
function Printed({ P, label, selected }: { P: Projector; label: Label; selected: boolean }) {
  const u = 0.01; // a text unit, in world units
  const c = P(label.center), along = P(add(label.center, [0, 0, -u])), up = P(add(label.center, [-u, 0, 0]));
  const size = Math.min(TEXT, label.length / (0.58 * label.name.length)) / u;
  const m = [along.x - c.x, along.y - c.y, c.x - up.x, c.y - up.y, c.x, c.y].map((v) => v.toFixed(4)).join(" ");
  return (
    <text transform={`matrix(${m})`} fontSize={size} fontWeight={600} fontFamily="system-ui, sans-serif" textAnchor="middle"
      dominantBaseline="central" style={{ fill: selected ? INK.selected : INK[label.tone] }} pointerEvents="none">{label.name}</text>
  );
}

// Ball is a pin: a done ticket a flat dot printed on its slab, anything else
// a shaded ball resting on it, in its status colour. In-progress balls pulse;
// the highlighted one wears a ring.
function Ball({ P, pin, r, highlight, onMarker }: { P: Projector; pin: Pin; r: number; highlight: boolean; onMarker: (m: Marker) => void }) {
  const m = pin.marker, id = markerId(m), color = colorOf(m), title = m.kind === "ticket" ? m.t.title : m.b.title;
  const g = P(pin.at), c = P(add(pin.at, [0, r, 0]));
  const squash = Math.abs(P(add(pin.at, [r, 0, r])).y - g.y) / (Math.SQRT2 * r * g.scale) || 0.8;
  const progress = m.kind === "ticket" && statusOf(m.t) === "progress";
  return (
    <g className="pin" data-district={pin.district} data-marker={id} aria-label={m.kind === "ticket" ? `${id} ${title}` : `${id} ${title} (blocker)`} {...activate(() => onMarker(m))}>
      <title>{`${id} · ${title}`}</title>
      {highlight && <ellipse cx={g.x} cy={g.y} rx={r * 1.5 * g.scale} ry={r * 1.5 * g.scale * squash} fill="none" style={{ stroke: "var(--focus)" }} strokeWidth={r * 0.3 * g.scale} />}
      {done(m)
        ? <ellipse cx={g.x} cy={g.y} rx={r * 0.7 * g.scale} ry={r * 0.7 * g.scale * squash} style={{ fill: color }} />
        : <circle className={progress ? "pulse" : undefined} cx={c.x} cy={c.y} r={r * c.scale} fill={`url(#${gradientId(color)})`} />}
    </g>
  );
}

// FALLBACK is the size drawn at before the element has one (or where it
// never will, as in tests).
const FALLBACK = { w: 960, h: 600 };

// useSize is an element's size in CSS pixels, kept up to date.
function useSize(): [(el: HTMLDivElement | null) => void, { w: number; h: number }] {
  const [size, setSize] = useState(FALLBACK);
  // The ref is stable: a new one would make React reattach it, and the new
  // observer's first report would re-render the map every frame.
  const ref = useCallback((el: HTMLDivElement | null) => {
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(([e]) => { if (e) {
      const w = Math.round(e.contentRect.width), h = Math.round(e.contentRect.height);
      if (w > 0 && h > 0) setSize((s) => s.w === w && s.h === h ? s : { w, h });
    } });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return [ref, size];
}

// useZoom is the wheel's zoom, easing to each new value over EASE.
function useZoom() {
  const [to, set] = useState(1);
  const [now, setNow] = useState(1);
  const from = useRef(1);
  useEffect(() => {
    const start = performance.now(), a = from.current;
    const ease = matchMedia("(prefers-reduced-motion: reduce)").matches ? 0 : EASE;
    let raf = 0;
    const step = () => {
      const t = ease ? Math.min(1, (performance.now() - start) / ease) : 1, v = a + (to - a) * (1 - (1 - t) ** 3);
      from.current = v;
      setNow(v);
      if (t < 1) raf = requestAnimationFrame(step);
    };
    raf = requestAnimationFrame(step);
    return () => cancelAnimationFrame(raf);
  }, [to]);
  return { now, set };
}
