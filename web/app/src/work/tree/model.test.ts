// @vitest-environment node
import { describe, expect, it } from "vitest";
import type { WorkTreeRow } from "../../api/types";
import { groups, nest, type Node } from "./model";

const row = (key: string, more: Partial<WorkTreeRow> = {}): WorkTreeRow => ({
  key, project: "acme", title: key, status: "todo", priority: 0, lane: "", changed: "2026-12-01T00:00:00Z", unread: 0, needsYou: false, ...more,
});
// shape is nodes as keys, a node's children in brackets.
const shape = (ns: Node[]): string => ns.map((n) => n.row.key + (n.children.length ? `[${shape(n.children)}]` : "")).join(" ");

describe("the work tree's grouping", () => {
  it("groups by state, what needs a person first, and always offers Done and Canceled", () => {
    const gs = groups([row("A-1", { status: "backlog" }), row("A-2", { status: "in-progress" }), row("A-3", { status: "needs-input" })], "state", "key");
    expect(gs.map((g) => [g.label, g.count, g.closed])).toEqual([
      ["Needs input", 1, false], ["In progress", 1, false], ["Backlog", 1, false], ["Done", 0, true], ["Canceled", 0, true],
    ]);
  });

  it("puts a status it doesn't know after Backlog", () => {
    const gs = groups([row("A-1", { status: "triage" }), row("A-2", { status: "backlog" }), row("A-3", { status: "ready" }), row("A-4")], "state", "key");
    expect(gs.map((g) => g.label)).toEqual(["Ready", "Todo", "Backlog", "Triage", "Done", "Canceled"]);
  });

  it("groups by project by name, or not at all", () => {
    const rs = [row("Z-1", { project: "zeta" }), row("A-1")];
    expect(groups(rs, "project", "key").map((g) => g.label)).toEqual(["acme", "zeta"]);
    const none = groups(rs, "none", "key");
    expect(none).toHaveLength(1);
    expect(shape(none[0]!.nodes)).toBe("A-1 Z-1");
  });

  it("shows a child under its parent in the same group, and at the top of its own otherwise", () => {
    const rs = [row("A-1"), row("A-2", { parent: { key: "A-1", title: "", status: "" } }), row("A-3", { status: "backlog", parent: { key: "A-1", title: "", status: "" } })];
    const gs = groups(rs, "state", "key");
    expect(shape(gs.find((g) => g.id === "todo")!.nodes)).toBe("A-1[A-2]");
    expect(shape(gs.find((g) => g.id === "backlog")!.nodes)).toBe("A-3");
  });

  it("searches by key or title, in any case", () => {
    const rs = [row("A-1", { title: "Login page" }), row("A-2", { title: "Retry" }), row("B-12", { title: "Other" })];
    expect(shape(groups(rs, "none", "key", "login")[0]!.nodes)).toBe("A-1");
    expect(shape(groups(rs, "none", "key", "b-1")[0]!.nodes)).toBe("B-12");
  });
});

describe("the work tree's sorting", () => {
  it("sorts by priority, urgent first and none last, then by key", () => {
    const rs = [row("A-1"), row("A-2", { priority: 4 }), row("A-3", { priority: 1 }), row("A-4", { priority: 1 })];
    expect(shape(nest(rs, "priority"))).toBe("A-3 A-4 A-2 A-1");
  });

  it("sorts keys by their numbers", () => {
    expect(shape(nest([row("A-10"), row("A-9"), row("A-100")], "key"))).toBe("A-9 A-10 A-100");
  });

  it("sorts by the last change, newest first", () => {
    const rs = [row("A-1", { changed: "2026-12-01T00:00:00Z" }), row("A-2", { changed: "2026-12-03T00:00:00Z" })];
    expect(shape(nest(rs, "changed"))).toBe("A-2 A-1");
  });

  it("shows every row once when parents make a cycle", () => {
    const rs = [row("A-1", { parent: { key: "A-2", title: "", status: "" } }), row("A-2", { parent: { key: "A-1", title: "", status: "" } })];
    expect(shape(nest(rs, "key"))).toBe("A-1[A-2]");
  });
});
