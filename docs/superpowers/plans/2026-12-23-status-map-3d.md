# The status map in 3D: implementation plan

> **Superseded:** the map shipped in SVG, not three.js, and `MapView` is gone; see [What shipped instead](../specs/2026-12-23-status-map-3d-design.md#what-shipped-instead).

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Draw the status view's map as a white study model in three.js (soft shadows, ambient occlusion, high perspective camera, tilt-shift), keeping today's SVG map as the fallback.

**Architecture:** Pure layout and camera maths in node-tested modules (`scene.ts`, `camera.ts`).
A lazily loaded `ModelMap` (React Three Fiber) draws them; a plain-DOM `Overlay` over the canvas carries the labels and the accessible buttons.
`MapView` picks `ModelMap` when the browser can render 3D in hardware, and `IsoMap` otherwise and while the chunk loads.

**Tech Stack:** React 19.3, TypeScript, Vite, Vitest (jsdom and node), three 0.187, @react-three/fiber 9.8, @react-three/drei 10.7, @react-three/postprocessing 3.2, postprocessing 6.39, n8ao 2.1.

**Spec:** `docs/superpowers/specs/2026-12-23-status-map-3d-design.md`

## Global Constraints

- Work in `web/app/`. Run checks with `npm run check` and `npm run build && npm run size` there; `just app-check` runs the API-types check as well.
- Pin exact versions (the app pins every dependency): `three` `0.187.x` (`postprocessing` 6.39 requires `three` `<0.188`), `@react-three/fiber` `9.8.2` (requires React `<19.4`), `@react-three/drei` `10.7.9`, `@react-three/postprocessing` `3.2.2`, `postprocessing` `6.39.6`, `n8ao` `2.1.2`, and `@types/three` matching `three`.
- No three.js module is imported, statically, from anything the initial bundle loads: only `src/status/model/*` imports three, and only `MapView` imports `ModelMap`, through `React.lazy`. `npm run size` (350 KB gzipped initial JS) must pass.
- `IsoMap.tsx` and `iso.ts` keep their behaviour; `StatusPage.test.tsx` passes unchanged except for the hint text (Task 3).
- `ModelMap` takes `IsoMapProps` (exported from `IsoMap.tsx`, today's `Props`), so `MapView` passes the same props to either.
- Grid to world: grid `(x, y)` at height `z` is world `(x, z, y)` (three's Y is up). A grid unit is one world unit.
- Colours: blocks `#f4f3f0`; outside systems and the lot `#d9d7d3`; ground `#ebe6dc`; pins `STATUS[s].color` and `BLOCKER_COLOR` from `statuses.ts`. Books get no colour of their own.
- Camera: perspective, pitched 55° down, yawed 45° (looking from the grid's +x +y corner toward the back corner, as the isometric view does). Wheel zoom 0.6× to 3×, eased over 350 ms; instant under `prefers-reduced-motion`. No orbit, no drag pan, no move on click.
- Click a district or pin: select it, as today (`onDistrict`, `onMarker`), and pull the depth-of-field focus onto it over 350 ms. Click the ground: `onGround`, focus back to the map's middle.
- The blur covers the whole scene, pins included. If it makes pins unreadable or costs too much, the depth of field is removed entirely (spec, Post-processing).
- `frameloop="demand"`: an idle map draws nothing. In-progress pins pulse at 15 fps, and not at all under `prefers-reduced-motion` or when none is in progress. A hidden layer (the Board view) or tab draws nothing.
- Book pages (`metafore/books/`) are never edited by hand (`AGENTS.md`): docs change through a request from `j.editor`, written in with `book_export`.

## Review Focus

- **A refresh mid-look:** the status query refetches every `POLL_MS`; a new answer must keep the zoom, the selection and the focus, and draw one new frame. Test in Task 3.
- **A project with no map:** `mapMissing`, so the districts are the lot alone; the overview frames it and nothing divides by zero. Test in Task 1.
- **A crowded district:** 60 pins on one district stay on its top face and each has its own button. Test in Task 1 (positions) and Task 3 (buttons).
- **WebGL lost mid-session** (`webglcontextlost`, a GPU reset or a sleeping laptop): the view switches to `IsoMap` instead of a blank stage. Test in Task 2.
- **The stage resizing** (window resize, chats panel): the camera reframes and the overlay follows. Test in Task 1 (framing by aspect) and Task 3 (overlay recomputed on resize).

---

### Task 1: The scene and the camera, as pure maths

**Files:**
- Create: `web/app/src/status/model/scene.ts`, `web/app/src/status/model/camera.ts`
- Test: `web/app/src/status/model/scene.test.ts`, `web/app/src/status/model/camera.test.ts` (both `// @vitest-environment node`)

**Interfaces:**
- Consumes: `box`, `bounds`, `markerSlots`, `UNPLACED` from `../iso`; `Marker` from `../IsoMap`.
- Produces:
  - `type Vec3 = [number, number, number]`
  - `type Block = { id: string; center: Vec3; size: Vec3; tone: "own" | "outside" }` (`size` is `[w, h, d]`; the lot and outside districts are `"outside"`)
  - `type Strip = { from: string; to: string; start: Vec3; end: Vec3 }` (on the ground, `y` = 0.02)
  - `type Scene = { blocks: Block[]; strips: Strip[]; ground: { center: Vec3; size: [number, number] }; plinth: { center: Vec3; size: Vec3 } | null; middle: Vec3 }`
  - `sceneOf(districts: StatusDistrict[], links: string[][]): Scene`
  - `pinsOf(districts: StatusDistrict[], markers: Map<string, Marker[]>): { marker: Marker; at: Vec3; district: string }[]`
  - `type View = { position: Vec3; target: Vec3 }`
  - `overview(scene: Scene, aspect: number, fovDeg: number): View`
  - `zoomed(view: View, factor: number): View` (moves the camera along its line of sight; `factor` is clamped to `[0.6, 3]`)
  - `ZOOM_MIN = 0.6`, `ZOOM_MAX = 3`, `PITCH_DEG = 55`, `YAW_DEG = 45`

- [ ] **Step 1: Write the failing tests**

`scene.test.ts`, with Jam's map as `map_read` gives it today (the ten districts and eight links) as the fixture `jamMap` in `web/app/src/status/model/fixture.ts` (also used by Task 2's preview):

```ts
it("makes a block per district, standing on the ground", () => {
  const s = sceneOf(jamMap.districts, jamMap.links);
  const studios = s.blocks.find((b) => b.id === "studios")!;
  expect(studios.size).toEqual([3.6, 1.6, 6.4]);
  expect(studios.center).toEqual([8 + 1.8, 0.8, 0 + 3.2]);
  expect(s.blocks.find((b) => b.id === "linear")!.tone).toBe("outside");
  expect(s.blocks.find((b) => b.id === "books")!.tone).toBe("own");
});
it("joins linked districts' centres, skipping links to unknown ids", () => {
  const s = sceneOf(jamMap.districts, [...jamMap.links, ["hub", "nowhere"]]);
  expect(s.strips).toHaveLength(jamMap.links.length);
});
it("puts a plinth under the project's own districts only", () => { /* plinth spans own districts' bounds + 0.4, height 0.08; null when there are none */ });
it("frames a map with only the lot", () => {
  const s = sceneOf(layoutDistricts([]), []);
  expect(s.blocks).toHaveLength(1);
  expect(s.plinth).toBeNull();
  const v = overview(s, 1.6, 35);
  expect(v.position.every(Number.isFinite)).toBe(true);
});
it("stands 60 pins on a district's top face", () => {
  // 60 ticket markers on intercom: every pin's x, z inside the block's footprint, y = its height, no two equal.
});
```

`camera.test.ts`:

```ts
it("looks down at 55° from the +x +y side", () => {
  const v = overview(sceneOf(jamMap.districts, []), 1.6, 35);
  const [dx, dy, dz] = v.position.map((p, i) => p - v.target[i]!);
  expect(Math.atan2(dy, Math.hypot(dx, dz)) * 180 / Math.PI).toBeCloseTo(55);
  expect(dx).toBeCloseTo(dz); expect(dx).toBeGreaterThan(0);
  expect(v.target).toEqual(sceneOf(jamMap.districts, []).middle);
});
it("frames the whole ground at any aspect", () => { /* for aspect 0.8 and 2.4: every ground corner projects inside [-1, 1] NDC, using three-free maths in the test */ });
it("clamps zoom", () => { /* zoomed(v, 10) equals zoomed(v, 3); zoomed(v, 0.1) equals zoomed(v, 0.6) */ });
```

- [ ] **Step 2: Run them and see them fail**

Run: `cd web/app && npx vitest run src/status/model` — Expected: FAIL, modules not found.

- [ ] **Step 3: Implement `scene.ts` and `camera.ts`**

`pinsOf` uses `markerSlots` exactly as `IsoMap`'s `District` does, so the 3D and SVG maps place markers alike.
`overview` picks the camera distance at which the ground's four corners fit the vertical and horizontal field of view, plus 8% margin.
No three.js imports here: plain number tuples, so the tests run in node.

- [ ] **Step 4: Run them and see them pass**

Run: `cd web/app && npx vitest run src/status/model` — Expected: PASS.

- [ ] **Step 5: Commit** — `git commit -m "app: the 3D status map's scene and camera maths"`

---

### Task 2: The bare scene, lazily loaded, with the fallback

**Files:**
- Modify: `web/app/package.json` (the dependencies above), `web/app/package-lock.json`
- Modify: `web/app/src/status/IsoMap.tsx` (export `Props` as `IsoMapProps`; no other change)
- Create: `web/app/src/status/model/webgl.ts`, `web/app/src/status/MapView.tsx`, `web/app/src/status/model/ModelMap.tsx`, `web/app/src/status/model/Blocks.tsx`
- Create: `web/app/dev/model-map.html`, `web/app/dev/model-map.tsx` (a dev-only page; `vite build` doesn't include it, since `build` has no extra `rollupOptions.input`)
- Modify: `web/app/src/status/StatusPage.tsx` (render `MapView` where it renders `IsoMap`)
- Test: `web/app/src/status/MapView.test.tsx`

**Interfaces:**
- Consumes: Task 1's `sceneOf`, `overview`; `IsoMapProps`.
- Produces:
  - `canRender3D(): boolean` in `webgl.ts`: a WebGL 2 context can be created, and `WEBGL_debug_renderer_info`'s renderer, when given, doesn't match `/swiftshader|llvmpipe|software|basic render/i`.
  - `MapView(p: IsoMapProps)`: `ModelMap` (lazy) when `canRender3D()` and no context has been lost; `IsoMap` otherwise and as the `Suspense` fallback.
  - `ModelMap` default export, `(p: IsoMapProps & { onContextLost: () => void })`.

- [ ] **Step 1: Write the failing tests** (`MapView.test.tsx`, jsdom)

```ts
it("draws the SVG map when the browser can't render 3D", async () => {
  vi.spyOn(webgl, "canRender3D").mockReturnValue(false);
  render(<MapView {...props} />);
  expect(screen.getByRole("group", { name: "Jam map" }).tagName).toBe("svg");
});
it("loads the 3D map when it can", async () => {
  vi.spyOn(webgl, "canRender3D").mockReturnValue(true);
  vi.mock("./model/ModelMap", () => ({ default: () => <div data-testid="model-map" /> }));
  render(<MapView {...props} />);
  expect(await screen.findByTestId("model-map")).toBeInTheDocument();
});
it("falls back to the SVG map when the WebGL context is lost", async () => {
  // the mocked ModelMap renders a button that calls onContextLost; clicking it shows the svg group.
});
```

- [ ] **Step 2: Run and see them fail** — `npx vitest run src/status/MapView.test.tsx`: FAIL, module not found.

- [ ] **Step 3: Install the dependencies** — `npm install --save-exact three@0.187 @react-three/fiber@9.8.2 @react-three/drei@10.7.9 @react-three/postprocessing@3.2.2 postprocessing@6.39.6 n8ao@2.1.2 && npm install --save-exact --save-dev @types/three@0.187` (take the newest `0.187.x` of each).

- [ ] **Step 4: Implement `webgl.ts`, `MapView.tsx`, `ModelMap.tsx` and `Blocks.tsx`**

`ModelMap`: a `Canvas` (`shadows`, `dpr={[1, 2]}`, `frameloop="demand"`), a `PerspectiveCamera` at `overview(...)` with fov 35 reframed on resize, an `Environment` (drei, a built-in preset so nothing is fetched at runtime; check the preset ships with drei and isn't downloaded, or use a `Lightformer` rig) for fill, one `directionalLight` from the back left casting shadows, `Blocks` (each `Block` a drei `RoundedBox`, radius 0.04, `meshStandardMaterial` roughness 0.85 in its tone's colour; the ground plane; the plinth; the strips as boxes 0.08 wide and 0.03 high), and `EffectComposer` with `N8AO` and SMAA.
The canvas listens for `webglcontextlost` and calls `onContextLost`.
No pins, labels, or interaction yet.

`dev/model-map.tsx` mounts `ModelMap` full screen with `jamMap` and no tickets; serve it with `npx vite` and open `/app/dev/model-map.html`.

- [ ] **Step 5: Run the checks** — `npm run check` passes; `npm run build && npm run size` passes, and the build lists a separate chunk containing three.

- [ ] **Step 6: Commit** — `git commit -m "app: the 3D status map's bare scene, lazily loaded, SVG fallback"`

- [ ] **Step 7: Checkpoint: the user signs off on the look**

Serve the preview (`npx vite --host 127.0.0.1 --port 5173` under `keep_start`), `expose` it, and send the user the link to `/app/dev/model-map.html`.
Tune light angle, AO radius and intensity, bevel and colours with them.
Don't start Task 3 until they approve the look; commit the tuned values.

---

### Task 3: Pins, labels, buttons and interaction

**Files:**
- Create: `web/app/src/status/model/Pins.tsx`, `web/app/src/status/model/Overlay.tsx`
- Modify: `web/app/src/status/model/ModelMap.tsx`, `web/app/src/status/StatusPage.tsx` (hint text), `web/app/src/status/status.css`
- Test: `web/app/src/status/model/Overlay.test.tsx`, `web/app/src/status/StatusPage.test.tsx` (hint text only)

**Interfaces:**
- Consumes: Task 1's `pinsOf`, `zoomed`; `IsoMapProps`; `Marker`, `statusOf`, `STATUS`, `BLOCKER_COLOR`.
- Produces:
  - `Overlay(p: { districts: StatusDistrict[]; pins: { marker: Marker; district: string }[]; at: Map<string, [number, number]>; hidden: Set<Status>; selected: string; highlight: string; onDistrict; onMarker })`: plain DOM, absolutely positioned over the canvas. `at` maps a district id, or `pin:<identifier>`, to its screen point in CSS pixels; `ModelMap` computes it by projecting each label point and pin through the camera whenever the camera, the data, or the canvas size changes.
  - Each district: a `div[data-district]` holding its label (`.lbl`, `.lbl.ext` for outside) and a `button` with `aria-label={d.name}`. Each visible pin: a `button[data-marker]` inside its district's `div`, with today's `aria-label`s (`` `${id} ${title}` ``, `` `${id} ${title} (blocker)` ``). Enter and Space activate, as `activate` in `IsoMap.tsx` does.

- [ ] **Step 1: Write the failing tests** (`Overlay.test.tsx`, jsdom)

```ts
it("gives each district and pin a labelled button where the camera puts it", () => {
  render(<Overlay {...props} at={new Map([["intercom", [120, 80]], ["pin:COV-1", [130, 90]]])} />);
  const pin = screen.getByRole("button", { name: "COV-1 Fix the thing" });
  expect(pin.closest("[data-district]")).toHaveAttribute("data-district", "intercom");
  expect(pin.style.transform).toBe("translate(130px, 90px)");
});
it("hides the pins of hidden statuses", () => { /* hidden has "plan": its pins have no button */ });
it("activates with Enter and Space", () => { /* onMarker and onDistrict called once each */ });
it("gives each of 60 crowded pins its own button", () => { /* 60 markers on one district: 60 buttons, distinct names */ });
it("marks the highlighted pin and the selected district", () => { /* .hl on the pin, .sel on the district */ });
```

- [ ] **Step 2: Run and see them fail** — `npx vitest run src/status/model/Overlay.test.tsx`: FAIL.

- [ ] **Step 3: Implement `Pins.tsx`, `Overlay.tsx`, and the interaction in `ModelMap.tsx`**

- Pins as the spec draws them: a sphere (radius 0.09) on a stalk (0.18 high), in the status colour with `emissiveIntensity` 0.35; a done ticket a flat disc (radius 0.06). A highlighted pin gets a white torus at its head.
- Pulse: in-progress pins scale between 1 and 1.25 over 1.6 s, driven by a 15 fps interval that calls `invalidate()`; no interval when no in-progress pin is visible, under `prefers-reduced-motion`, while `document.hidden`, or while the canvas has no size (its layer is `hidden` behind the Board view).
- Raycast clicks (R3F `onClick` with `stopPropagation`) on a block call `onDistrict`, on a pin `onMarker`; `onPointerMissed` calls `onGround`. Pointer hover on a block outlines it (drei `Outlines`, `#ffffff` on hover, `#5aa9ff` when selected).
- Wheel over the canvas: `zoomed(view, z * (deltaY < 0 ? 1.12 : 0.9))`, eased over 350 ms (`invalidate()` each frame until done).
- Labels are dark: `.model .lbl { fill: none; color: #2b2830; text-shadow: 0 0 3px #fff }`; outside ones `#6b6680`.
- Selection, zoom and focus are `ModelMap` state, not derived from the data, so a refetch keeps them; a change of `districts`, `tickets` or `outside` calls `invalidate()` once.
- `StatusPage`'s hint reads "Click a district or a marker to focus · scroll to zoom · drag windows by their title bar" when the 3D map is on, and today's text otherwise (`MapView` reports which via `onMode?: (m: "3d" | "svg") => void`).

- [ ] **Step 4: Add the refresh test** in `MapView.test.tsx`: with `ModelMap` mocked to record its props, re-render with a new `tickets` array and assert the mock wasn't remounted (one mount) and received the new tickets.

- [ ] **Step 5: Run the checks** — `npm run check` passes, including `StatusPage.test.tsx`.

- [ ] **Step 6: Check by hand in the preview** — `dev/model-map.tsx` now adds tickets of every status (and 60 on one district): click, keyboard Tab and Enter, wheel, resize the window; the buttons' focus rings sit on their pins.

- [ ] **Step 7: Commit** — `git commit -m "app: pins, labels and interaction on the 3D status map"`

---

### Task 4: Tilt-shift, focus pulls, and drawing only when needed

**Files:**
- Create: `web/app/src/status/model/Effects.tsx`
- Modify: `web/app/src/status/model/ModelMap.tsx`, `web/app/src/status/model/camera.ts`
- Test: `web/app/src/status/model/camera.test.ts`

**Interfaces:**
- Consumes: Task 1's `View`, `Scene`; Task 3's selection state.
- Produces: `focusOn(view: View, point: Vec3): number` in `camera.ts` (the distance from the camera to `point` along its line of sight, the depth-of-field focus distance); `Effects(p: { focus: number; moving: boolean })`.

- [ ] **Step 1: Write the failing test** (`camera.test.ts`)

```ts
it("focuses on the map's middle in the overview, and on a district when one is picked", () => {
  const s = sceneOf(jamMap.districts, []); const v = overview(s, 1.6, 35);
  expect(focusOn(v, s.middle)).toBeCloseTo(Math.hypot(...v.position.map((p, i) => p - s.middle[i]!)));
  expect(focusOn(v, s.blocks.find((b) => b.id === "linear")!.center)).toBeLessThan(focusOn(v, s.middle));
});
```

- [ ] **Step 2: Run and see it fail**, then **implement** `focusOn`, and `Effects`: `N8AO` (`halfRes` while `moving`), `DepthOfField` (`focusDistance` from `focus`, a band about one district deep, off while `moving`), SMAA.
  Clicking a district or pin eases `focus` to it over 350 ms; the ground eases it back to `scene.middle`. Soft shadows: drei `AccumulativeShadows` (about 40 frames, re-accumulated after a zoom or data change), or `SoftShadows` if that looks better at less cost.

- [ ] **Step 3: Check the idle cost** — in the preview, with no in-progress pins and the mouse still, Chrome DevTools' Performance panel shows no frames after shadows settle; with in-progress pins, frames at about 15 fps. Hide the layer (switch to Board) and see no frames.

- [ ] **Step 4: Readability check with the user** — send the preview link. If pins blur too much to read, or the frame cost is too high, remove `DepthOfField` and the focus pull entirely (keep `focusOn` out too), as the spec says, and note it in the PR.

- [ ] **Step 5: Run the checks, commit** — `npm run check`, `npm run build && npm run size`; `git commit -m "app: tilt-shift and on-demand rendering on the 3D status map"`.

---

### Task 5: Docs and the PR

**Files:**
- Book pages via a Jam request: `metafore/books/architecture/usage/jam/status-page.md` (the 3D map, `MapView` and its fallback, the lazy chunk, click-to-focus), and the help book's status view page if it describes the map's look or its click-to-zoom.
- Modify: `docs/superpowers/specs/2026-12-23-status-map-3d-design.md` only if Task 4 dropped the depth of field (one line saying so).

- [ ] **Step 1:** Ask `j.editor` for a request covering the pages above, quoting what changed. When it's approved, `book_export` it into the checkout and commit.
- [ ] **Step 2:** Run the docs audit with the repo's flags (`markdown-books.md`, "Auditing the architecture book") and `just app-check`.
- [ ] **Step 3:** Rebase on `main`, push, open the PR following `pull-requests.md`, with before and after screenshots from the preview.
