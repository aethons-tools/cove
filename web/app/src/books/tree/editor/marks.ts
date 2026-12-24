// Live change marks: the doc as it is being edited, set against the base the
// page was loaded from, as ProseMirror decorations.
import type { Node as PMNode } from "prosemirror-model";
import { Decoration, DecorationSet } from "prosemirror-view";
import type { TreeNode } from "../../../api/tree";
import { byId, sameTree, textOf } from "../model";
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

const textOfBlock = (n: PMNode) => n.textBetween(0, n.content.size, "\n", "￼");
// A cell is part of its row: the row is the unit a person adds or removes.
const isCell = (n: PMNode) => n.type.name === "table_cell" || n.type.name === "table_header";
const isIdBlock = (n: PMNode) => n.type.spec.attrs !== undefined && "id" in n.type.spec.attrs && !isCell(n);
const idOf = (n: PMNode) => n.attrs.id as string;

const shallow = (n: TreeNode): TreeNode => ({ type: n.type, attrs: n.attrs });

function deletedWidget(base: TreeNode, inTable: boolean): () => HTMLElement {
  return () => {
    const del = document.createElement("del");
    del.textContent = textOf(base);
    if (inTable) {
      const tr = document.createElement("tr");
      const td = document.createElement("td");
      td.appendChild(del);
      tr.appendChild(td);
      tr.className = "change-old";
      return tr;
    }
    const div = document.createElement("div");
    div.className = "change-old";
    div.appendChild(del);
    return div;
  };
}

function partWidget(text: string): () => HTMLElement {
  return () => {
    const del = document.createElement("del");
    del.className = "change-del";
    del.textContent = text;
    return del;
  };
}

// changeDecorations marks doc against base: a new block, a changed block
// (with the words added and removed), and a block that is gone, drawn struck
// through where it was. With no base there is nothing to mark.
export function changeDecorations(base: TreeNode | undefined, doc: PMNode): DecorationSet {
  if (!base) return DecorationSet.empty;
  const baseDoc = toStored(fromStored(base));
  const old = byId(baseDoc);
  const decos: Decoration[] = [];
  const inDoc = new Map<string, { pos: number; node: PMNode }>();

  doc.descendants((node, pos) => {
    if (!isIdBlock(node)) return;
    const id = idOf(node);
    const end = pos + node.nodeSize;
    const was = id === "" ? undefined : old.get(id);
    if (!was) {
      decos.push(Decoration.node(pos, end, { class: "change-new" }));
      return false;
    }
    inDoc.set(id, { pos, node });
    const now = toStored(node);
    if (sameTree(now, was)) return;
    if (!node.isTextblock) {
      if (!sameTree(shallow(now), shallow(was))) decos.push(Decoration.node(pos, end, { class: "change-changed" }));
      return;
    }
    const parts = wordDiff(textOfBlock(fromStored(was)), textOfBlock(node));
    let offset = 0;
    for (const part of parts) {
      const at = pos + 1 + offset;
      if (part.op === "del") decos.push(Decoration.widget(at, partWidget(part.text), { side: -1, key: `del-${id}-${at}-${part.text}` }));
      else {
        if (part.op === "ins") decos.push(Decoration.inline(at, at + part.text.length, { nodeName: "ins", class: "change-ins" }));
        offset += part.text.length;
      }
    }
    // A change in marks or attrs alone still changes the block.
    decos.push(Decoration.node(pos, end, { class: "change-changed" }));
  });

  const isCellNode = (n: TreeNode) => n.type === "table_cell" || n.type === "table_header";
  const walk = (n: TreeNode) => {
    const kids = n.content ?? [];
    kids.forEach((kid, i) => {
      const id = kid.attrs?.id;
      if (typeof id !== "string" || id === "" || isCellNode(kid)) return walk(kid);
      const here = inDoc.get(id);
      if (here) return walk(kid);
      // Gone: only the outermost one, and only where its parent survives.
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
      decos.push(Decoration.widget(at, deletedWidget(kid, n.type === "table"), { side: -1, key: `old-${id}` }));
    });
  };
  walk(baseDoc);

  return DecorationSet.create(doc, decos);
}
