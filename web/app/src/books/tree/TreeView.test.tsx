import { describe, expect, it } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../../test/server";
import { boot, renderApp } from "../../test/render";
import { treeRequest, treeView } from "./fixtures";
import { serveTree } from "./serve";
import type { StatusView } from "../../api/types";
import { STATUS } from "../../status/statuses";

const open = (path: string) => renderApp({ ...boot, projects: ["jam"] }, path);
const tree = () => screen.getByRole("navigation", { name: "Pages" });
const doc = () => document.querySelector("article.book-doc") as HTMLElement;

describe("the Books view on a tree project", () => {
  it("shows the as-is page on Next", async () => {
    serveTree();
    open("/app/user/p/jam/books");
    expect(await screen.findByText("Old words.")).toBeInTheDocument();
    expect(doc().querySelector(".change-new, ins, del")).toBeNull();
    expect(within(tree()).getByRole("link", { name: "Start" })).toHaveAttribute("aria-current", "page");
    expect(within(tree()).getByRole("link", { name: "Books" })).toHaveAttribute("href", "/app/user/p/jam/books/help/p3/books");
    const panel = screen.getByRole("complementary", { name: "Page details" });
    expect(within(panel).getByRole("button", { name: "COV-1" })).toBeInTheDocument();
    expect(within(panel).queryByText("Revisions")).toBeNull();
  });

  it("shows a request's overlay with its marks", async () => {
    serveTree();
    open("/app/user/p/jam/books/help/p2/start?v=COV-1");
    const ins = await waitFor(() => {
      const el = doc().querySelector("ins.change-chg");
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    expect(ins).toHaveTextContent("New words.");
    expect(doc()).not.toHaveTextContent("Old words.");
    expect(doc().querySelector("tr.change-new")).not.toBeNull();
    expect(screen.getByRole("complementary", { name: "Spec" })).toHaveTextContent("Say more");
    // A spec's version from a link, with no picker: neither Next nor Goal is on.
    expect(screen.queryByRole("combobox", { name: "Spec" })).toBeNull();
    expect(screen.getByRole("radio", { name: "Next" })).not.toBeChecked();
    expect(screen.getByRole("radio", { name: "Goal" })).not.toBeChecked();
  });

  it("offers Next and Goal, and no spec picker", async () => {
    serveTree();
    open("/app/user/p/jam/books/help/p2/start");
    await screen.findByText("Old words.");
    expect(screen.getByRole("radio", { name: "Next" })).toBeChecked();
    expect(screen.getByRole("radio", { name: "Goal" })).toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Spec" })).toBeNull();
    expect(screen.queryByText("A spec…")).toBeNull();
  });

  it("shows the overlay on Goal", async () => {
    serveTree();
    const user = userEvent.setup();
    const { router } = open("/app/user/p/jam/books/help/p2/start");
    await screen.findByText("Old words.");
    await user.click(screen.getByText("Goal"));
    await waitFor(() => expect(doc().querySelector("ins.change-chg")).not.toBeNull());
    expect(router.state.location.search).toBe("?v=goal");
  });

  it("reverts a change from its diff window", async () => {
    const { posted } = serveTree();
    const user = userEvent.setup();
    open("/app/user/p/jam/books/help/p2/start?v=COV-1");
    await user.click(await screen.findByRole("button", { name: "Change: show the diff" }));
    const win = await screen.findByRole("dialog", { name: "Changed paragraph · Say more" });
    expect(win.querySelector("del.change-del")).toHaveTextContent("Old words.");
    await user.click(await within(win).findByRole("button", { name: "Revert" }));
    await waitFor(() => expect(posted).toEqual([{ path: "/COV-1/edit", body: { version: 1, ops: [{ op: "drop", node: "n3" }] } }]));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("offers no Revert to a member who can't edit the request", async () => {
    serveTree({ request: { ...treeRequest(), moves: [] } });
    const user = userEvent.setup();
    open("/app/user/p/jam/books/help/p2/start?v=COV-1");
    await user.click(await screen.findByRole("button", { name: "Change: show the diff" }));
    const win = await screen.findByRole("dialog", { name: "Changed paragraph · Say more" });
    await screen.findByText("Say more", { selector: ".book-panel h5" });
    expect(within(win).queryByRole("button", { name: "Revert" })).toBeNull();
  });

  it("lists the page a request adds, marked new, and opens it", async () => {
    serveTree();
    const user = userEvent.setup();
    const { router } = open("/app/user/p/jam/books/help/p2/start?v=COV-1");
    await screen.findByText("New words.");
    const link = within(tree()).getByRole("link", { name: "New page" });
    expect(link.closest("li")).toHaveClass("mark-new");
    await user.click(link);
    expect(await screen.findByText("All new.")).toBeInTheDocument();
    expect(doc()).toHaveClass("change-new");
    expect(router.state.location.pathname + router.state.location.search).toBe("/app/user/p/jam/books/help/p9/new-page?v=COV-1");
  });

  it("is not found for a page the version doesn't have", async () => {
    serveTree();
    const { router } = open("/app/user/p/jam/books/help/p9/new-page");
    expect(await screen.findByText("Nothing here.")).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/app/user/p/jam/books/help/p9/new-page");
  });

  it("is not found for a path or an id no page has", async () => {
    serveTree();
    const { unmount } = open("/app/user/p/jam/books/help/nothing/here");
    expect(await screen.findByText("Nothing here.")).toBeInTheDocument();
    unmount();
    open("/app/user/p/jam/books/help/p99/gone");
    expect(await screen.findByText("Nothing here.")).toBeInTheDocument();
  });

  it("opens a page from the tree by its id route", async () => {
    serveTree();
    const user = userEvent.setup();
    const { router } = open("/app/user/p/jam/books/help/p2/start");
    await screen.findByText("Old words.");
    await user.click(within(tree()).getByRole("link", { name: "Books" }));
    expect(await screen.findByText("About books.")).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/app/user/p/jam/books/help/p3/books");
  });

  it("rewrites a route by path to the id route, keeping ?v= and #", async () => {
    serveTree();
    const { router, unmount } = open("/app/user/p/jam/books/help/start?v=COV-1#n9");
    await screen.findByText("New words.");
    expect(router.state.location.pathname).toBe("/app/user/p/jam/books/help/p2/start");
    expect(router.state.location.search).toBe("?v=COV-1");
    expect(router.state.location.hash).toBe("#n9");
    unmount();
    const nested = open("/app/user/p/jam/books/help/usage/books.md");
    await screen.findByText("About books.");
    expect(nested.router.state.location.pathname).toBe("/app/user/p/jam/books/help/p3/books");
  });

  it("opens an old path by the aliases, not by the pages' paths", async () => {
    serveTree({ aliases: { "help/old/start": "p2" } });
    const { router, unmount } = open("/app/user/p/jam/books/help/old/start");
    await screen.findByText("Old words.");
    expect(router.state.location.pathname).toBe("/app/user/p/jam/books/help/p2/start");
    unmount();
    // start.md is p2's path, but no alias holds it.
    open("/app/user/p/jam/books/help/start");
    expect(await screen.findByText("Nothing here.")).toBeInTheDocument();
  });

  it("opens a path in the book before a page of another book whose id it is", async () => {
    const start = { id: "start", book: "architecture", title: "Other" };
    serveTree({ view: { ...treeView, pages: [...treeView.pages, start] } });
    const { router } = open("/app/user/p/jam/books/help/start");
    await screen.findByText("Old words.");
    expect(router.state.location.pathname).toBe("/app/user/p/jam/books/help/p2/start");
  });

  it("shows a failed path lookup as an error, not as not found", async () => {
    serveTree();
    server.use(http.get("/app/user/api/projects/jam/books/:book/aliases/*", () =>
      HttpResponse.json({ error: "the store is down", code: "internal" }, { status: 500 })));
    open("/app/user/p/jam/books/help/old/start");
    expect(await screen.findByText(/the store is down/)).toBeInTheDocument();
    expect(screen.queryByText("Nothing here.")).toBeNull();
  });

  it("rewrites a stale or missing slug, and a page in another book, to the page's route", async () => {
    serveTree();
    const { router, unmount } = open("/app/user/p/jam/books/help/p2/an-old-title?v=COV-1#n9");
    await screen.findByText("New words.");
    expect(router.state.location.pathname + router.state.location.search + router.state.location.hash).toBe("/app/user/p/jam/books/help/p2/start?v=COV-1#n9");
    unmount();
    const bare = open("/app/user/p/jam/books/help/p3");
    await screen.findByText("About books.");
    expect(bare.router.state.location.pathname).toBe("/app/user/p/jam/books/help/p3/books");
    bare.unmount();
    const other = open("/app/user/p/jam/books/help/p4/overview");
    await screen.findByText("The start.");
    expect(other.router.state.location.pathname).toBe("/app/user/p/jam/books/architecture/p4/overview");
  });

  it("follows a page's title: its old URL redirects to the new slug", async () => {
    serveTree();
    server.use(http.get("/app/user/api/projects/jam/books", () =>
      HttpResponse.json({ ...treeView, pages: treeView.pages.map((p) => (p.id === "p3" ? { ...p, title: "Using books" } : p)) })));
    const { router } = open("/app/user/p/jam/books/help/p3/books");
    await screen.findByText("About books.");
    expect(router.state.location.pathname).toBe("/app/user/p/jam/books/help/p3/using-books");
  });

  it("opens a page by id and rewrites the URL to its id route", async () => {
    serveTree();
    const { router } = open("/app/user/p/jam/books/-/p2?v=COV-1#n9");
    await screen.findByText("New words.");
    expect(router.state.location.pathname).toBe("/app/user/p/jam/books/help/p2/start");
    expect(router.state.location.search).toBe("?v=COV-1");
    expect(router.state.location.hash).toBe("#n9");
  });

  it("opens a page a request adds by id, and is not found for an unknown id", async () => {
    serveTree();
    const { router, unmount } = open("/app/user/p/jam/books/-/p9?v=COV-1");
    await screen.findByText("All new.");
    expect(router.state.location.pathname).toBe("/app/user/p/jam/books/help/p9/new-page");
    unmount();
    open("/app/user/p/jam/books/-/nope");
    expect(await screen.findByText("Nothing here.")).toBeInTheDocument();
  });

  it("says so when the project has no books, without book_import", async () => {
    serveTree();
    server.use(http.get("/app/user/api/projects/jam/books", () => HttpResponse.json({ ...treeView, books: [], pages: [], requests: [] })));
    open("/app/user/p/jam/books");
    expect(await screen.findByText("This project has no books in Jam yet.")).toBeInTheDocument();
  });

  describe("the spec's panel", () => {
    const url = "/app/user/p/jam/books/help/p2/start?v=COV-1";
    const panel = async () => {
      await screen.findByLabelText("Spec state"); // the request in full has loaded
      return within(screen.getByRole("complementary", { name: "Spec" }));
    };
    const stale = { level: "decision", code: "stale", file: "", line: 0, page: "p2", node: "n7", message: "Another change landed on n7." };
    const withRequest = (over: Record<string, unknown>) => ({ ...treeRequest(3), ...over }) as ReturnType<typeof treeRequest>;

    it("shows the spec's changes in its panel and opens one at its node", async () => {
      const line = 'added row "Blocked" to the table under Statuses';
      serveTree({ request: withRequest({ version: 3, changes: [{ page: "p2", node: "n9", kind: "added", line }] }) });
      const user = userEvent.setup();
      const { router } = open(url);
      const p = await panel();
      const list = await p.findByRole("list", { name: "Changes" });
      await user.click(within(list).getByRole("link", { name: line }));
      expect(router.state.location.hash).toBe("#n9");
    });

    it("offers Write after for a conflicting request", async () => {
      const state = { ready: false, conflicts: ["COV-2"], stale: [], blockedBy: [], notAfter: [], deadLinks: [], errors: 0 };
      const { posted } = serveTree({ request: withRequest({ state }) });
      const user = userEvent.setup();
      open(url);
      await user.click(await (await panel()).findByRole("button", { name: "Write after COV-2" }));
      await waitFor(() => expect(posted).toHaveLength(1));
      expect(posted[0]).toEqual({ path: "/COV-1/edit", body: { version: 3, ops: [{ op: "fields", after: ["COV-2"] }] } });
    });

    it("shows why Jam refused a Write after, by the button", async () => {
      const state = { ready: false, conflicts: ["COV-2"], stale: [], blockedBy: [], notAfter: [], deadLinks: [], errors: 0 };
      const error = "request COV-1 has stale edits: Start: node n7 — drop them ({op: drop, node} / {op: drop, book}) or resend the page (or the nav)";
      // One who may not edit the spec stays out of the editor.
      serveTree({
        request: withRequest({ state, moves: ["apply", "remove"] }),
        answer: () => HttpResponse.json({ error, code: "conflict", findings: [stale] }, { status: 409 }),
      });
      const user = userEvent.setup();
      open(url);
      const p = await panel();
      await user.click(await p.findByRole("button", { name: "Write after COV-2" }));
      const refused = await p.findByRole("alert", { name: "Write after refused" });
      expect(refused).toHaveTextContent(`Jam refused Write after COV-2: ${error}`);
      expect(within(refused).getByRole("link", { name: stale.message })).toHaveAttribute("href", "/app/user/p/jam/books/help/p2/start?v=COV-1#n7");
      expect(p.getByRole("button", { name: "Write after COV-2" })).toBeEnabled();
    });

    it("approves, and turns Approve off on errors", async () => {
      const { posted } = serveTree({ request: withRequest({ moves: ["approve", "remove"] }) });
      const user = userEvent.setup();
      const { unmount } = open(url);
      await user.click(await (await panel()).findByRole("button", { name: "Approve" }));
      await waitFor(() => expect(posted).toEqual([{ path: "/COV-1/approve", body: { version: 3 } }]));
      unmount();
      serveTree({ request: withRequest({ moves: ["approve"], state: { ready: false, conflicts: [], stale: [], blockedBy: [], notAfter: [], deadLinks: [], errors: 1 } }) });
      open(url);
      expect(await (await panel()).findByRole("button", { name: "Approve" })).toBeDisabled();
    });

    it("drops a stale change", async () => {
      const { posted } = serveTree({ request: withRequest({ findings: [stale] }) });
      const user = userEvent.setup();
      open(url);
      const p = await panel();
      expect(await p.findByRole("link", { name: stale.message })).toHaveAttribute("href", "/app/user/p/jam/books/help/p2/start?v=COV-1#n7");
      expect(p.getByText("Changes that no longer apply")).toBeInTheDocument();
      await user.click(p.getByRole("button", { name: "Drop this change" }));
      await waitFor(() => expect(posted).toHaveLength(1));
      expect(posted[0]).toEqual({ path: "/COV-1/edit", body: { version: 3, ops: [{ op: "drop", node: "n7" }] } });
    });

    it("drops a stale change on a building request", async () => {
      const building = withRequest({ lifecycle: "building", findings: [stale] });
      const { posted } = serveTree({ request: building });
      const user = userEvent.setup();
      open(url);
      const p = await panel();
      await user.click(await p.findByRole("button", { name: "Drop this change" }));
      await waitFor(() => expect(posted).toHaveLength(1));
      expect(posted[0]!.body).toEqual({ version: 3, ops: [{ op: "drop", node: "n7" }] });
      expect(p.queryByRole("button", { name: "Keep the page as shown" })).toBeNull();
      expect(await p.findByText("building")).toBeInTheDocument();
    });
  });

  it("names the page's district by the nav entry nearest it", async () => {
    const help = treeView.books[0]!;
    const nav = [{ id: "n6", page: "p2" }, { id: "n7", title: "Usage", children: [{ id: "n8", page: "p3" }] }];
    serveTree({ view: { ...treeView, books: [{ ...help, nav }, ...treeView.books.slice(1)] } });
    const district = (id: string, name: string, pages: string[]) => ({ id, name, at: [0, 0], size: [1, 1], height: 1, outside: false, teams: [], pages });
    const status = { project: "jam", mapMissing: false, fetched: "2026-12-21T10:00:00Z", outside: [], agents: [], tickets: [],
      map: { title: "Jam", links: [], districts: [district("other", "Other", ["n99"]), district("usage", "Usage lot", ["n7"])] } } as unknown as StatusView;
    server.use(http.get("/app/user/api/projects/jam/status", () => HttpResponse.json(status)));
    const { unmount } = open("/app/user/p/jam/books/help/p3/books");
    const panel = await screen.findByRole("complementary", { name: "Page details" });
    expect(await within(panel).findByRole("link", { name: "Usage lot" })).toHaveAttribute("href", "/app/user/p/jam/status?district=usage");
    unmount();
    open("/app/user/p/jam/books/help/p2/start");
    expect(await within(await screen.findByRole("complementary", { name: "Page details" })).findByText("On no district of the map.")).toBeInTheDocument();
  });

  it("lists the units whose pages name the page, with their statuses", async () => {
    serveTree();
    const unit = (identifier: string, status: string, pages: string[], labels: string[] = []) => ({
      identifier, title: `Unit ${identifier}`, url: "", state: status, status, district: "_unplaced", specUrl: "", changes: [],
      labels, owner: "", lane: "", waitsOn: [], blockers: [], pages: pages.map((id) => ({ id, title: id, url: "" })),
    });
    const status = { project: "jam", mapMissing: true, fetched: "2026-12-21T10:00:00Z", outside: [], agents: [],
      tickets: [unit("COV-1", "progress", ["p9", "p3"]), unit("COV-2", "ready", ["p2"]), unit("COV-3", "blocked", [], ["page:p3"])] } as unknown as StatusView;
    server.use(http.get("/app/user/api/projects/jam/status", () => HttpResponse.json(status)));
    const { unmount } = open("/app/user/p/jam/books/help/p3/books");
    const panel = await screen.findByRole("complementary", { name: "Page details" });
    const work = await within(panel).findByRole("list", { name: "Work" });
    const unit1 = within(work).getByRole("button", { name: "COV-1" });
    expect(unit1.closest("li")!.querySelector<HTMLElement>(".dot")!.style.background).toBe(STATUS.progress.color);
    expect(within(work).queryByRole("button", { name: "COV-2" })).toBeNull();
    expect(within(work).queryByRole("button", { name: "COV-3" })).toBeNull();
    expect(within(panel).queryByText("Label")).toBeNull();
    unmount();
    open("/app/user/p/jam/books/architecture/p4/overview");
    expect(await within(await screen.findByRole("complementary", { name: "Page details" })).findByText("No unit of work names this page.")).toBeInTheDocument();
  });
});
