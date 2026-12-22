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
// The books are kept in the form MDXEditor writes (COV-916), so that the page
// editor changes only what a person changes. Two more modes keep them so:
// --check round-trips the pages as the measurement does, writes no report,
// and exits 1 naming each block that came back changed (the gate runs it on
// the pages a change touches: scripts/books-roundtrip-check.sh); --write
// writes back to each page what MDXEditor gives back for it, with
// `:::internal` edited in place, so a page is normalized by the editor itself,
// not by hand.
//
//   npm run books-roundtrip                                (or `just books-roundtrip`)
//   npm run books-roundtrip -- --check [page…]             (or `just books-roundtrip-check [--changed REF | path…]`)
//   npm run books-roundtrip -- --write [page…]             (or `just books-roundtrip-write [page…]`)
//
// A page argument is a path, absolute or under the repository's root, such as
// metafore/books/help/glossary.md, or any part of a path under metafore/books/;
// without one, every page.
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
// BOOKS_DIR points it at another tree's books (scripts/books-roundtrip-check.sh
// passes its repository's, and its test a fixture's).
const BOOKS = process.env.BOOKS_DIR ? path.resolve(process.env.BOOKS_DIR) : path.join(ROOT, "metafore/books");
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
// Whether team-only content is edited in place, in a nested editor, rather
// than locked: the second pass.
let internalEditable = false;

// hash is the anchor hash (third_party/protophor/bookbuild/requests/model.js
// `hash`): sha256 of the text with each run of whitespace collapsed to one
// space, and none at the ends.
function hash(text: string): string {
  return `sha256:${crypto.createHash("sha256").update(text.replace(/\s+/g, " ").trim()).digest("hex")}`;
}

const isDirective = (n: MdNode) => /^(container|leaf|text)Directive$/.test(n.type);
const isInternal = (n: MdNode) => n.type === "containerDirective" && n.name === "internal";
function contains(node: MdNode, test: (n: MdNode) => boolean): boolean {
  return test(node) || (node.children ?? []).some((c) => contains(c, test));
}

// lockedKind says why the page editor locks a block, or undefined: team-only
// content (unless it's edited in place), a request anchor in it, a definition
// list, or a `mermaid` fence. A block that holds one of these is locked whole,
// but for a `:::internal` block edited in place: its own blocks are, each as
// any other.
function lockedKind(node: MdNode): string | undefined {
  if (node.type === "root") return undefined;
  if (internalEditable && isInternal(node)) return undefined;
  if (node.type === "defList") return "definition list";
  if (node.type === "code" && node.lang === "mermaid") return "mermaid";
  if (contains(node, (n) => isDirective(n) && !!n.name?.startsWith("mf-"))) return "request anchor";
  if (!internalEditable && contains(node, (n) => isDirective(n) && n.name === "internal")) return "team-only";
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
// Team-only content edited in place: a nested editor, as MDXEditor's
// admonitions have.
const internalDescriptor = {
  name: "internal",
  testNode: (node: { name: string }) => node.name === "internal",
  attributes: [],
  hasChildren: true,
  Editor: ({ mdastNode }: { mdastNode: { type: string } }) => React.createElement(mdx.NestedLexicalEditor, {
    block: mdastNode.type === "containerDirective",
    getContent: (node: { children: unknown[] }) => node.children,
    getUpdatedMdastNode: (node: object, children: unknown[]) => ({ ...node, children }),
  } as never),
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
    mdx.directivesPlugin({ directiveDescriptors: [lockedDescriptor as never, noteDescriptor as never, internalDescriptor as never], ...DIRECTIVES }),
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
    // A nested editor (a table cell, a note's or team-only block's content)
    // writes its content back through Lexical only when it loses focus, as
    // after a person's edit there: each one is blurred, innermost first, so
    // that all of the page makes the trip.
    const nested = [...container.querySelectorAll("[data-lexical-editor]")]
      .filter((el) => el.parentElement?.closest("[data-lexical-editor]")).reverse();
    if (process.env.DBG) console.log("nested", nested.length, container.querySelectorAll("[data-lexical-editor]").length);
    await act(async () => {
      for (const el of nested) el.dispatchEvent(new dom.window.FocusEvent("blur", { relatedTarget: null }));
    });
    if (errors.length) throw new Error(errors.join("; "));
    return ref.current!.getMarkdown();
  } finally {
    await act(async () => root.unmount());
    container.remove();
  }
}

