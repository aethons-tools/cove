// Live change marks: the doc as it is being edited, set against the base the
// page was loaded from, as ProseMirror decorations.
import type { Node as PMNode } from "prosemirror-model";
import type { EditorState, Transaction } from "prosemirror-state";
import { Decoration, DecorationSet } from "prosemirror-view";
import type { TreeNode } from "../../../api/tree";
import { partKinds } from "../changes";
import { byId, sameTree } from "../model";
import { fromStored, toStored } from "./schema";

export type DiffPart = { op: "same" | "ins" | "del"; text: string };

const tokens = (s: string) => s.match(/\s+|[^\s]+/g) ?? [];

const MAX_TOKENS = 4000; // about 2,000 words and their spaces

// wordDiff is a word-level diff of a to b: an LCS over words and the spaces
// between them, adjacent parts of one op merged.
export function wordDiff(a: string, b: string): DiffPart[] {
  const x = tokens(a);
  const y = tokens(b);
  // The table is quadratic and this runs on every keystroke: a block over the
  // cap is shown as wholly changed.
  if (x.length + y.length > MAX_TOKENS) return [...(a ? [{ op: "del" as const, text: a }] : []), ...(b ? [{ op: "ins" as const, text: b }] : [])];
  const lcs: number[][] = Array.from({ length: x.length + 1 }, () => new Array<number>(y.length + 1).fill(0));
  for (let i = x.length - 1; i >= 0; i--) {
    for (let j = y.length - 1; j >= 0; j--) {
      lcs[i]![j] = x[i] === y[j] ? lcs[i + 1]![j + 1]! + 1 : Math.max(lcs[i + 1]![j]!, lcs[i]![j + 1]!);
    }
  }
  const out: DiffPart[] = [];
  const push = (op: DiffPart["op"], text: string) => {
    const last = out[out.length - 1];
    if (last?.op === op) last.text += text;
    else out.push({ op, text });
  };
  let i = 0;
  let j = 0;
  while (i < x.length || j < y.length) {
    if (i < x.length && j < y.length && x[i] === y[j]) {
      push("same", x[i++]!);
      j++;
    }
    else if (j >= y.length || (i < x.length && lcs[i + 1]![j]! >= lcs[i]![j + 1]!)) push("del", x[i++]!);
    else push("ins", y[j++]!);
  }
  return out;
}

// gaps joins the changes a word diff splits at a shared space: a run of white
// space between two changes counts as removed and added, so the words around
// it read as one change, as the books API's word diff marks them.
export function gaps(parts: DiffPart[]): DiffPart[] {
  const out: DiffPart[] = [];
  parts.forEach((part, i) => {
    const between = part.op === "same" && /^\s+$/.test(part.text) && i > 0 && i < parts.length - 1;
    if (!between) return out.push({ ...part });
    out.push({ op: "del", text: part.text }, { op: "ins", text: part.text });
  });
  // Removed words go before added ones in each gap, adjacent parts merged.
  const merged: DiffPart[] = [];
  for (let i = 0; i < out.length;) {
    if (out[i]!.op === "same") { merged.push(out[i++]!); continue; }
    let del = "";
    let ins = "";
    for (; i < out.length && out[i]!.op !== "same"; i++) {
      if (out[i]!.op === "del") del += out[i]!.text;
      else ins += out[i]!.text;
    }
    if (del) merged.push({ op: "del", text: del });
    if (ins) merged.push({ op: "ins", text: ins });
  }
  return merged;
}

const textOfBlock = (n: PMNode) => n.textBetween(0, n.content.size, "\n", "￼");
// A cell is part of its row: the row is the unit a person adds or removes.
const isCell = (n: PMNode) => n.type.name === "table_cell" || n.type.name === "table_header";
const isIdBlock = (n: PMNode) => n.type.spec.attrs !== undefined && "id" in n.type.spec.attrs && !isCell(n);
const idOf = (n: PMNode) => n.attrs.id as string;

