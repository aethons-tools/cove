# The status map in 3D: design

**Status:** approved by the user 2026-12-23, from a design conversation between the user and `coder-02` on 2026-12-23.
Decisions the user made are marked *(user)*.
Everything else is a proposal, marked *(proposal)*, that the user can correct.
**Context:** this redraws the map of [the metafore status view](2026-12-11-metafore-status-view-design.md).
The model, the API and the page around the map don't change
(`metafore/books/architecture/usage/jam/status-view.md`, `status-page.md`).

## What shipped instead

Built in three.js, the model was sluggish, so the user changed course on 2026-12-23 *(user)*:

- **SVG, not WebGL.** `web/app/src/status/model/ModelMap.tsx` draws the same scene through the same perspective camera in SVG,
  projected by hand; blurred shapes stand in for the shadows and the ambient occlusion, and shaded circles for the balls.
  It replaces both `IsoMap` and the three.js map, so there is no WebGL check, no fallback, and no three.js.
- **No depth of field or tilt-shift.** Dropped for speed.
- **Flat districts.** Each district is a thin slab, not a block of its `height`, with its name printed on it along its front edge.
- **Pins as a column chart.** A district's pins stand in a column per status, left to right in timeline order
  (`done`, `review`, `progress`, `ready`, `waiting`, `blocked`, `plan`, then outside blockers),
  each column widening when it doesn't fit; done tickets are flat discs, the rest balls.

The sections below are the design as approved, before this change.

## Intent

Today the map is a flat isometric SVG drawing (`web/app/src/status/IsoMap.tsx`):
coloured blocks, dashed links, and pins.
The user wants it rendered as a modelled 3D scene with real light and shadow,
so the picture reads as a place worth looking at, not a diagram *(user)*.
This serves the status view's own anti-goal: if the picture is decoration next to the lists, the view has failed.
A picture people enjoy looking at is one they read.

The look is an architect's white study model *(user)*:

- **The same shapes as today:** each district a block from its `at`, `size` and `height` in `map.yml` *(user)*.
- **All white,** with ambient occlusion where blocks meet the ground and each other *(user)*.
- **A high perspective camera** looking down at an angle, not the isometric projection *(user)*.
- **Tilt-shift depth of field:** a band of focus, the near and far edges blurred, so the board reads as a miniature *(user)*.
- Not a real place, and not textured photoreal: modelled and rendered *(user)*.

## Goals

- The map renders as the white model above, with soft shadows and ambient occlusion.
- Everything the map does today still works:
  click a district to open its window, click the ground to close it, wheel to zoom,
  click a pin to open its card, hover a list row to highlight its pin,
  hide statuses from the meters, pulse in-progress pins, honour `prefers-reduced-motion`.
- Every district and pin stays a keyboard-reachable button with its label, as today.
- The view looks its best when still: that is how it is mostly seen *(user)*.

## Non-goals

- New map data. `map.yml` keeps its fields; nothing in the Go side changes.
- Models or textures per district (buildings, terrain). The blocks stay blocks.
- Free camera flight. The camera stays on the overview; only the wheel moves it.
- A path tracer. A later upgrade, if the rasterized look falls short (Approaches).

## Anti-goals

- **A slower start for the whole app.** The 3D code must not count against the 350 KB initial-JS budget (`web/app/scripts/size-budget.mjs`).
- **A map that only works with WebGL.** A browser without it, and the test runner, still get a working, accessible map.
- **Colour noise.** The white model is the point: colour appears only where it carries meaning.
- **A laptop fan.** An idle status page must not keep the GPU busy.

## How the view is used

The view is mostly glanced at *(user)*.
Clicking focuses on a district or a ticket without necessarily changing the view *(user)*:
the camera stays where it is, and the focus moves to what was clicked (Camera, Post-processing).
So the renderer spends its quality budget on the still view.

## Approaches