// Block is a top-level block of a page, as the book build parses it; or, in
// the second pass, a block in a `:::internal` block (inner), or the fences
// around one: its opening and closing lines, matched on their exact text.
type Block = { kind: string; text: string; key: string; locked?: string; inner?: "fence" | "block" };
const FENCE = "`:::internal` fence";

function blocksOf(text: string): Block[] {
  const out: Block[] = [];
  const slice = (from: number | undefined, to: number | undefined) => text.slice(from, to);
  const add = (node: MdNode, inner: boolean) => {
    const at = node.position!;
    const kids = node.children ?? [];
    if (internalEditable && isInternal(node) && kids.length) {
      const fence = `${slice(at.start.offset, kids[0]!.position!.start.offset).trim()}\n…\n` +
        slice(kids.at(-1)!.position!.end.offset, at.end.offset).trim();
      out.push({ kind: FENCE, text: fence, key: `exact:${fence}`, inner: "fence" });
      for (const c of kids) add(c, true);
      return;
    }
    // A definition list's place takes in the blank lines after it: they
    // aren't the block's.
    const t = slice(at.start.offset, at.end.offset).trimEnd();
    const kind = node.type === "code" ? `code${node.lang ? ` (${node.lang})` : ""}`
      : isDirective(node) ? `${node.type} ${node.name}` : node.type;
    const exact = node.type === "code" || node.type === "table";
    out.push({ kind, text: t, key: exact ? `exact:${t}` : hash(t), locked: lockedKind(node), inner: inner ? "block" : undefined });
  };
  for (const node of parsePage(text).children ?? []) add(node, false);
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
// as it was), with what came back in its place.
type Change = { kind: string; changes: string[]; before: string; after: string; locked?: string; inner?: Block["inner"] };
// PageResult is a page's blocks, and its changed ones; lockedBy has a locked
// block's reason for each, inner the second pass's inner blocks and fences.
type PageResult = {
  page: string; blocks: number; lockedBy: string[]; inner: Block[]; changes: Change[]; error?: string;
};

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

const exactKind = (b: { kind: string; locked?: string }) =>
  b.kind.startsWith("code") || b.kind === "table" || b.kind === FENCE || !!b.locked;

function pageResult(page: string, blocks: Block[], changes: Change[], error?: string): PageResult {
  return { page, blocks: blocks.length, lockedBy: blocks.flatMap((b) => b.locked ? [b.locked] : []), inner: blocks.filter((b) => b.inner), changes, error };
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
        changes.push({ kind: blk.kind, locked: blk.locked, inner: blk.inner, changes: changeKinds(blk.text, got.text, exactKind(blk)), before: blk.text, after: got.text });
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
      changes.push({ kind: blk.kind, locked: blk.locked, inner: blk.inner, changes: changeKinds(blk.text, after, exactKind(blk)), before: blk.text, after: after ?? "" });
    }
    i = end;
    next = stop;
  }
  return pageResult(page, a, changes);
}

function pages(dir: string): string[] {
  return fs.readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const p = path.join(dir, e.name);
    if (e.isDirectory()) return pages(p);
    return e.isFile() && e.name.endsWith(".md") && e.name !== "nav.md" ? [p] : [];
  }).sort();
}


