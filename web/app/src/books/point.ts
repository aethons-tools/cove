// Point is what a viewer points at in the Books view, for the agent chats
// to name (the architecture book's status-page.md, "Board"): a page by its
// id, what book_read takes, in a request (none on Next or Goal), and, for a
// change or a selection, its first and last node ids in the page, and the
// text selected.
export type Point = { request?: string; page: string; nodes?: [string, string]; text?: string };

const NODE_ID = /^n[0-9a-z]+$/;

// cleanPoint is p as the chats take it: a point whose node ids are
// malformed is the page alone; text goes with nodes, and is one line of at
// most 80 characters.
export function cleanPoint(p: Point): Point {
  const out: Point = p.request ? { request: p.request, page: p.page } : { page: p.page };
  if (!p.nodes || !(NODE_ID.test(p.nodes[0]) && NODE_ID.test(p.nodes[1]))) return out;
  out.nodes = [p.nodes[0], p.nodes[1]];
  const text = p.text?.replace(/\s+/g, " ").trim().slice(0, 80);
  if (text) out.text = text;
  return out;
}

// pointLabel is a point as the chats' Pointing at line names it:
// `<request> <page>#<first>..<last> "<text>"` for nodes (`#<first>` for one),
// or `<request> <page>` for a page alone, without `<request>` for none.
export function pointLabel(p: Point): string {
  const page = p.request ? `${p.request} ${p.page}` : p.page;
  if (!p.nodes) return page;
  const text = p.text ? ` "${p.text}"` : "";
  return `${page}#${p.nodes[0] === p.nodes[1] ? p.nodes[0] : `${p.nodes[0]}..${p.nodes[1]}`}${text}`;
}
