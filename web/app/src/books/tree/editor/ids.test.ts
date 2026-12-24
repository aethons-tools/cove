import { EditorState, TextSelection } from "prosemirror-state";
import type { EditorView } from "prosemirror-view";
import { Slice } from "prosemirror-model";
import { addRowAfter } from "prosemirror-tables";
import { describe, expect, it } from "vitest";
import type { TreeNode } from "../../../api/tree";
import { pasteIds, stripIds, uniqueIds } from "./ids";
import { fromStored } from "./schema";

const doc = (...content: TreeNode[]) => fromStored({ type: "doc", content });
const p = (id: string, text: string): TreeNode => ({ type: "paragraph", attrs: { id }, content: [{ type: "text", text }] });
const idsOf = (d: ReturnType<typeof doc>, type: string) => {
  const out: unknown[] = [];
  d.descendants((n) => {
    if (n.type.name === type) out.push(n.attrs.id);
  });
  return out;
};
const cell = (id: string, t: string): TreeNode => ({ type: "table_cell", attrs: { id, align: null }, content: [{ type: "text", text: t }] });
const row = (id: string, ...cells: TreeNode[]): TreeNode => ({ type: "table_row", attrs: { id }, content: cells });

describe("uniqueIds", () => {
  it("keeps the first id when a paragraph is split", () => {
    const d = doc(p("n3", "Hello world"));
    let state = EditorState.create({ doc: d, plugins: [uniqueIds()] });
    state = state.apply(state.tr.split(6));
    expect(idsOf(state.doc, "paragraph")).toEqual(["n3", ""]);
  });
  it("keeps ids when a row is added by copy", () => {
    const d = doc({ type: "table", attrs: { id: "n4" }, content: [row("n5", cell("c1", "a")), row("n6", cell("c2", "b"))] });
    let state = EditorState.create({ doc: d, plugins: [uniqueIds()] });
    state = state.apply(state.tr.setSelection(TextSelection.create(state.doc, 4)));
    let next = state;
    expect(addRowAfter(state, (tr) => (next = state.apply(tr)))).toBe(true);
    expect(idsOf(next.doc, "table_row")).toEqual(["n5", "", "n6"]);
    expect(idsOf(next.doc, "table_cell")).toEqual(["c1", "", "c2"]);
  });
  it("clears a repeated id from a copied row", () => {
    const d = doc({ type: "table", attrs: { id: "n4" }, content: [row("n5", cell("c1", "a"))] });
    let state = EditorState.create({ doc: d, plugins: [uniqueIds()] });
    const copy = d.firstChild!.firstChild!;
    state = state.apply(state.tr.insert(1 + copy.nodeSize, copy));
    expect(idsOf(state.doc, "table_row")).toEqual(["n5", ""]);
    expect(idsOf(state.doc, "table_cell")).toEqual(["c1", ""]);
  });
  it("returns null when nothing repeats", () => {
    const d = doc(p("n1", "a"), p("n2", "b"));
    const state = EditorState.create({ doc: d, plugins: [uniqueIds()] });
    const next = state.apply(state.tr.insertText("x", 2));
    expect(idsOf(next.doc, "paragraph")).toEqual(["n1", "n2"]);
  });
});

const sliceOf = (...content: TreeNode[]) => new Slice(doc(...content).content, 0, 0);
const viewOf = (d: ReturnType<typeof doc>, dragging?: { move: boolean }) =>
  ({ state: EditorState.create({ doc: d }), dragging }) as unknown as EditorView;
const paste = (plugin: ReturnType<typeof pasteIds>, slice: Slice, view: EditorView) =>
  (plugin.props.transformPasted as (s: Slice, v: EditorView) => Slice).call(plugin, slice, view);
const firstId = (s: Slice) => s.content.firstChild!.attrs.id;

describe("pasted ids", () => {
  it("strips ids from a pasted slice", () => {
    expect(firstId(stripIds(sliceOf(p("n9", "x"))))).toBe("");
  });
  it("strips ids nested in a slice", () => {
    const s = stripIds(sliceOf({ type: "bullet_list", attrs: { id: "l" }, content: [{ type: "list_item", attrs: { id: "i" }, content: [p("n9", "x")] }] }));
    expect(JSON.stringify(s.toJSON())).not.toMatch(/"id":"[^"]/);
  });
  it("keeps ids for the editor's own drag-move", () => {
    const out = paste(pasteIds(), sliceOf(p("n9", "x")), viewOf(doc(p("n1", "a")), { move: true }));
    expect(firstId(out)).toBe("n9");
  });
  it("keeps the id of a block cut from this page and pasted back", () => {
    const out = paste(pasteIds(new Set(["n1", "n9"])), sliceOf(p("n9", "x")), viewOf(doc(p("n1", "a"))));
    expect(firstId(out)).toBe("n9");
  });
  it("strips the id of a copy of a block still in the doc", () => {
    const out = paste(pasteIds(new Set(["n1"])), sliceOf(p("n1", "a")), viewOf(doc(p("n1", "a"))));
    expect(firstId(out)).toBe("");
  });
  it("strips the id of a block from another page", () => {
    const out = paste(pasteIds(new Set(["n1"])), sliceOf(p("zz", "x")), viewOf(doc(p("n1", "a"))));
    expect(firstId(out)).toBe("");
  });
});

