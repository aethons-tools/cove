import { http, HttpResponse } from "msw";
import type { TreeChange, TreeNode, TreePage } from "../../api/tree";
import type { BookCheck, BookRequestEdit, StatusView, TreeBookPage, TreeBookRequest, TreeBooksView, TreeRequestEntry } from "../../api/types";
import { server } from "../../test/server";

// Fixtures for the tree view: a project on the block model with two books and
// one request, COV-1 "Say more", which changes a paragraph and adds a table
// row on help/start.md and adds help/new.md. Used by the view's tests and the
// shot mocks.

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

const status = { project: "jam", mapMissing: true, fetched: "2026-12-21T10:00:00Z", outside: [], agents: [], tickets: [] } as unknown as StatusView;

// serveTree answers the tree view's API for the test, and records the writes.
export function serveTree(opts: { view?: TreeBooksView; pages?: Record<string, TreeBookPage>; request?: TreeBookRequest | (() => TreeBookRequest); answer?: (path: string, body: BookRequestEdit) => Response | undefined } = {}): { posted: { path: string; body: unknown }[] } {
  const posted: { path: string; body: unknown }[] = [];
  const { view = treeView, pages = treePages, request: given = treeRequest(), answer } = opts;
  const current = () => (typeof given === "function" ? given() : given);
  server.use(
    http.get("/app/user/api/rail", () => HttpResponse.json({ unreadTotal: 0, me: [], work: [], agents: [], history: [] })),
    http.get("/app/user/api/projects/jam/books", () => HttpResponse.json(view)),
    http.get("/app/user/api/projects/jam/books/pages/:id", ({ params, request: r }) => {
      const p = pages[`${String(params.id)}?v=${new URL(r.url).searchParams.get("v") ?? "next"}`];
      return p ? HttpResponse.json(p) : HttpResponse.json({ error: "no such page" }, { status: 404 });
    }),
    http.get("/app/user/api/projects/jam/books/requests/:id", ({ params }) =>
      params.id === current().id ? HttpResponse.json(current()) : HttpResponse.json({ error: "no" }, { status: 404 })),
    http.post("/app/user/api/projects/jam/books/requests/:id/:move", async ({ request: r, params }) => {
      const body = (await r.json().catch(() => ({}))) as BookRequestEdit;
      const path = `/${String(params.id)}/${String(params.move)}`;
      posted.push({ path, body });
      return answer?.(path, body) ?? HttpResponse.json(current());
    }),
    http.get("/app/user/api/projects/jam/status", () => HttpResponse.json(status)),
  );
  return { posted };
}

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
