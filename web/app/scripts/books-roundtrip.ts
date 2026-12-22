// books-roundtrip.ts — measures how faithfully MDXEditor (@mdxeditor/editor)
// round-trips the books' Markdown (COV-900), before the Books view's page
// editor is built on it (metafore/books/architecture/usage/jam/books-view.md,
// "Editing"). For every page under metafore/books/ but nav.md, it loads the
// page into MDXEditor, rendered in jsdom with the plugins the page editor will
// use, takes its Markdown back, and compares the two block by block as Jam
// compares a `page` op with its base (books-lifecycle.md, "Editing a whole
// page"): code blocks and tables on their exact text, any other block on its
// anchor hash. It writes books-roundtrip-report.md and prints PASS or FAIL; it
// exits 0 either way, as it's a measurement.
//
//   npm run books-roundtrip            (or `just books-roundtrip`)
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";
import { unified } from "unified";
import { remarkDefinitionList } from "remark-definition-list";
import { parsePage, type MdNode } from "../src/books/render/tree.ts";

const APP = path.dirname(path.dirname(fileURLToPath(import.meta.url)));
const ROOT = path.resolve(APP, "../..");
const BOOKS = path.join(ROOT, "metafore/books");
const REPORT = path.join(APP, "books-roundtrip-report.md");
// The share of unmatched blocks, outside the locked kinds, that still passes.
const THRESHOLD = 0.01;

// The settings handed to MDXEditor, which the report lists: the toMarkdown
// options match the books' own style (markdown-books.md).
const TO_MARKDOWN = { bullet: "*", emphasis: "_", strong: "*", rule: "-", fence: "`" } as const;
const DIRECTIVES = { escapeUnknownTextDirectives: true } as const;
const TABLES = { tablePipeAlign: false } as const;
const LINKS = { disableAutoLink: true } as const;

// MDXEditor renders into a DOM: jsdom's, set up before React and the editor
// load.
const dom = new JSDOM("<!doctype html><html><body></body></html>", { pretendToBeVisual: true });
const g = globalThis as Record<string, unknown>;
for (const key of ["window", "document", "navigator", "Node", "Element", "HTMLElement", "Text", "DocumentFragment",
  "MutationObserver", "getComputedStyle", "requestAnimationFrame", "cancelAnimationFrame", "DOMParser",
  "KeyboardEvent", "MouseEvent", "InputEvent", "Event", "CustomEvent", "Range", "Selection", "HTMLDivElement",
  "HTMLSpanElement", "HTMLParagraphElement", "HTMLAnchorElement", "HTMLImageElement", "HTMLTableElement",
  "HTMLTableCellElement", "HTMLInputElement", "HTMLTextAreaElement", "HTMLBRElement", "ShadowRoot", "SVGElement",
  "NodeFilter", "DOMRect"]) {
  if (!(key in g) || g[key] === undefined) {
    Object.defineProperty(g, key, { value: (dom.window as unknown as Record<string, unknown>)[key], configurable: true, writable: true });
  }
}
g.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} };
// jsdom loads no images: the image editor waits for one to load, so this one
// does at once.
g.Image = class {
  onload?: () => void;
  set src(_: string) { queueMicrotask(() => this.onload?.()); }
};
g.IS_REACT_ACT_ENVIRONMENT = true;
(dom.window as unknown as Record<string, unknown>).ResizeObserver = g.ResizeObserver;

const React = await import("react");
const { createRoot } = await import("react-dom/client");
const { act } = React;
const mdx = await import("@mdxeditor/editor");

// The page being round-tripped: the locked visitor keeps its blocks' source.
let source = "";

// hash is the anchor hash (third_party/protophor/bookbuild/requests/model.js
// `hash`): sha256 of the text with each run of whitespace collapsed to one
// space, and none at the ends.
function hash(text: string): string {
  return `sha256:${crypto.createHash("sha256").update(text.replace(/\s+/g, " ").trim()).digest("hex")}`;
}

const isDirective = (n: MdNode) => /^(container|leaf|text)Directive$/.test(n.type);
function contains(node: MdNode, test: (n: MdNode) => boolean): boolean {
  return test(node) || (node.children ?? []).some((c) => contains(c, test));
}

