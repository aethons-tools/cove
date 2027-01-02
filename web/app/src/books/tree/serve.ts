import { http, HttpResponse } from "msw";
import type { BookPageHistory, BookRequestEdit, StatusView, TreeBookPage, TreeBookRequest, TreeBooksView } from "../../api/types";
import { server } from "../../test/server";
import { treePages, treeRequest, treeView } from "./fixtures";

const status = { project: "jam", mapMissing: true, fetched: "2026-12-21T10:00:00Z", outside: [], agents: [], tickets: [] } as unknown as StatusView;

// treeAliases are book_page_aliases for the fixtures: each page's old path,
// by book, and one path that no page has now.
const treeAliases: Record<string, string> = { "help/start": "p2", "help/usage/books": "p3", "architecture/index": "p4", "help/old/start": "p2" };

// serveTree answers the tree view's API for the test, and records the writes.
// history is each page's history of applied specs, by its id; none for a
// page it doesn't name. pages are by `${pageID}?v=${v}`, and
// `${pageID}?v=${v}&after=${after}` for a page read with after. As Jam does,
// it answers 404 for a page that neither
// the view's pages nor an open request's added pages have.
export function serveTree(opts: { view?: TreeBooksView; pages?: Record<string, TreeBookPage>; request?: TreeBookRequest | (() => TreeBookRequest); aliases?: Record<string, string>; history?: Record<string, BookPageHistory>; answer?: (path: string, body: BookRequestEdit) => Response | undefined } = {}): { posted: { path: string; body: unknown }[] } {
  const posted: { path: string; body: unknown }[] = [];
  const { view = treeView, pages = treePages, request: given = treeRequest(), aliases = treeAliases, history = {}, answer } = opts;
  const current = () => (typeof given === "function" ? given() : given);
  server.use(
    http.get("/app/user/api/rail", () => HttpResponse.json({ unreadTotal: 0, me: [], work: [], agents: [], history: [] })),
    http.get("/app/user/api/projects/jam/books", () => HttpResponse.json(view)),
    http.get("/app/user/api/projects/jam/books/pages/:id/history", ({ params }) => {
      const id = String(params.id);
      const known = [...view.pages, ...view.requests.flatMap((r) => r.added)].some((p) => p.id === id);
      return known ? HttpResponse.json(history[id] ?? { specs: [] }) : HttpResponse.json({ error: "no such page" }, { status: 404 });
    }),
    http.get("/app/user/api/projects/jam/books/pages/:id", ({ params, request: r }) => {
      const q = new URL(r.url).searchParams;
      const p = pages[`${String(params.id)}?v=${q.get("v") ?? "next"}${q.has("after") ? `&after=${q.get("after")}` : ""}`];
      return p ? HttpResponse.json(p) : HttpResponse.json({ error: "no such page" }, { status: 404 });
    }),
    http.get("/app/user/api/projects/jam/books/:book/aliases/*", ({ params, request: r }) => {
      const path = decodeURIComponent(new URL(r.url).pathname.split("/aliases/")[1] ?? "").replace(/\.md$/, "");
      const page = aliases[`${String(params.book)}/${path}`];
      return page ? HttpResponse.json({ page, route: "" }) : HttpResponse.json({ error: "no such page" }, { status: 404 });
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
