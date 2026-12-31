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
  it("groups by state as the map's lists do, in their order and with their headings, then Canceled", () => {
    const gs = groups([
      row("A-1", { status: "backlog", mapStatus: "plan" }), row("A-2", { status: "in-progress", mapStatus: "progress" }),
      row("A-3", { status: "needs-input", mapStatus: "blocked" }), row("A-4", { status: "todo", lane: "autonomous", mapStatus: "waiting" }),
      row("A-5", { status: "todo", lane: "autonomous", mapStatus: "ready" }), row("A-6", { status: "in-review", mapStatus: "review" }),
      row("A-7", { status: "done", mapStatus: "done" }), row("A-8", { status: "canceled" }),
    ], "state", "key");
    expect(gs.map((g) => [g.id, g.label, g.count])).toEqual([
      ["done", "Done", 1], ["review", "In review", 1], ["progress", "In progress", 1], ["ready", "Ready, not blocked", 1],
      ["waiting", "Ready, blocked", 1], ["blocked", "Blocked", 1], ["plan", "Needs planning", 1], ["canceled", "Canceled", 1],
    ]);
  });

  it("groups by mapStatus, not the unit's status", () => {
    const gs = groups([row("A-1", { status: "in-progress", mapStatus: "blocked" }), row("A-2", { status: "todo", lane: "autonomous", mapStatus: "waiting" })], "state", "key");
    expect(gs.map((g) => [g.id, shape(g.nodes)])).toEqual([["done", ""], ["waiting", "A-2"], ["blocked", "A-1"], ["canceled", ""]]);
  });

  it("starts Done, Needs planning, and Canceled folded, and always offers Done and Canceled", () => {
    const gs = groups([row("A-1", { status: "backlog", mapStatus: "plan" }), row("A-2", { status: "in-progress", mapStatus: "progress" })], "state", "key");
    expect(gs.map((g) => [g.label, g.count, g.folded, g.closed])).toEqual([
      ["Done", 0, true, true], ["In progress", 1, false, false], ["Needs planning", 1, true, false], ["Canceled", 0, true, true],
    ]);
  });

  it("places a row with no mapStatus by its status and lane", () => {
    const gs = groups([row("A-1", { status: "todo" }), row("A-2", { status: "todo", lane: "attended" }), row("A-3", { status: "in-review" })], "state", "key");
    expect(gs.map((g) => [g.id, shape(g.nodes)])).toEqual([["done", ""], ["review", "A-3"], ["ready", "A-2"], ["plan", "A-1"], ["canceled", ""]]);
  });

  it("folds no group by project", () => {
    expect(groups([row("A-1", { status: "done", mapStatus: "done" })], "project", "key").map((g) => [g.id, g.folded, g.closed])).toEqual([["acme", false, false]]);
  });

  it("groups by project by name, or not at all", () => {
    const rs = [row("Z-1", { project: "zeta" }), row("A-1")];
    expect(groups(rs, "project", "key").map((g) => g.label)).toEqual(["acme", "zeta"]);
    const none = groups(rs, "none", "key");
    expect(none).toHaveLength(1);
    expect(shape(none[0]!.nodes)).toBe("A-1 Z-1");
  });

  it("shows a child under its parent in the same group, and at the top of its own otherwise", () => {
    const rs = [row("A-1"), row("A-2", { parent: { key: "A-1", title: "", status: "" } }), row("A-3", { mapStatus: "waiting", parent: { key: "A-1", title: "", status: "" } })];
    const gs = groups(rs, "state", "key");
    expect(shape(gs.find((g) => g.id === "plan")!.nodes)).toBe("A-1[A-2]");
    expect(shape(gs.find((g) => g.id === "waiting")!.nodes)).toBe("A-3");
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