// lockedKind says why the page editor locks a block, or undefined: team-only
// content, a request anchor in it, a definition list, or a `mermaid` fence.
// A block that holds one of these is locked whole.
function lockedKind(node: MdNode): string | undefined {
  if (node.type === "root") return undefined;
  if (node.type === "defList") return "definition list";
  if (node.type === "code" && node.lang === "mermaid") return "mermaid";
  if (contains(node, (n) => isDirective(n) && !!n.name?.startsWith("mf-"))) return "request anchor";
  if (contains(node, (n) => isDirective(n) && n.name === "internal")) return "team-only";
  return undefined;
}

// lockedPlugin is the page editor's lock: it parses definition lists as the
// book build does, and makes each block lockedKind names a `locked` directive
// node that holds the block's Markdown and writes it back as it is.
const defListExtensions = (() => {
  const p = unified().use(remarkDefinitionList);
  p.freeze();
  return p.data() as { micromarkExtensions: unknown[]; fromMarkdownExtensions: unknown[] };
})();
type Position = { start: { offset?: number }; end: { offset?: number } };
const lockedPlugin = mdx.realmPlugin({
  init(realm) {
    realm.pubIn({
      [mdx.addSyntaxExtension$]: defListExtensions.micromarkExtensions,
      [mdx.addMdastExtension$]: defListExtensions.fromMarkdownExtensions,
      [mdx.addImportVisitor$]: {
        priority: 100,
        testNode: (node: MdNode) => lockedKind(node) !== undefined,
        visitNode({ mdastNode, lexicalParent }: { mdastNode: { position: Position }; lexicalParent: { append: (n: unknown) => void } }) {
          const at = mdastNode.position;
          const text = source.slice(at.start.offset, at.end.offset).trimEnd();
          lexicalParent.append(mdx.$createDirectiveNode({
            type: "leafDirective", name: "locked", attributes: {}, children: [], data: { source: text },
          } as never));
        },
      },
      [mdx.addExportVisitor$]: {
        priority: 100,
        testLexicalNode: (node: unknown) => mdx.$isDirectiveNode(node as never) &&
          (node as { getMdastNode: () => { name: string } }).getMdastNode().name === "locked",
        visitLexicalNode({ actions, mdastParent, lexicalNode }: {
          actions: { appendToParent: (p: unknown, n: unknown) => void }; mdastParent: unknown;
          lexicalNode: { getMdastNode: () => { data: { source: string } } };
        }) {
          actions.appendToParent(mdastParent, { type: "html", value: lexicalNode.getMdastNode().data.source });
        },
      },
    } as never);
  },
});

const lockedDescriptor = {
  name: "locked",
  testNode: (node: { name: string }) => node.name === "locked",
  attributes: [],
  hasChildren: false,
  Editor: ({ mdastNode }: { mdastNode: { data: { source: string } } }) =>
    React.createElement("pre", null, mdastNode.data.source),
};
// `:::note` isn't locked: the page editor edits it as MDXEditor's generic
// directive.
const noteDescriptor = {
  name: "note",
  testNode: (node: { name: string }) => node.name === "note",
  attributes: [],
  hasChildren: true,
  Editor: mdx.GenericDirectiveEditor,
};
const plainCode = {
  priority: 0,
  match: () => true,
  Editor: ({ code }: { code: string }) => React.createElement("pre", null, code),
};

function plugins() {
  return [
    mdx.headingsPlugin(), mdx.listsPlugin(), mdx.quotePlugin(), mdx.linkPlugin(LINKS), mdx.imagePlugin(),
    mdx.tablePlugin(TABLES), mdx.thematicBreakPlugin(),
    mdx.codeBlockPlugin({ codeBlockEditorDescriptors: [plainCode as never] }),
    mdx.frontmatterPlugin(),
    mdx.directivesPlugin({ directiveDescriptors: [lockedDescriptor as never, noteDescriptor as never], ...DIRECTIVES }),
    lockedPlugin(),
  ];
}