// runPass round-trips the pages and compares each with what came back.
async function runPass(files: string[]): Promise<PageResult[]> {
  const results: PageResult[] = [];
  for (const file of files) {
    const page = path.relative(BOOKS, file);
    const text = fs.readFileSync(file, "utf8");
    let after: string;
    try {
      after = await roundTrip(text);
    } catch (e) {
      results.push(pageResult(page, blocksOf(text), [], String((e as Error).message ?? e).split("\n")[0]));
      continue;
    }
    results.push(comparePage(page, text, after));
  }
  return results;
}

// Arguments, if any, pick the pages: a path, absolute or under the
// repository's root, or any part of a path under metafore/books/ (a report on
// those alone, for debugging). A path that is no page, such as nav.md, picks
// none.
const args = process.argv.slice(2);
const mode = args.includes("--check") ? "check" : args.includes("--write") ? "write" : "measure";
const only = args.filter((a) => !a.startsWith("--"));
const files = pages(BOOKS).filter((f) => !only.length ||
  only.some((o) => path.resolve(ROOT, o) === f || path.relative(BOOKS, f).includes(o)));

if (mode === "write") {
  internalEditable = true;
  let wrote = 0;
  for (const file of files) {
    const text = fs.readFileSync(file, "utf8");
    const after = (await roundTrip(text)).replace(/\n*$/, "\n");
    if (after !== text) {
      fs.writeFileSync(file, after);
      wrote++;
    }
  }
  console.log(`Wrote ${wrote} of ${files.length} pages as MDXEditor gives them back.`);
  dom.window.close();
  process.exit(0);
}

console.log("Round-tripping the books' pages through MDXEditor: this takes a few minutes.");
// The first pass locks team-only content. The second edits `:::internal` in
// place: it only round-trips the pages that have one again, as the others
// come back as in the first.
const first = await runPass(files);
internalEditable = true;
const withInternal = files.filter((f) => contains(parsePage(fs.readFileSync(f, "utf8")), isInternal));
const again = new Map((await runPass(withInternal)).map((r) => [r.page, r]));
const second = first.map((r) => again.get(r.page) ?? r);

if (mode === "check") {
  // Every block of the first pass that came back changed, and the second
  // pass's own: the `:::internal` blocks' fences and inner blocks.
  const bad = [
    ...first.flatMap((r) => r.error ? [`${r.page}: failed to import: ${r.error}`] : r.changes.map((c) => checkLine(r.page, c))),
    ...[...again.values()].flatMap((r) => r.error ? [`${r.page} (\`:::internal\` edited in place): failed to import: ${r.error}`]
      : r.changes.filter((c) => c.inner).map((c) => checkLine(`${r.page} (\`:::internal\` edited in place)`, c))),
  ];
  for (const line of bad) console.log(line);
  console.log(bad.length
    ? `FAIL: ${bad.length} blocks came back changed from MDXEditor. Normalize the pages with \`just books-roundtrip-write <page>…\` (metafore/books/architecture/markdown-books.md).`
    : `PASS: every block of the ${files.length} pages came back from MDXEditor as it was.`);
  dom.window.close();
  process.exit(bad.length ? 1 : 0);
}

// checkLine names a changed block for --check: its page, kind, what changed,
// and the text before and after where they differ.
function checkLine(page: string, c: Change): string {
  const flat = (t: string) => exactKind(c) ? t : t.replace(/\s+/g, " ").trim();
  const [before, after] = c.after ? around(flat(c.before), flat(c.after)) : [c.before, ""];
  const one = (t: string) => JSON.stringify(t.length > 200 ? `${t.slice(0, 200)}…` : t);
  return `${page}: ${c.kind}${c.locked ? ` (locked: ${c.locked})` : ""}: ${c.changes.join(", ")}: ${one(before)} → ${one(after)}`;
}

