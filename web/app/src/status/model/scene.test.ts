// @vitest-environment node
import { describe, expect, it } from "vitest";
import type { StatusTicket } from "../../api/types";
import type { Marker } from "../IsoMap";
import { layoutDistricts } from "../iso";
import { jamMap } from "./fixture";
import { overview } from "./camera";
import { pinsOf, sceneOf } from "./scene";

const ticket = (identifier: string, status = "plan"): Marker => ({ kind: "ticket", t: { identifier, title: identifier, status } as StatusTicket });

describe("sceneOf", () => {
  it("makes a block per district, standing on the ground", () => {
    const s = sceneOf(jamMap.districts, jamMap.links);
    expect(s.blocks).toHaveLength(jamMap.districts.length);
    const studios = s.blocks.find((b) => b.id === "studios")!;
    expect(studios.size).toEqual([3.6, 1.6, 6.4]);
    expect(studios.center).toEqual([9.8, 0.8, 3.2]);
    expect(s.blocks.find((b) => b.id === "linear")!.tone).toBe("outside");
    expect(s.blocks.find((b) => b.id === "books")!.tone).toBe("own");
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
  it("stands 60 pins on a district's top face", () => {
    const intercom = jamMap.districts.find((d) => d.id === "intercom")!;
    const markers = new Map([["intercom", Array.from({ length: 60 }, (_, i) => ticket(`COV-${i}`))]]);
    const pins = pinsOf(jamMap.districts, markers);
    expect(pins).toHaveLength(60);
    for (const p of pins) {
      expect(p.district).toBe("intercom");
      expect(p.at[0]).toBeGreaterThan(0);
      expect(p.at[0]).toBeLessThan(4);
      expect(p.at[2]).toBeGreaterThan(0);
      expect(p.at[2]).toBeLessThan(3);
      expect(p.at[1]).toBe(intercom.height);
    }
    expect(new Set(pins.map((p) => p.at.join(","))).size).toBe(60);
  });

  it("stands them in timeline order from the left of the view: done, in review, in progress, ...", () => {
    const order = ["done", "review", "progress", "ready", "waiting", "blocked", "plan"];
    const ms = [...order].reverse().flatMap((st) => [1, 2, 3].map((i) => ticket(`${st}-${i}`, st)));
    const pins = pinsOf(jamMap.districts, new Map([["intercom", ms]]));
    // The camera looks from the +x +z corner: the view's left is low x - z.
    const left = (at: number[]) => at[0]! - at[2]!;
    const sorted = [...pins].sort((a, b) => left(a.at) - left(b.at));
    const ranks = sorted.map((p) => order.indexOf(p.marker.kind === "ticket" ? p.marker.t.status : ""));
    expect(ranks).toEqual([...ranks].sort((a, b) => a - b));
  });

  it("drops markers on districts the map doesn't have", () => {
    expect(pinsOf(jamMap.districts, new Map([["nowhere", [ticket("COV-1")]]]))).toEqual([]);
  });
});