const shallow = (n: TreeNode): TreeNode => ({ type: n.type, attrs: n.attrs });

// goneWidget is where a removed block was: nothing to see, only a place for
// its deletion mark in the gutter, in the element its parent can hold.
function goneWidget(g: GoneBlock): () => HTMLElement {
  return () => {
    const el = document.createElement(g.parent === "table" ? "tr" : g.parent === "bullet_list" || g.parent === "ordered_list" ? "li" : "div");
    el.className = "change-gone";
    el.setAttribute("aria-hidden", "true");
    el.dataset.change = "delete";
    el.dataset.changeNode = g.id;
    return el;
  };
}

// GoneBlock is a block of the base that the doc no longer holds: the outermost
// one, where its parent survives, at the position it would go back to.
export type GoneBlock = { id: string; node: TreeNode; at: number; parent: string };

const isCellNode = (n: TreeNode) => n.type === "table_cell" || n.type === "table_header";

function docIds(doc: PMNode): Map<string, { pos: number; node: PMNode }> {
  const m = new Map<string, { pos: number; node: PMNode }>();
  doc.descendants((node, pos) => {
    if (isIdBlock(node) && idOf(node) !== "") m.set(idOf(node), { pos, node });
  });
  return m;
}

// goneBlocks are the blocks of baseDoc that doc no longer holds.
export function goneBlocks(baseDoc: TreeNode, doc: PMNode): GoneBlock[] {
  const inDoc = docIds(doc);
  const out: GoneBlock[] = [];
  const walk = (n: TreeNode) => {
    const kids = n.content ?? [];
    kids.forEach((kid, i) => {
      const id = kid.attrs?.id;
      if (typeof id !== "string" || id === "" || isCellNode(kid)) return walk(kid);
      if (inDoc.has(id)) return walk(kid);
      const pid = n.attrs?.id;
      const parent = n === baseDoc ? "root" : typeof pid === "string" ? inDoc.get(pid) : undefined;
      if (!parent) return;
      let at = parent === "root" ? 0 : parent.pos + 1;
      for (let k = i - 1; k >= 0; k--) {
        const sid = kids[k]?.attrs?.id;
        const sib = typeof sid === "string" ? inDoc.get(sid) : undefined;
        if (sib) {
          at = sib.pos + sib.node.nodeSize;
          break;
        }
      }
      out.push({ id, node: kid, at, parent: n.type });
    });
  };
  walk(baseDoc);
  return out;
}

// storedBase is the base as the editor would save it, so it compares with the doc.
export const storedBase = (base: TreeNode) => toStored(fromStored(base));

// changeDecorations marks doc against base as the page will read
// (books-view.md, "Drawing a page"): an added block green, added words green,
// or orange where they replace removed ones, and each change's mark for the
// gutter (data-change, data-change-node), with a place where a block was
// removed. With no base there is nothing to mark.
export function changeDecorations(base: TreeNode | undefined, doc: PMNode): DecorationSet {
  if (!base) return DecorationSet.empty;
  const baseDoc = storedBase(base);
  const old = byId(baseDoc);
  const decos: Decoration[] = [];
  const mark = (pos: number, end: number, change: string, id: string, cls?: string) =>
    decos.push(Decoration.node(pos, end, { ...(cls && { class: cls }), "data-change": change, "data-change-node": id }));

  doc.descendants((node, pos) => {
    if (!isIdBlock(node)) return;
    const id = idOf(node);
    const end = pos + node.nodeSize;
    const was = id === "" ? undefined : old.get(id);
    if (!was) {
      // A new block may have no id yet: its mark names it by its position.
      mark(pos, end, "insert", id || `@${pos}`, "change-new");
      return false;
    }
    const now = toStored(node);
    if (sameTree(now, was)) return;
    if (!node.isTextblock) {
      if (!sameTree(shallow(now), shallow(was))) mark(pos, end, "change", id);
      return;
    }
    const parts = gaps(wordDiff(textOfBlock(fromStored(was)), textOfBlock(node)));
    const kinds = partKinds(parts.map((p) => p.op));
    let offset = 0;
    parts.forEach((part, i) => {
      if (part.op === "del") return;
      const at = pos + 1 + offset;
      if (part.op === "ins") decos.push(Decoration.inline(at, at + part.text.length, { nodeName: "ins", class: kinds[i] === "changed" ? "change-chg" : "change-ins" }));
      offset += part.text.length;
    });
    // Words only added are an insertion; anything else, even a change in
    // marks or attrs alone, changes the block.
    mark(pos, end, kinds.includes("new") && !kinds.includes("hidden") ? "insert" : "change", id);
  });

  for (const g of goneBlocks(baseDoc, doc)) decos.push(Decoration.widget(g.at, goneWidget(g), { side: -1, key: `old-${g.id}` }));
  return DecorationSet.create(doc, decos);
}

