import { EffectComposer, N8AO, SMAA, ToneMapping } from "@react-three/postprocessing";
import { ToneMappingMode } from "postprocessing";

// Effects is the map's post-processing: ambient occlusion, tone mapping and
// antialiasing.
export function Effects() {
  return (
    <EffectComposer multisampling={0}>
      <N8AO aoRadius={2} intensity={5} distanceFalloff={1} quality="high" />
      <ToneMapping mode={ToneMappingMode.NEUTRAL} />
      <SMAA />
    </EffectComposer>
  );
}
