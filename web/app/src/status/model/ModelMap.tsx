import { Canvas, useFrame, useThree } from "@react-three/fiber";
import { Environment, Lightformer } from "@react-three/drei";
import { useEffect, useMemo, useRef, useState, type WheelEvent } from "react";
import { Object3D, Vector3 } from "three";
import { markersOf, type IsoMapProps } from "../IsoMap";
import { box } from "../iso";
import { statusOf } from "../statuses";
import { Blocks } from "./Blocks";
import { Effects } from "./Effects";
import { overview, zoomed, ZOOM_MAX, ZOOM_MIN } from "./camera";
import { markerId, Overlay, pinKey } from "./Overlay";
import { Pins, type Pin } from "./Pins";
import { pinsOf, sceneOf, type Scene } from "./scene";

// FOV is the camera's vertical field of view, in degrees.
const FOV = 35;
// EASE is how long a zoom takes, in milliseconds.
const EASE = 350;

type At = Map<string, [number, number]>;

type Props = IsoMapProps & { onContextLost: () => void };

// ModelMap is the status view's map as a white study model
// (docs/superpowers/specs/2026-12-23-status-map-3d-design.md): the districts
// as blocks under one soft key light, ambient occlusion, seen from a high
// perspective camera. It draws only when something changes.
export default function ModelMap(p: Props) {
  const scene = useMemo(() => sceneOf(p.districts, p.links), [p.districts, p.links]);
  const { districts, tickets, outside } = p;
  const pins = useMemo(() => pinsOf(districts, markersOf({ districts, tickets, outside })), [districts, tickets, outside]);
  const shown = useMemo(() => pins.filter((q) => !(q.marker.kind === "ticket" && p.hidden.has(statusOf(q.marker.t)))), [pins, p.hidden]);
  // The focus rests on the highlighted pin, else the selected district, else
  // the map's middle.
  const focus = useMemo(() => {
    const pin = pins.find((q) => markerId(q.marker) === p.highlight);
    if (pin) return pin.at;
    return scene.blocks.find((b) => b.id === p.selected)?.center ?? scene.middle;
  }, [pins, scene, p.highlight, p.selected]);
  const [zoom, setZoom] = useState(1);
  const [at, setAt] = useState<At>(new Map());
  const onWheel = (e: WheelEvent) => setZoom((z) => Math.max(ZOOM_MIN, Math.min(ZOOM_MAX, z * (e.deltaY < 0 ? 1.12 : 0.9))));
  return (
    <div className="model" onWheel={onWheel}>
      <Canvas shadows dpr={[1, 2]} frameloop="demand" camera={{ fov: FOV, near: 0.1, far: 500 }}
        aria-label={`${p.title} map`} onPointerMissed={() => p.onGround()}
        onCreated={({ gl }) => gl.domElement.addEventListener("webglcontextlost", p.onContextLost)}>
        <Rig scene={scene} zoom={zoom} pins={shown} districts={p.districts} onProject={setAt} />
        <Environment resolution={256} frames={1} environmentIntensity={2}>
          <Lightformer form="ring" intensity={2} position={[0, 10, 0]} rotation-x={Math.PI / 2} scale={40} />
          <Lightformer form="rect" intensity={0.5} position={[0, 4, -12]} scale={[40, 8, 1]} />
          <Lightformer form="rect" intensity={0.5} position={[0, 4, 12]} rotation-y={Math.PI} scale={[40, 8, 1]} />
          <Lightformer form="rect" intensity={0.5} position={[-12, 4, 0]} rotation-y={Math.PI / 2} scale={[40, 8, 1]} />
          <Lightformer form="rect" intensity={0.5} position={[12, 4, 0]} rotation-y={-Math.PI / 2} scale={[40, 8, 1]} />
        </Environment>
        <ambientLight intensity={0.15} />
        <KeyLight scene={scene} />
        <Blocks scene={scene} selected={p.selected} onBlock={(id) => { const d = p.districts.find((x) => x.id === id); if (d) p.onDistrict(d); }} />
        <Pins pins={shown} highlight={p.highlight} />
        <Effects point={focus} />
      </Canvas>
      <Overlay districts={p.districts} pins={pins} at={at} hidden={p.hidden} selected={p.selected} highlight={p.highlight}
        onDistrict={p.onDistrict} onMarker={p.onMarker} />
    </div>
  );
}

// Rig puts the camera at the overview for the canvas's shape, zoomed, easing
// to a new zoom over EASE, and reports where each district's label and each
// pin fall on screen whenever the camera, the map or the canvas changes.
function Rig({ scene, zoom, pins, districts, onProject }: { scene: Scene; zoom: number; pins: Pin[]; districts: IsoMapProps["districts"]; onProject: (at: At) => void }) {
  const { camera, size, invalidate } = useThree();
  const ease = useRef({ from: zoom, to: zoom, start: 0, now: zoom });
  const last = useRef("");
  useEffect(() => {
    const e = ease.current;
    if (e.to !== zoom) ease.current = { from: e.now, to: zoom, start: performance.now(), now: e.now };
  }, [zoom]);
  useEffect(() => { invalidate(); }, [scene, size, zoom, pins, districts, invalidate]);
  useFrame(() => {
    const e = ease.current;
    const reduced = matchMedia("(prefers-reduced-motion: reduce)").matches;
    const t = reduced ? 1 : Math.min(1, (performance.now() - e.start) / EASE);
    e.now = e.from + (e.to - e.from) * (1 - (1 - t) ** 3);
    if (t < 1) invalidate();
    const v = zoomed(overview(scene, size.width / Math.max(1, size.height), FOV), e.now);
    camera.position.set(...v.position);
    camera.lookAt(...v.target);
    camera.updateMatrixWorld();
    const at: At = new Map();
    const put = (key: string, x: number, y: number, z: number) => {
      const q = new Vector3(x, y, z).project(camera);
      at.set(key, [Math.round((q.x + 1) / 2 * size.width), Math.round((1 - q.y) / 2 * size.height)]);
    };
    for (const d of districts) { const b = box(d); put(d.id, b.x + 0.15, b.h, b.y + b.d - 0.2); }
    for (const q of pins) put(pinKey(q.marker), q.at[0], q.at[1] + 0.1, q.at[2]);
    const key = JSON.stringify([...at]);
    if (key !== last.current) { last.current = key; onProject(at); }
  }, -1);
  return null;
}

// KeyLight is the one light that casts shadows, from the back left, its
// shadow camera covering the ground.
function KeyLight({ scene }: { scene: Scene }) {
  const [cx, , cz] = scene.middle;
  const r = Math.max(...scene.ground.size) / 2 + 2;
  const target = useMemo(() => new Object3D(), []);
  target.position.set(cx, 0, cz);
  return (
    <>
    <primitive object={target} />
    <directionalLight castShadow intensity={0.5} position={[cx - 14, 12, cz - 6]} target={target}
      shadow-mapSize={[2048, 2048]} shadow-bias={-0.0004} shadow-normalBias={0.02} shadow-radius={6} shadow-blurSamples={16}
      shadow-camera-left={-r} shadow-camera-right={r} shadow-camera-top={r} shadow-camera-bottom={-r} shadow-camera-far={80} />
    </>
  );
}
