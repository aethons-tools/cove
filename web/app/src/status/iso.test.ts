// @vitest-environment node
import { describe, expect, it } from "vitest";
import type { StatusDistrict } from "../api/types";
import { layoutDistricts, UNPLACED } from "./iso";

const d = (over: Partial<StatusDistrict> = {}): StatusDistrict => ({
  id: "intercom", name: "Intercom & sessions", at: [0, 0], size: [4, 3], height: 1.2, outside: false, teams: [], pages: [], ...over,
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
