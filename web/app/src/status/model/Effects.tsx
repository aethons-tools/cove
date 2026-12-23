import { EffectComposer, N8AO, SMAA, ToneMapping } from "@react-three/postprocessing";
import { ToneMappingMode } from "postprocessing";

// Effects is the map's post-processing: ambient occlusion, at half
// resolution to keep it cheap, tone mapping and antialiasing.
export function Effects() {
  return (
    <EffectComposer multisampling={0}>
      <N8AO aoRadius={2} intensity={5} distanceFalloff={1} quality="medium" halfRes />
      <ToneMapping mode={ToneMappingMode.NEUTRAL} />
      <SMAA />
    </EffectComposer>
  );
}
