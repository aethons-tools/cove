// blocks.ts: copied from the book build's plugins/blocks.js. It reports what
// the books don't use (markdown-books.md), and gives the books' blocks their
// HTML:
//   - raw HTML other than a comment or a table: reported and dropped. A
//     comment is dropped. A table is kept, and Markdown between its lines (a
//     list in a cell) renders as usual; tableHtml() below then parses it and
//     keeps only a table's tags and a cell's simple content, with no
//     attributes but `colspan` and `rowspan` (and an `href` to a page, file,
//     or web or mail address on a link), reporting the rest;
//   - a directive other than the books' (`:::internal` and `:internal[]`,
//     which internal.ts has handled, the request anchors requests.ts has,
//     the markers overlay.ts has, `:::note`, and `:::change` and `::change`):
//     reported, and rendered as its content. A colon followed by a word in
//     prose (`10:30`, `key:value`) parses as a text directive with no label
//     or attributes: it stays text;
//   - `:::note` becomes <div class="note">; a `:::change` container or
//     `::change` line becomes its content, or nothing;
//   - no level-1 heading, or a second one: reported. The first's text is the
//     page's title, file.data.title;
//   - a definition list's description followed at once by another, which is
//     what a term without a blank line before it becomes: a warning.
import { raw } from "hast-util-raw";
import type { Root as HastRoot } from "hast";
import type { VFile } from "vfile";
import { error, text, walk, warning, type MdNode } from "./tree";

const DIRECTIVES: Record<string, Set<string>> = {
  containerDirective: new Set(["internal", "note", "change"]),
  leafDirective: new Set(["change"]),
  textDirective: new Set(["internal"]),
};
const TABLE_TAGS = new Set(["table", "caption", "colgroup", "col", "thead", "tbody", "tfoot", "tr", "th", "td",
  "p", "br", "ul", "ol", "li", "dl", "dt", "dd", "code", "pre", "em", "strong", "b", "i", "a", "kbd", "sub", "sup"]);
const ATTRIBUTES: Record<string, string[]> = { th: ["colspan", "rowspan"], td: ["colspan", "rowspan"], a: ["href"] };
const COMMENTS = /<!--[\s\S]*?-->/g;

export default function blocks() {
  return (tree: MdNode, file: VFile) => {
    let title: string | undefined;
    let table = 0; // tables open across HTML blocks
    const lines = String(file.value).split("\n");
    walk(tree, (node, index, parent) => {
      switch (node.type) {
        case "html": {
          const html = (node.value ?? "").replace(COMMENTS, "");
          if (html.trim() === "") break;
          if (table > 0 || /^\s*<table\b/i.test(html)) {
            // Counting tags only finds where the table ends: tableHtml() checks
            // what is kept.
            const count = (re: RegExp) => (html.match(re) ?? []).length;
            table = Math.max(0, table + count(/<table\b/gi) - count(/<\/table\s*>/gi));
            node.value = html;
            return;
          }
          error(file, node, `raw HTML: ${html.trim().split("\n")[0]!.slice(0, 60)} (only a comment or a table)`);
          break;
        }
        case "containerDirective":
        case "leafDirective":
        case "textDirective":
          if (node.data?.hName) return;
          if (!DIRECTIVES[node.type]!.has(node.name ?? "")) {
            const source = String(file.value).slice(node.position!.start.offset, node.position!.end.offset);
            if (node.type === "textDirective") {
              if (/[[{]/.test(source)) error(file, node, `unknown directive: ${source.slice(0, 60)}`);
              parent.children![index] = { type: "text", value: source, position: node.position };
              return index + 1;
            }
            error(file, node, `unknown directive: ${source.split("\n")[0]!.slice(0, 60)}`);
            parent.children!.splice(index, 1, ...(node.children ?? []));
            return index;
          }
          if (node.name === "note") {
            node.data = { ...node.data, hName: "div", hProperties: { className: ["note"] } };
            return;
          }
          // An unmarked change: its content, or nothing.
          parent.children!.splice(index, 1, ...(node.type === "containerDirective" ? node.children ?? [] : []));
          return index;
        case "heading":
          if (node.depth !== 1) return;
          if (title === undefined) title = text(node).trim();
          else error(file, node, "a second level-1 heading: the title is the page's only one");
          return;
        case "defList":
          node.children!.forEach((child, i) => {
            const next = node.children![i + 1];
            if (child.type !== "defListDescription" || next?.type !== "defListDescription") return;
            const end = (child.children!.at(-1) ?? child).position!.end.line;
            if (next.position!.start.line === end + 1 && !/^\s*:/.test(lines[end - 1] ?? "")) {
              warning(file, { line: end, column: 1 }, "this line joins the definition above it: put a blank line before a term");
            }
          });
          return;
        default:
          return;
      }
      // Dropped HTML.
      parent.children!.splice(index, 1);
      return index;
    });
    if (title === undefined) error(file, { line: 1, column: 1 }, "the page has no level-1 heading for its title");
    file.data.title = title;
  };
}

// tableHtml is the rehype step after remark-rehype: it parses the raw HTML that
// blocks() kept, the tables, into the tree, and drops (reporting it) what a
// table's HTML may not have. Raw HTML is told from the Markdown's own elements
// by a mark on the latter it can't guess.
export function tableHtml() {
  return (tree: HastRoot, file: VFile) => {
    const mark = crypto.randomUUID();
    walk(tree as unknown as MdNode, (node) => {
      if (node.type === "element") node.properties = { ...node.properties, dataBookbuild: mark };
    });
    const parsed = raw(tree, { file }) as unknown as MdNode;
    walk(parsed, (node, index, parent) => {
      if (node.type === "comment") {
        parent.children!.splice(index, 1);
        return index;
      }
      if (node.type !== "element") return;
      const { dataBookbuild, ...properties } = node.properties ?? {};
      node.properties = properties;
      if (dataBookbuild === mark) return;
      const at = node.position ? node : (parent.position ? parent : { line: 1, column: 1 });
      if (!TABLE_TAGS.has(node.tagName ?? "")) {
        error(file, at, `raw HTML in a table: <${node.tagName}>`);
        parent.children!.splice(index, 1);
        return index;
      }
      for (const [prop, value] of Object.entries(properties)) {
        const attr = prop === "className" ? "class" : prop.toLowerCase();
        if (!(ATTRIBUTES[node.tagName!] ?? []).includes(attr)) {
          error(file, at, `raw HTML in a table: the attribute ${attr} on <${node.tagName}>`);
          delete node.properties[prop];
        } else if (attr === "href" && !safeUrl(value)) {
          error(file, at, `raw HTML in a table: a link to ${String(value).slice(0, 60)} (only a page, file, or http, https or mailto URL)`);
          delete node.properties[prop];
        }
      }
    });
    return parsed as unknown as HastRoot;
  };
}

// safeUrl says whether a link's (decoded) URL is relative or http, https or
// mailto, as a browser reads it: ignoring tabs and newlines, and leading
// spaces and control characters.
export function safeUrl(url: unknown): boolean {
  const u = String(url).replace(/[\t\n\r]/g, "").replace(/^[\x00-\x20]+/, "");
  return !/^[^/?#]*:/.test(u) || /^(https?|mailto):/i.test(u);
}
