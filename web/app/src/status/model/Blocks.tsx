import { Outlines, RoundedBox } from "@react-three/drei";
import { useState } from "react";
import type { Scene } from "./scene";

// The white model's colours (the spec's Scene): the project's own districts
// white, the systems it talks to and the lot a step darker, the ground a
// touch warmer.
export const WHITE = "#f4f3f0";
export const GREY = "#d9d7d3";
export const GROUND = "#ebe8e2";

const BEVEL = 0.04;
const STRIP = { w: 0.08, h: 0.03 };

const matte = (color: string) => <meshStandardMaterial color={color} roughness={0.85} />;

// Blocks is the map as a model: the ground, the plinth under the project's
// own districts, a bevelled block per district, and the links as strips.
// A block under the pointer is outlined grey, the selected one blue;
// clicking one calls onBlock.
export function Blocks({ scene, selected = "", onBlock = () => {} }: { scene: Scene; selected?: string; onBlock?: (id: string) => void }) {
  const { ground, plinth } = scene;
  const [hover, setHover] = useState("");
  return (
    <group>
      <mesh rotation-x={-Math.PI / 2} position={ground.center} receiveShadow>
        <planeGeometry args={[ground.size[0] + 400, ground.size[1] + 400]} />
        {matte(GROUND)}
      </mesh>
      {plinth && (
        <RoundedBox args={plinth.size} radius={0.02} position={plinth.center} castShadow receiveShadow>{matte(WHITE)}</RoundedBox>
      )}
      {scene.blocks.map((b) => (
        <RoundedBox key={b.id} name={b.id} args={b.size} radius={BEVEL} smoothness={3} position={b.center} castShadow receiveShadow
          onClick={(e) => { e.stopPropagation(); onBlock(b.id); }}
          onPointerOver={(e) => { e.stopPropagation(); setHover(b.id); }} onPointerOut={() => setHover((h) => (h === b.id ? "" : h))}>
          {matte(b.tone === "own" ? WHITE : GREY)}
          {(selected === b.id || hover === b.id) && <Outlines thickness={2} color={selected === b.id ? "#5aa9ff" : "#9a96a0"} />}
        </RoundedBox>
      ))}
      {scene.strips.map((l) => {
        const dx = l.end[0] - l.start[0], dz = l.end[2] - l.start[2];
        return (
          <mesh key={`${l.from}-${l.to}`} position={[(l.start[0] + l.end[0]) / 2, l.start[1], (l.start[2] + l.end[2]) / 2]}
            rotation-y={-Math.atan2(dz, dx)} castShadow receiveShadow>
            <boxGeometry args={[Math.hypot(dx, dz), STRIP.h, STRIP.w]} />
            {matte(WHITE)}
          </mesh>
        );
      })}
    </group>
  );
}
