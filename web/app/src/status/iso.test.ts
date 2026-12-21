// @vitest-environment node
import { describe, expect, it } from "vitest";
import type { StatusDistrict } from "../api/types";
import { layoutDistricts, markerSlots, project, UNPLACED } from "./iso";

const d = (over: Partial<StatusDistrict> = {}): StatusDistrict => ({
  id: "intercom", name: "Intercom & sessions", at: [0, 0], size: [4, 3], height: 1.2, outside: false, teams: [], pages: [], ...over,
});

describe("markerSlots", () => {
  for (const district of [d(), d({ at: [-4.6, 7], size: [3.4, 4] }), d({ size: [1, 0.8] })]) {
    for (const n of [1, 12, 60]) {
      it(`gives ${n} points inside ${district.size.join("×")} at ${district.at.join(",")}`, () => {
        const slots = markerSlots(district, n);
        expect(slots).toHaveLength(n);
        const [x, y] = district.at as [number, number];
        const [w, dd] = district.size as [number, number];
        for (const p of slots) {
          expect(p.x).toBeGreaterThan(x);
          expect(p.x).toBeLessThan(x + w);
          expect(p.y).toBeGreaterThan(y);
          expect(p.y).toBeLessThan(y + dd);
        }
        // No two markers share a slot.
        expect(new Set(slots.map((p) => `${p.x},${p.y}`)).size).toBe(n);
      });
    }
  }

  it("ends for a district with no width or depth", () => {
    expect(markerSlots(d({ size: [0, 0] }), 5)).toHaveLength(5);
    expect(markerSlots(d({ size: [-1, 2] }), 5)).toHaveLength(5);
  });

  it("gives no points for no markers", () => {
    expect(markerSlots(d(), 0)).toEqual([]);
  });
});

describe("project", () => {
  it("draws the grid isometrically: x goes right and down, y left and down, z up", () => {
    const [ox, oy] = project(0, 0);
    const [xx, xy] = project(1, 0);
    const [yx, yy] = project(0, 1);
    const [, zy] = project(0, 0, 1);
    expect(xx).toBeGreaterThan(ox);
    expect(xy).toBeGreaterThan(oy);
    expect(yx).toBeLessThan(ox);
    expect(yy).toBeGreaterThan(oy);
    expect(zy).toBeLessThan(oy);
  });
});

describe("layoutDistricts", () => {
  it("adds the Not on any page lot right of the map", () => {
    const all = layoutDistricts([d(), d({ id: "studios", at: [8, 0], size: [3.6, 6.4] })]);
    const lot = all.find((x) => x.id === UNPLACED)!;
    expect(lot.name).toBe("Not on any page");
    expect(lot.at[0]).toBeGreaterThan(11.6);
  });

  it("draws the lot alone when there is no map", () => {
    expect(layoutDistricts([]).map((x) => x.id)).toEqual([UNPLACED]);
  });
});
