// Ids through edits: a block's id is how the server tells an edit from a
// delete plus an insert, so the editor never lets one id sit on two blocks
// and never carries in an id from elsewhere.
import { Fragment, Slice, type Node as PMNode } from "prosemirror-model";
import { Plugin } from "prosemirror-state";

const hasId = (n: PMNode) => n.type.spec.attrs !== undefined && "id" in n.type.spec.attrs;

// uniqueIds keeps the first block with an id and gives any later block with
// the same id none, so it saves as a new block. Splitting a paragraph, or
// copying a row, leaves two nodes with one id.
export function uniqueIds(): Plugin {
  return new Plugin({
    appendTransaction(trs, _old, state) {
      if (!trs.some((t) => t.docChanged)) return null;
      const seen = new Set<string>();
      const repeats: number[] = [];
      state.doc.descendants((n, pos) => {
        if (!hasId(n)) return;
        const id = n.attrs.id as string;
        if (id === "") return;
        if (seen.has(id)) repeats.push(pos);
        else seen.add(id);
      });
      if (repeats.length === 0) return null;
      const tr = state.tr;
      for (const pos of repeats) tr.setNodeAttribute(pos, "id", "");
      return tr;
    },
  });
}

function mapIds(frag: Fragment, keep: (id: string) => boolean): Fragment {
  const out: PMNode[] = [];
  frag.forEach((n) => {
    if (n.isText) {
      out.push(n);
      return;
    }
    const content = n.content.size ? mapIds(n.content, keep) : n.content;
    const id = hasId(n) ? (n.attrs.id as string) : "";
    const attrs = id !== "" && !keep(id) ? { ...n.attrs, id: "" } : n.attrs;
    out.push(n.type.create(attrs, content, n.marks));
  });
  return Fragment.fromArray(out);
}

// stripIds is the slice with every block's id cleared.
export function stripIds(slice: Slice): Slice {
  return new Slice(mapIds(slice.content, () => false), slice.openStart, slice.openEnd);
}

function docIds(doc: PMNode): Set<string> {
  const ids = new Set<string>();
  doc.descendants((n) => {
    if (hasId(n) && n.attrs.id !== "") ids.add(n.attrs.id as string);
  });
  return ids;
}

// pasteIds clears the ids of pasted blocks, so a copy is new content and not
// a move of another page's block. Two cases keep an id: the editor's own
// drag-move, and a block cut from this page (its id is in `page`, the ids the
// draft loaded, and no longer in the doc) and pasted back, which is a move.
export function pasteIds(page: ReadonlySet<string> = new Set()): Plugin {
  return new Plugin({
    props: {
      transformPasted(slice, view) {
        if (view.dragging?.move) return slice;
        const present = docIds(view.state.doc);
        return new Slice(mapIds(slice.content, (id) => page.has(id) && !present.has(id)), slice.openStart, slice.openEnd);
      },
    },
  });
}
