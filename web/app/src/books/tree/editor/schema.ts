// The ProseMirror schema for book trees: phase 1's "The schema" tables, node
// for node. The stored form is the schema's JSON with a few attrs dropped.
import { Schema, type DOMOutputSpec, type MarkSpec, type Node as PMNode, type NodeSpec, type TagParseRule } from "prosemirror-model";
import { tableNodes } from "prosemirror-tables";
import type { TreeNode } from "../../../api/tree";
import { MARK_ORDER } from "../model";

export { MARK_ORDER };

const id = { default: "" };
const str = (v: unknown) => (typeof v === "string" ? v : "");

// A block's id rides the clipboard in data-id, so a block cut from the page
// and pasted back keeps it (pasteIds decides which ids a paste may keep).
const idOut = (n: PMNode) => ({ "data-id": str(n.attrs.id) || undefined });
const idIn = (dom: HTMLElement) => ({ id: dom.getAttribute("data-id") ?? "" });
const el = (dom: Node | string) => dom as HTMLElement;
const block = (tag: string, extra: Partial<TagParseRule> = {}): TagParseRule => ({ tag, getAttrs: (d) => idIn(el(d)), ...extra });

const tables = tableNodes({
  tableGroup: "block",
  cellContent: "inline*",
  cellAttributes: {
    id: {
      default: "",
      getFromDOM: (d) => d.getAttribute("data-id") ?? "",
      setDOMAttr: (v, attrs) => { if (typeof v === "string" && v !== "") attrs["data-id"] = v; },
    },
    align: {
      default: null,
      getFromDOM: (d) => d.style.textAlign || null,
      setDOMAttr: (v, attrs) => { if (typeof v === "string" && v !== "") attrs.style = `text-align: ${v}`; },
    },
  },
});
const table: NodeSpec = {
  ...tables.table, attrs: { ...tables.table.attrs, id },
  parseDOM: [block("table")], toDOM: (n): DOMOutputSpec => ["table", idOut(n), ["tbody", 0]],
};
const tableRow: NodeSpec = {
  ...tables.table_row, attrs: { ...tables.table_row.attrs, id }, content: "(table_header* | table_cell*)",
  parseDOM: [block("tr")], toDOM: (n): DOMOutputSpec => ["tr", idOut(n), 0],
};

const level = (n: PMNode) => Math.min(6, Math.max(1, Number(n.attrs.level) || 1));
const language = (pre: HTMLElement) => {
  const code = pre.querySelector("code");
  const lang = code?.getAttribute("data-lang") ?? pre.getAttribute("data-lang");
  if (lang) return lang;
  const cls = [...(code?.classList ?? []), ...pre.classList].find((c) => c.startsWith("language-"));
  return cls ? cls.slice("language-".length) : "";
};
const tightIn = (d: HTMLElement) => d.getAttribute("data-tight") !== "false";
const tightOut = (n: PMNode) => ({ "data-tight": n.attrs.tight === false ? "false" : undefined });
const imageAttrs = (img: HTMLElement, holder: HTMLElement) => ({
  ...idIn(holder),
  src: img.getAttribute("src") ?? "",
  alt: img.getAttribute("alt"),
  title: img.getAttribute("title") || null,
});

