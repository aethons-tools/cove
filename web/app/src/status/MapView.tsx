import { lazy, Suspense, useState } from "react";
import { IsoMap, type IsoMapProps } from "./IsoMap";
import { canRender3D } from "./model/webgl";

// ModelMap is the 3D map: three.js lives only in its chunk, loaded when the
// status page first draws a map (web/app/scripts/size-budget.mjs).
const ModelMap = lazy(() => import("./model/ModelMap"));

// MapView is the status view's map: the 3D model when the browser can
// render it in hardware, and the isometric SVG map otherwise, while the 3D
// chunk loads, and for good once a WebGL context is lost.
export function MapView(p: IsoMapProps) {
  const [three, setThree] = useState(canRender3D);
  if (!three) return <IsoMap {...p} />;
  return (
    <Suspense fallback={<IsoMap {...p} />}>
      <ModelMap {...p} onContextLost={() => setThree(false)} />
    </Suspense>
  );
}
