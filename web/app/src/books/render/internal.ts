// internal.ts: team-only content, copied from the book build's
// plugins/internal.js. Only a project's members read the Books view, so it
// renders as the team build does: each `:::internal` container and
// `:internal[…]` phrase is marked with the class `internal`, which books.css
// draws as a dashed "Team" box around a container and a dotted underline
// under a phrase.
import { walk, type MdNode } from "./tree";

export default function internal() {
  return (tree: MdNode) => markInternal(tree);
}

const isInternal = (node: MdNode) =>
  (node.type === "containerDirective" || node.type === "textDirective") && node.name === "internal";

// markInternal marks the team-only content in tree.
export function markInternal(tree: MdNode): void {
  walk(tree, (node) => {
    if (!isInternal(node)) return;
    node.data = {
      ...node.data,
      hName: node.type === "containerDirective" ? "div" : "span",
      hProperties: { className: ["internal"] },
    };
  });
}
