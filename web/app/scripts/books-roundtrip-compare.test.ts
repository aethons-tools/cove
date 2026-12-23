import { describe, expect, it } from "vitest";
import { blocksOf, comparePage } from "./books-roundtrip-compare.ts";

const brief = (before: string, after: string, internalEditable = true) =>
  comparePage("p.md", before, after, internalEditable).changes.map((c) => [c.kind, c.inner ?? "", c.changes.join(", "), c.after]);

describe("comparePage", () => {
  it("counts a block that came back where the page had none", () => {
    expect(brief("# T\n\nA.\n", "# T\n\nA.\n\nB.\n")).toEqual([["paragraph", "", "added", "B."]]);
    expect(brief("# T\n\nA.\n\nC.\n", "# T\n\nA.\n\nB.\n\nC.\n")).toEqual([["paragraph", "", "added", "B."]]);
    expect(brief("A *x*.\n", "A _x_.\n\nB.\n")).toEqual([
      ["paragraph", "", "emphasis marker changed", "A _x_."],
      ["paragraph", "", "added", "B."],
    ]);
  });

  it("still counts a block that came back with nothing in its place as dropped", () => {
    expect(brief("# T\n\nA.\n\nB.\n", "# T\n\nB.\n")).toEqual([["paragraph", "", "dropped", ""]]);
  });

  it("stops pairing a `:::internal` block's dropped block at its closing fence", () => {
    const before = ":::internal\nInner.\n\n<!-- c -->\n:::\n\nAfter *star*.\n";
    const after = ":::internal\nInner.\n:::\n\nAfter _star_.\n";
    expect(brief(before, after)).toEqual([
      ["html", "block", "dropped", ""],
      ["paragraph", "", "emphasis marker changed", "After _star_."],
    ]);
  });

  it("pairs `:::internal` blocks by their fences before the blocks in them", () => {
    const before = ":::internal\nOne.\n:::\n\n:::internal\nTwo *x*.\n:::\n";
    const after = ":::internal\nTwo _x_.\n:::\n";
    expect(brief(before, after)).toEqual([
      ["`:::internal` fence", "fence", "dropped", ""],
      ["paragraph", "block", "dropped", ""],
      ["paragraph", "block", "emphasis marker changed", "Two _x_."],
    ]);
  });

  it("checks a top-level block with `:internal[]` in a line once team-only content is edited in place", () => {
    const before = "A *star* and :internal[a secret] here.\n";
    const after = "A _star_ and :internal[a secret] here.\n";
    expect(brief(before, after)).toEqual([
      ["paragraph", "inline", "emphasis marker changed", "A _star_ and :internal[a secret] here."],
    ]);
    // The first pass locks it, and its lock gives it back as it was.
    expect(blocksOf(before, false)).toMatchObject([{ locked: "team-only", inner: undefined }]);
    expect(brief(before, before, false)).toEqual([]);
  });
});
