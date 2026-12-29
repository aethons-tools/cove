import { afterEach, describe, expect, it } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { boot, renderApp } from "../test/render";
import type { Conversation, StatusView, WorkUnit } from "../api/types";
import { treePages } from "./tree/fixtures";
import { serveTree } from "./tree/serve";

const tabs = [...boot.tabs, { key: "books", label: "Books", href: "/app/user/p/jam/books", badge: 0, badgeRed: false, badgeTitle: "" }];
const open = (path: string) => renderApp({ ...boot, tabs, projects: ["jam"] }, path);
const details = () => screen.findByRole("complementary", { name: "Page details" });

// withFront is p2 on Next with front matter.
const withFront = { ...treePages["p2?v=next"]!, page: { ...treePages["p2?v=next"]!.page, front: [{ key: "summary", value: "Where to start" }, { key: "tier", value: "leaf" }] } };

const history = { specs: [{ id: "COV-9", title: "Newest", applied: "2026-12-20T10:00:00Z" }, { id: "COV-4", title: "Older", applied: null }] };

const unit = (key: string): WorkUnit => ({
  id: `wrk_${key}`, key, title: `Unit ${key}`, url: "", log: "", project: "jam", state: "", status: "in-progress", gone: "", seq: 1,
  body: "", own: false, priority: 0, labels: [], owner: "", lane: "", blockers: [], children: [], workers: [], pullRequests: [], pages: [],
});

// serveDetails answers the Books view with p2's front matter and history,
// a status view whose unit COV-2 names p2, and the work items.
function serveDetails() {
  serveTree({ pages: { ...treePages, "p2?v=next": withFront }, history: { p2: history } });
  const t = { identifier: "COV-2", title: "Unit COV-2", url: "", state: "todo", status: "ready", district: "_unplaced", specUrl: "", changes: [],
    labels: [], owner: "", lane: "", waitsOn: [], blockers: [], pages: [{ id: "p2", title: "Start", url: "" }] };
  const status = { project: "jam", mapMissing: true, fetched: "2026-12-21T10:00:00Z", outside: [], agents: [], tickets: [t] } as unknown as StatusView;
  server.use(
    http.get("/app/user/api/projects/jam/status", () => HttpResponse.json(status)),
    http.get("/app/user/api/work/:key", ({ params }) => HttpResponse.json(unit(String(params.key)))),
    http.get("/app/user/api/conversations/:c", () => HttpResponse.json({} as Conversation, { status: 404 })),
  );
}

afterEach(() => localStorage.clear());

