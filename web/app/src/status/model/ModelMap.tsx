import { Canvas, useThree } from "@react-three/fiber";
import { Environment, Lightformer } from "@react-three/drei";
import { EffectComposer, N8AO, SMAA, ToneMapping } from "@react-three/postprocessing";
import { ToneMappingMode } from "postprocessing";
import { useLayoutEffect, useMemo } from "react";
import { Object3D } from "three";
import type { IsoMapProps } from "../IsoMap";
import { Blocks } from "./Blocks";
import { overview } from "./camera";
import { sceneOf, type Scene } from "./scene";

// FOV is the camera's vertical field of view, in degrees.
const FOV = 35;

type Props = IsoMapProps & { onContextLost: () => void };

// ModelMap is the status view's map as a white study model
// (docs/superpowers/specs/2026-12-23-status-map-3d-design.md): the districts
// as blocks under one soft key light, ambient occlusion, seen from a high
// perspective camera. It draws only when something changes.
export default function ModelMap(p: Props) {
  const scene = useMemo(() => sceneOf(p.districts, p.links), [p.districts, p.links]);
  return (
    <Canvas className="model" shadows dpr={[1, 2]} frameloop="demand" camera={{ fov: FOV, near: 0.1, far: 500 }}
      aria-label={`${p.title} map`}
      onCreated={({ gl }) => gl.domElement.addEventListener("webglcontextlost", p.onContextLost)}>
      <Frame scene={scene} />
      <Environment resolution={256} frames={1} environmentIntensity={2}>
        <Lightformer form="ring" intensity={2} position={[0, 10, 0]} rotation-x={Math.PI / 2} scale={40} />
        <Lightformer form="rect" intensity={0.5} position={[0, 4, -12]} scale={[40, 8, 1]} />
        <Lightformer form="rect" intensity={0.5} position={[0, 4, 12]} rotation-y={Math.PI} scale={[40, 8, 1]} />
        <Lightformer form="rect" intensity={0.5} position={[-12, 4, 0]} rotation-y={Math.PI / 2} scale={[40, 8, 1]} />
        <Lightformer form="rect" intensity={0.5} position={[12, 4, 0]} rotation-y={-Math.PI / 2} scale={[40, 8, 1]} />
      </Environment>
      <ambientLight intensity={0.15} />
      <KeyLight scene={scene} />
      <Blocks scene={scene} />
      <EffectComposer multisampling={0}>
        <N8AO aoRadius={2} intensity={5} distanceFalloff={1} quality="high" />
        <ToneMapping mode={ToneMappingMode.NEUTRAL} />
        <SMAA />
      </EffectComposer>
    </Canvas>
  );
}

// Frame puts the camera at the overview for the canvas's shape, again
// whenever the map or the canvas changes.
function Frame({ scene }: { scene: Scene }) {
  const { camera, size, invalidate } = useThree();
  useLayoutEffect(() => {
    const v = overview(scene, size.width / Math.max(1, size.height), FOV);
    camera.position.set(...v.position);
    camera.lookAt(...v.target);
    camera.updateProjectionMatrix();
    invalidate();
  }, [scene, size, camera, invalidate]);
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
