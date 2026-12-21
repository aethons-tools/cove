// Helpers the book build's plugins share: walking a tree, a node's text, the
// parser, heading slugs, and reporting a message on a node. Copied from
// third_party/protophor/bookbuild/lib/tree.js, typed, without the catalog's
// outline (the Books view has one page's text, not the book's).
import GithubSlugger from "github-slugger";
import { unified } from "unified";
import remarkParse from "remark-parse";
import remarkGfm from "remark-gfm";
import remarkFrontmatter from "remark-frontmatter";
import remarkDirective from "remark-directive";
import { remarkDefinitionList } from "remark-definition-list";
import type { VFile } from "vfile";

// Point and Position are a node's place in its source.
export type Point = { line: number; column: number; offset?: number };
export type Position = { start: Point; end: Point };

// MdNode is an mdast (or hast) node as the plugins read and write it.
export type MdNode = {
  type: string;
  name?: string;
  value?: string;
  url?: string;
  alt?: string | null;
  title?: string | null;
  lang?: string | null;
  meta?: string | null;
  depth?: number;
  identifier?: string;
  tagName?: string;
  properties?: Record<string, unknown>;
  attributes?: Record<string, string | null | undefined> | null;
  children?: MdNode[];
  position?: Position;
  data?: {
    hName?: string;
    hProperties?: Record<string, unknown>;
    hChildren?: unknown[];
    directiveLabel?: boolean;
    linked?: boolean;
  };
};

// parser parses a page as book-build.md's first step does.
export function parser() {
  return unified().use(remarkParse).use(remarkGfm).use(remarkFrontmatter, ["yaml"])
    .use(remarkDirective).use(remarkDefinitionList);
}

const parse = parser();

// parsePage returns a page's mdast.
export function parsePage(text: string): MdNode {
  return parse.parse(text) as unknown as MdNode;
}

// walk calls fn(node, index, parent) on every node under tree, parents first
// (tree itself is its own parent). fn returns SKIP not to enter the node, or, when it has replaced or removed
// nodes in parent.children, the index to go on at (without entering the node).
export const SKIP = Symbol("skip");
export type Visit = (node: MdNode, index: number, parent: MdNode) => typeof SKIP | number | void;
export function walk(tree: MdNode, fn: Visit): void {
  const go = (node: MdNode, index: number, parent: MdNode | undefined): number => {
    const next = parent ? fn(node, index, parent) : fn(node, index, node);
    if (typeof next === "number") return next;
    if (next !== SKIP && node.children) {
      for (let i = 0; i < node.children.length;) i = go(node.children[i]!, i, node);
    }
    return index + 1;
  };
  go(tree, 0, undefined);
}

// text returns a node's text as rehype-slug sees it once rendered: no image
// alt text and no raw HTML.
export function text(node: MdNode): string {
  if (node.type === "text" || node.type === "inlineCode") return node.value ?? "";
  if (node.type === "image" || node.type === "html") return "";
  return (node.children ?? []).map(text).join("");
}

// headings returns the slugs of tree's headings (as rehype-slug makes them,
// GitHub's) and the text of its first level-1 heading.
export function headings(tree: MdNode): { slugs: Set<string>; title?: string } {
  const slugger = new GithubSlugger();
  const slugs = new Set<string>();
  let title: string | undefined;
  walk(tree, (node) => {
    if (node.type !== "heading") return;
    const t = text(node);
    slugs.add(slugger.slug(t));
    if (node.depth === 1 && title === undefined) title = t.trim();
    return SKIP;
  });
  return { slugs, title };
}

// error and warning add a message about node to the file.
export function error(file: VFile, node: MdNode | Point, message: string): void {
  file.message(message, "type" in node ? node.position : node).fatal = true;
}
export function warning(file: VFile, node: MdNode | Point, message: string): void {
  file.message(message, "type" in node ? node.position : node).fatal = false;
}
