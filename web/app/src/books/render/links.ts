// links.ts: resolves each link to a page of the book, copied from the book
// build's plugins/links.js. A relative link to a `.md` file that names a page
// of the book goes to the page's route in the Books view (its `#slug` with
// it), and a link with no text shows the page's title; a link that names no
// page, or leaves the book, shows as plain text in a <span
// class="broken-link">. A `#slug` alone must be a section of this page. The
// view has the book's page list, not its pages' text, so a `#slug` on
// another page isn't checked. Other links are images.ts's (files) or not the
// book's (URLs).
import type { VFile } from "vfile";
import { dirname, join } from "./path";
import { error, headings, walk, type MdNode } from "./tree";

// LinkContext is what links.ts needs of the page and its book.
export type LinkContext = {
  path: string; // the page's path in the book, with .md
  pages: Map<string, string>; // the book's pages, by path: their titles ("" for none)
  pageUrl: (path: string, hash: string) => string; // a page's route, hash with its #
};

// external says whether url is not relative to the page: a scheme, `//host`,
// or `/path`.
export const external = (url: string) => /^([a-z][a-z0-9+.-]*:|\/)/i.test(url);

// resolve returns the book path that relative path p from page names, or
// undefined when it leaves the book.
export function resolve(page: string, p: string): string | undefined {
  let decoded = p;
  try { decoded = decodeURI(p); } catch { /* as written */ }
  const target = join(dirname(page), decoded);
  if (target.startsWith("../") || target === "..") return;
  return target;
}

// broken is a link that names no page: its text, marked.
const broken = (node: MdNode, why: string): MdNode => ({
  type: "brokenLink",
  position: node.position,
  data: { hName: "span", hProperties: { className: ["broken-link"], title: why } },
  children: node.children?.length ? node.children : [{ type: "text", value: node.url ?? "" }],
});

export default function links({ path, pages, pageUrl }: LinkContext) {
  return (tree: MdNode, file: VFile) => {
    let own: Set<string> | undefined;
    // A definition's identifier: its page's title, or why it names no page.
    const titles = new Map<string, string>();
    const bad = new Map<string, string>();
    walk(tree, (node, index, parent) => {
      if ((node.type !== "link" && node.type !== "definition") || external(node.url ?? "")) return;
      const url = node.url ?? "";
      const hash = url.indexOf("#");
      const p = hash < 0 ? url : url.slice(0, hash);
      const slug = hash < 0 ? "" : url.slice(hash + 1);
      if (p === "") {
        own ??= headings(tree).slugs;
        if (slug && !own.has(slug)) error(file, node, `link to a section that isn't there: #${slug}`);
        node.data = { ...node.data, linked: true };
        return;
      }
      if (!p.endsWith(".md")) return;
      node.data = { ...node.data, linked: true };
      const target = resolve(path, p);
      const why = target === undefined ? `link out of the book: ${p}` : !pages.has(target) ? `link to a page that isn't there: ${p}` : "";
      if (why) {
        error(file, node, why);
        if (node.type === "definition") {
          bad.set(node.identifier ?? "", why);
          return;
        }
        parent.children![index] = broken(node, why);
        return index + 1;
      }
      node.url = pageUrl(target!, hash < 0 ? "" : url.slice(hash));
      const title = pages.get(target!) || target!;
      if (node.type === "definition") titles.set(node.identifier ?? "", title);
      else if (node.children!.length === 0) node.children = [{ type: "text", value: title }];
    });
    walk(tree, (node, index, parent) => {
      if (node.type !== "linkReference") return;
      const id = node.identifier ?? "";
      if (bad.has(id)) {
        parent.children![index] = broken(node, bad.get(id)!);
        return index + 1;
      }
      if (node.children!.length === 0 && titles.has(id)) node.children = [{ type: "text", value: titles.get(id)! }];
    });
  };
}
