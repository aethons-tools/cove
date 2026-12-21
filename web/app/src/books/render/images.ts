// images.ts: resolves each image, and each link to a file such as a
// clickable mockup in attachments/, to a file of the book, copied from the
// book build's plugins/images.js. A raster image loads from the books API;
// an SVG image becomes a link that downloads it, as does a link to any other
// file: the books API serves only raster images inline. An image needs its
// alt text. A path out of the book is left as it is, with a warning.
import type { VFile } from "vfile";
import { external, resolve } from "./links";
import { error, walk, warning, type MdNode } from "./tree";

// RASTER are the images the books API serves inline, by extension.
const RASTER = /\.(png|jpe?g|gif|webp)$/i;

// ImageContext is what images.ts needs of the page and its book.
export type ImageContext = {
  path: string; // the page's path in the book, with .md
  fileUrl: (path: string) => string; // a file of the book, in the books API
};

// download is a link that downloads a file of the book.
const download = (url: string, path: string, node: MdNode, children: MdNode[]): MdNode => ({
  type: "link",
  url,
  position: node.position,
  data: { hProperties: { download: path.split("/").pop(), className: ["book-download"] } },
  children,
});

export default function images({ path, fileUrl }: ImageContext) {
  return (tree: MdNode, file: VFile) => {
    walk(tree, (node, index, parent) => {
      if (node.type === "image" && !node.alt?.trim()) error(file, node, "an image needs its alt text");
      if (!["image", "link", "definition"].includes(node.type) || node.data?.linked || external(node.url ?? "")) return;
      const p = (node.url ?? "").split(/[?#]/)[0]!;
      if (p === "") return;
      const what = node.type === "image" ? "image" : "file";
      const target = resolve(path, p);
      if (target === undefined) return warning(file, node, `${what} out of the book: ${p}`);
      const url = fileUrl(target);
      if (node.type === "image" && RASTER.test(target)) node.url = url;
      else if (node.type === "image") {
        parent.children![index] = download(url, target, node, [{ type: "text", value: node.alt || target }]);
        return index + 1;
      } else if (node.type === "link") {
        Object.assign(node, { url, data: download(url, target, node, []).data });
      } else node.url = url;
    });
  };
}
