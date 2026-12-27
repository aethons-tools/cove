import { describe, expect, it } from "vitest";
import type { TreeNode } from "../../api/tree";
import { blockKind, changeTitle, partKinds, wordKinds } from "./changes";

const t = (text: string, mark?: "ins" | "del"): TreeNode => ({ type: "text", text, ...(mark && { marks: [{ type: mark, attrs: { req: "COV-1" } }] }) });
const both: TreeNode = { type: "text", text: "x", marks: [{ type: "ins" }, { type: "del" }] };

describe("wordKinds", () => {
  it("hides removed words, and colours added ones by their gap", () => {
    expect(wordKinds([t("a "), t("b", "ins"), t(" c "), t("d", "del"), t("e", "ins")])).toEqual([undefined, "new", undefined, "hidden", "changed"]);
  });
  it("hides words one request adds and a later one removes", () => {
    expect(wordKinds([t("a"), both, t("b", "ins")])).toEqual([undefined, "hidden", "changed"]);
  });
  it("reads the editor's word diff alike", () => {
    expect(partKinds(["same", "del", "ins", "same", "ins"])).toEqual([undefined, "hidden", "changed", undefined, "new"]);
  });
});

describe("blockKind", () => {
  const para = (change: string | undefined, ...content: TreeNode[]): TreeNode => ({ type: "paragraph", attrs: { id: "n1", ...(change && { change }) }, content });
  it("reads a block's change for the gutter", () => {
    expect(blockKind(para("new", t("a")))).toBe("insert");
    expect(blockKind(para("old", t("a")))).toBe("delete");
    expect(blockKind(para("moved", t("a")))).toBe("move");
    expect(blockKind(para("changed", t("a"), t("b", "ins")))).toBe("insert");
    expect(blockKind(para("changed", t("a"), t("b", "del")))).toBe("change");
    expect(blockKind(para("changed", t("a"), t("b", "del"), t("c", "ins")))).toBe("change");
    expect(blockKind({ type: "heading", attrs: { id: "n1", level: 2, change: "changed" }, content: [t("a")] })).toBe("change");
    expect(blockKind(para(undefined, t("a")))).toBeUndefined();
  });
});

describe("changeTitle", () => {
  it("names what changed", () => {
    expect(changeTitle("change", "paragraph")).toBe("Changed paragraph");
    expect(changeTitle("delete", "table_row")).toBe("Removed row");
    expect(changeTitle("change", "mystery")).toBe("Changed block");
  });
});
