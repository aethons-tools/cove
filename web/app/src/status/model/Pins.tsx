import { useFrame, useThree } from "@react-three/fiber";
import { useEffect, useMemo, useRef } from "react";
import type { Group } from "three";
import type { Marker } from "../IsoMap";
import { BLOCKER_COLOR, STATUS, statusOf } from "../statuses";
import { markerId } from "./Overlay";
import type { Vec3 } from "./scene";

export type Pin = { marker: Marker; at: Vec3; district: string };

// R is a ball's radius on an uncrowded district; a crowded one shrinks its
// balls so they never touch.
const R = 0.15;
// PULSE is an in-progress ball's breath: its period in seconds, the scale it
// swells to, and the frame rate it's drawn at.
const PULSE = { period: 1.6, swell: 1.25, fps: 15 };

const colorOf = (m: Marker) => m.kind === "blocker" ? BLOCKER_COLOR : STATUS[statusOf(m.t)].color;

// radii is each district's ball radius: R, or less where its markers stand
// closer than 2.5 R.
function radii(pins: Pin[]): Map<string, number> {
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

// Pins is the markers on the 3D map: a done ticket a flat dot on its
// district's top, being built in; anything else a ball resting on it, in its
// status colour. In-progress balls pulse; the highlighted one wears a ring.
export function Pins({ pins, highlight }: { pins: Pin[]; highlight: string }) {
  const r = useMemo(() => radii(pins), [pins]);
  const pulsing = useRef(new Set<Group>());
  const anyPulse = pins.some((p) => p.marker.kind === "ticket" && statusOf(p.marker.t) === "progress");
  usePulse(anyPulse);
  useFrame(({ clock }) => {
    const s = 1 + (PULSE.swell - 1) * (0.5 - 0.5 * Math.cos((clock.elapsedTime / PULSE.period) * 2 * Math.PI));
    for (const g of pulsing.current) g.scale.setScalar(s);
  });
  return (
    <group>
      {pins.map((p) => {
        const m = p.marker, id = markerId(m), rr = r.get(p.district) ?? R, color = colorOf(m);
        const done = m.kind === "ticket" && statusOf(m.t) === "done";
        const progress = m.kind === "ticket" && statusOf(m.t) === "progress";
        return (
          <group key={`${m.kind}:${id}`} position={p.at}>
            {done ? (
              <mesh rotation-x={-Math.PI / 2} position-y={0.004}>
                <circleGeometry args={[rr * 0.7, 24]} />
                <meshStandardMaterial color={color} roughness={0.7} />
              </mesh>
            ) : (
              <group position-y={rr} ref={progress ? (g) => { if (!g) return; pulsing.current.add(g); return () => { pulsing.current.delete(g); }; } : undefined}>
                <mesh castShadow>
                  <sphereGeometry args={[rr, 24, 16]} />
                  <meshStandardMaterial color={color} roughness={0.35} emissive={color} emissiveIntensity={0.35} />
                </mesh>
              </group>
            )}
            {highlight === id && (
              <mesh rotation-x={-Math.PI / 2} position-y={0.006}>
                <ringGeometry args={[rr * 1.3, rr * 1.6, 32]} />
                <meshBasicMaterial color="#ffffff" />
              </mesh>
            )}
          </group>
        );
      })}
    </group>
  );
}

// usePulse draws PULSE.fps frames a second while on, the page is shown,
// the canvas has a size and the viewer hasn't asked for less motion.
function usePulse(on: boolean) {
  const { invalidate, size } = useThree();
  const shown = size.width > 0 && size.height > 0;
  useEffect(() => {
    if (!on || !shown || matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    let timer = 0;
    const start = () => { if (!timer && !document.hidden) timer = window.setInterval(() => invalidate(), 1000 / PULSE.fps); };
    const stop = () => { window.clearInterval(timer); timer = 0; };
    const onVisibility = () => (document.hidden ? stop() : start());
    start();
    document.addEventListener("visibilitychange", onVisibility);
    return () => { stop(); document.removeEventListener("visibilitychange", onVisibility); };
  }, [on, shown, invalidate]);
}
