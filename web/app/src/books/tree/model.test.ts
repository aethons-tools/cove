// @vitest-environment node
import { describe, expect, it } from "vitest";
import type { TreePage } from "../../api/tree";
import fixtureJSON from "./testdata/every-node.json";
import { byId, pageLink, POINTABLE, sameTree, textOf, walkTree } from "./model";

const fixture = fixtureJSON as unknown as TreePage;

describe("tree model", () => {
  it("parses page links", () => {
    expect(pageLink("page:p7#n12")).toEqual({ page: "p7", node: "n12" });
    expect(pageLink("page:p7")).toEqual({ page: "p7" });
    expect(pageLink("https://x")).toBeUndefined();
  });
  it("treats an absent attr as null", () => {
    expect(sameTree({ type: "list_item", attrs: { id: "n1" } }, { type: "list_item", attrs: { id: "n1", checked: null } })).toBe(true);
    expect(sameTree({ type: "list_item", attrs: { id: "n1" } }, { type: "list_item", attrs: { id: "n1", checked: true } })).toBe(false);
  });
  it("compares content, text and marks", () => {
    const t = (text: string, mark?: string): import("../../api/tree").TreeNode => ({ type: "text", text, marks: mark ? [{ type: mark }] : undefined });
    const p = (...c: import("../../api/tree").TreeNode[]) => ({ type: "paragraph", content: c });
    expect(sameTree(p(t("a")), p(t("a")))).toBe(true);
    expect(sameTree(p(t("a")), p(t("b")))).toBe(false);
    expect(sameTree(p(t("a")), p(t("a", "em")))).toBe(false);
    expect(sameTree(p(t("a")), p(t("a"), t("b")))).toBe(false);
  });
  it("finds nodes by id", () => {
    const m = byId(fixture.doc);
    expect(m.get("n2")?.type).toBe("heading");
    expect(m.has("")).toBe(false);
  });
  it("gives plain text, atoms as empty", () => {
    const m = byId(fixture.doc);
    expect(textOf(m.get("n2")!)).toBe("Every node");
    expect(textOf(m.get("n1b")!)).toBe("");
  });
  it("walks with parents", () => {
    let seen = 0;
    walkTree(fixture.doc, (n, parent) => {
      seen++;
      if (n.type === "doc") expect(parent).toBeUndefined();
      else expect(parent).toBeDefined();
    });
    expect(seen).toBeGreaterThan(50);
  });
  it("lists the pointable blocks", () => {
    expect(POINTABLE.size).toBe(15);
    expect(POINTABLE.has("list_item")).toBe(true);
    expect(POINTABLE.has("table_cell")).toBe(false);
  });
});
