// @vitest-environment node
import { describe, expect, it } from "vitest";
import { blocksOf, changeMarks, lockedKind, splitFront, undo } from "./markdown";
import { parsePage } from "../render/tree";

const base = "# Books\n\nOne word.\n\nTwo.\n\n| a |\n| - |\n| b |\n\nThree.\n";

describe("the page editor's Markdown", () => {
  it("splits front matter from the body", () => {
    expect(splitFront("---\nid: x\n---\n# T\n")).toEqual({ front: "---\nid: x\n---\n", body: "# T\n" });
    expect(splitFront("# T\n")).toEqual({ front: "", body: "# T\n" });
  });

  it("locks another request's mark, a definition list, and a mermaid fence, but not team-only content", () => {
    const kinds = (text: string) => (parsePage(text).children ?? []).map((n) => lockedKind(n));
    expect(kinds("A :mf-del[b]{req=COV-2}:mf-ins[d]{req=COV-2} c.\n\nTerm\n: Its definition.\n\n```mermaid\ngraph TD\n```\n\n:::internal\nTeam.\n:::\n\nPlain.\n"))
      .toEqual(["request mark", "definition list", "mermaid", undefined, undefined]);
    expect(kinds(":::internal\nTeam.\n:::\n").map(String)).toEqual(["undefined"]);
    expect((parsePage(":::internal\nTeam.\n:::\n").children ?? []).map((n) => lockedKind(n, false))).toEqual(["team-only"]);
  });

  it("matches a paragraph whose lines were broken anew, but a table only on its exact text", () => {
    expect(changeMarks(base, base.replace("One word.", "One\n  word.")).length).toBe(0);
    expect(changeMarks(base, base.replace("| b |", "|  b |"))).toEqual([{ kind: "changed", at: 3, base: expect.objectContaining({ text: "| a |\n| - |\n| b |" }) }]);
  });

  it("marks a block added, changed, or deleted", () => {
    const text = "# Books\n\nOne, changed.\n\nNew.\n\n| a |\n| - |\n| b |\n";
    expect(changeMarks(base, text)).toEqual([
      { kind: "changed", at: 1, base: expect.objectContaining({ text: "One word." }) },
      { kind: "changed", at: 2, base: expect.objectContaining({ text: "Two." }) },
      { kind: "deleted", at: 4, base: expect.objectContaining({ text: "Three." }) },
    ]);
    expect(changeMarks(base, base.replace("Two.\n\n", "Two.\n\nAdded.\n\n"))).toEqual([{ kind: "added", at: 3 }]);
    expect(changeMarks(base, base.replace("Two.\n\n", ""))).toEqual([{ kind: "deleted", at: 2, base: expect.objectContaining({ text: "Two." }) }]);
  });

  it("undoes a mark: the base's block back, and an added block gone", () => {
    const changed = base.replace("Two.", "Too.");
    expect(undo(changed, changeMarks(base, changed)[0]!)).toBe(base);
    const added = base.replace("Two.\n\n", "Two.\n\nAdded.\n\n");
    expect(undo(added, changeMarks(base, added)[0]!)).toBe(base);
    const deleted = base.replace("Two.\n\n", "");
    expect(undo(deleted, changeMarks(base, deleted)[0]!)).toBe(base);
    const last = base.replace("\n\nThree.\n", "\n");
    expect(blocksOf(undo(last, changeMarks(base, last)[0]!)).map((b) => b.text)).toEqual(blocksOf(base).map((b) => b.text));
  });
});