// Totals is a pass's numbers.
function totals(results: PageResult[]) {
  const ok = results.filter((r) => !r.error);
  const sum = (rs: PageResult[], f: (r: PageResult) => number) => rs.reduce((s, r) => s + f(r), 0);
  const unlocked = sum(ok, (r) => r.blocks - r.lockedBy.length);
  const unmatched = sum(ok, (r) => r.changes.filter((c) => !c.locked).length);
  const lockedBad = sum(ok, (r) => r.changes.filter((c) => c.locked).length);
  const failed = results.filter((r) => r.error);
  const share = unlocked ? unmatched / unlocked : 0;
  const lockedBy = new Map<string, number>();
  for (const k of results.flatMap((r) => r.lockedBy)) lockedBy.set(k, (lockedBy.get(k) ?? 0) + 1);
  return {
    ok, failed, unlocked, unmatched, lockedBad, share, lockedBy,
    blocks: sum(results, (r) => r.blocks), locked: sum(results, (r) => r.lockedBy.length),
    pass: failed.length === 0 && lockedBad === 0 && share <= THRESHOLD,
  };
}
const t1 = totals(first), t2 = totals(second);
// The second pass's own blocks: the `:::internal` blocks' fences, and the
// blocks inside them.
const innerOf = (r: PageResult, what: Block["inner"]) => r.inner.filter((b) => b.inner === what && !b.locked).length;
const innerChanged = (r: PageResult, what: Block["inner"]) => r.changes.filter((c) => c.inner === what && !c.locked).length;
const fences = t2.ok.reduce((s, r) => s + innerOf(r, "fence"), 0);
const innerBlocks = t2.ok.reduce((s, r) => s + innerOf(r, "block"), 0);
const innerLocked = t2.ok.reduce((s, r) => s + r.inner.filter((b) => b.locked).length, 0);
const fencesChanged = t2.ok.reduce((s, r) => s + innerChanged(r, "fence"), 0);
const innerUnmatched = t2.ok.reduce((s, r) => s + innerChanged(r, "block"), 0);

// kindsOf counts each kind of change, with the blocks that show it by their
// kind, worst first.
function kindsOf(changes: Change[]) {
  const kinds = new Map<string, Map<string, number>>();
  for (const c of changes) for (const k of c.changes) {
    const by = kinds.get(k) ?? new Map<string, number>();
    by.set(c.kind, (by.get(c.kind) ?? 0) + 1);
    kinds.set(k, by);
  }
  const total = (by: Map<string, number>) => [...by.values()].reduce((x, y) => x + y, 0);
  return [...kinds].map(([k, by]) => [k, total(by), by] as const).sort((x, y) => y[1] - x[1] || x[0].localeCompare(y[0]));
}
const worst = kindsOf(t1.ok.flatMap((r) => r.changes));
const innerChanges = (r: PageResult) => r.changes.filter((c) => c.inner);
const worstInner = kindsOf(t2.ok.flatMap(innerChanges));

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
const verdict = (t: ReturnType<typeof totals>) => t.pass ? "PASS" : "FAIL";
const summary = (t: ReturnType<typeof totals>) =>
  `${t.unmatched} of ${t.unlocked} blocks outside the locked kinds came back unmatched (${pct(t.share)}; the threshold is ${pct(THRESHOLD)}), ` +
  `${t.lockedBad} of ${t.locked} locked blocks didn't come back verbatim, and ${t.failed.length} of ${first.length} pages failed to import`;
const worstLine = (w: typeof worst) => w.slice(0, 5).map(([k, n]) => `${k} ${n}`).join(", ") || "none";
const innerLine = `${fences} \`:::internal\` blocks, ${innerBlocks} inner blocks (and ${innerLocked} locked in them), ` +
  `${innerUnmatched} unmatched inner blocks, and ${fencesChanged} fences not as they were. Worst kinds of change: ${worstLine(worstInner)}.`;
const turns = t1.pass && !t2.pass ? "This pass alone turns PASS into FAIL: COV-912 keeps `:::internal` locked."
  : !t1.pass ? `This pass doesn't turn PASS into FAIL: the first pass already fails${t2.pass ? ", and the second passes" : ""}.`
  : "Both passes pass.";
