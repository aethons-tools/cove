// markdown.ts: the page editor's Markdown, with no React: the settings
// MDXEditor writes the books' form with, which blocks it locks, and the
// change marks, worked out block by block as Jam works out a `page` op
// (books-lifecycle.md, "Editing a whole page"). web/app/scripts/books-roundtrip.ts
// round-trips the books with the same settings and locks
// (manual-mdxeditor.md), so a page the gate passes comes back from the
// editor as it went in.
import { parsePage, type MdNode } from "../render/tree.ts";

// The settings handed to MDXEditor: the toMarkdown options match the books'
// own style (markdown-books.md).
export const TO_MARKDOWN = { bullet: "*", emphasis: "_", strong: "*", rule: "-", fence: "`" } as const;
export const DIRECTIVES = { escapeUnknownTextDirectives: true } as const;
export const TABLES = { tablePipeAlign: false } as const;
export const LINKS = { disableAutoLink: true } as const;

const isDirective = (n: MdNode) => /^(container|leaf|text)Directive$/.test(n.type);
const isInternal = (n: MdNode) => n.type === "containerDirective" && n.name === "internal";
const contains = (node: MdNode, test: (n: MdNode) => boolean): boolean =>
  test(node) || (node.children ?? []).some((c) => contains(c, test));

// lockedKind says why the page editor locks a block, or undefined: a request
// mark in it (another open request's), a definition list, or a `mermaid`
// fence; with internalEditable false, team-only content too. A block that
// holds one of these is locked whole, but for a `:::internal` block edited in
// place: its own blocks are, each as any other.
export function lockedKind(node: MdNode, internalEditable = true): "request mark" | "definition list" | "mermaid" | "team-only" | undefined {
  if (node.type === "root") return undefined;
  if (internalEditable && isInternal(node)) return undefined;
  if (node.type === "defList") return "definition list";
  if (node.type === "code" && node.lang === "mermaid") return "mermaid";
  if (contains(node, (n) => isDirective(n) && !!n.name?.startsWith("mf-"))) return "request mark";
  if (!internalEditable && contains(node, (n) => isDirective(n) && n.name === "internal")) return "team-only";
  return undefined;
}

// splitFront splits a page's front matter (its `---` lines and what's between
// them, and the line break after) from its body: the editor shows the body.
export function splitFront(text: string): { front: string; body: string } {
  const first = parsePage(text).children?.[0];
  if (first?.type !== "yaml") return { front: "", body: text };
  let end = first.position!.end.offset!;
  while (text[end] === "\n") end++;
  return { front: text.slice(0, end), body: text.slice(end) };
}

// Block is a top-level block of a text: its span, its text, and what it
// matches on: a code block or a table its exact text, any other block its
// text with each run of whitespace one space, as Jam matches them
// (books-lifecycle.md, "Editing a whole page").
export type Block = { start: number; end: number; text: string; key: string; node: MdNode };

export function blocksOf(text: string): Block[] {
  return (parsePage(text).children ?? []).filter((n) => n.type !== "yaml").map((node) => {
    const start = node.position!.start.offset!;
    // A definition list's place takes in the blank lines after it.
    const t = text.slice(start, node.position!.end.offset).trimEnd();
    const exact = node.type === "code" || node.type === "table";
    return { start, end: start + t.length, text: t, key: exact ? `exact\0${t}` : `hash\0${t.replace(/\s+/g, " ").trim()}`, node };
  });
}

// match pairs a's and b's keys in order, as the page op does (a longest
// common subsequence): for each of a's, the index of its match in b, or -1.
export function match(a: string[], b: string[]): number[] {
  const n = a.length, m = b.length;
  const lcs = Array.from({ length: n + 1 }, () => new Array<number>(m + 1).fill(0));
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      lcs[i]![j] = a[i] === b[j] ? lcs[i + 1]![j + 1]! + 1 : Math.max(lcs[i + 1]![j]!, lcs[i]![j + 1]!);
    }
  }
  const out = new Array<number>(n).fill(-1);
  for (let i = 0, j = 0; i < n && j < m;) {
    if (a[i] === b[j]) out[i++] = j++;
    else if (lcs[i + 1]![j]! >= lcs[i]![j + 1]!) i++;
    else j++;
  }
  return out;
}

// Mark is one of the request's changes to a page's blocks: a block it adds
// or changes (at is its index in the text's blocks, and base the block it
// changes), or one it deletes (base, which goes before the text's block at,
// or at the end when at is the number of blocks).
export type Mark =
  | { kind: "added"; at: number }
  | { kind: "changed"; at: number; base: Block }
  | { kind: "deleted"; at: number; base: Block };

// changeMarks compares text's blocks with base's, as Jam does on Save: each
// run of blocks that don't match pairs its blocks in order, so a block in
// the text that has a block of the base beside it in the run changes it, one
// past them is added, and a base block past the text's is deleted.
export function changeMarks(base: string, text: string): Mark[] {
  const b = blocksOf(base);
  const t = blocksOf(text);
  const m = match(b.map((x) => x.key), t.map((x) => x.key));
  const marks: Mark[] = [];
  // Each run is the base's blocks from i to end that match none, and the
  // text's blocks from next to stop between the matches around them.
  for (let i = 0, next = 0; i <= b.length;) {
    let end = i;
    while (end < b.length && m[end] === -1) end++;
    const stop = end < b.length ? m[end]! : t.length;
    const n = stop - next;
    for (let k = 0; k < Math.max(end - i, n); k++) {
      if (k < n && k < end - i) marks.push({ kind: "changed", at: next + k, base: b[i + k]! });
      else if (k < n) marks.push({ kind: "added", at: next + k });
      else marks.push({ kind: "deleted", at: stop, base: b[i + k]! });
    }
    i = end + 1;
    next = stop + 1;
  }
  return marks;
}

// undo returns text with mark undone: the base's block back in place of the
// one the request changed, or where it deleted one, and a block it added
// gone.
export function undo(text: string, mark: Mark): string {
  const t = blocksOf(text);
  if (mark.kind === "deleted") {
    if (mark.at < t.length) {
      const at = t[mark.at]!.start;
      return `${text.slice(0, at)}${mark.base.text}\n\n${text.slice(at)}`;
    }
    return `${text.replace(/\s*$/, "")}\n\n${mark.base.text}\n`;
  }
  const blk = t[mark.at]!;
  if (mark.kind === "changed") return text.slice(0, blk.start) + mark.base.text + text.slice(blk.end);
  // The blank lines after an added block go with it.
  let end = blk.end;
  while (end < text.length && /\s/.test(text[end]!)) end++;
  return text.slice(0, blk.start) + text.slice(end);
}
