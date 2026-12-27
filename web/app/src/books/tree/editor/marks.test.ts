import type { Decoration } from "prosemirror-view";
import { describe, expect, it } from "vitest";
import type { TreeNode } from "../../../api/tree";
import { EditorState } from "prosemirror-state";
import { changeDecorations, changeDiff, gaps, revertChange, wordDiff } from "./marks";
import { fromStored, toStored } from "./schema";

const p = (id: string, text: string): TreeNode => ({ type: "paragraph", attrs: id ? { id } : undefined, content: [{ type: "text", text }] });
const docOf = (...content: TreeNode[]): TreeNode => ({ type: "doc", content });
const cell = (id: string, t: string): TreeNode => ({ type: "table_cell", attrs: { id, align: null }, content: [{ type: "text", text: t }] });
const row = (id: string, ...cells: TreeNode[]): TreeNode => ({ type: "table_row", attrs: { id }, content: cells });
const table = (...rows: TreeNode[]): TreeNode => ({ type: "table", attrs: { id: "n4" }, content: rows });

const find = (base: TreeNode, doc: TreeNode) => changeDecorations(base, fromStored(doc)).find();
const attrs = (d: Decoration) => (d as unknown as { type: { attrs?: Record<string, string> } }).type.attrs ?? {};
const cls = (d: Decoration) => attrs(d).class;
const render = (d: Decoration) => (d as unknown as { type: { toDOM: () => HTMLElement } }).type.toDOM();

describe("wordDiff", () => {
  it("diffs words", () =>
    expect(wordDiff("one two three", "one 2 three")).toEqual([
      { op: "same", text: "one " },
      { op: "del", text: "two" },
      { op: "ins", text: "2" },
      { op: "same", text: " three" },
    ]));
  it("handles empty sides", () => {
    expect(wordDiff("", "a")).toEqual([{ op: "ins", text: "a" }]);
    expect(wordDiff("a", "")).toEqual([{ op: "del", text: "a" }]);
    expect(wordDiff("", "")).toEqual([]);
  });
});

describe("gaps", () => {
  it("joins changes split at a shared space into one gap", () => {
    expect(gaps(wordDiff("see what that changes.", "see the page as you read."))).toEqual([
      { op: "same", text: "see " },
      { op: "del", text: "what that changes." },
      { op: "ins", text: "the page as you read." },
    ]);
  });
  it("keeps the white space around a gap", () => {
    expect(gaps(wordDiff("one two three", "one 2 three"))).toEqual(wordDiff("one two three", "one 2 three"));
  });
});

describe("wordDiff size cap", () => {
  it("marks a huge block wholly changed", () => {
    const a = Array.from({ length: 1500 }, (_, i) => `a${i}`).join(" ");
    const b = a + " more " + Array.from({ length: 600 }, (_, i) => `b${i}`).join(" ");
    expect(wordDiff(a, b)).toEqual([{ op: "del", text: a }, { op: "ins", text: b }]);
  });
});

const change = (d: Decoration) => attrs(d)["data-change"];

describe("changeDecorations", () => {
  it("returns nothing without a base", () => {
    expect(changeDecorations(undefined, fromStored(docOf(p("n1", "a")))).find()).toEqual([]);
  });
  it("draws the page as it will read: a new block, a changed word, and a place for a deleted block", () => {
    const base = docOf(p("n1", "a b"), p("n2", "gone"), p("n3", "c"));
    const doc = docOf(p("n1", "a B"), p("n3", "c"), p("", "d"));
    const d = fromStored(doc);
    const found = changeDecorations(base, d).find();
    const changed = found.filter((x) => change(x) === "change");
    expect(changed).toHaveLength(1);
    expect(changed[0]!.from).toBe(0);
    expect(attrs(changed[0]!)["data-change-node"]).toBe("n1");
    // B replaces b: changed, orange; the removed b isn't drawn.
    const chg = found.filter((x) => cls(x) === "change-chg");
    expect(chg).toHaveLength(1);
    expect(attrs(chg[0]!).nodeName).toBe("ins");
    expect(d.textBetween(chg[0]!.from, chg[0]!.to)).toBe("B");
    expect(found.filter((x) => cls(x) === "change-ins")).toEqual([]);
    const widgets = found.filter((x) => x.from === x.to);
    expect(widgets).toHaveLength(1);
    const gone = render(widgets[0]!);
    expect(gone.className).toBe("change-gone");
    expect(gone.tagName).toBe("DIV");
    expect(gone.textContent).toBe("");
    expect(gone.dataset.change).toBe("delete");
    expect(gone.dataset.changeNode).toBe("n2");
    expect(widgets[0]!.from).toBe(d.child(0).nodeSize);
    const added = found.filter((x) => cls(x) === "change-new");
    expect(added).toHaveLength(1);
    expect(change(added[0]!)).toBe("insert");
    expect(added[0]!.from).toBe(d.child(0).nodeSize + d.child(1).nodeSize);
  });
  it("marks words only added green, and their block an insertion", () => {
    const found = find(docOf(p("n1", "a b")), docOf(p("n1", "a new b")));
    expect(found.filter((x) => cls(x) === "change-ins")).toHaveLength(1);
    expect(found.filter((x) => change(x)).map(change)).toEqual(["insert"]);
  });
  it("marks a block whose words were only removed a change, with nothing on the page", () => {
    const found = find(docOf(p("n1", "a b c")), docOf(p("n1", "a c")));
    expect(found.map(change)).toEqual(["change"]);
  });
  it("marks nothing against an identical base", () => {
    const base = docOf(p("n1", "a b"), table(row("n5", cell("c1", "x")), row("n6", cell("c2", "y"))));
    expect(find(base, base)).toEqual([]);
  });
  it("marks a table row the person added and nothing else", () => {
    const base = docOf(table(row("n5", cell("c1", "x")), row("n6", cell("c2", "y"))));
    const doc = docOf(table(row("n5", cell("c1", "x")), row("n6", cell("c2", "y")), row("", { type: "table_cell", attrs: { id: "", align: null }, content: [] })));
    const found = find(base, doc);
    expect(found).toHaveLength(1);
    expect(cls(found[0]!)).toBe("change-new");
  });
  it("puts a deleted table row's place in a tr", () => {
    const base = docOf(table(row("n5", cell("c1", "x")), row("n6", cell("c2", "y"))));
    const doc = docOf(table(row("n5", cell("c1", "x"))));
    const found = find(base, doc);
    expect(found).toHaveLength(1);
    expect(render(found[0]!).tagName).toBe("TR");
    expect(render(found[0]!).textContent).toBe("");
  });
  it("marks a block whose marks alone changed", () => {
    const strong: TreeNode = { type: "paragraph", attrs: { id: "n1" }, content: [{ type: "text", text: "a", marks: [{ type: "strong" }] }] };
    const found = find(docOf(p("n1", "a")), docOf(strong));
    expect(found.map(change)).toEqual(["change"]);
  });
  it("marks an attr change on a non-textblock, not its children", () => {
    const li = (checked: boolean | null): TreeNode => ({ type: "list_item", attrs: { id: "i1", checked }, content: [p("n1", "a")] });
    const list = (li: TreeNode): TreeNode => ({ type: "bullet_list", attrs: { id: "l1", tight: true }, content: [li] });
    const found = find(docOf(list(li(null))), docOf(list(li(true))));
    expect(found).toHaveLength(1);
    expect(change(found[0]!)).toBe("change");
    expect(found[0]!.from).toBe(1);
  });
});