| Approach | Trade-off | Outcome |
|---|---|---|
| **three.js via React Three Fiber, with drei and `@react-three/postprocessing`** (N8AO ambient occlusion, depth of field, accumulative soft shadows, HTML overlays) | Scene written as React components like the rest of the app; the effects exist off the shelf. A lazy chunk of roughly 250 KB gzipped. | **Chosen** *(user)* |
| Plain three.js and `postprocessing`, in one imperative React component | About 70 KB smaller; the camera, picking, overlays and render loop written by hand. | Rejected: more code for little visible gain |
| A progressive path tracer (`three-gpu-pathtracer`) refining while idle | The truest light and soft shadows; heavy on laptops, noisy while interacting, hard to test. | Deferred: a possible upgrade on top of the chosen approach |

## Design

### Loading and fallback *(proposal)*

- `IsoMap` stays, unchanged, as the fallback.
- A new `ModelMap` (in `web/app/src/status/model/`) takes the same props as `IsoMap`.
  The status page loads it with `React.lazy` only when the browser has WebGL 2 on a hardware renderer;
  otherwise, and while the chunk loads, it draws `IsoMap`.
  A software renderer (SwiftShader, llvmpipe and the like, read from `WEBGL_debug_renderer_info` where the browser gives it) counts as none *(proposal: builder check)*.
- The three.js code lives only in that lazy chunk, so `npm run size` still passes.
- Pinned versions: `three` 0.187.x (`postprocessing` 6.39 requires `three` below 0.188),
  `@react-three/fiber` 9.8 (requires React below 19.4; the app has 19.3.1),
  `@react-three/drei` 10.7, `@react-three/postprocessing` 3.2, `postprocessing` 6.39.
  Renovate will propose bumps; the `three` pin moves when `postprocessing` allows it.

### The scene *(proposal unless marked)*

- **Coordinates:** a grid unit is one world unit. A district is a box at `at`, of `size` and `height`,
  on a ground plane a little larger than the map's bounds (`bounds` in `iso.ts`).
  The Not on any page lot comes from `layoutDistricts`, as today.
- **Material:** every block matte white *(user)*, slightly rough.
  Outside systems and the lot are a light grey, a step darker, so Jam's own districts still stand out:
  today the map tells them apart by colour, and the white model keeps that difference in value only.
  Books are no longer told apart from Jam's own parts: both are white, and their labels name them *(user)*.
- **Edges:** blocks have a small bevel, so their edges catch the light as a model's do.
- **Ground:** off-white, a touch warmer than the blocks, filling the stage. The page chrome around it stays dark.
- **The project's ground:** today's `Region` (dashed ground under the project's own districts, with the map's title) becomes a low plinth under them,
  its title an HTML label like the districts' *(proposal: builder check)*.
- **Light:** an environment for soft fill, and one directional key light from the back left, casting soft shadows.
- **Links:** thin raised strips on the ground between district centres, in the same white, visible by their shadow and AO.
  Not dashed arcs: an arc in the air reads badly in perspective.
- **Selection and hover:** a district under the pointer or keyboard focus, or selected, gets a thin coloured outline (drei `Outlines`), not a colour change.

### Pins *(proposal)*

- Pins keep their status colours (`STATUS` in `statuses.ts`) and the blocker colour: the only colour on the board.
- Each pin is a small sphere on a thin stalk, standing on the top face where `markerSlots` puts it; a done ticket is a small flat dot, as today.
- Pins are lit but emissive enough that their colour reads at a glance in shadow.
- An in-progress pin pulses by scale; none pulse under `prefers-reduced-motion`.
- A highlighted pin (list hover, keyboard focus) gets a white ring, as today's halo.

### Camera *(proposal unless marked)*

- A perspective camera, high and pitched about 55° down *(user: high perspective, not iso)*,
  turned 45° so the map reads the same way round as today's isometric view.
