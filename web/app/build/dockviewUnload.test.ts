import { describe, expect, it } from "vitest";
import { dockviewUnload } from "./dockviewUnload";

const ID = "/x/node_modules/dockview-core/dist/package/main.esm.mjs";
const CODE = 'try {\n\texternalWindow.addEventListener("unload", () => {});\n} catch (err) {';

// run feeds the plugin's hooks as a build would: transform each module,
// then finish the bundle.
function run(modules: [string, string][]) {
  const p = dockviewUnload();
  const t = p.transform as (code: string, id: string) => { code: string } | null;
  const out = modules.map(([id, code]) => t.call({}, code, id)?.code ?? code);
  (p.generateBundle as (o: unknown, b: unknown) => void).call({ error: (m: string) => { throw new Error(m); } }, {}, {});
  return out;
}

describe("the Dockview unload plugin", () => {
  it("moves the popout window's probe listener to pagehide", () => {
    expect(run([[ID, CODE]])).toEqual(['try {\n\texternalWindow.addEventListener("pagehide", () => {});\n} catch (err) {']);
  });

  it("fails the build if the listener wasn't found while Dockview is in it", () => {
    expect(() => run([[ID, 'externalWindow.addEventListener("unload", onUnload);']])).toThrow(/rewrote 0/);
  });

  it("leaves a build without Dockview alone", () => {
    expect(run([["/x/src/main.ts", 'externalWindow.addEventListener("unload", () => {})']])).toEqual(['externalWindow.addEventListener("unload", () => {})']);
  });
});