// roundTrip loads markdown into MDXEditor and returns the Markdown it gives
// back, or throws what it reported.
async function roundTrip(markdown: string): Promise<string> {
  source = markdown;
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  const ref = React.createRef<{ getMarkdown: () => string }>();
  const errors: string[] = [];
  try {
    await act(async () => {
      root.render(React.createElement(mdx.MDXEditor, {
        ref, markdown, plugins: plugins(), toMarkdownOptions: TO_MARKDOWN,
        onError: ({ error }: { error: string }) => errors.push(error),
      } as never));
    });
    if (errors.length) throw new Error(errors.join("; "));
    return ref.current!.getMarkdown();
  } finally {
    await act(async () => root.unmount());
    container.remove();
  }
}

// Block is a top-level block of a page, as the book build parses it.
type Block = { kind: string; text: string; key: string; locked?: string };

function blocksOf(text: string): Block[] {
  return (parsePage(text).children ?? []).map((node) => {
    // A definition list's place takes in the blank lines after it: they
    // aren't the block's.
    const t = text.slice(node.position!.start.offset, node.position!.end.offset).trimEnd();
    const kind = node.type === "code" ? `code${node.lang ? ` (${node.lang})` : ""}`
      : isDirective(node) ? `${node.type} ${node.name}` : node.type;
    const exact = node.type === "code" || node.type === "table";
    return { kind, text: t, key: exact ? `exact:${t}` : hash(t), locked: lockedKind(node) };
  });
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
// as it was), with what came back in its place.
type Change = { kind: string; changes: string[]; before: string; after: string; locked?: string };
type PageResult = { page: string; blocks: number; locked: number; changes: Change[]; error?: string };

// CHANGES name what MDXEditor did to a block: each undoes one kind of change
// on both texts, for changeKinds to find which ones a block shows. They only
// sort the differences in the report: the matching itself compares the texts
// as they are.
const CHANGES: [string, (t: string) => string][] = [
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

const exactKind = (b: { kind: string; locked?: string }) => b.kind.startsWith("code") || b.kind === "table" || !!b.locked;

// countLocked returns how many of a page's blocks are locked, and counts them
// by why in lockedBy.
const lockedBy = new Map<string, number>();
function countLocked(blocks: Block[]): number {
  const locked = blocks.filter((b) => b.locked);
  for (const b of locked) lockedBy.set(b.locked!, (lockedBy.get(b.locked!) ?? 0) + 1);
  return locked.length;
}

function comparePage(page: string, before: string, after: string): PageResult {
  const a = blocksOf(before);
  const b = blocksOf(after);
  const m = match(a, b);
  const changes: Change[] = [];
  // The result's blocks in each gap between matches, to show beside the
  // unmatched original blocks there.
  let next = 0;
  for (let i = 0; i < a.length;) {
    if (m[i] !== -1) {
      const blk = a[i]!, got = b[m[i]!]!;
      if (blk.locked && got.text !== blk.text) {
        changes.push({ kind: blk.kind, locked: blk.locked, changes: changeKinds(blk.text, got.text, exactKind(blk)), before: blk.text, after: got.text });
      }
      next = m[i]! + 1;
      i++;
      continue;
    }
    let end = i;
    while (end < a.length && m[end] === -1) end++;
    const stop = end < a.length ? m[end]! : b.length;
    const got = b.slice(next, stop);
    for (let k = i; k < end; k++) {
      const blk = a[k]!;
      const after = got[k - i]?.text;
      changes.push({ kind: blk.kind, locked: blk.locked, changes: changeKinds(blk.text, after, exactKind(blk)), before: blk.text, after: after ?? "" });
    }
    i = end;
    next = stop;
  }
  return { page, blocks: a.length, locked: countLocked(a), changes };
}

function pages(dir: string): string[] {
  return fs.readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const p = path.join(dir, e.name);
    if (e.isDirectory()) return pages(p);
    return e.isFile() && e.name.endsWith(".md") && e.name !== "nav.md" ? [p] : [];
  }).sort();
}

