// Point is what a viewer points at in the Books view, for the agent chats
// to name (status-page.md, "Board"): a page by its path under
// metafore/books/, in a request (none on Next or Goal), and, for a change or
// a selection, its first and last lines in the page with the request
// applied (on a tree project, its first and last node ids instead, never
// both), and the text selected.
export type Point = { request?: string; page: string; lines?: [number, number]; nodes?: [string, string]; text?: string };

const NODE_ID = /^n[0-9a-z]+$/;

// cleanPoint is p as the chats take it: a point whose lines are out of
// order, or whose node ids are malformed, is the page alone; text goes with
// lines or nodes, and is one line of at most 80 characters. Nodes win over
// lines, and a point keeps one of them.
export function cleanPoint(p: Point): Point {
  const out: Point = p.request ? { request: p.request, page: p.page } : { page: p.page };
  if (p.nodes) {
    if (!(NODE_ID.test(p.nodes[0]) && NODE_ID.test(p.nodes[1]))) return out;
    out.nodes = [p.nodes[0], p.nodes[1]];
  } else {
    const [first, last] = p.lines ?? [0, 0];
    if (!(Number.isInteger(first) && Number.isInteger(last) && first > 0 && first <= last)) return out;
    out.lines = [first, last];
  }
  const text = p.text?.replace(/\s+/g, " ").trim().slice(0, 80);
  if (text) out.text = text;
  return out;
}

// pointLabel is a point as the chats' Pointing at line names it:
// `<request> <page>:<first>-<last> "<text>"`, `<request> <page>#<first>..<last>
// "<text>"` for nodes (`#<first>` for one), or `<request> <page>` for a page
// alone, without `<request>` for none.
export function pointLabel(p: Point): string {
  const page = p.request ? `${p.request} ${p.page}` : p.page;
  const text = p.text ? ` "${p.text}"` : "";
  if (p.nodes) return `${page}#${p.nodes[0] === p.nodes[1] ? p.nodes[0] : `${p.nodes[0]}..${p.nodes[1]}`}${text}`;
  if (!p.lines) return page;
  return `${page}:${p.lines[0]}-${p.lines[1]}${text}`;
}

// Lines maps a line of a page's marked text (apply.ts) to its line in the
// page as shown, the same text without the markers: from is the first line
// shown at or after it, and to the last at or before it. A marker's own
// lines, the blank line place puts before an end marker, and the blocks a
// request removes aren't shown.
export type Lines = { from: (line: number) => number; to: (line: number) => number };

const OPEN = /^[\s>]*::overlay\{([^}]*)\}\s*$/;
const END = /^[\s>]*::overlay-end\s*$/;

export function linesOf(text: string): Lines {
  const src = text.split("\n");
  const shown: (number | undefined)[] = [];
  const open: boolean[] = []; // each open marker: whether it removes
  let n = 0;
  src.forEach((l, i) => {
    const o = OPEN.exec(l);
    if (o) open.push(/\bkind=old\b/.test(o[1]!));
    else if (END.test(l)) open.pop();
    else if (!open.includes(true) && !(open.length && /^[\s>]*$/.test(l) && END.test(src[i + 1] ?? ""))) shown[i] = ++n;
  });
  return {
    from: (line) => {
      for (let i = line - 1; i < src.length; i++) if (shown[i]) return shown[i]!;
      return n;
    },
    to: (line) => {
      for (let i = Math.min(line, src.length) - 1; i >= 0; i--) if (shown[i]) return shown[i]!;
      return 1;
    },
  };
}
