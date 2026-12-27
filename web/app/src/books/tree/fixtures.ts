import type { TreeChange, TreeNode, TreePage } from "../../api/tree";
import type { BookCheck, TreeBookPage, TreeBookRequest, TreeBooksView, TreeRequestEntry } from "../../api/types";

// Fixtures for the tree view: a project on the block model with two books and
// one request, COV-1 "Say more", which changes a paragraph and adds a table
// row on help/start.md and adds help/new.md. Used by the view's tests and the
// shot mocks, so this file imports nothing from msw: serveTree is in serve.ts.

const check: BookCheck = { ready: true, conflicts: [], stale: [], blockedBy: [], notAfter: [], deadLinks: [], errors: 0 };

const changes: TreeChange[] = [
  { page: "p2", node: "n3", kind: "changed", line: "help/start.md: changed a paragraph" },
  { page: "p2", node: "n7", kind: "added", line: "help/start.md: added a table row" },
  { page: "p9", kind: "new-page", line: "help/new.md: new page" },
];

const request: TreeRequestEntry = {
  id: "COV-1", title: "Say more", lifecycle: "approved", state: check, changes,
  added: [{ id: "p9", book: "help", path: "new.md", label: "new", title: "New page" }],
};

export const treeView: TreeBooksView = {
  model: "tree",
  project: "jam",
  books: [
    { folder: "help", name: "jam", title: "Jam manual", label: "", nav: [{ page: "p2" }, { title: "Usage", children: [{ page: "p3" }] }], internalAreas: [], public: true },
    { folder: "architecture", name: "architecture", title: "Architecture", label: "arch/", nav: [{ page: "p4" }], internalAreas: [], public: false },
  ],
  pages: [
    { id: "p2", book: "help", path: "start.md", label: "start", title: "Start" },
    { id: "p3", book: "help", path: "usage/books.md", label: "usage/books", title: "Books" },
    { id: "p4", book: "architecture", path: "index.md", label: "arch/index", title: "Overview" },
  ],
  requests: [request],
};

const attrs = (id: string, more: Record<string, unknown> = {}) => ({ id, ...more });
const text = (t: string, ...marks: { type: string; attrs?: Record<string, unknown> }[]): TreeNode => ({ type: "text", text: t, ...(marks.length && { marks }) });
const para = (id: string, content: TreeNode[], more?: Record<string, unknown>): TreeNode => ({ type: "paragraph", attrs: attrs(id, more), content });
const cell = (t: string, header = false): TreeNode => ({ type: header ? "table_header" : "table_cell", attrs: { align: null }, content: [text(t)] });
const row = (id: string, cells: TreeNode[], more?: Record<string, unknown>): TreeNode => ({ type: "table_row", attrs: attrs(id, more), content: cells });
const mark = { change: "changed", req: "COV-1" };
const page = (p: Omit<TreePage, "doc">, ...content: TreeNode[]): TreePage => ({ ...p, doc: { type: "doc", content } });

const startInfo = { id: "p2", book: "help", path: "start.md", label: "start", title: "Start" };
const heading = { type: "heading", attrs: attrs("n1", { level: 1 }), content: [text("Start")] };
const table = (...rows: TreeNode[]): TreeNode => ({ type: "table", attrs: attrs("n4"), content: rows });
const header = row("n5", [cell("Word", true)]);

const start = page(startInfo, heading, para("n2", [text("Hello.")]), para("n3", [text("Old words.")]), table(header, row("n6", [cell("one")])));
const startOverlay = page(startInfo, heading, para("n2", [text("Hello.")]),
  para("n3", [text("Old words.", { type: "del", attrs: { req: "COV-1" } }), text("New words.", { type: "ins", attrs: { req: "COV-1" } })], mark),
  table(header, row("n6", [cell("one")]), row("n7", [cell("two")], { change: "new", req: "COV-1" })));

const startGoal = page(startInfo, heading, para("n2", [text("Hello.")]), para("n3", [text("New words.")]),
  table(header, row("n6", [cell("one")]), row("n7", [cell("two")])));

const newInfo = { id: "p9", book: "help", path: "new.md", label: "new", title: "New page" };
const newBody = [{ ...heading, attrs: attrs("n20", { level: 1 }), content: [text("New page")] }, para("n21", [text("All new.")])];
const newPage = page(newInfo, ...newBody);
const newOverlay: TreePage = { ...newPage, doc: { ...newPage.doc, attrs: { change: "new", req: "COV-1" } } };

const books = page({ id: "p3", book: "help", path: "usage/books.md", label: "usage/books", title: "Books" }, { ...heading, attrs: attrs("n10", { level: 1 }), content: [text("Books")] }, para("n11", [text("About books.")]));
const overview = page({ id: "p4", book: "architecture", path: "index.md", label: "arch/index", title: "Overview" }, { ...heading, attrs: attrs("n30", { level: 1 }), content: [text("Overview")] }, para("n31", [text("The start.")]));

const touching = (id: string) => treeView.requests.filter((r) => r.changes.some((c) => c.page === id));
const entry = (p: TreePage, overlay?: TreePage, goal?: TreePage, base?: TreePage): TreeBookPage =>
  ({ page: p, ...(overlay && { overlay }), ...(goal && { goal }), ...(base && { base }), requests: touching(p.id) });

// treePages are the pages the API serves, by `${pageID}?v=${v}`; a page the
// version doesn't have isn't there.
export const treeGoal = startGoal;

export const treePages: Record<string, TreeBookPage> = {
  "p2?v=next": entry(start),
  "p2?v=goal": entry(start, startOverlay),
  "p2?v=COV-1": entry(start, startOverlay, startGoal, start),
  "p3?v=next": entry(books),
  "p3?v=goal": entry(books, books),
  "p3?v=COV-1": entry(books, books),
  "p4?v=next": entry(overview),
  "p4?v=goal": entry(overview, overview),
  "p4?v=COV-1": entry(overview, overview),
  "p9?v=goal": entry(newPage, newOverlay),
  "p9?v=COV-1": entry(newPage, newOverlay, newPage),
};