// paragraph comes first among the blocks: ProseMirror makes the first block
// type the default, the one Enter and a plain-text paste make.
const nodes: Record<string, NodeSpec> = {
  doc: { content: "block*" },
  text: { group: "inline" },
  paragraph: { group: "block", content: "inline*", attrs: { id }, parseDOM: [block("p")], toDOM: (n) => ["p", idOut(n), 0] },
  heading: {
    group: "block", content: "inline*", attrs: { id, level: { default: 1 } }, defining: true,
    parseDOM: [1, 2, 3, 4, 5, 6].map((l) => block(`h${l}`, { getAttrs: (d) => ({ ...idIn(el(d)), level: l }) })),
    toDOM: (n): DOMOutputSpec => [`h${level(n)}`, idOut(n), 0],
  },
  blockquote: { group: "block", content: "block+", attrs: { id }, defining: true, parseDOM: [block("blockquote")], toDOM: (n) => ["blockquote", idOut(n), 0] },
  note: { group: "block", content: "block+", attrs: { id }, parseDOM: [block("div.note", { priority: 60 })], toDOM: (n) => ["div", { class: "note", ...idOut(n) }, 0] },
  internal: { group: "block", content: "block+", attrs: { id }, parseDOM: [block("div.internal", { priority: 60 })], toDOM: (n) => ["div", { class: "internal", ...idOut(n) }, 0] },
  bullet_list: {
    group: "block", content: "list_item+", attrs: { id, tight: { default: true } },
    parseDOM: [block("ul", { getAttrs: (d) => ({ ...idIn(el(d)), tight: tightIn(el(d)) }) })],
    toDOM: (n) => ["ul", { ...idOut(n), ...tightOut(n) }, 0],
  },
  ordered_list: {
    group: "block", content: "list_item+", attrs: { id, start: { default: 1 }, tight: { default: true } },
    parseDOM: [block("ol", { getAttrs: (d) => ({ ...idIn(el(d)), tight: tightIn(el(d)), start: el(d).hasAttribute("start") ? Number(el(d).getAttribute("start")) || 1 : 1 }) })],
    toDOM: (n): DOMOutputSpec => ["ol", { start: String(n.attrs.start), ...idOut(n), ...tightOut(n) }, 0],
  },
  list_item: {
    content: "block*", attrs: { id, checked: { default: null } }, defining: true,
    parseDOM: [block("li", {
      getAttrs: (d) => {
        const c = el(d).getAttribute("data-checked");
        return { ...idIn(el(d)), checked: c === "true" ? true : c === "false" ? false : null };
      },
    })],
    toDOM: (n): DOMOutputSpec => ["li", { ...idOut(n), "data-checked": n.attrs.checked === null ? undefined : String(n.attrs.checked) }, 0],
  },
  table,
  table_row: tableRow,
  table_header: tables.table_header,
  table_cell: tables.table_cell,
  code_block: {
    group: "block", content: "text*", code: true, marks: "", defining: true, attrs: { id, language: { default: "" } },
    parseDOM: [block("pre", { preserveWhitespace: "full", getAttrs: (d) => ({ ...idIn(el(d)), language: language(el(d)) }) })],
    toDOM: (n): DOMOutputSpec => ["pre", idOut(n), ["code", { "data-lang": str(n.attrs.language) || undefined }, 0]],
  },
  diagram: {
    group: "block", content: "text*", code: true, marks: "", attrs: { id, alt: { default: "" } },
    parseDOM: [block("pre.diagram", {
      priority: 60, preserveWhitespace: "full",
      getAttrs: (d) => ({ ...idIn(el(d)), alt: el(d).getAttribute("data-alt") ?? "" }),
    })],
    toDOM: (n): DOMOutputSpec => ["pre", { class: "diagram", "data-alt": str(n.attrs.alt) || undefined, ...idOut(n) }, ["code", 0]],
  },
  image: {
    group: "block", atom: true, attrs: { id, src: { default: "" }, alt: { default: null }, title: { default: null } },
    parseDOM: [
      {
        tag: "figure", priority: 60,
        getAttrs: (d) => {
          const img = el(d).querySelector("img[src]");
          return img ? imageAttrs(img as HTMLElement, el(d)) : false;
        },
      },
      { tag: "img[src]", getAttrs: (d) => imageAttrs(el(d), el(d)) },
    ],
    toDOM: (n): DOMOutputSpec => ["figure", idOut(n), ["img", { src: str(n.attrs.src), alt: typeof n.attrs.alt === "string" ? n.attrs.alt : undefined, title: str(n.attrs.title) || undefined }]],
  },
  definition_list: { group: "block", content: "(definition_term+ definition_description+)+", attrs: { id }, parseDOM: [block("dl")], toDOM: (n) => ["dl", idOut(n), 0] },
  definition_term: { content: "inline*", attrs: { id }, parseDOM: [block("dt")], toDOM: (n) => ["dt", idOut(n), 0] },
  definition_description: { content: "block+", attrs: { id }, parseDOM: [block("dd")], toDOM: (n) => ["dd", idOut(n), 0] },
  horizontal_rule: { group: "block", atom: true, attrs: { id }, parseDOM: [block("hr")], toDOM: (n) => ["hr", idOut(n)] },
  html_block: {
    group: "block", atom: true, attrs: { id, raw: { default: "" } },
    parseDOM: [block("pre.book-raw", { priority: 70, getAttrs: (d) => ({ ...idIn(el(d)), raw: el(d).textContent ?? "" }) })],
    toDOM: (n): DOMOutputSpec => ["pre", { class: "book-raw", ...idOut(n) }, str(n.attrs.raw)],
  },
  footnote_definition: {
    group: "block", content: "block+", attrs: { id, label: { default: "" } },
    parseDOM: [block("div.footnote", {
      priority: 60,
      getAttrs: (d) => ({ ...idIn(el(d)), label: (el(d).getAttribute("id") ?? "").replace(/^fn-/, "") }),
    })],
    toDOM: (n): DOMOutputSpec => ["div", { class: "footnote", id: `fn-${str(n.attrs.label)}`, ...idOut(n) }, 0],
  },
  hard_break: { group: "inline", inline: true, selectable: false, parseDOM: [{ tag: "br" }], toDOM: () => ["br"] },
  footnote_ref: {
    group: "inline", inline: true, atom: true, attrs: { label: { default: "" } },
    parseDOM: [{
      tag: "sup", priority: 60,
      getAttrs: (d) => {
        const href = el(d).querySelector("a")?.getAttribute("href") ?? "";
        return href.startsWith("#fn-") ? { label: href.slice("#fn-".length) } : false;
      },
    }],
    toDOM: (n): DOMOutputSpec => ["sup", ["a", { href: `#fn-${str(n.attrs.label)}` }, str(n.attrs.label)]],
  },
  inline_html: {
    group: "inline", inline: true, atom: true, attrs: { raw: { default: "" } },
    parseDOM: [{ tag: "span.book-raw", priority: 70, getAttrs: (d) => ({ raw: el(d).textContent ?? "" }) }],
    toDOM: (n): DOMOutputSpec => ["span", { class: "book-raw" }, str(n.attrs.raw)],
  },
  title_link: {
    group: "inline", inline: true, atom: true, attrs: { href: { default: "" }, title: { default: null }, fragment: { default: null } },
    parseDOM: [{
      tag: "a.title-link", priority: 70,
      getAttrs: (d) => ({ href: el(d).getAttribute("data-href") ?? el(d).getAttribute("href") ?? "", title: el(d).getAttribute("data-title"), fragment: el(d).getAttribute("data-fragment") }),
    }],
    // The editor shows the target's address; the reader's TreeDoc shows its title.
    toDOM: (n): DOMOutputSpec => ["a", {
      href: str(n.attrs.href), class: "title-link", "data-href": str(n.attrs.href),
      "data-title": str(n.attrs.title) || undefined, "data-fragment": str(n.attrs.fragment) || undefined,
    }, str(n.attrs.href)],
  },
};

