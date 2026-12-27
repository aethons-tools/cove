// @vitest-environment node
import { describe, expect, it } from "vitest";
import { cleanPoint, pointLabel } from "./point";

describe("node points", () => {
  it("names a node", () => expect(pointLabel({ request: "COV-1", page: "help/start.md", nodes: ["n7", "n7"] })).toBe("COV-1 help/start.md#n7"));
  it("names a run of nodes and the text", () => expect(pointLabel({ page: "help/start.md", nodes: ["n7", "n9"], text: "Each release" })).toBe('help/start.md#n7..n9 "Each release"'));
  it("drops malformed node ids", () => expect(cleanPoint({ page: "a.md", nodes: ["n7", "x y"] })).toEqual({ page: "a.md" }));
  it("keeps nodes with their text, cleaned", () =>
    expect(cleanPoint({ request: "COV-1", page: "a.md", nodes: ["n7", "n9"], text: " Each\n release " })).toEqual({ request: "COV-1", page: "a.md", nodes: ["n7", "n9"], text: "Each release" }));
});

describe("page points", () => {
  it("names the request and the page, none on Next", () => {
    expect(pointLabel({ request: "COV-700", page: "help/a.md" })).toBe("COV-700 help/a.md");
    expect(pointLabel({ page: "help/a.md" })).toBe("help/a.md");
  });
  it("cuts text to 80 characters", () => {
    expect(cleanPoint({ page: "a.md", nodes: ["n1", "n1"], text: "x".repeat(100) }).text).toHaveLength(80);
  });
});
