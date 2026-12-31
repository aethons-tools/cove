// @vitest-environment node
import { describe, expect, it } from "vitest";
import { mainGroup, PEEK, pinnedAt, planOpen, planPeek, togglePin, type StageSnap } from "./open";

// stage is a snapshot: tabs as [id, pinned, group], their index their order
// in the group.
const stage = (tabs: [string, boolean, string][], recent: string[] = [], groups = [{ id: "g1", grid: true, area: 100 }]): StageSnap => ({
  tabs: tabs.map(([id, pinned, group]) => ({ id, pinned, group, index: tabs.filter((t) => t[2] === group).findIndex((t) => t[0] === id) })),
  groups,
  recent,
});

describe("planOpen", () => {
  it("brings an open tab forward, pinned or not", () => {
    const s = stage([["map:jam", true, "g1"], ["work:COV-1", false, "g1"], ["work:COV-2", true, "g1"]]);
    expect(planOpen(s, "work", "COV-1")).toEqual({ op: "front", id: "work:COV-1" });
    expect(planOpen(s, "work", "COV-2")).toEqual({ op: "front", id: "work:COV-2" });
  });

  it("shows the thing in the unpinned tab of its kind, at its group and index", () => {
    const s = stage([["map:jam", true, "g1"], ["conversation:chn_a", false, "g1"], ["work:COV-1", false, "g2"]], [],
      [{ id: "g1", grid: true, area: 100 }, { id: "g2", grid: true, area: 50 }]);
    expect(planOpen(s, "work", "COV-2")).toEqual({ op: "replace", id: "work:COV-2", old: "work:COV-1", group: "g2", index: 0 });
    expect(planOpen(s, "conversation", "chn_b")).toEqual({ op: "replace", id: "conversation:chn_b", old: "conversation:chn_a", group: "g1", index: 1 });
  });

  it("reuses the unpinned tab of the kind that was active last", () => {
    const s = stage([["work:COV-1", false, "g1"], ["work:COV-2", false, "g1"]], ["work:COV-2", "work:COV-1"]);
    expect(planOpen(s, "work", "COV-3")).toMatchObject({ op: "replace", old: "work:COV-2", index: 1 });
  });

  it("adds a tab in the main group when no unpinned tab of the kind is open", () => {
    const groups = [{ id: "g1", grid: true, area: 100 }, { id: "g2", grid: true, area: 400 }, { id: "f1", grid: false, area: 900 }];
    const s = stage([["map:jam", true, "g1"], ["work:COV-1", true, "g2"], ["book:jam/help", false, "f1"]], ["book:jam/help", "map:jam"], groups);
    expect(planOpen(s, "work", "COV-2")).toEqual({ op: "add", id: "work:COV-2", group: "g1" });
    expect(planOpen({ ...s, recent: [] }, "session", "ses_a")).toEqual({ op: "add", id: "session:ses_a", group: "g2" });
    expect(planOpen(stage([], [], []), "map", "jam")).toEqual({ op: "add", id: "map:jam", group: undefined });
  });

  it("shows another project in the one map tab, which is always pinned", () => {
    const s = stage([["work:COV-1", false, "g1"], ["map:jam", true, "g1"]]);
    expect(planOpen(s, "map", "other")).toEqual({ op: "replace", id: "map:other", old: "map:jam", group: "g1", index: 1 });
    expect(planOpen(s, "map", "jam")).toEqual({ op: "front", id: "map:jam" });
    expect(planOpen(stage([]), "map", "jam")).toEqual({ op: "add", id: "map:jam", group: "g1" });
  });
});

describe("mainGroup", () => {
  it("is the last active tab's grid group, else the largest grid group", () => {
    const groups = [{ id: "g1", grid: true, area: 10 }, { id: "g2", grid: true, area: 20 }, { id: "f", grid: false, area: 99 }];
    expect(mainGroup(stage([["a:1", true, "f"], ["map:x", true, "g1"]], ["a:1", "map:x"], groups))).toBe("g1");
    expect(mainGroup(stage([["a:1", true, "f"]], ["a:1", "gone:1"], groups))).toBe("g2");
  });
});

describe("pinning", () => {
  it("opens a map tab pinned and other kinds unpinned", () => {
    expect([pinnedAt("map"), pinnedAt("conversation"), pinnedAt("session"), pinnedAt("book"), pinnedAt("work")]).toEqual([true, false, false, false, false]);
  });

  it("toggles a tab's pin, except a map tab's", () => {
    expect(togglePin("work", false)).toBe(true);
    expect(togglePin("work", true)).toBe(false);
    expect(togglePin("map", true)).toBe(true);
  });
});

describe("planPeek", () => {
  it("keeps the peek of the same thing, and replaces another: one peek at most", () => {
    expect(planPeek({}, "work", "COV-1")).toEqual({ op: "show" });
    expect(planPeek({ peek: "work:COV-1" }, "work", "COV-1")).toEqual({ op: "keep" });
    expect(planPeek({ peek: "work:COV-1" }, "conversation", "chn_a")).toEqual({ op: "show", close: PEEK });
  });
});
