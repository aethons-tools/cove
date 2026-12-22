// overlay.ts: when the view applies requests, renders the markers apply.ts
// wrote, copied from the book build's plugins/overlay.js (without places), so
// a reader sees which request changed what. Each marked passage names its
// request:
//   - `::overlay{req=… kind=new}` … `::overlay-end`, the blocks a request put
//     in place, is a <div class="overlay-new"> holding the request's name and
//     the blocks in an <ins>; kind=changed, a change's, is the same with the
//     class overlay-changed;
//   - `::overlay{req=… kind=old}` … `::overlay-end`, the blocks it removes, is
//     a <div class="overlay-old"> holding its name and the blocks in a <del>,
//     struck through;
//   - `:overlay[…]{req=…}`, the text it put in a line, is an
//     <ins class="overlay-new"> (overlay-changed with kind=changed) with the
//     request's name as its title.
// Each has the request's id as data-req and its slot's as data-slot, and a
// marked passage spans its markers' lines. context.overlay.titles (a Map of id
// to title) gives the names their titles. Without context.overlay, a marker
// is blocks.ts's unknown directive.
import { walk, type MdNode } from "./tree";

export type OverlayOptions = { titles?: Map<string, string> };

const CLASSES: Record<string, string> = { new: "overlay-new", changed: "overlay-changed", old: "overlay-old" };

export default function overlay(context: { overlay?: OverlayOptions }) {
  if (!context.overlay) return;
  const titles = context.overlay.titles ?? new Map<string, string>();
  const name = (req: string) => titles.has(req) ? `${req}: ${titles.get(req)}` : req;
  return (tree: MdNode) => {
    walk(tree, (node) => {
      if (node.type === "textDirective" && node.name === "overlay") {
        const req = node.attributes?.req ?? "";
        const cls = node.attributes?.kind === "changed" ? CLASSES.changed : CLASSES.new;
        node.data = { ...node.data, hName: "ins", hProperties: { className: [cls], dataReq: req, dataSlot: node.attributes?.slot ?? "", title: name(req) } };
        return;
      }
      if (node.children) node.children = wrap(node.children, name);
    });
  };
}

// wrap returns children with each passage between a leaf `overlay` and its
// `overlay-end` in a marker; a passage inside one is wrapped when walk enters
// it.
function wrap(children: MdNode[], name: (req: string) => string): MdNode[] {
  const out: MdNode[] = [];
  const open: { node: MdNode; children: MdNode[] }[] = []; // the markers still open
  for (const node of children) {
    const into = open.at(-1)?.children ?? out;
    if (node.type === "leafDirective" && node.name === "overlay") {
      open.push({ node, children: [] });
    } else if (node.type === "leafDirective" && node.name === "overlay-end") {
      const o = open.pop();
      if (o) (open.at(-1)?.children ?? out).push(marker(o.node, o.children, name, node));
    } else into.push(node);
  }
  // A marker with no end (the page's text cut it short) takes what follows it.
  while (open.length) {
    const o = open.pop()!;
    (open.at(-1)?.children ?? out).push(marker(o.node, o.children, name));
  }
  return out;
}

// marker is a marked passage: the request's name, then the blocks in an <ins>
// or a <del>.
function marker(node: MdNode, children: MdNode[], name: (req: string) => string, end?: MdNode): MdNode {
  const req = node.attributes?.req ?? "";
  const kind = node.attributes?.kind ?? "new";
  const old = kind === "old";
  const label: MdNode = {
    type: "overlayName",
    data: {
      hName: "div",
      hProperties: { className: ["change-nav"] },
      hChildren: [{ type: "element", tagName: "span", properties: { className: ["change-name"] }, children: [{ type: "text", value: name(req) }] }],
    },
  };
  const body: MdNode = { type: "overlayText", data: { hName: old ? "del" : "ins" }, children };
  return {
    type: "overlayMarker",
    position: node.position && { start: node.position.start, end: (end ?? children.at(-1) ?? node).position?.end ?? node.position.end },
    data: { hName: "div", hProperties: { className: [CLASSES[kind] ?? CLASSES.new], dataReq: req, dataSlot: node.attributes?.slot ?? "" } },
    children: [label, body],
  };
}
