import type { TreeNode } from "../../api/tree";

// How a request's changes read on the page as it will be (books-view.md,
// "Drawing a page"): pure helpers over the marked goal's tree, shared by the
// read-only page and the editor. Nothing here loads ProseMirror.

// ChangeKind is a change's mark in the gutter.
export type ChangeKind = "insert" | "change" | "delete" | "move";

// WordKind is how an inline run of the marked goal reads: hidden (removed),
// new (added, replacing nothing), changed (added in place of removed words),
// or as it was.
export type WordKind = "hidden" | "new" | "changed" | undefined;

const has = (n: TreeNode, type: string) => (n.marks ?? []).some((m) => m.type === type);

// wordKinds says how each of a block's inline nodes reads. A gap is a run of
// nodes each added or removed; its added words are changed when the gap also
// removes some, and new when it removes none. Words one request adds and a
// later one removes are removed.
export function wordKinds(inlines: TreeNode[]): WordKind[] {
  const out: WordKind[] = inlines.map((n) => (has(n, "del") ? "hidden" : has(n, "ins") ? "new" : undefined));
  for (let i = 0; i < out.length;) {
    if (out[i] === undefined) { i++; continue; }
    let j = i;
    while (j < out.length && out[j] !== undefined) j++;
    if (out.slice(i, j).includes("hidden")) for (let k = i; k < j; k++) if (out[k] === "new") out[k] = "changed";
    i = j;
  }
  return out;
}

// partKinds is wordKinds for a word diff's parts, as the editor makes them.
export function partKinds(ops: ("same" | "ins" | "del")[]): WordKind[] {
  return wordKinds(ops.map((op) => ({ type: "text", text: "", marks: op === "same" ? undefined : [{ type: op }] })));
}

// blockKind is a block's mark in the gutter, from its change: an added block
// is an insertion, and so is a changed block that only adds words; a block
// whose words are removed or replaced, or whose attributes change, is a
// change; a removed block is a deletion; a moved one, a move.
export function blockKind(n: TreeNode): ChangeKind | undefined {
  const change = n.attrs?.change;
  if (change === "new") return "insert";
  if (change === "old") return "delete";
  // A moved block whose words also change is marked by its words, so its
  // change has a window and Revert.
  const kinds = n.text === undefined ? wordKinds(n.content ?? []) : [];
  if (kinds.includes("hidden")) return "change";
  if (kinds.includes("new")) return "insert";
  if (change === "moved") return "move";
  return change === "changed" ? "change" : undefined;
}

// NOUNS names a block in a diff window's title.
const NOUNS: Record<string, string> = {
  heading: "heading", paragraph: "paragraph", list_item: "item", bullet_list: "list", ordered_list: "list", table: "table", table_row: "row",
  code_block: "code block", diagram: "diagram", image: "image", html_block: "HTML block", definition_list: "definition list",
  definition_term: "term", definition_description: "description", footnote_definition: "footnote", horizontal_rule: "rule",
  note: "note", internal: "team-only block", blockquote: "quote",
};

// changeTitle is a diff window's title: what changed, such as "Changed paragraph".
export function changeTitle(kind: ChangeKind, type: string): string {
  const verb = kind === "delete" ? "Removed" : kind === "insert" ? "Added" : kind === "move" ? "Moved" : "Changed";
  return `${verb} ${NOUNS[type] ?? "block"}`;
}
