import { describe, expect, it } from "vitest";
import type { StatusDistrict, StatusMap, TreeNavEntry } from "../api/types";
import { cover } from "./coverage";

// map is a map whose districts a, b, … name these ids, in this order.
const map = (...pages: string[][]): StatusMap => ({
  title: "T", links: [],
  districts: pages.map((p, i): StatusDistrict => ({ id: String.fromCharCode(97 + i), name: "", at: [0, 0], size: [1, 1], height: 1, outside: false, teams: [], pages: p })),
});

// A heading n1 over p1 (n2) and p2 (n3), p2 over p3 (n4); p4 (n5) on its
// own; p5 in no nav.
const nav: TreeNavEntry[] = [
  { id: "n1", title: "Heading", children: [
    { id: "n2", page: "p1" },
    { id: "n3", page: "p2", children: [{ id: "n4", page: "p3" }] },
  ] },
  { id: "n5", page: "p4" },
];
const pages = ["p1", "p2", "p3", "p4", "p5"];
const of = (m: StatusMap, n = nav) => Object.fromEntries(cover(m, [n], pages));

describe("cover", () => {
  it("covers the pages under a heading", () => {
    expect(of(map(["n1"]))).toEqual({ p1: "a", p2: "a", p3: "a" });
  });
  it("covers a page moved under a heading", () => {
    const moved: TreeNavEntry[] = [{ id: "n1", title: "Heading", children: [{ id: "n5", page: "p4" }, { id: "n2", page: "p1" }] }];
    expect(of(map(["n1"]), moved)).toEqual({ p4: "a", p1: "a" });
  });
  it("lets the nearest entry win", () => {
    expect(of(map(["n1"], ["n3"], ["p3"]))).toEqual({ p1: "a", p2: "b", p3: "c" });
  });
  it("breaks a tie by the map's order", () => {
    expect(of(map(["n3"], ["p2", "n1"]))).toEqual({ p1: "b", p2: "a", p3: "a" });
  });
  it("covers a page in no nav only by its id", () => {
    expect(of(map(["p5", "n9", "arch/*"]))).toEqual({ p5: "a" });
  });
});