const marks: Record<(typeof MARK_ORDER)[number], MarkSpec> = {
  internal_phrase: { parseDOM: [{ tag: "span.internal", priority: 60 }], toDOM: () => ["span", { class: "internal" }, 0] },
  directive: {
    attrs: { name: { default: "" }, attrs: { default: null } },
    parseDOM: [{
      tag: "span[data-directive]", priority: 60,
      getAttrs: (d) => {
        const raw = el(d).getAttribute("data-attrs");
        let attrs: unknown = null;
        try { attrs = raw ? JSON.parse(raw) : null; } catch { attrs = null; }
        return { name: el(d).getAttribute("data-directive") ?? "", attrs };
      },
    }],
    toDOM: (m): DOMOutputSpec => ["span", { "data-directive": str(m.attrs.name), "data-attrs": m.attrs.attrs == null ? undefined : JSON.stringify(m.attrs.attrs) }, 0],
  },
  strong: {
    parseDOM: [
      { tag: "strong" },
      // Google Docs wraps a whole paste in <b style="font-weight:normal">.
      { tag: "b", getAttrs: (d) => el(d).style.fontWeight !== "normal" && null },
      { style: "font-weight=400", clearMark: (m) => m.type.name === "strong" },
      { style: "font-weight", getAttrs: (v) => /^(bold(er)?|[5-9]\d{2,})$/.test(v as string) && null },
    ],
    toDOM: () => ["strong", 0],
  },
  em: { parseDOM: [{ tag: "em" }, { tag: "i" }, { style: "font-style=italic" }], toDOM: () => ["em", 0] },
  strike: { parseDOM: [{ tag: "s" }, { tag: "del" }, { tag: "strike" }, { style: "text-decoration=line-through" }], toDOM: () => ["s", 0] },
  link: {
    attrs: { href: { default: "" }, title: { default: null }, fragment: { default: null } },
    inclusive: false,
    parseDOM: [{
      tag: "a[href]",
      getAttrs: (d) => ({ href: el(d).getAttribute("href") ?? "", title: el(d).getAttribute("title"), fragment: el(d).getAttribute("data-fragment") }),
    }],
    toDOM: (m): DOMOutputSpec => ["a", { href: str(m.attrs.href), title: str(m.attrs.title) || undefined, "data-fragment": str(m.attrs.fragment) || undefined }, 0],
  },
  code: { parseDOM: [{ tag: "code" }], code: true, toDOM: () => ["code", 0] },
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
