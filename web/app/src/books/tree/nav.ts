import type { TreeBook, TreeNavEntry, TreePageEntry } from "../../api/types";
import type { NavItem } from "../PageTree";
import { safeUrl } from "./url";

// treeNav is a book's nav as PageTree draws it: each entry by page id, with
// its own title or else its page's, a heading for an entry with no page, and
// a link outside the books for one with a safe URL. The book's pages no entry
// lists go under other, by path. marks says which pages a request adds ("new")
// or removes ("old"), by page id.
export function treeNav(book: TreeBook, pages: TreePageEntry[], marks: Map<string, "new" | "old">): { navs: NavItem[][]; other: NavItem[] } {
  const mine = pages.filter((p) => p.book === book.folder);
  const byID = new Map(mine.map((p) => [p.id, p]));
  const seen = new Set<string>();
  const items = (entries: TreeNavEntry[]): NavItem[] => entries.flatMap((e): NavItem[] => {
    const page = e.page ? byID.get(e.page) : undefined;
    const sub = items(e.children ?? []);
    const title = e.title || page?.title || "";
    if (page) seen.add(page.id);
    const mark = page && marks.get(page.id);
    const item: NavItem = { title, items: sub };
    if (page) item.path = page.path;
    else if (e.url && safeUrl(e.url)) item.url = e.url;
    if (mark) item.mark = mark;
    return item.path || item.url || title || sub.length ? [item] : [];
  });
  const navs = [items(book.nav)];
  const other = mine.filter((p) => !seen.has(p.id)).sort((a, b) => (a.path < b.path ? -1 : 1))
    .map((p): NavItem => ({ title: p.title || p.path, path: p.path, items: [], ...(marks.has(p.id) && { mark: marks.get(p.id) }) }));
  return { navs, other };
}

// firstPath is the first page a nav lists, in order.
export function firstPath(items: NavItem[]): string | undefined {
  for (const i of items) {
    const p = i.path ?? firstPath(i.items);
    if (p) return p;
  }
}