const lockedList = (t: ReturnType<typeof totals>) =>
  [...t.lockedBy].sort((x, y) => y[1] - x[1]).map(([k, n]) => `${k} ${n}`).join(", ") || "none";
const passRow = (name: string, t: ReturnType<typeof totals>) =>
  `| ${name} | ${verdict(t)} | ${first.length} | ${t.failed.length} | ${t.blocks} | ${t.locked} | ${t.unmatched} | ${pct(t.share)} | ${t.lockedBad} |`;
const kindsTable = (w: typeof worst) => !w.length ? ["None."] : [
  "| Change | Blocks | By kind of block |",
  "| --- | ---: | --- |",
  ...w.map(([k, n, by]) => `| ${k} | ${n} | ${[...by].sort((x, y) => y[1] - x[1]).map(([b, m]) => `${b} ${m}`).join(", ")} |`),
];
const changeRows = (changes: Change[]) => changes.map((c) => {
  const flat = (t: string) => exactKind(c) ? t : t.replace(/\s+/g, " ").trim();
  const [before, after] = c.after ? around(flat(c.before), flat(c.after)) : [c.before, ""];
  return `| ${c.kind}${c.locked ? ` (locked: ${c.locked})` : ""} | ${c.changes.join(", ")} | ${short(before)} | ${after ? short(after) : ""} |`;
});

const lines = [
  "<!-- Generated by web/app/scripts/books-roundtrip.ts (`just books-roundtrip`): don't edit. -->",
  "",
  "# MDXEditor round trip of the books",
  "",
  `**${verdict(t1)}** with team-only content locked: ${summary(t1)}.`,
  "",
  `**${verdict(t2)}** with \`:::internal\` edited in place: ${summary(t2)}.`,
  "",
  `Team-only content edited in place (the second pass): ${innerLine} ${turns}`,
  "",
  `\`@mdxeditor/editor\` ${(JSON.parse(fs.readFileSync(path.join(APP, "node_modules/@mdxeditor/editor/package.json"), "utf8")) as { version: string }).version}, ` +
    "with the headings, lists, quote, link, image, table, thematic break, code block, front matter and directives plugins, and the locked block.",
  "",
  "Settings used:",
  "",
  `* \`toMarkdownOptions\`: \`\` ${JSON.stringify(TO_MARKDOWN)} \`\``,
  `* \`directivesPlugin\`: \`${JSON.stringify(DIRECTIVES)}\`, a generic descriptor for \`:::note\`, ` +
    "and, in the second pass, a descriptor for `:::internal` whose editor is a `NestedLexicalEditor`, as MDXEditor's admonitions have",
  `* \`linkPlugin\`: \`${JSON.stringify(LINKS)}\``,
  `* \`tablePlugin\`: \`${JSON.stringify(TABLES)}\``,
  "* `codeBlockPlugin`: one plain descriptor for every language",
  "",
  "A nested editor (a table cell, a `:::note`'s or a `:::internal`'s content) writes its content back through Lexical only when it loses focus, " +
    "as after a person's edit there: each one is blurred, innermost first, before the Markdown is taken, so all of the page makes the trip.",
  "",
  "A top-level block is locked when it is, or holds, a request anchor (`mf-*`), a definition list, or a `mermaid` fence, " +
    "and, in the first pass, team-only content (`:::internal`, or `:internal[]` in a line): a `locked` directive node keeps its Markdown as it is. " +
    "In the second pass a `:::internal` block is edited in place: its fences and the blocks in it are matched as the page's are, " +
    "and a block in it that holds one of the locked kinds is locked. " +
    `Locked in the first pass: ${lockedList(t1)}; in the second: ${lockedList(t2)}` +
    `${t1.lockedBy.has("mermaid") ? "" : " (no page has a `mermaid` fence)"}.`,
  "",
  "## Totals",
  "",
  "| Pass | Verdict | Pages | Failed to import | Blocks | Locked | Unmatched (unlocked) | Share | Locked not verbatim |",
  "| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |",
  passRow("Team-only content locked", t1),
  passRow("`:::internal` edited in place", t2),
  "",
  "## Kinds of change",
  "",
  "What MDXEditor did to the blocks that came back unmatched or, locked, not verbatim, in the first pass. A block may show more than one: " +
    CHANGES.map(([k]) => `\`${k}\``).join(", ") + ", or `other` (whatever is left once those are undone); " +
    "`whitespace` (only spacing or line breaks, in a block matched on its exact text), or `dropped` (nothing came back in its place).",
  "",
  ...kindsTable(worst),
  "",
  "### Inside `:::internal` blocks, edited in place",
  "",
  "What MDXEditor did to the blocks in `:::internal` blocks, and to their fences, in the second pass.",
  "",
  ...kindsTable(worstInner),
  "",
];
if (t1.failed.length || t2.failed.length) {
  lines.push("## Pages that failed to import", "", "| Page | Pass | Error |", "| --- | --- | --- |",
    ...t1.failed.map((r) => `| \`${r.page}\` | first | ${short(r.error!)} |`),
    ...[...again.values()].filter((r) => r.error).map((r) => `| \`${r.page}\` | second | ${short(r.error!)} |`), "");
}
const secondCols = (r: PageResult | undefined) => !r ? "| | | |"
  : r.error ? "| failed to import | | |"
  : `| ${innerOf(r, "fence")} | ${innerOf(r, "block")} | ${innerChanged(r, "block") + innerChanged(r, "fence")} |`;