describe("a page's details", () => {
  it("shows the front matter, district, units, open specs, and history, in that order", async () => {
    serveDetails();
    open("/app/user/p/jam/books/help/p2/start");
    const d = await details();
    await within(d).findByRole("list", { name: "Work" }); // the status view has loaded
    expect(within(d).getAllByRole("heading").map((h) => h.textContent)).toEqual(["Front matter", "District", "Work", "Specs", "History"]);
    expect(within(within(d).getByRole("list", { name: "Front matter" })).getAllByRole("listitem").map((li) => li.textContent))
      .toEqual(["summary: Where to start", "tier: leaf"]);
    expect(within(within(d).getByRole("list", { name: "Work" })).getByRole("button", { name: "COV-2" })).toBeInTheDocument();
    const specs = within(d).getByRole("list", { name: "Open specs" });
    expect(specs).toHaveTextContent("COV-1: Say more approved ready");
    const rows = within(await within(d).findByRole("list", { name: "History" })).getAllByRole("listitem");
    expect(rows.map((r) => r.textContent)).toEqual(["COV-9: Newest · 2026-12-20", "COV-4: Older"]);
  });

  it("says so for a page with no front matter and no history", async () => {
    serveTree();
    open("/app/user/p/jam/books/help/p3/books");
    const d = await details();
    expect(within(d).getByText("No front matter.")).toBeInTheDocument();
    expect(await within(d).findByText("No spec has landed on this page.")).toBeInTheDocument();
  });

  it("says no spec has landed on a page only an open spec adds", async () => {
    serveTree();
    open("/app/user/p/jam/books/help/p9/new-page?v=goal");
    const d = await details();
    expect(await within(d).findByText("No spec has landed on this page.")).toBeInTheDocument();
  });

  it("sits under the page with a bar to drag, and Hide folds it away and keeps it so", async () => {
    serveTree();
    const user = userEvent.setup();
    const { unmount } = open("/app/user/p/jam/books/help/p2/start");
    await details();
    expect(screen.getByRole("separator", { name: "Resize details" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Hide" }));
    expect(screen.queryByRole("complementary", { name: "Page details" })).toBeNull();
    expect(screen.getByText("Old words.")).toBeInTheDocument();
    unmount();
    open("/app/user/p/jam/books/help/p3/books");
    await screen.findByText("About books.");
    expect(screen.queryByRole("complementary", { name: "Page details" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "Show details" }));
    expect(await details()).toBeInTheDocument();
  });
});

describe("the floating work item dialog", () => {
  it("opens a unit from the details over the page, with ?item= in the route, and closes", async () => {
    serveDetails();
    const user = userEvent.setup();
    const { router } = open("/app/user/p/jam/books/help/p2/start");
    await user.click(await within(await details()).findByRole("button", { name: "COV-2" }));
    const win = await screen.findByRole("dialog");
    expect(win).toHaveClass("item-win");
    expect(await within(win).findByRole("banner", { name: "Unit of work" })).toHaveTextContent("Unit COV-2");
    expect(within(win).getByRole("link", { name: "Open in Work" })).toBeInTheDocument();
    expect(router.state.location.pathname + router.state.location.search).toBe("/app/user/p/jam/books/help/p2/start?item=COV-2");
    expect(screen.getByText("Old words.")).toBeInTheDocument();
    await user.click(within(win).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(router.state.location.search).toBe("");
  });

  it("opens a spec and a spec from the history too, and ?item= in a link opens it", async () => {
    serveDetails();
    const user = userEvent.setup();
    const { router, unmount } = open("/app/user/p/jam/books/help/p2/start");
    await user.click(within(within(await details()).getByRole("list", { name: "Open specs" })).getByRole("button", { name: "COV-1" }));
    expect(await within(await screen.findByRole("dialog")).findByRole("banner", { name: "Unit of work" })).toHaveTextContent("Unit COV-1");
    expect(router.state.location.search).toBe("?item=COV-1");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await user.click(within(await screen.findByRole("list", { name: "History" })).getByRole("button", { name: "COV-9" }));
    expect(await within(await screen.findByRole("dialog")).findByRole("banner", { name: "Unit of work" })).toHaveTextContent("Unit COV-9");
    unmount();
    open("/app/user/p/jam/books/help/p2/start?item=COV-4");
    expect(await within(await screen.findByRole("dialog")).findByRole("banner", { name: "Unit of work" })).toHaveTextContent("Unit COV-4");
  });

  it("keeps ?item= when an old path or a stale slug gives way to the page's route", async () => {
    serveDetails();
    const { router, unmount } = open("/app/user/p/jam/books/help/start?item=COV-2");
    await waitFor(() => expect(router.state.location.pathname + router.state.location.search).toBe("/app/user/p/jam/books/help/p2/start?item=COV-2"));
    expect(await within(await screen.findByRole("dialog")).findByRole("banner", { name: "Unit of work" })).toHaveTextContent("Unit COV-2");
    unmount();
    const again = open("/app/user/p/jam/books/help/p2/old-title?v=goal&item=COV-2#n7");
    await waitFor(() => expect(again.router.state.location.pathname + again.router.state.location.search + again.router.state.location.hash)
      .toBe("/app/user/p/jam/books/help/p2/start?v=goal&item=COV-2#n7"));
    expect(await within(await screen.findByRole("dialog")).findByRole("banner", { name: "Unit of work" })).toHaveTextContent("Unit COV-2");
  });

  it("stays open as a link in the table of contents moves the page", async () => {
    serveDetails();
    const user = userEvent.setup();
    const { router } = open("/app/user/p/jam/books/help/p2/start?item=COV-2");
    await within(await screen.findByRole("dialog")).findByRole("banner", { name: "Unit of work" });
    const toc = within(screen.getByRole("navigation", { name: "Pages" }));
    expect(toc.getByRole("link", { name: "Books" })).toHaveAttribute("href", "/app/user/p/jam/books/help/p3/books?item=COV-2");
    await user.click(toc.getByRole("link", { name: "Books" }));
    await waitFor(() => expect(router.state.location.pathname + router.state.location.search).toBe("/app/user/p/jam/books/help/p3/books?item=COV-2"));
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });
});