// treeRequest is COV-1 in full, at version.
export const treeRequest = (version = 1): TreeBookRequest => ({
  id: "COV-1", unit: "COV-1", title: "Say more", changelog: "Say more.", after: [], lifecycle: "approved", version, base: 1,
  state: check, findings: [], moves: ["edit", "apply", "remove"], changes, edits: [],
});

// editorDoc is a small page for the editor's tests: a heading, a paragraph and
// a table whose rows are n5 and n6.
const txt = (t: string): TreeNode[] => [{ type: "text", text: t }];
const tcell = (id: string, t: string, type = "table_cell"): TreeNode => ({ type, attrs: { id, align: null }, content: txt(t) });
export const editorDoc: TreeNode = {
  type: "doc",
  content: [
    { type: "heading", attrs: { id: "n1", level: 1 }, content: txt("Title") },
    { type: "paragraph", attrs: { id: "n2" }, content: txt("Some words.") },
    {
      type: "table", attrs: { id: "n3" },
      content: [
        { type: "table_row", attrs: { id: "n5" }, content: [tcell("n7", "A", "table_header"), tcell("n8", "B", "table_header")] },
        { type: "table_row", attrs: { id: "n6" }, content: [tcell("n9", "1"), tcell("n10", "2")] },
      ],
    },
  ],
};

// The shot mocks' project, acme-tree: one book, help, with the page
// help/concepts/books.md and the request COV-1000, which rewords a paragraph
// (n3, changed), removes one (n12), and adds a list item (n10, new). The page
// opens at ?v=COV-1000 as it will read: the reworded words orange, the new
// item green, and each change marked in the gutter.
const shotInfo = { id: "p2", book: "help", path: "concepts/books.md", label: "concepts/books", title: "Books" };
const shotReq = "COV-1000";
const shotMark = (change: string) => ({ change, req: shotReq });
const insText = (t: string): TreeNode => text(t, { type: "ins", attrs: { req: shotReq } });
const delText = (t: string): TreeNode => text(t, { type: "del", attrs: { req: shotReq } });
const item = (id: string, pid: string, t: TreeNode[], more?: Record<string, unknown>): TreeNode =>
  ({ type: "list_item", attrs: attrs(id, more), content: [para(pid, t)] });
const bullets = (...items: TreeNode[]): TreeNode => ({ type: "bullet_list", attrs: attrs("n5", { tight: true }), content: items });
const shotHead = { ...heading, attrs: attrs("n1", { level: 1 }), content: [text("Books")] };
const shotIntro = para("n2", [text("A book is a folder of pages. A page is a tree of blocks, and each block has an id.")]);
const shotLead = (t: TreeNode[], more?: Record<string, unknown>) => para("n3", t, more);
const shotGone = para("n12", [text("Removed text is shown struck through, in its old place.")]);
const shotMarked = para("n4", [text("Changes are marked on the page itself:")]);
const shotAdds = item("n6", "n7", [text("green for what a request adds")]);
const shotChanged = item("n8", "n9", [text("orange for what it changes")]);
const shotNext = page(shotInfo, shotHead, shotIntro,
  shotLead([text("Open a request to see what it changes. It is shown on the page.")]),
  shotGone, shotMarked, bullets(shotAdds, shotChanged));
const shotGoal = page(shotInfo, shotHead, shotIntro,
  shotLead([text("Open a request to see the page as it will read.")]),
  shotMarked, bullets(shotAdds, shotChanged, item("n10", "n11", [text("a mark in the gutter for each change, and for what it removes")])));
const shotOverlay = page(shotInfo, shotHead, shotIntro,
  shotLead([text("Open a request to see "), delText("what it changes"), insText("the page as it will read"), text("."), delText(" It is shown on the page.")], shotMark("changed")),
  { ...shotGone, attrs: attrs("n12", shotMark("old")) },
  shotMarked, bullets(shotAdds, shotChanged, item("n10", "n11", [text("a mark in the gutter for each change, and for what it removes")], shotMark("new"))));

const shotChanges: TreeChange[] = [
  { page: "p2", node: "n3", kind: "changed", line: "help/concepts/books.md: changed a paragraph" },
  { page: "p2", node: "n12", kind: "removed", line: "help/concepts/books.md: removed a paragraph" },
  { page: "p2", node: "n10", kind: "added", line: "help/concepts/books.md: added a list item" },
];

export const treeShotView: TreeBooksView = {
  model: "tree",
  project: "acme-tree",
  books: [{ folder: "help", name: "acme", title: "Acme manual", label: "", nav: [{ page: "p2" }], internalAreas: [], public: true }],
  pages: [shotInfo],
  requests: [{ id: shotReq, title: "Show changes on the page", lifecycle: "approved", state: check, changes: shotChanges, added: [] }],
};

// treeShotPages are the pages the shot's API serves, by `${pageID}?v=${v}`.
export const treeShotPages: Record<string, TreeBookPage> = {
  "p2?v=next": { page: shotNext, requests: [] },
  [`p2?v=${shotReq}`]: { page: shotNext, overlay: shotOverlay, goal: shotGoal, base: shotNext, requests: treeShotView.requests },
};

export const treeShotRequest: TreeBookRequest = {
  id: shotReq, unit: shotReq, title: "Show changes on the page", changelog: "Show changes on the page.", after: [], lifecycle: "approved",
  version: 1, base: 1, state: check, findings: [], moves: ["edit", "apply", "remove"], changes: shotChanges, edits: [],
};
