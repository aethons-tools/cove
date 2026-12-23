import { RoundedBox } from "@react-three/drei";
import type { Scene } from "./scene";

// The white model's colours (the spec's Scene): the project's own districts
// white, the systems it talks to and the lot a step darker, the ground a
// touch warmer.
export const WHITE = "#f4f3f0";
export const GREY = "#d9d7d3";
export const GROUND = "#d8d2c6";

const BEVEL = 0.04;
const STRIP = { w: 0.08, h: 0.03 };

const matte = (color: string) => <meshStandardMaterial color={color} roughness={0.85} />;

// Blocks is the map as a model: the ground, the plinth under the project's
// own districts, a bevelled block per district, and the links as strips.
export function Blocks({ scene }: { scene: Scene }) {
  const { ground, plinth } = scene;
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
        <RoundedBox key={b.id} name={b.id} args={b.size} radius={BEVEL} smoothness={3} position={b.center} castShadow receiveShadow>
          {matte(b.tone === "own" ? WHITE : GREY)}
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