const results: PageResult[] = [];
// Arguments, if any, pick the pages whose path holds one of them (a report on
// those alone, for debugging).
const only = process.argv.slice(2);
console.log("Round-tripping the books' pages through MDXEditor: this takes a few minutes.");
for (const file of pages(BOOKS)) {
  const page = path.relative(BOOKS, file);
  if (only.length && !only.some((o) => page.includes(o))) continue;
  const text = fs.readFileSync(file, "utf8");
  let after: string;
  try {
    after = await roundTrip(text);
  } catch (e) {
    const blocks = blocksOf(text);
    results.push({ page, blocks: blocks.length, locked: countLocked(blocks), changes: [], error: String((e as Error).message ?? e).split("\n")[0] });
    continue;
  }
  results.push(comparePage(page, text, after));
}

// The report.
const sum = (f: (r: PageResult) => number) => results.reduce((s, r) => s + f(r), 0);
const ok = results.filter((r) => !r.error);
const blocks = sum((r) => r.blocks);
const locked = sum((r) => r.locked);
const unlocked = ok.reduce((s, r) => s + r.blocks - r.locked, 0);
const unmatched = ok.reduce((s, r) => s + r.changes.filter((c) => !c.locked).length, 0);
const lockedBad = ok.reduce((s, r) => s + r.changes.filter((c) => c.locked).length, 0);
const failed = results.filter((r) => r.error);
const share = unlocked ? unmatched / unlocked : 0;
const pass = failed.length === 0 && lockedBad === 0 && share <= THRESHOLD;

// Each kind of change, with the blocks that show it by their kind.
const kinds = new Map<string, Map<string, number>>();
for (const r of ok) for (const c of r.changes) for (const k of c.changes) {
  const by = kinds.get(k) ?? new Map<string, number>();
  by.set(c.kind, (by.get(c.kind) ?? 0) + 1);
  kinds.set(k, by);
}
const total = (by: Map<string, number>) => [...by.values()].reduce((x, y) => x + y, 0);
const worst = [...kinds].map(([k, by]) => [k, total(by), by] as const).sort((x, y) => y[1] - x[1] || x[0].localeCompare(y[0]));