lines.push("## Pages", "",
  "The first pass's numbers, and the second's for the pages with a `:::internal` block: those blocks, the blocks in them, and how many of either came back unmatched.", "",
  "| Page | Blocks | Locked | Unmatched | Locked not verbatim | `:::internal` | Inner blocks | Inner unmatched |",
  "| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |",
  ...first.map((r) => (r.error
    ? `| \`${r.page}\` | ${r.blocks} | ${r.lockedBy.length} | failed to import | `
    : `| \`${r.page}\` | ${r.blocks} | ${r.lockedBy.length} | ${r.changes.filter((c) => !c.locked).length} | ${r.changes.filter((c) => c.locked).length} `) +
    secondCols(again.get(r.page))), "");
lines.push("## Changed blocks", "");
for (const r of t1.ok.filter((x) => x.changes.length)) {
  lines.push(`### \`${r.page}\``, "", "| Kind | Change | Before | After |", "| --- | --- | --- | --- |", ...changeRows(r.changes), "");
}
lines.push("## Changed blocks inside `:::internal` blocks", "");
const innerPages = [...again.values()].filter((r) => !r.error && innerChanges(r).length);
if (!innerPages.length) lines.push("None.", "");
for (const r of innerPages) {
  lines.push(`### \`${r.page}\``, "", "| Kind | Change | Before | After |", "| --- | --- | --- | --- |", ...changeRows(innerChanges(r)), "");
}
fs.writeFileSync(REPORT, lines.join("\n"));

const said = (name: string, t: ReturnType<typeof totals>) => console.log(`${verdict(t)} (${name}): ` +
  `${t.unmatched}/${t.unlocked} unlocked blocks unmatched (${pct(t.share)}, threshold ${pct(THRESHOLD)}); ` +
  `${t.lockedBad}/${t.locked} locked blocks not verbatim; ${t.failed.length}/${first.length} pages failed to import`);
said("team-only content locked", t1);
said("`:::internal` edited in place", t2);
console.log(`Inside \`:::internal\`: ${innerLine}`);
console.log(turns);
console.log("Worst kinds of change (team-only content locked):");
for (const [k, n] of worst.slice(0, 5)) console.log(`  ${n}\t${k}`);
console.log(`Report: ${path.relative(ROOT, REPORT)}`);
// jsdom's and the editor's timers would keep Node running.
dom.window.close();
process.exit(0);
