// requests.ts: request marks (books-requests.md, "Marks"). A page holds its
// as-is text and the marks of the requests that change it; the view renders
// the as-is text, so each mark gives way to it:
//   - an `:::mf-del{…}` container, to its blocks, and an `:mf-del[…]{…}`
//     phrase, to its text: the as-is text a request removes;
//   - an `:::mf-ins{…}` container or an `:mf-ins[…]{…}` phrase, to nothing,
//     and a paragraph it leaves empty is dropped.
// Another request's mark inside one goes the same way. Putting a request's
// text in place is apply.ts's, before the render.
import { walk, type MdNode } from "./tree";

const MARKS = new Set(["containerDirective", "textDirective"]);

export default function requests() {
  return (tree: MdNode) => dropMarks(tree);
}

// dropMarks replaces each request mark in tree with the as-is text it
// holds.
export function dropMarks(tree: MdNode): void {
  let emptied = false;
  walk(tree, (node, index, parent) => {
    if (!MARKS.has(node.type) || (node.name !== "mf-del" && node.name !== "mf-ins")) return;
    const keep = node.name === "mf-ins" ? [] : (node.children ?? []).filter((c) => !c.data?.directiveLabel);
    parent.children!.splice(index, 1, ...keep);
    if (!keep.length && parent.type === "paragraph") emptied = true;
    // The kept nodes may hold marks too: go on at the first of them.
    return index;
  });
  if (emptied) prune(tree);
}

// prune drops the paragraphs under node left with no text.
function prune(node: MdNode): void {
  if (!node.children) return;
  node.children = node.children.filter((c) => c.type !== "paragraph" || !c.children!.every((t) => t.type === "text" && !t.value!.trim()));
  node.children.forEach(prune);
}
