// books-roundtrip-compare.ts — the comparison web/app/scripts/books-roundtrip.ts
// makes of a page with what MDXEditor gives back for it, block by block, as
// Jam compares a `page` op with its base (books-lifecycle.md, "Editing a whole
// page"). It has no DOM and no editor, so books-roundtrip-compare.test.ts
// drives it on its own.
import crypto from "node:crypto";
import { parsePage, type MdNode } from "../src/books/render/tree.ts";
import { lockedKind } from "../src/books/edit/markdown.ts";

// hash is the anchor hash (third_party/protophor/bookbuild/requests/model.js
// `hash`): sha256 of the text with each run of whitespace collapsed to one
// space, and none at the ends.
function hash(text: string): string {
  return `sha256:${crypto.createHash("sha256").update(text.replace(/\s+/g, " ").trim()).digest("hex")}`;
}

const isDirective = (n: MdNode) => /^(container|leaf|text)Directive$/.test(n.type);
const isInternal = (n: MdNode) => n.type === "containerDirective" && n.name === "internal";
// hasTeamOnly says whether a node is or holds team-only content: `:::internal`,
// or `:internal[]` in a line.
export const hasTeamOnly = (node: MdNode): boolean =>
  (isDirective(node) && node.name === "internal") || (node.children ?? []).some(hasTeamOnly);

// Block is a top-level block of a page, as the book build parses it; or, in
// the second pass (internalEditable), a block in a `:::internal` block
// (inner "block", and within, the index of that block's fence among the
// page's), the fences around one (inner "fence"): its opening and closing
// lines, matched on their exact text, or a top-level block with `:internal[]`
// in a line (inner "inline"), which the first pass locks.
export type Block = {
  kind: string; text: string; key: string; locked?: string; inner?: "fence" | "block" | "inline"; within?: number;
};
export const FENCE = "`:::internal` fence";

export function blocksOf(text: string, internalEditable: boolean): Block[] {
  const out: Block[] = [];
  let fences = 0;
  const slice = (from: number | undefined, to: number | undefined) => text.slice(from, to);
  const add = (node: MdNode, within: number | undefined) => {
    const at = node.position!;
    const kids = node.children ?? [];
    if (internalEditable && isInternal(node) && kids.length) {
      const fence = `${slice(at.start.offset, kids[0]!.position!.start.offset).trim()}\n…\n` +
        slice(kids.at(-1)!.position!.end.offset, at.end.offset).trim();
      out.push({ kind: FENCE, text: fence, key: `exact:${fence}`, inner: "fence", within });
      const own = fences++;
      for (const c of kids) add(c, own);
      return;
    }
    // A definition list's place takes in the blank lines after it: they
    // aren't the block's.
    const t = slice(at.start.offset, at.end.offset).trimEnd();
    const kind = node.type === "code" ? `code${node.lang ? ` (${node.lang})` : ""}`
      : isDirective(node) ? `${node.type} ${node.name}` : node.type;
    const exact = node.type === "code" || node.type === "table";
    const inner = within !== undefined ? "block" : internalEditable && hasTeamOnly(node) ? "inline" : undefined;
    out.push({ kind, text: t, key: exact ? `exact:${t}` : hash(t), locked: lockedKind(node, internalEditable), inner, within });
  };
  for (const node of parsePage(text).children ?? []) add(node, undefined);
  return out;
}

// match pairs a's and b's blocks in order (a longest common subsequence of
// their keys) and returns, for each of a's blocks, the index of its match in
// b, or -1.
function match(a: Block[], b: Block[]): number[] {
  const n = a.length, m = b.length;
  const lcs = Array.from({ length: n + 1 }, () => new Array<number>(m + 1).fill(0));
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      lcs[i]![j] = a[i]!.key === b[j]!.key ? lcs[i + 1]![j + 1]! + 1 : Math.max(lcs[i + 1]![j]!, lcs[i]![j + 1]!);
    }
  }
  const out = new Array<number>(n).fill(-1);
  for (let i = 0, j = 0; i < n && j < m;) {
    if (a[i]!.key === b[j]!.key) out[i++] = j++;
    else if (lcs[i + 1]![j]! >= lcs[i]![j + 1]!) i++;
    else j++;
  }
  return out;
}

// Change is one of a page's blocks that came back unmatched (or, locked, not
// as it was), with what came back in its place; or a block that came back
// where the page had none (before is empty).
export type Change = { kind: string; changes: string[]; before: string; after: string; locked?: string; inner?: Block["inner"] };
// PageResult is a page's blocks, and its changed ones; lockedBy has a locked
// block's reason for each, inner the second pass's inner blocks and fences,
// and blocks with `:internal[]` in a line.
export type PageResult = {
  page: string; blocks: number; lockedBy: string[]; inner: Block[]; changes: Change[]; error?: string;
};

