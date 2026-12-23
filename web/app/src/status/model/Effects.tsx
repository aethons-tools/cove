import { useFrame, useThree } from "@react-three/fiber";
import { DepthOfField, EffectComposer, N8AO, SMAA, ToneMapping } from "@react-three/postprocessing";
import { ToneMappingMode, type DepthOfFieldEffect } from "postprocessing";
import { useEffect, useMemo, useRef } from "react";
import { Vector3 } from "three";
import { focusOn, type Vec3 } from "./camera";

// EASE is how long a focus pull takes, in milliseconds.
const EASE = 350;
// RANGE is how deep the sharp band is, in world units: about two districts.
const RANGE = 7;

// Effects is the map's post-processing: ambient occlusion, a shallow depth of
// field that makes the model read as a miniature (tilt-shift), tone mapping
// and antialiasing. The focus eases onto point over EASE whenever it moves.
export function Effects({ point }: { point: Vec3 }) {
  const { camera, invalidate } = useThree();
  const dof = useRef<DepthOfFieldEffect>(null);
  const dir = useMemo(() => new Vector3(), []);
  const ease = useRef({ from: point, to: point, start: 0, now: point });
  useEffect(() => {
    const e = ease.current;
    if (e.to.join() !== point.join()) ease.current = { from: e.now, to: point, start: performance.now(), now: e.now };
    invalidate();
  }, [point, invalidate]);
  useFrame(() => {
    const e = ease.current;
    const reduced = matchMedia("(prefers-reduced-motion: reduce)").matches;
    const t = reduced ? 1 : Math.min(1, (performance.now() - e.start) / EASE);
    const k = 1 - (1 - t) ** 3;
    e.now = [0, 1, 2].map((i) => e.from[i]! + (e.to[i]! - e.from[i]!) * k) as Vec3;
    if (t < 1) invalidate();
    const fwd = camera.getWorldDirection(dir);
    const pos = camera.position;
    const view = { position: [pos.x, pos.y, pos.z] as Vec3, target: [pos.x + fwd.x, pos.y + fwd.y, pos.z + fwd.z] as Vec3 };
    if (dof.current) dof.current.cocMaterial.worldFocusDistance = focusOn(view, e.now);
  });
  return (
    <EffectComposer multisampling={0}>
      <N8AO aoRadius={2} intensity={5} distanceFalloff={1} quality="high" />
      <DepthOfField ref={dof} worldFocusDistance={30} worldFocusRange={RANGE} bokehScale={2} />
      <ToneMapping mode={ToneMappingMode.NEUTRAL} />
      <SMAA />
    </EffectComposer>
  );
}