// short shows a text on one line, line breaks as ⏎, at most 90 characters.
const short = (s: string) => {
  const one = s.replace(/\n/g, "⏎");
  return "`` " + (one.length > 90 ? `${one.slice(0, 90)}…` : one).replace(/`/g, "ˋ").replace(/\|/g, "\\|") + " ``";
};
// around returns the part of before and of after where they differ, with a
// little of what is the same on each side.
function around(before: string, after: string): [string, string] {
  let p = 0;
  while (p < before.length && p < after.length && before[p] === after[p]) p++;
  let e = 0;
  while (e < before.length - p && e < after.length - p && before[before.length - 1 - e] === after[after.length - 1 - e]) e++;
  const from = Math.max(0, p - 20);
  const cut = (t: string) => `${from > 0 ? "…" : ""}${t.slice(from, Math.max(t.length - e + 20, p + 1))}${t.length - e + 20 < t.length ? "…" : ""}`;
  return [cut(before), cut(after)];
}
const pct = (x: number) => `${(x * 100).toFixed(2)}%`;
const verdict = pass ? "PASS" : "FAIL";
const lines = [
  "<!-- Generated by web/app/scripts/books-roundtrip.ts (`just books-roundtrip`): don't edit. -->",
  "",
  "# MDXEditor round trip of the books",
  "",
  `**${verdict}**: ${unmatched} of ${unlocked} blocks outside the locked kinds came back unmatched (${pct(share)}; the threshold is ${pct(THRESHOLD)}), ` +
    `${lockedBad} of ${locked} locked blocks didn't come back verbatim, and ${failed.length} of ${results.length} pages failed to import.`,
  "",
  `\`@mdxeditor/editor\` ${(JSON.parse(fs.readFileSync(path.join(APP, "node_modules/@mdxeditor/editor/package.json"), "utf8")) as { version: string }).version}, ` +
    "with the headings, lists, quote, link, image, table, thematic break, code block, front matter and directives plugins, and the locked block.",
  "",
  "Settings used:",
  "",
  `* \`toMarkdownOptions\`: \`\` ${JSON.stringify(TO_MARKDOWN)} \`\``,
  `* \`directivesPlugin\`: \`${JSON.stringify(DIRECTIVES)}\`, and a generic descriptor for \`:::note\``,
  `* \`linkPlugin\`: \`${JSON.stringify(LINKS)}\``,
  `* \`tablePlugin\`: \`${JSON.stringify(TABLES)}\``,
  "* `codeBlockPlugin`: one plain descriptor for every language",
  "",
  "A top-level block is locked when it is, or holds, team-only content (`:::internal`, or `:internal[]` in a line), " +
    "a request anchor (`mf-*`), a definition list, or a `mermaid` fence: a `locked` directive node keeps its Markdown as it is. " +
    `Locked here: ${[...lockedBy].sort((x, y) => y[1] - x[1]).map(([k, n]) => `${k} ${n}`).join(", ") || "none"}` +
    `${lockedBy.has("mermaid") ? "" : " (no page has a `mermaid` fence)"}.`,
  "",
  "## Totals",
  "",
  "| Pages | Failed to import | Blocks | Locked | Unmatched (unlocked) | Locked not verbatim |",
  "| ---: | ---: | ---: | ---: | ---: | ---: |",
  `| ${results.length} | ${failed.length} | ${blocks} | ${locked} | ${unmatched} | ${lockedBad} |`,
  "",
  "## Kinds of change",
  "",
  "What MDXEditor did to the blocks that came back unmatched or, locked, not verbatim. A block may show more than one: " +
    CHANGES.map(([k]) => `\`${k}\``).join(", ") + ", or `other` (whatever is left once those are undone); " +
    "`whitespace` (only spacing or line breaks, in a block matched on its exact text), or `dropped` (nothing came back in its place).",
  "",
  "| Change | Blocks | By kind of block |",
  "| --- | ---: | --- |",
  ...worst.map(([k, n, by]) => `| ${k} | ${n} | ${[...by].sort((x, y) => y[1] - x[1]).map(([b, m]) => `${b} ${m}`).join(", ")} |`),
  "",
];
if (failed.length) {
  lines.push("## Pages that failed to import", "", "| Page | Error |", "| --- | --- |",
    ...failed.map((r) => `| \`${r.page}\` | ${short(r.error!)} |`), "");
}
lines.push("## Pages", "", "| Page | Blocks | Locked | Unmatched | Locked not verbatim |", "| --- | ---: | ---: | ---: | ---: |",
  ...results.map((r) => r.error
    ? `| \`${r.page}\` | ${r.blocks} | ${r.locked} | failed to import | |`
    : `| \`${r.page}\` | ${r.blocks} | ${r.locked} | ${r.changes.filter((c) => !c.locked).length} | ${r.changes.filter((c) => c.locked).length} |`), "");
lines.push("## Changed blocks", "");
for (const r of ok.filter((x) => x.changes.length)) {
  lines.push(`### \`${r.page}\``, "", "| Kind | Change | Before | After |", "| --- | --- | --- | --- |",
    ...r.changes.map((c) => {
      const flat = (t: string) => exactKind(c) ? t : t.replace(/\s+/g, " ").trim();
      const [before, after] = c.after ? around(flat(c.before), flat(c.after)) : [c.before, ""];
      return `| ${c.kind}${c.locked ? ` (locked: ${c.locked})` : ""} | ${c.changes.join(", ")} | ${short(before)} | ${after ? short(after) : ""} |`;
    }), "");
}
fs.writeFileSync(REPORT, lines.join("\n"));

console.log(`${verdict}: ${unmatched}/${unlocked} unlocked blocks unmatched (${pct(share)}, threshold ${pct(THRESHOLD)}); ` +
  `${lockedBad}/${locked} locked blocks not verbatim; ${failed.length}/${results.length} pages failed to import`);
console.log("Worst kinds of change:");
for (const [k, n] of worst.slice(0, 5)) console.log(`  ${n}\t${k}`);
console.log(`Report: ${path.relative(ROOT, REPORT)}`);
// jsdom's and the editor's timers would keep Node running.
dom.window.close();
process.exit(0);
