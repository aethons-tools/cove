// @vitest-environment node
import { describe, expect, it } from "vitest";
import { pointLabel, pointOf } from "./BoardView";

const msg = (point: Record<string, unknown>) => ({ type: "jam-point", point: { request: "COV-700", page: "help/a.md", ...point } });

describe("pointOf", () => {
  it("keeps lines in order", () => {
    expect(pointOf(msg({ lines: [12, 14] }))?.lines).toEqual([12, 14]);
    expect(pointOf(msg({ lines: [14, 14] }))?.lines).toEqual([14, 14]);
  });

  it("drops lines out of order, so the point is the page alone", () => {
    const p = pointOf(msg({ lines: [14, 12], slot: "3", text: "x" }))!;
    expect(p).toEqual({ request: "COV-700", page: "help/a.md" });
    expect(pointLabel(p)).toBe("COV-700 help/a.md");
  });
});
