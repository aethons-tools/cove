import type { StatusMap, TreeNavEntry } from "../api/types";

// cover gives the district each of pages (page ids) belongs to, by its id,
// as Go's books.Cover does (the architecture book's books-map.md, "What a
// district covers"): the district that names the entry nearest the page, the
// page itself (by its id or its nav entry's), else the nearest heading or
// page above it in the books' navs; the first district in the map's order
// wins a tie. A page no nav entry lists belongs to the first district that
// names it. A page no district covers is left out.
export function cover(m: StatusMap, navs: TreeNavEntry[][], pages: string[]): Map<string, string> {
  const owner = new Map<string, number>();
  m.districts.forEach((d, i) => {
    for (const id of d.pages) if (!owner.has(id)) owner.set(id, i);
  });
  // named is the first district naming one of ids, or -1.
  const named = (...ids: (string | undefined)[]) => {
    let first = -1;
    for (const id of ids) {
      const i = id ? owner.get(id) : undefined;
      if (i !== undefined && (first < 0 || i < first)) first = i;
    }
    return first;
  };
  const exists = new Set(pages);
  const out = new Map<string, string>();
  const listed = new Set<string>();
  const walk = (es: TreeNavEntry[] | undefined, above: number) => {
    for (const e of es ?? []) {
      const i = named(e.id, e.page);
      const d = i >= 0 ? i : above;
      if (e.page && exists.has(e.page) && !listed.has(e.page)) {
        listed.add(e.page);
        if (d >= 0) out.set(e.page, m.districts[d]!.id);
      }
      walk(e.children, d);
    }
  };
  for (const nav of navs) walk(nav, -1);
  for (const p of pages) {
    if (listed.has(p)) continue;
    const i = named(p);
    if (i >= 0) out.set(p, m.districts[i]!.id);
  }
  return out;
}
