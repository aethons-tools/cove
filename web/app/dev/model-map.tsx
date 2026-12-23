// The 3D status map's dev preview: ModelMap full screen on Jam's map
// (src/status/model/fixture.ts), for tuning its look by eye.
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { layoutDistricts } from "../src/status/iso";
import { jamMap } from "../src/status/model/fixture";
import ModelMap from "../src/status/model/ModelMap";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <ModelMap title={jamMap.title} districts={layoutDistricts(jamMap.districts)} links={jamMap.links} tickets={[]} outside={[]}
      hidden={new Set()} selected="" highlight="" onDistrict={() => {}} onMarker={() => {}} onGround={() => {}}
      onContextLost={() => console.warn("WebGL context lost")} />
  </StrictMode>,
);
