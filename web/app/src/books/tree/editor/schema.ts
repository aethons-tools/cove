// The ProseMirror schema for book trees: phase 1's "The schema" tables, node
// for node. The stored form is the schema's JSON with a few attrs dropped.
import { Schema, type DOMOutputSpec, type MarkSpec, type Node as PMNode, type NodeSpec } from "prosemirror-model";
import { tableNodes } from "prosemirror-tables";
import type { TreeNode } from "../../../api/tree";
import { MARK_ORDER } from "../model";

export { MARK_ORDER };

const id = { default: "" };
const str = (v: unknown) => (typeof v === "string" ? v : "");

const tables = tableNodes({
  tableGroup: "block",
  cellContent: "inline*",
  cellAttributes: { id: { default: "" }, align: { default: null } },
});
const table: NodeSpec = { ...tables.table, attrs: { ...tables.table.attrs, id } };
const tableRow: NodeSpec = { ...tables.table_row, attrs: { ...tables.table_row.attrs, id }, content: "(table_header* | table_cell*)" };

const nodes: Record<string, NodeSpec> = {
  doc: { content: "block*" },
  text: { group: "inline" },
  heading: {
    group: "block", content: "inline*", attrs: { id, level: { default: 1 } },
    toDOM: (n): DOMOutputSpec => [`h${Math.min(6, Math.max(1, Number(n.attrs.level) || 1))}`, 0],
  },
  paragraph: { group: "block", content: "inline*", attrs: { id }, toDOM: () => ["p", 0] },
  blockquote: { group: "block", content: "block+", attrs: { id }, toDOM: () => ["blockquote", 0] },
  note: { group: "block", content: "block+", attrs: { id }, toDOM: () => ["div", { class: "note" }, 0] },
  internal: { group: "block", content: "block+", attrs: { id }, toDOM: () => ["div", { class: "internal" }, 0] },
  bullet_list: { group: "block", content: "list_item+", attrs: { id, tight: { default: true } }, toDOM: () => ["ul", 0] },
  ordered_list: {
    group: "block", content: "list_item+", attrs: { id, start: { default: 1 }, tight: { default: true } },
    toDOM: (n): DOMOutputSpec => ["ol", { start: String(n.attrs.start) }, 0],
  },
  list_item: { content: "block*", attrs: { id, checked: { default: null } }, toDOM: () => ["li", 0] },
  table,
  table_row: tableRow,
  table_header: tables.table_header,
  table_cell: tables.table_cell,
  code_block: {
    group: "block", content: "text*", code: true, marks: "", attrs: { id, language: { default: "" } },
    toDOM: (n): DOMOutputSpec => ["pre", ["code", { "data-lang": str(n.attrs.language) || undefined }, 0]],
  },
  diagram: {
    group: "block", content: "text*", code: true, marks: "", attrs: { id, alt: { default: "" } },
    toDOM: (n): DOMOutputSpec => ["pre", { class: "diagram", "data-alt": str(n.attrs.alt) || undefined }, ["code", 0]],
  },
  image: {
    group: "block", atom: true, attrs: { id, src: { default: "" }, alt: { default: null }, title: { default: null } },
    toDOM: (n): DOMOutputSpec => ["figure", ["img", { src: str(n.attrs.src), alt: str(n.attrs.alt), title: str(n.attrs.title) || undefined }]],
  },
  definition_list: { group: "block", content: "(definition_term+ definition_description+)+", attrs: { id }, toDOM: () => ["dl", 0] },
  definition_term: { content: "inline*", attrs: { id }, toDOM: () => ["dt", 0] },
  definition_description: { content: "block+", attrs: { id }, toDOM: () => ["dd", 0] },
  horizontal_rule: { group: "block", atom: true, attrs: { id }, toDOM: () => ["hr"] },
  html_block: {
    group: "block", atom: true, attrs: { id, raw: { default: "" } },
    toDOM: (n): DOMOutputSpec => ["pre", { class: "book-raw" }, str(n.attrs.raw)],
  },
  footnote_definition: {
    group: "block", content: "block+", attrs: { id, label: { default: "" } },
    toDOM: (n): DOMOutputSpec => ["div", { class: "footnote", id: `fn-${str(n.attrs.label)}` }, 0],
  },
  hard_break: { group: "inline", inline: true, selectable: false, toDOM: () => ["br"] },
  footnote_ref: {
    group: "inline", inline: true, atom: true, attrs: { label: { default: "" } },
    toDOM: (n): DOMOutputSpec => ["sup", ["a", { href: `#fn-${str(n.attrs.label)}` }, str(n.attrs.label)]],
  },
  inline_html: { group: "inline", inline: true, atom: true, attrs: { raw: { default: "" } }, toDOM: (n): DOMOutputSpec => ["span", { class: "book-raw" }, str(n.attrs.raw)] },
  title_link: {
    group: "inline", inline: true, atom: true, attrs: { href: { default: "" }, title: { default: null }, fragment: { default: null } },
    // The editor shows the target's address; the reader's TreeDoc shows its title.
    toDOM: (n): DOMOutputSpec => ["a", { href: str(n.attrs.href), class: "title-link" }, str(n.attrs.href)],
  },
};

const marks: Record<(typeof MARK_ORDER)[number], MarkSpec> = {
  internal_phrase: { toDOM: () => ["span", { class: "internal" }, 0] },
  directive: {
    attrs: { name: { default: "" }, attrs: { default: null } },
    toDOM: (m): DOMOutputSpec => ["span", { "data-directive": str(m.attrs.name) }, 0],
  },
  strong: { toDOM: () => ["strong", 0] },
  em: { toDOM: () => ["em", 0] },
  strike: { toDOM: () => ["s", 0] },
  link: {
    attrs: { href: { default: "" }, title: { default: null }, fragment: { default: null } },
    inclusive: false,
    toDOM: (m): DOMOutputSpec => ["a", { href: str(m.attrs.href), title: str(m.attrs.title) || undefined }, 0],
  },
  code: { toDOM: () => ["code", 0] },
};

export const schema = new Schema({ nodes, marks });

// fromStored loads a stored tree.
export function fromStored(doc: TreeNode): PMNode {
  return schema.nodeFromJSON(doc);
}

const SPAN_ATTRS = new Set(["colspan", "rowspan", "colwidth"]);
const CELLS = new Set(["table_header", "table_cell"]);

function clean(n: TreeNode): TreeNode {
  const out: TreeNode = { ...n };
  if (n.attrs) {
    const attrs: Record<string, unknown> = {};
    for (const [k, v] of Object.entries(n.attrs)) {
      if (k === "id" && v === "") continue;
      if (CELLS.has(n.type) && SPAN_ATTRS.has(k)) continue;
      attrs[k] = v;
    }
    if (Object.keys(attrs).length) out.attrs = attrs;
    else delete out.attrs;
  }
  if (n.content) out.content = n.content.map(clean);
  return out;
}

// toStored saves a node as a stored tree: its JSON, less the empty ids of
// new blocks and prosemirror-tables' span attrs.
export function toStored(n: PMNode): TreeNode {
  return clean(n.toJSON() as TreeNode);
}