// addedBlock is the new block a mark names: by its position (@<pos>) when it
// has no id, else by an id the base doesn't hold.
function addedBlock(baseDoc: TreeNode, doc: PMNode, ref: string): { pos: number; node: PMNode } | undefined {
  if (ref.startsWith("@")) {
    const pos = Number(ref.slice(1));
    const node = Number.isInteger(pos) && pos >= 0 && pos < doc.content.size ? doc.nodeAt(pos) : null;
    return node && isIdBlock(node) && !byId(baseDoc).has(idOf(node)) ? { pos, node } : undefined;
  }
  return byId(baseDoc).has(ref) ? undefined : docIds(doc).get(ref);
}

// changeDiff is a change as a diff window shows it, as marked tree nodes:
// an added block whole, in green; a removed block struck through; a changed text block with its removed and
// added words; any other changed block as it was, struck through, then as it
// is. Undefined when the node isn't a change.
export function changeDiff(base: TreeNode | undefined, doc: PMNode, id: string): TreeNode[] | undefined {
  if (!base || id === "") return;
  const baseDoc = storedBase(base);
  const added = addedBlock(baseDoc, doc, id);
  if (added) {
    const now = toStored(added.node);
    return [{ ...now, attrs: { ...now.attrs, change: "new" } }];
  }
  const was = byId(baseDoc).get(id);
  if (!was) return;
  const here = docIds(doc).get(id);
  if (!here) return [{ ...was, attrs: { ...was.attrs, change: "old" } }];
  const now = toStored(here.node);
  if (!here.node.isTextblock) return [{ ...was, attrs: { ...was.attrs, change: "old" } }, { ...now, attrs: { ...now.attrs, change: "new" } }];
  const content = gaps(wordDiff(textOfBlock(fromStored(was)), textOfBlock(here.node)))
    .filter((p) => p.text !== "")
    .map((p): TreeNode => ({ type: "text", text: p.text, ...(p.op !== "same" && { marks: [{ type: p.op }] }) }));
  return [{ type: now.type, attrs: { ...now.attrs, change: "changed" }, content }];
}

// revertChange puts a block back as base has it: a changed block in its place,
// a removed one where it was, and an added one taken out. Undefined when
// there's nothing to put back.
export function revertChange(base: TreeNode | undefined, state: EditorState, id: string): Transaction | undefined {
  if (!base || id === "") return;
  const baseDoc = storedBase(base);
  const added = addedBlock(baseDoc, state.doc, id);
  if (added) return state.tr.delete(added.pos, added.pos + added.node.nodeSize);
  const was = byId(baseDoc).get(id);
  if (!was) return;
  const node = fromStored(was);
  const here = docIds(state.doc).get(id);
  if (here) return state.tr.replaceWith(here.pos, here.pos + here.node.nodeSize, node);
  const g = goneBlocks(baseDoc, state.doc).find((x) => x.id === id);
  return g && state.tr.insert(g.at, node);
}
