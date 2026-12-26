import type { TreeNode } from "../../api/tree";

// Pure helpers over the stored tree JSON (internal/books/tree). Nothing here
// loads ProseMirror, so the read-only view and the manual stay light.

// MARK_ORDER is the nesting order of a text node's marks, outermost first:
// phase 1's rank, the order tree.SortMarks sorts in. The editor's schema
// builds its marks in this order.
export const MARK_ORDER = ["internal_phrase", "directive", "strong", "em", "strike", "link", "code"] as const;

// POINTABLE are the block types an agent can be pointed at by node id.
export const POINTABLE: ReadonlySet<string> = new Set([
  "heading", "paragraph", "list_item", "table_row", "code_block", "diagram", "image", "html_block",
  "definition_term", "definition_description", "footnote_definition", "horizontal_rule", "note", "internal", "blockquote",
]);

// textOf is a node's plain text, with atoms as "".
export function textOf(n: TreeNode): string {
  if (n.text !== undefined) return n.text;
  return (n.content ?? []).map(textOf).join("");
}

// walkTree calls fn on n and each node under it, in document order, with the
// node's parent.
export function walkTree(n: TreeNode, fn: (n: TreeNode, parent?: TreeNode) => void): void {
  const visit = (node: TreeNode, parent?: TreeNode) => {
    fn(node, parent);
    for (const c of node.content ?? []) visit(c, node);
  };
  visit(n);
}

// byId maps each node id under doc to its node.
export function byId(doc: TreeNode): Map<string, TreeNode> {
  const m = new Map<string, TreeNode>();
  walkTree(doc, (n) => {
    const id = n.attrs?.id;
    if (typeof id === "string" && id !== "") m.set(id, n);
  });
  return m;
}

// pageLink parses a `page:<id>[#<node>]` href; undefined for any other.
export function pageLink(href: string): { page: string; node?: string } | undefined {
  const m = /^page:([^#]+)(?:#(.*))?$/.exec(href);
  if (!m) return;
  const [, page = "", node] = m;
  return node ? { page, node } : { page };
}

const nullish = (v: unknown) => v ?? null;

function sameAttrs(a: Record<string, unknown> = {}, b: Record<string, unknown> = {}): boolean {
  for (const k of new Set([...Object.keys(a), ...Object.keys(b)])) {
    if (!sameValue(nullish(a[k]), nullish(b[k]))) return false;
  }
  return true;
}

function sameValue(a: unknown, b: unknown): boolean {
  if (a === b) return true;
  if (typeof a !== "object" || typeof b !== "object" || a === null || b === null) return false;
  if (Array.isArray(a) !== Array.isArray(b)) return false;
  return sameAttrs(a as Record<string, unknown>, b as Record<string, unknown>);
}

// sameTree is deep equality of two trees, where an absent attr equals null.
export function sameTree(a: TreeNode, b: TreeNode): boolean {
  if (a.type !== b.type || (a.text ?? "") !== (b.text ?? "") || !sameAttrs(a.attrs, b.attrs)) return false;
  const [ac, bc, am, bm] = [a.content ?? [], b.content ?? [], a.marks ?? [], b.marks ?? []];
  if (ac.length !== bc.length || am.length !== bm.length) return false;
  return am.every((m, i) => m.type === bm[i]?.type && sameAttrs(m.attrs, bm[i]?.attrs)) && ac.every((c, i) => sameTree(c, bc[i] as TreeNode));
}