// CHANGES name what MDXEditor did to a block: each undoes one kind of change
// on both texts, for changeKinds to find which ones a block shows. They only
// sort the differences in the report: the matching itself compares the texts
// as they are.
export const CHANGES: [string, (t: string) => string][] = [
  ["table delimiter row rewritten", (t) => t.replace(/\|(?: *:?-+:? *\|)+/g, (row) => row.replace(/-+/g, "-"))],
  ["empty table cell respaced", (t) => t.replace(/\| {2,}(?=\|)/g, "| ")],
  ["hard line break dropped", (t) => t.replace(/\\(?=\s)/g, "")],
  ["character reference rewritten", (t) => t.replace(/&(lt|gt|amp|quot|#x[0-9a-f]+|#[0-9]+);/gi, (_, r: string) =>
    ({ lt: "<", gt: ">", amp: "&", quot: "\"" } as Record<string, string>)[r.toLowerCase()] ??
    String.fromCodePoint(r[1] === "x" || r[1] === "X" ? parseInt(r.slice(2), 16) : parseInt(r.slice(1), 10)))],
  ["characters escaped", (t) => t.replace(/\\([!-/:-@[-`{-~])/g, "$1")],
  ["emphasis marker changed", (t) => t.replace(/(?<![\w*\\])\*(?![\s*])([^*\n]*?[^\s*\\])\*(?![\w*])/g, "_$1_")],
  ["strong moved into a link", (t) => t.replace(/\[\*\*([^\]]*)\*\*\]\(([^)]*)\)/g, "**[$1]($2)**")],
];

// changeKinds names what MDXEditor did to a block, from the two texts: the
// CHANGES that, undone in turn, bring the two closer, and "other" when they
// still differ after them all.
function changeKinds(before: string, after: string | undefined, exact: boolean): string[] {
  if (after === undefined) return ["dropped"];
  const flat = (t: string) => exact ? t : t.replace(/\s+/g, " ").trim();
  let x = flat(before), y = flat(after);
  if (x === y) return ["whitespace"];
  const kinds: string[] = [];
  for (const [name, undo] of CHANGES) {
    const nx = flat(undo(x)), ny = flat(undo(y));
    if (apart(nx, ny) < apart(x, y)) kinds.push(name);
    x = nx;
    y = ny;
    if (x === y) return kinds;
  }
  return [...kinds, "other"];
}

// apart is how much of two texts differs: their length past what they share at
// each end.
function apart(x: string, y: string): number {
  let p = 0;
  while (p < x.length && p < y.length && x[p] === y[p]) p++;
  let e = 0;
  while (e < x.length - p && e < y.length - p && x[x.length - 1 - e] === y[y.length - 1 - e]) e++;
  return x.length + y.length - 2 * (p + e);
}

export const exactKind = (b: { kind: string; locked?: string }) =>
  b.kind.startsWith("code") || b.kind === FENCE || b.kind === "table" || !!b.locked;

export function pageResult(page: string, blocks: Block[], changes: Change[], error?: string): PageResult {
  return { page, blocks: blocks.length, lockedBy: blocks.flatMap((b) => b.locked ? [b.locked] : []), inner: blocks.filter((b) => b.inner), changes, error };
}

// group is where a block pairs in a run of unmatched blocks: a fence with a
// fence, a block in a `:::internal` block with a block in the same one, a
// top-level block with a top-level block. So pairing stops at a closing
// fence: a block MDXEditor dropped from a `:::internal` block isn't paired
// with the page's next block.
const group = (b: Block) => b.inner === "fence" ? "fence" : String(b.within ?? "top");

// pairRun pairs a run of the page's unmatched blocks with the blocks that came
// back between the same matches, in order within each group: each of the
// page's is changed, or dropped with nothing left to pair it with; each block
// that came back past the page's is added.
function pairRun(a: Block[], b: Block[]): Change[] {
  const left = new Map<string, Block[]>();
  for (const got of b) left.set(group(got), [...left.get(group(got)) ?? [], got]);
  const changes: Change[] = [];
  for (const blk of a) {
    const got = left.get(group(blk))?.shift();
    changes.push({ kind: blk.kind, locked: blk.locked, inner: blk.inner, changes: changeKinds(blk.text, got?.text, exactKind(blk)), before: blk.text, after: got?.text ?? "" });
  }
  for (const got of b) {
    if (left.get(group(got))?.includes(got)) {
      changes.push({ kind: got.kind, inner: got.inner, changes: ["added"], before: "", after: got.text });
    }
  }
  return changes;
}

// comparePage compares a page's text (before) with what MDXEditor gave back
// for it (after).
export function comparePage(page: string, before: string, after: string, internalEditable: boolean): PageResult {
  const a = blocksOf(before, internalEditable);
  const b = blocksOf(after, internalEditable);
  const m = match(a, b);
  const changes: Change[] = [];
  // Each run is a's blocks from i to end that match none, and b's from next
  // to stop between the matches around them; then the match after it, if
  // any, which a locked block makes only when it came back as it was.
  for (let i = 0, next = 0; i <= a.length;) {
    let end = i;
    while (end < a.length && m[end] === -1) end++;
    const stop = end < a.length ? m[end]! : b.length;
    changes.push(...pairRun(a.slice(i, end), b.slice(next, stop)));
    const blk = a[end], got = b[stop];
    if (blk?.locked && got && got.text !== blk.text) {
      changes.push({ kind: blk.kind, locked: blk.locked, inner: blk.inner, changes: changeKinds(blk.text, got.text, true), before: blk.text, after: got.text });
    }
    i = end + 1;
    next = stop + 1;
  }
  return pageResult(page, a, changes);
}
