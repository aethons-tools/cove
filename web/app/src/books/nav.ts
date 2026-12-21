import { safeUrl } from "./render/blocks";
import { dirname, join } from "./render/path";
import { dropAnchors } from "./render/requests";
import { SKIP, parsePage, text, walk, type MdNode } from "./render/tree";

// NavItem is an entry of a book's nav: a link to a page (path, in the book),
// or a heading over the items under it. mark says a request adds it ("new")
// or removes it ("old") in the version shown.
export type NavItem = { title: string; path?: string; url?: string; items: NavItem[]; mark?: "new" | "old" };

// readNav reads a nav.md as the book build's catalog.js does: a nested bullet
// list whose items are each a link to a page or plain text heading the items
// under it; an item that shows nothing is left out. file is its path in the
// book, and pages the book's pages by path, with their titles. Its text may
// be marked (render/apply.ts): an item a request adds, or removes, is marked
// so; the anchors of a request not applied give way to the as-is text.
export function readNav(source: string, file: string, pages: Map<string, string>): NavItem[] {
  const tree = parsePage(source);
  dropAnchors(tree);
  const items = (list: MdNode, inherited?: NavItem["mark"]): NavItem[] => (list.children ?? []).filter((li) => !blank(li)).map((li) => {
    const mark = inherited ?? markOf(li);
    const head = li.children!.find((c) => c.type === "paragraph");
    const sub = li.children!.find((c) => c.type === "list");
    const item: NavItem = { title: head ? text(head).trim() : "", items: sub ? items(sub, mark) : [], ...(mark && { mark }) };
    let link: MdNode | undefined;
    if (head) walk(head, (n) => { link ??= n.type === "link" ? n : undefined; });
    const url = link?.url ?? "";
    // A URL that isn't http, https or mailto shows as its title, as on a page.
    if (link && /^([a-z][a-z0-9+.-]*:|\/)/i.test(url)) {
      if (safeUrl(url)) item.url = url;
    } else if (link) {
      const target = join(dirname(file), url.split("#")[0]!);
      if (pages.has(target)) {
        item.path = target;
        if (!item.title) item.title = pages.get(target) || target;
      }
    }
    return item;
  }).filter((item) => item.title || item.path || item.url || item.items.length);
  const list = tree.children!.find((c) => c.type === "list");
  return list ? items(list) : [];
}

// markOf is the mark of a list item a request adds (its text marked new) or
// removes (marked old).
function markOf(li: MdNode): NavItem["mark"] {
  let mark: NavItem["mark"];
  walk(li, (n) => {
    if (n !== li && n.type === "list") return SKIP;
    if (n.name !== "overlay" || (n.type !== "leafDirective" && n.type !== "textDirective")) return;
    mark ??= n.attributes?.kind === "old" ? "old" : "new";
  });
  return mark;
}

// blank says whether a list item shows nothing: it holds no sub-list and no
// text or link beside the markers of a request's changes.
const isMarker = (n: MdNode) => n.type === "leafDirective" && (n.name === "overlay" || n.name === "overlay-end");
const blank = (li: MdNode) => (li.children ?? []).every((c) => isMarker(c) ||
  (c.type === "paragraph" && (c.children ?? []).every((t) => t.type === "text" && !t.value?.trim())));

// listed is every page a nav lists.
export function listed(items: NavItem[], out = new Set<string>()): Set<string> {
  for (const i of items) {
    if (i.path) out.add(i.path);
    listed(i.items, out);
  }
  return out;
}

// firstPage is the first page a nav lists, in order.
export function firstPage(items: NavItem[]): string | undefined {
  for (const i of items) {
    const p = i.path ?? firstPage(i.items);
    if (p) return p;
  }
}