describe("changeDiff", () => {
  const base = docOf(p("n1", "a b"), p("n2", "gone"));
  const doc = fromStored(docOf(p("n1", "a B")));
  it("shows a changed text block's removed and added words", () => {
    expect(changeDiff(base, doc, "n1")).toEqual([{
      type: "paragraph", attrs: { id: "n1", change: "changed" },
      content: [{ type: "text", text: "a " }, { type: "text", text: "b", marks: [{ type: "del" }] }, { type: "text", text: "B", marks: [{ type: "ins" }] }],
    }]);
  });
  it("shows a removed block struck through", () => {
    expect(changeDiff(base, doc, "n2")).toEqual([{ ...p("n2", "gone"), attrs: { id: "n2", change: "old" } }]);
  });
  it("shows an added block whole", () => {
    const d = fromStored(docOf(p("n1", "a b"), p("", "new")));
    expect(changeDiff(base, d, `@${d.child(0).nodeSize}`)).toEqual([{ type: "paragraph", attrs: { change: "new" }, content: [{ type: "text", text: "new" }] }]);
  });
  it("shows nothing for a block neither has", () => {
    expect(changeDiff(base, doc, "n9")).toBeUndefined();
    expect(changeDiff(undefined, doc, "n1")).toBeUndefined();
  });
});

describe("revertChange", () => {
  const base = docOf(p("n1", "a b"), p("n2", "gone"), p("n3", "c"));
  const state = (doc: TreeNode) => EditorState.create({ doc: fromStored(doc) });
  it("puts a changed block back as the base has it", () => {
    const s = state(docOf(p("n1", "a B"), p("n3", "c")));
    const tr = revertChange(base, s, "n1")!;
    expect(toStored(tr.doc)).toEqual(docOf(p("n1", "a b"), p("n3", "c")));
  });
  it("puts a removed block back where it was", () => {
    const s = state(docOf(p("n1", "a B"), p("n3", "c")));
    const tr = revertChange(base, s, "n2")!;
    expect(toStored(tr.doc)).toEqual(docOf(p("n1", "a B"), p("n2", "gone"), p("n3", "c")));
  });
  it("does nothing for a block neither has", () => {
    expect(revertChange(base, state(base), "n9")).toBeUndefined();
  });
  it("takes an added block out, named by its id or its position", () => {
    const s = state(docOf(p("n1", "a b"), p("n7", "new"), p("n2", "gone"), p("n3", "c"), p("", "newer")));
    expect(toStored(revertChange(base, s, "n7")!.doc)).toEqual(docOf(p("n1", "a b"), p("n2", "gone"), p("n3", "c"), p("", "newer")));
    const at = s.doc.child(0).nodeSize + s.doc.child(1).nodeSize + s.doc.child(2).nodeSize + s.doc.child(3).nodeSize;
    expect(toStored(revertChange(base, s, `@${at}`)!.doc)).toEqual(docOf(p("n1", "a b"), p("n7", "new"), p("n2", "gone"), p("n3", "c")));
    expect(revertChange(base, s, "@0")).toBeUndefined(); // n1 is the base's
  });
});
