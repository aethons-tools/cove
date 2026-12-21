// diagrams.ts: each ```mermaid alt="…"``` fence, which the book build's
// plugins/diagrams.js draws with mmdc at build time, becomes a
// <div class="book-mermaid" data-alt="…"> holding its source, which the
// Books view draws in the browser (Mermaid.tsx, a lazy chunk). `alt` is
// required: it is the image's alt text. A fence without alt, or one whose alt
// holds its own quote, is an error and shows as code.
import type { VFile } from "vfile";
import { error, walk, type MdNode } from "./tree";

export default function diagrams() {
  return (tree: MdNode, file: VFile) => {
    walk(tree, (node, index, parent) => {
      if (node.type !== "code" || node.lang !== "mermaid") return;
      const alt = altOf(node.meta);
      if (alt === CUT) return error(file, node, "a mermaid fence's alt can't hold its own quote: put a \" inside alt='…', or a ' inside alt=\"…\"");
      if (!alt) return error(file, node, "a mermaid fence needs alt=\"…\", the image's alt text");
      parent.children![index] = {
        type: "mermaid",
        position: node.position,
        data: { hName: "div", hProperties: { className: ["book-mermaid"], dataAlt: alt }, hChildren: [{ type: "text", value: node.value ?? "" }] },
      };
    });
  };
}

// altOf returns the alt="…" (or alt='…') in a fence's meta, or CUT when a
// quote of its own ends it early (Markdown has already read `\"` as `"`).
const CUT = Symbol("cut");
function altOf(meta: string | null | undefined): string | typeof CUT {
  const m = (meta ?? "").match(/(?:^|\s)alt=(?:"([^"]*)"|'([^']*)')(\S?)/);
  if (m?.[3]) return CUT;
  return (m?.[1] ?? m?.[2] ?? "").trim();
}
