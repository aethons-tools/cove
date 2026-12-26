import type { TreeNode } from "../../../api/tree";
import { EditorState } from "prosemirror-state";
import { addRowAfter } from "prosemirror-tables";
import { TextSelection } from "prosemirror-state";
import { describe, expect, it } from "vitest";
import fixture from "../testdata/every-node.json";
import { DOMParser, DOMSerializer } from "prosemirror-model";
import { fromStored, MARK_ORDER, schema, toStored } from "./schema";

const ids = (n: TreeNode, t: string): string[] => [...(n.type === t ? [n.attrs?.id as string] : []), ...(n.content ?? []).flatMap((c) => ids(c, t))];

describe("schema", () => {
  it("loads the Go fixture and saves it unchanged", () => {
    const doc = fromStored(fixture.doc as TreeNode);
    doc.check();
    expect(toStored(doc)).toEqual(fixture.doc);
    for (const t of ["table", "table_row", "table_header", "table_cell"]) {
      expect(ids(fixture.doc, t).length).toBeGreaterThan(0);
      expect(ids(toStored(doc), t)).toEqual(ids(fixture.doc, t));
    }
  });
  it("drops a new block's empty id", () => {
    const p = schema.nodes.paragraph!.create(null, schema.text("x"));
    expect(toStored(p)).toEqual({ type: "paragraph", content: [{ type: "text", text: "x" }] });
  });
  it("keeps null-valued attrs", () => {
    const li = schema.nodes.list_item!.create({ id: "n4" }, schema.nodes.paragraph!.create({ id: "n5" }));
    expect(toStored(li).attrs).toEqual({ id: "n4", checked: null });
  });
  it("drops prosemirror-tables' span attrs", () => {
    const cell = (id: string, text: string) => ({ type: "table_cell", attrs: { id, align: null }, content: [{ type: "text", text }] });
    const stored = {
      type: "doc",
      content: [{ type: "table", attrs: { id: "t" }, content: [{ type: "table_row", attrs: { id: "r" }, content: [cell("c1", "a")] }] }],
    };
    const doc = fromStored(stored as TreeNode);
    let state = EditorState.create({ doc });
    // Put the cursor in the only cell: table(0) > row(1) > cell(2) > text.
    state = state.apply(state.tr.setSelection(TextSelection.create(doc, 4)));
    let next = state;
    expect(addRowAfter(state, (tr) => (next = state.apply(tr)))).toBe(true);
    const saved = toStored(next.doc);
    const rows = saved.content![0]!.content!;
    expect(rows).toHaveLength(2);
    const added = rows[1]!.content![0]!;
    expect(added.type).toBe("table_cell");
    expect(added.attrs).toEqual({ align: null });
    for (const k of ["id", "colspan", "rowspan", "colwidth"]) expect(added.attrs).not.toHaveProperty(k);
    expect(rows[0]!.content![0]!).toEqual(cell("c1", "a"));
  });
  it("orders marks as phase 1's rank", () => {
    expect([...MARK_ORDER]).toEqual(["internal_phrase", "directive", "strong", "em", "strike", "link", "code"]);
    expect(Object.keys(schema.marks)).toEqual([...MARK_ORDER]);
  });
  it("keeps a two-mark run's mark order on a round trip", () => {
    const run = { type: "text", text: "x", marks: [{ type: "strong" }, { type: "link", attrs: { href: "https://x", title: null, fragment: null } }] };
    const p = { type: "paragraph", attrs: { id: "n1" }, content: [run] };
    expect(toStored(fromStored({ type: "doc", content: [p] }))).toEqual({ type: "doc", content: [p] });
  });
  it("parses its own DOM back: every node, mark and id survives the clipboard", () => {
    const doc = fromStored(fixture.doc as TreeNode);
    const host = document.createElement("div");
    host.appendChild(DOMSerializer.fromSchema(schema).serializeFragment(doc.content));
    // The editor's own copy carries data-pm-slice, so its paste keeps whitespace.
    const back = DOMParser.fromSchema(schema).parse(host, { preserveWhitespace: true });
    // Only soft breaks change: whitespace-preserving parsing still reads a
    // newline in text as a space, which renders the same.
    const code = new Set(["code_block", "diagram"]);
    const soft = (n: TreeNode): TreeNode => code.has(n.type) ? n : ({
      ...n, ...(n.text ? { text: n.text.replace(/\n/g, " ") } : {}), ...(n.content ? { content: n.content.map(soft) } : {}),
    });
    expect(toStored(back)).toEqual(soft(fixture.doc as TreeNode));
  });
  it("makes a paragraph its default block", () => {
    expect(schema.topNodeType.contentMatch.defaultType?.name).toBe("paragraph");
  });
});
