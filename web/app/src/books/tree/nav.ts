import type { TreeBook, TreeNavEntry, TreePageEntry } from "../../api/types";
import type { TreeEdit } from "../../api/tree";
import type { NavItem } from "../PageTree";
import { dirname, slug } from "../render/path";
import { safeUrl } from "./url";

// treeNav is a book's nav as PageTree draws it: each entry by page id, with
// its own title or else its page's, a heading for an entry with no page, and
// a link outside the books for one with a safe URL. The book's pages no entry
// lists go under other, by path. marks says which pages a request adds ("new")
// or removes ("old"), by page id. nav is the nav shown, the book's by default.
//
// A heading (an entry with neither page nor URL) is a folder: it has its place
// in nav, and the folder pages added under it go in: its first page's, or else
// the one named for it (named, by place joined with "."), or else its title's
// slug in its parent's folder.
export function treeNav(book: TreeBook, pages: TreePageEntry[], marks: Map<string, "new" | "old">, nav: TreeNavEntry[] = book.nav,
  named: (place: string) => string | undefined = () => undefined): { navs: NavItem[][]; other: NavItem[] } {
  const mine = pages.filter((p) => p.book === book.folder);
  const byID = new Map(mine.map((p) => [p.id, p]));
  const seen = new Set<string>();
  const items = (entries: TreeNavEntry[], at: number[], parent: string): NavItem[] => entries.flatMap((e, i): NavItem[] => {
    const page = e.page ? byID.get(e.page) : undefined;
    const title = e.title || page?.title || "";
    const here = [...at, i];
    const heading = !e.page && !e.url;
    const first = (e.children ?? []).map((c) => c.page && byID.get(c.page)?.path).find(Boolean);
    const folder = !heading ? parent : first ? folderOf(first) : named(here.join(".")) ?? inFolder(parent, slug(title));
    const sub = items(e.children ?? [], here, folder);
    if (page) seen.add(page.id);
    const mark = page && marks.get(page.id);
    const item: NavItem = { title, items: sub };
    if (page) item.path = page.path;
    else if (e.url && safeUrl(e.url)) item.url = e.url;
    if (heading) Object.assign(item, { at: here, folder });
    if (mark) item.mark = mark;
    return item.path || item.url || title || sub.length ? [item] : [];
  });
  const navs = [items(nav, [], "")];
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

// folderOf is the folder of a page's path in its book, "" for its top.
const folderOf = (path: string) => (dirname(path) === "." ? "" : dirname(path));

// inFolder is name in folder, both paths in the book with "" for its top.
const inFolder = (folder: string, name: string) => (name ? (folder ? `${folder}/${name}` : name) : folder);

// requestNav is a request's nav edit on book, if it has one.
export const requestNav = (edits: TreeEdit[], book: string): TreeEdit | undefined =>
  edits.filter((x) => x.op === "nav" && x.book === book).at(-1);

// withEntry is nav with entry added last in the heading at (an index per
// level), or at its top for at [].
export function withEntry(nav: TreeNavEntry[], at: number[], entry: TreeNavEntry): TreeNavEntry[] {
  if (!at.length) return [...nav, entry];
  const [i = 0, ...rest] = at;
  return nav.map((e, j) => (j === i ? { ...e, children: withEntry(e.children ?? [], rest, entry) } : e));
}

// liveNav is nav with the entries of pages not live taken out, their
// children in their place, as the server drops a removed page's.
export function liveNav(nav: TreeNavEntry[], live: (page: string) => boolean): TreeNavEntry[] {
  return nav.flatMap((e) => {
    const children = e.children && liveNav(e.children, live);
    if (e.page && !live(e.page)) return children ?? [];
    return [children ? { ...e, children } : e];
  });
}

// placeOf is the place of entry (the object) in nav, an index per level.
export function placeOf(nav: TreeNavEntry[], entry: TreeNavEntry): number[] | undefined {
  for (const [i, e] of nav.entries()) {
    if (e === entry) return [i];
    const sub = placeOf(e.children ?? [], entry);
    if (sub) return [i, ...sub];
  }
}
