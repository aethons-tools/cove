// @vitest-environment node
import { describe, expect, it } from "vitest";
import { cleanPoint, linesOf, pointLabel } from "./point";

describe("node points", () => {
  it("names a node", () => expect(pointLabel({ request: "COV-1", page: "help/start.md", nodes: ["n7", "n7"] })).toBe("COV-1 help/start.md#n7"));
  it("names a run of nodes and the text", () => expect(pointLabel({ page: "help/start.md", nodes: ["n7", "n9"], text: "Each release" })).toBe('help/start.md#n7..n9 "Each release"'));
  it("drops malformed node ids", () => expect(cleanPoint({ page: "a.md", nodes: ["n7", "x y"] })).toEqual({ page: "a.md" }));
  it("keeps nodes with their text, cleaned", () =>
    expect(cleanPoint({ request: "COV-1", page: "a.md", nodes: ["n7", "n9"], text: " Each\n release " })).toEqual({ request: "COV-1", page: "a.md", nodes: ["n7", "n9"], text: "Each release" }));
});

describe("cleanPoint", () => {
  it("keeps lines in order, with their text", () => {
    expect(cleanPoint({ request: "COV-700", page: "help/a.md", lines: [12, 14], text: "  Each\n release " }))
      .toEqual({ request: "COV-700", page: "help/a.md", lines: [12, 14], text: "Each release" });
    expect(cleanPoint({ page: "help/a.md", lines: [14, 14] }).lines).toEqual([14, 14]);
  });

  it("drops lines out of order, so the point is the page alone", () => {
    const p = cleanPoint({ request: "COV-700", page: "help/a.md", lines: [14, 12], text: "x" });
    expect(p).toEqual({ request: "COV-700", page: "help/a.md" });
    expect(pointLabel(p)).toBe("COV-700 help/a.md");
  });

  it("cuts text to 80 characters", () => {
    expect(cleanPoint({ page: "a.md", lines: [1, 1], text: "x".repeat(100) }).text).toHaveLength(80);
  });
});

describe("pointLabel", () => {
  it("names the request, the page, its lines, and the text", () => {
    expect(pointLabel({ request: "COV-700", page: "help/a.md", lines: [12, 14], text: "Each release" }))
      .toBe('COV-700 help/a.md:12-14 "Each release"');
  });

  it("names no request on Next", () => {
    expect(pointLabel({ page: "help/a.md" })).toBe("help/a.md");
    expect(pointLabel({ page: "help/a.md", lines: [2, 3], text: "Hi" })).toBe('help/a.md:2-3 "Hi"');
  });
});

describe("linesOf", () => {
  // Lines 1-9 of a marked page: an insert's block (2-6), and a removed
  // block (7-9); shown, the page is "# A", "New.", "", "End.".
  const marked = [
    "# A", //                                  1 → 1
    "::overlay{req=COV-1 kind=new}", // 2
    "New.", //                                 3 → 2
    "", //                                     4: the blank line before the end
    "::overlay-end", //                        5
    "", //                                     6 → 3
    "::overlay{req=COV-1 kind=old}", // 7
    "Gone.", //                                8
    "::overlay-end", //                        9
    "End.", //                                10 → 4
  ].join("\n");
  const l = linesOf(marked);

  it("maps a marked block to its lines as shown", () => {
    expect([l.from(2), l.to(5)]).toEqual([2, 2]);
    expect([l.from(1), l.to(1)]).toEqual([1, 1]);
    expect([l.from(10), l.to(10)]).toEqual([4, 4]);
  });

  it("puts a removed block between the lines around it", () => {
    expect([l.from(7), l.to(9)]).toEqual([4, 3]);
  });

  it("is the identity on a text with no markers", () => {
    const id = linesOf("a\n\nb\n");
    expect([1, 2, 3].map(id.from)).toEqual([1, 2, 3]);
    expect([1, 2, 3].map(id.to)).toEqual([1, 2, 3]);
  });
});
