// @vitest-environment node
import { describe, expect, it } from "vitest";
import type { StatusTicket } from "../../api/types";
import type { Marker } from "../map";
import { layoutDistricts } from "../iso";
import { jamMap } from "./fixture";
import { overview } from "./camera";
import { pinsOf, sceneOf, SLAB } from "./scene";

const ticket = (identifier: string, status = "plan"): Marker => ({ kind: "ticket", t: { identifier, title: identifier, status } as StatusTicket });

describe("sceneOf", () => {
  it("makes a flat slab per district, standing on the ground", () => {
    const s = sceneOf(jamMap.districts, jamMap.links);
    expect(s.blocks).toHaveLength(jamMap.districts.length);
    const studios = s.blocks.find((b) => b.id === "studios")!;
    expect(studios.size).toEqual([3.6, SLAB, 6.4]);
    expect(studios.center).toEqual([9.8, SLAB / 2, 3.2]);
    expect(s.blocks.find((b) => b.id === "linear")!.tone).toBe("outside");
    expect(s.blocks.find((b) => b.id === "books")!.tone).toBe("own");
  });

  it("prints each district's name on its slab, along the front edge", () => {
    const s = sceneOf(jamMap.districts, []);
    const studios = s.labels.find((l) => l.id === "studios")!;
    expect(studios.name).toBe("Studios & kits");
    expect(studios.center[0]).toBeCloseTo(11.325);
    expect(studios.center[1]).toBe(SLAB);
    expect(studios.center[2]).toBeCloseTo(3.2);
    expect(studios.length).toBeCloseTo(5.9);
    expect(s.labels.find((l) => l.id === "linear")!.tone).toBe("outside");
  });

  it("joins linked districts' centres on the ground, skipping links to unknown ids", () => {
    const s = sceneOf(jamMap.districts, [...jamMap.links, ["hub", "nowhere"], ["solo"]]);
    expect(s.strips).toHaveLength(jamMap.links.length);
    const hub = s.strips.find((l) => l.from === "hub" && l.to === "intercom")!;
    expect(hub.start).toEqual([9.8, 0.095, 9]);
    expect(hub.end).toEqual([2, 0.095, 1.5]);
  });

  it("lays the ground under every district, with room around it", () => {
    const s = sceneOf(jamMap.districts, []);
    // bounds x -4.6..15.6, y 0..11, plus 0.8 each side
    expect(s.ground.size[0]).toBeCloseTo(21.8);
    expect(s.ground.size[1]).toBeCloseTo(12.6);
    expect(s.ground.center[0]).toBeCloseTo(5.5);
    expect(s.ground.center[2]).toBeCloseTo(5.5);
    expect(s.middle).toEqual(s.ground.center);
  });

  it("puts a plinth under the project's own districts only", () => {
    const s = sceneOf(jamMap.districts, []);
    // own districts x 0..11.6, y 0..11, plus 0.4 each side
    expect(s.plinth!.size[0]).toBeCloseTo(12.4);
    expect(s.plinth!.size[1]).toBeCloseTo(0.08);
    expect(s.plinth!.size[2]).toBeCloseTo(11.8);
    expect(s.plinth!.center[0]).toBeCloseTo(5.8);
    expect(s.plinth!.center[1]).toBeCloseTo(0.04);
  });

  it("frames a map with only the lot", () => {
    const s = sceneOf(layoutDistricts([]), []);
    expect(s.blocks).toHaveLength(1);
    expect(s.blocks[0]!.tone).toBe("outside");
    expect(s.plinth).toBeNull();
    const v = overview(s, 1.6, 35);
    expect([...v.position, ...v.target].every(Number.isFinite)).toBe(true);
  });
});

describe("pinsOf", () => {
  it("stands 60 pins on a district's slab, behind its label", () => {
    const markers = new Map([["intercom", Array.from({ length: 60 }, (_, i) => ticket(`COV-${i}`))]]);
    const pins = pinsOf(jamMap.districts, markers);
    expect(pins).toHaveLength(60);
    for (const p of pins) {
      expect(p.district).toBe("intercom");
      expect(p.at[0]).toBeGreaterThan(0);
      expect(p.at[0]).toBeLessThan(4 - 0.55);
      expect(p.at[2]).toBeGreaterThan(0);
      expect(p.at[2]).toBeLessThan(3);
      expect(p.at[1]).toBe(SLAB);
    }
    expect(new Set(pins.map((p) => p.at.join(","))).size).toBe(60);
  });

  it("stands a column per status, left to right in timeline order: done, in review, in progress, ...", () => {
    const order = ["done", "review", "progress", "ready", "waiting", "blocked", "plan"];
    const ms = [...order].reverse().flatMap((st) => [1, 2, 3].map((i) => ticket(`${st}-${i}`, st)));
    const pins = pinsOf(jamMap.districts, new Map([["intercom", ms]]));
    // The camera looks from the +x +z corner: the view's left is high z.
    const sorted = [...pins].sort((a, b) => b.at[2] - a.at[2]);
    const ranks = sorted.map((p) => order.indexOf(p.marker.kind === "ticket" ? p.marker.t.status : ""));
    expect(ranks).toEqual([...ranks].sort((a, b) => a - b));
    // Three pins fit in a row: each column is one lane, its pins one behind another.
    for (const st of order) expect(new Set(pins.filter((p) => p.marker.kind === "ticket" && p.marker.t.status === st).map((p) => p.at[2])).size).toBe(1);
  });

  it("widens a column with more pins than fit in a row", () => {
    const ms = [...Array.from({ length: 20 }, (_, i) => ticket(`done-${i}`, "done")), ticket("plan-1", "plan")];
    const pins = pinsOf(jamMap.districts, new Map([["intercom", ms]]));
    const lanes = (st: string) => new Set(pins.filter((p) => p.marker.kind === "ticket" && p.marker.t.status === st).map((p) => p.at[2].toFixed(3))).size;
    expect(lanes("done")).toBeGreaterThan(1);
    expect(lanes("plan")).toBe(1);
    // the front row is the label's side: the column fills from there
    const front = Math.max(...pins.map((p) => p.at[0]));
    expect(pins.find((p) => p.marker.kind === "ticket" && p.marker.t.identifier === "done-0")!.at[0]).toBe(front);
  });

  it("keeps pins on a district too small for its label, even one of no size", () => {
    for (const size of [[0.5, 0.5], [0, 0]] as [number, number][]) {
      const tiny = { ...jamMap.districts[0]!, at: [2, 3] as [number, number], size };
      const pins = pinsOf([tiny], new Map([[tiny.id, Array.from({ length: 9 }, (_, i) => ticket(`COV-${i}`, i % 2 ? "done" : "plan"))]]));
      expect(pins).toHaveLength(9);
      for (const p of pins) {
        expect(p.at[0]).toBeGreaterThanOrEqual(2);
        expect(p.at[0]).toBeLessThanOrEqual(2 + size[0]);
        expect(p.at[2]).toBeGreaterThanOrEqual(3);
        expect(p.at[2]).toBeLessThanOrEqual(3 + size[1]);
      }
    }
  });

  it("drops markers on districts the map doesn't have", () => {
    expect(pinsOf(jamMap.districts, new Map([["nowhere", [ticket("COV-1")]]]))).toEqual([]);
  });
});
