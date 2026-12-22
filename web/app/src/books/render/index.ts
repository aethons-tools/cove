// render(text, context): a page's Markdown to hast, as the book build's
// render.js renders a page in the team build (book-build.md, "Rendering a
// page"), for the Books view to show with hast-util-to-jsx-runtime: remark
// with remark-directive, GFM, definition lists, and front matter, then the
// book build's plugins, copied here (books-view.md, "Rendering"). The view's
// differences: links go to the view's routes, images and files to the books
// API, and a Mermaid fence to a block the view draws in the browser.
import remarkRehype from "remark-rehype";
import { defListHastHandlers } from "remark-definition-list";
import rehypeSlug from "rehype-slug";
import type { Element, Root as HastRoot, RootContent } from "hast";
import type { Root as MdastRoot } from "mdast";
import { VFile } from "vfile";
import { parser, type MdNode } from "./tree";
import requests from "./requests";
import overlay, { type OverlayOptions } from "./overlay";
import internal from "./internal";
import links, { type LinkContext } from "./links";
import images, { type ImageContext } from "./images";
import diagrams from "./diagrams";
import blocks, { tableHtml } from "./blocks";

declare module "vfile" {
  interface DataMap {
    title: string | undefined;
  }
}

export type RenderContext = LinkContext & ImageContext & {
  // overlay renders the markers of a text apply.ts has marked.
  overlay?: OverlayOptions;
  // lines gives each element its lines in the text as data-lines
  // ("<first>-<last>"), for the view to point at what it shows.
  lines?: boolean;
};

// Message is a problem the plugins found on the page.
export type Message = { level: "error" | "warning"; line: number; message: string };

// mdast is a plugin's transformer, as unified's types take it.
const mdast = <C>(plugin: (context: C) => ((tree: MdNode, file: VFile) => void) | undefined) =>
  (context: C) => plugin(context) as ((tree: MdastRoot, file: VFile) => void) | undefined;

// render returns the page's hast, its title (its first level-1 heading), and
// the plugins' messages.
export function render(text: string, context: RenderContext): { hast: HastRoot; title?: string; messages: Message[] } {
  const processor = parser()
    .use(mdast(requests), context)
    .use(mdast(overlay), context)
    .use(mdast(internal), context)
    .use(mdast(links), context)
    .use(mdast(images), context)
    .use(mdast(diagrams), context)
    .use(mdast(blocks), context)
    // blocks.ts has dropped all raw HTML but the books' tables, which
    // tableHtml parses and checks.
    .use(remarkRehype, { handlers: defListHastHandlers, allowDangerousHtml: true })
    .use(tableHtml)
    .use(rehypeSlug)
    .use(lineData, context);
  const file = new VFile({ path: context.path, value: text });
  const hast = processor.runSync(processor.parse(file), file) as HastRoot;
  const messages = file.messages.map((m): Message => ({ level: m.fatal ? "error" : "warning", line: m.line ?? 1, message: m.reason }));
  return { hast, title: file.data.title, messages };
}

// lineData is a rehype plugin: with context.lines, each element with a
// position in the text gets its lines as data-lines.
function lineData(context: RenderContext) {
  if (!context.lines) return;
  const each = (nodes: RootContent[]) => {
    for (const n of nodes) {
      if (n.type !== "element") continue;
      const { position: at } = n as Element;
      if (at) n.properties.dataLines = `${at.start.line}-${at.end.line}`;
      each(n.children);
    }
  };
  return (tree: HastRoot) => each(tree.children);
}