- The overview frames the map's bounds in the stage.
- Clicking a district selects it (outline, its window, the chats point at it) and doesn't move the camera *(user: click to focus, not necessarily change the view)*.
  This replaces today's zoom onto a district (`ZOOM`). Clicking the ground clears the selection.
  The wheel zooms between the same limits as today (0.6× to 3×), toward the pointer.
- No orbit or pan by drag. Today's map has neither, and a fixed angle keeps the tilt-shift reading right.
- Wheel zoom eases over about 350 ms, matching today's transition; instant under `prefers-reduced-motion`.

### Post-processing *(user: AO and tilt-shift; the rest proposal)*

- **Ambient occlusion:** N8AO.
- **Tilt-shift:** a depth-of-field pass focused on the camera's target.
  The focus band lies on the map's middle; clicking a district or a pin pulls focus to it, easing over about 350 ms like a camera's focus pull,
  and clicking the ground pulls it back to the middle *(proposal: the user's "click to focus", taken literally)*.
  The blur covers the whole scene, pins included, as a real miniature would *(user)*.
  If it isn't practical (pins too hard to read, or too costly), the depth of field is dropped entirely rather than worked around *(user)*.
- **Antialiasing:** SMAA (or multisampling, if N8AO's settings allow).
- **Moving versus still:** the camera moves only on the wheel. While it moves, AO runs at half resolution and the depth of field is off.
  When it stops, full-quality AO and the depth of field come back, and the soft shadows accumulate over about a second.
  A focus pull keeps full quality: only the focus distance changes.

### Rendering on demand *(proposal)*

- The canvas renders on demand (`frameloop="demand"`): a frame when the data, camera, hover or size changes,
  and while shadows accumulate. An idle view draws nothing.
- Pulsing pins need frames. They animate at a low rate (about 15 fps), and not at all when no pin is in progress.
- A view in a hidden tab, or behind the Board view (the `layer` is `hidden`), renders nothing.

### Labels and accessibility *(proposal)*

- District names are HTML positioned over the canvas (drei `Html`), so the blur never touches them.
  Today's `.lbl` styles are light text for a dark ground; on the off-white board they become dark text with a light halo,
  outside systems' a step lighter *(proposal: builder check)*.
- Each district and pin also gets a real `button` in an HTML layer over the canvas,
  with today's `aria-label`s, `data-district` and `data-marker` attributes, and Enter and Space handling.
  Each button sits over its 3D object on screen, so the focus ring shows where the object is.
  Pointer clicks hit the 3D objects through raycasting. Keyboard users reach the same handlers through the buttons.
- `StatusPage.test.tsx` keeps testing the map through these buttons.
  In jsdom, which has no WebGL, the page draws `IsoMap`, so the existing tests run unchanged.

### Tests *(proposal)*

- Unit tests for the pure parts: the scene layout from districts (boxes, links, pin positions), and the camera framing for the overview and for a district.
- A test that the page falls back to `IsoMap` without WebGL, and loads `ModelMap` with it (WebGL detection mocked).
- `npm run size` passes with the new dependencies.
- A checkpoint early in the plan: a preview of the bare scene (blocks, light, AO, camera, no pins yet) for the user's sign-off on the look,
  before the pins, the depth of field and rendering on demand *(proposal: builder check)*.
- A visual check by hand in a real browser, through a studio preview, before the PR. There's no GPU in CI to screenshot against.

### Docs

`status-page.md` owns the status page and its map: it gains the 3D map, the fallback, and the lazy chunk.
Book pages change only through a request in Jam, so the PR asks `j.editor` for one and writes it in with `book_export` (AGENTS.md).
The help book's status-view page, if it describes the map's look, changes the same way.

## Left to the builder

- Exact light angles, colours, bevel radius, AO radius and intensity, and focus-band width: tune by eye in a preview.
- How the HTML button layer follows the camera (drei `Html` per object, or one projected layer).
- Whether shadows come from drei `AccumulativeShadows`, `SoftShadows`, or a plain shadow map with PCF, whichever looks right at the cost above.
