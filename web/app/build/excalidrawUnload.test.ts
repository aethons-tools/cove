import { describe, expect, it } from "vitest";
import { excalidrawUnload } from "./excalidrawUnload";

const ID = "/x/node_modules/@excalidraw/excalidraw/dist/prod/index.js";
const PROD = 'Ae(window,"resize",this.onResize,!1),Ae(window,"unload",this.onUnload,!1),Ae(window,"blur",this.onBlur,!1)';
const DEV = 'addEventListener(window, "unload" /* UNLOAD */, this.onUnload, false),';

// run feeds the plugin's hooks as a build would: transform each module,
// then finish the bundle.
function run(modules: [string, string][]) {
  const p = excalidrawUnload();
  const t = p.transform as (code: string, id: string) => { code: string } | null;
  const out = modules.map(([id, code]) => t.call({}, code, id)?.code ?? code);
  (p.generateBundle as (o: unknown, b: unknown) => void).call({ error: (m: string) => { throw new Error(m); } }, {}, {});
  return out;
}

describe("the Excalidraw unload plugin", () => {
  it("moves the unload listener to pagehide", () => {
    const [out] = run([[ID, PROD]]);
    expect(out).toBe('Ae(window,"resize",this.onResize,!1),Ae(window,"pagehide",this.onUnload,!1),Ae(window,"blur",this.onBlur,!1)');
  });

  it("rewrites the development build's form too", () => {
    expect(run([[ID.replace("prod", "dev"), DEV]])).toEqual(['addEventListener(window,"pagehide", this.onUnload, false),']);
  });

  it("fails the build if the listener wasn't found while Excalidraw is in it", () => {
    expect(() => run([[ID, 'Ae(window,"unload",this.onLeave,!1)']])).toThrow(/rewrote 0/);
  });

  it("leaves a build without Excalidraw alone", () => {
    expect(run([["/x/src/main.ts", 'addEventListener("unload", f)']])).toEqual(['addEventListener("unload", f)']);
  });
});
