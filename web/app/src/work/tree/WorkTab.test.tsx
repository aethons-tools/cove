import { afterEach, describe, expect, it } from "vitest";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { Notifications } from "@mantine/notifications";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryRouter, RouterProvider } from "react-router";
import { http, HttpResponse } from "msw";
import { server } from "../../test/server";
import { boot } from "../../test/render";
import { BootContext } from "../../BootContext";
import { theme } from "../../theme";
import type { WorkTreePrefs, WorkTreeRow, WorkUnit } from "../../api/types";
import { serveTree } from "../../books/tree/serve";
import { WorkTab } from "../../routes/Work";
import { STATUS } from "../../status/statuses";

// jsdom has no scrollIntoView, which a Select's dropdown calls.
Element.prototype.scrollIntoView ??= () => {};

const row = (key: string, more: Partial<WorkTreeRow> = {}): WorkTreeRow => ({
  key, project: "jam", title: `Title of ${key}`, status: "todo", priority: 0, lane: "", changed: "2026-12-01T00:00:00Z", unread: 0, needsYou: false, ...more,
});
const open = [
  row("COV-1", { status: "in-progress", mapStatus: "progress", needsYou: true, unread: 3 }),
  row("COV-2", { status: "in-progress", mapStatus: "progress", parent: { key: "COV-1", title: "", status: "" } }),
  row("COV-3", { status: "in-progress", mapStatus: "blocked", waitsOn: ["AET-7 (In Review)"], project: "acme", parent: { key: "COV-1", title: "", status: "" } }),
  row("COV-4", { status: "backlog" }),
];
const closed = [row("COV-9", { status: "done", mapStatus: "done" })];

const unit = (over: Partial<WorkUnit> = {}): WorkUnit => ({
  id: "wrk_cov1", key: "COV-1", title: "Title of COV-1", url: "", log: "", project: "jam", state: "", status: "in-progress", gone: "", seq: 1,
  body: "", own: true, priority: 0, labels: [], owner: "", lane: "", blockers: [], children: [], workers: [], pullRequests: [],
  pages: [{ id: "p3", title: "Books", url: "" }],
  spec: { id: "COV-1", title: "Say more", state: "building", version: 3, url: "", changes: [{ page: "p2", node: "n3", kind: "changed", line: "reworded" }] },
  ...over,
});

// serve answers the tree, its prefs, the books, and the unit; it records
// the tree's queries and the prefs saved.
function serve(opts: { prefs?: WorkTreePrefs; unit?: WorkUnit } = {}) {
  const asked: string[] = [];
  const saved: unknown[] = [];
  serveTree();
  server.use(
    http.get("/app/user/api/work", ({ request }) => {
      const q = new URL(request.url).searchParams;
      asked.push(q.toString());
      return HttpResponse.json({ units: q.get("closed") === "1" ? [...open, ...closed] : open });
    }),
    http.get("/app/user/api/prefs/work-tree", () => HttpResponse.json(opts.prefs ?? { group: "state", sort: "priority" })),
    http.put("/app/user/api/prefs/work-tree", async ({ request }) => {
      saved.push(await request.json());
      return new HttpResponse(null, { status: 204 });
    }),
    http.get("/app/user/api/work/:key", () => HttpResponse.json(opts.unit ?? unit())),
  );
  return { asked, saved };
}

function draw(path = "/app/user/work") {
  const router = createMemoryRouter([
    { path: "/app/user/work", element: <WorkTab /> },
    { path: "/app/user/work/:key", element: <WorkTab /> },
  ], { initialEntries: [path] });
  render(
    <MantineProvider theme={theme} env="test">
      <Notifications />
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <BootContext.Provider value={{ ...boot, projects: ["acme", "jam"] }}>
          <RouterProvider router={router} />
        </BootContext.Provider>
      </QueryClientProvider>
    </MantineProvider>,
  );
  return router;
}

const tree = () => screen.getByRole("navigation", { name: "Work" });
// shown waits for the tab, which loads lazily.
const shown = () => screen.findByRole("navigation", { name: "Work" });
const group = (name: string) => within(tree()).getByRole("region", { name });
const keys = (el: HTMLElement) => within(el).queryAllByRole("link").map((a) => a.querySelector(".id")?.textContent);

afterEach(() => localStorage.clear());

describe("the Work tab's tree", () => {
  it("groups by state as the map's lists do, children under their parent in the same group, with needs-you dots, unread counts, and what a blocked one waits on", async () => {
    const { asked } = serve();
    draw();
    await shown();
    await within(tree()).findByRole("region", { name: "In progress" });
    // The member's projects in scope, without the closed units.
    expect(asked[0]).toBe("project=acme&project=jam");
    expect(within(tree()).getAllByRole("region").map((r) => r.getAttribute("aria-label"))).toEqual(["Done", "In progress", "Blocked", "Needs planning", "Canceled"]);
    const prog = group("In progress");
    expect(keys(prog)).toEqual(["COV-1", "COV-2"]);
    // COV-2 is in the list under COV-1.
    const first = within(prog).getAllByRole("listitem")[0]!;
    expect(within(first).getByRole("link", { name: /COV-2/ })).toBeInTheDocument();
    const cov1 = within(prog).getByRole("link", { name: /COV-1/ });
    expect(within(cov1).getByRole("img", { name: "Needs you" })).toBeInTheDocument();
    expect(within(cov1).getByLabelText("3 unread")).toHaveTextContent("3");
    // A child in another group shows at the top of its own.
    expect(keys(group("Blocked"))).toEqual(["COV-3"]);
    expect(within(group("Blocked")).getByText("waits on AET-7 (In Review)").style.color).toBe(STATUS.blocked.text);
    // Needs planning starts folded.
    expect(within(group("Needs planning")).getByRole("button", { name: /Needs planning/ })).toHaveAttribute("aria-expanded", "false");
    expect(keys(group("Needs planning"))).toEqual([]);
  });

  it("groups by project once picked, and saves the grouping", async () => {
    const { saved } = serve();
    const user = userEvent.setup();
    draw();
    await shown();
    await within(tree()).findByRole("region", { name: "In progress" });
    await user.click(within(tree()).getByRole("combobox", { name: "Group" }));
    await user.click(await screen.findByRole("option", { name: "Project" }));
    await waitFor(() => expect(saved).toEqual([{ group: "project", sort: "priority" }]));
    expect(within(tree()).getAllByRole("region").map((r) => r.getAttribute("aria-label"))).toEqual(["acme", "jam"]);
  });

  it("takes the saved grouping and sorting", async () => {
    serve({ prefs: { group: "none", sort: "key" } });
    draw();
    await shown();
    await within(tree()).findByRole("link", { name: /COV-3/ });
    expect(within(tree()).queryAllByRole("region")).toEqual([]);
    expect(keys(tree())).toEqual(["COV-1", "COV-2", "COV-3", "COV-4"]);
  });

  it("folds Done, Needs planning, and Canceled, and asks for closed units when one is unfolded", async () => {
    const { asked } = serve();
    const user = userEvent.setup();
    draw();
    await shown();
    const done = await within(tree()).findByRole("region", { name: "Done" });
    const head = within(done).getByRole("button", { name: /Done/ });
    expect(head).toHaveAttribute("aria-expanded", "false");
    expect(head.querySelector("svg.tabler-icon-chevron-right")).toHaveAttribute("width", "1em");
    expect(keys(done)).toEqual([]);
    expect(asked.every((q) => !q.includes("closed"))).toBe(true);
    await user.click(head);
    await waitFor(() => expect(keys(group("Done"))).toEqual(["COV-9"]));
    expect(head.querySelector("svg.tabler-icon-chevron-down")).toBeInTheDocument();
    expect(asked.at(-1)).toBe("project=acme&project=jam&closed=1");
    // Folding another group hides its rows; the browser keeps it.
    await user.click(within(group("In progress")).getByRole("button", { name: /In progress/ }));
    expect(keys(group("In progress"))).toEqual([]);
    expect(JSON.parse(localStorage.getItem("jam-work-folds")!)).toEqual({ "state:done": false, "state:progress": true });
  });

  it("searches by key or title, closed units too", async () => {
    const { asked } = serve();
    const user = userEvent.setup();
    draw();
    await shown();
    await within(tree()).findByRole("region", { name: "In progress" });
    await user.type(within(tree()).getByRole("textbox", { name: "Search work" }), "cov-9");
    await waitFor(() => expect(keys(tree())).toEqual(["COV-9"]));
    expect(asked.at(-1)).toContain("closed=1");
  });

  it("opens a unit in the tab, with its work item pane", async () => {
    serve();
    const user = userEvent.setup();
    const router = draw();
    await shown();
    await user.click(await within(tree()).findByRole("link", { name: /COV-1/ }));
    expect(router.state.location.pathname).toBe("/app/user/work/COV-1");
    expect(await screen.findByRole("banner", { name: "Unit of work" })).toHaveTextContent("Title of COV-1");
    expect(within(tree()).getByRole("link", { name: /COV-1/ })).toHaveAttribute("aria-current", "page");
  });
});

// hideBooks is the books pane's own Hide, in its header (the page's split
// has one too).
const hideBooks = (books: HTMLElement) => within(books.querySelector("header")!).getByRole("button", { name: "Hide" });

describe("the Work tab's books pane", () => {
  const pages = () => within(screen.getByRole("navigation", { name: "Pages" })).getAllByRole("link").map((a) => a.textContent);

  it("lists only the pages the open spec changes, and all of them with ?books=all", async () => {
    serve();
    const user = userEvent.setup();
    const router = draw("/app/user/work/COV-1");
    const books = await screen.findByRole("region", { name: "Books" });
    await within(books).findByText("New words.");
    expect(pages()).toEqual(["Start", "New page"]);
    await user.click(within(books).getByRole("checkbox", { name: "Affected pages only" }));
    expect(router.state.location.search).toBe("?books=all");
    await waitFor(() => expect(pages().length).toBeGreaterThan(2));
    expect(within(books).getByRole("link", { name: "Open in Books" })).toHaveAttribute("href", expect.stringContaining("?v=COV-1"));
  });

  it("lists the pages the unit names when it has no open spec", async () => {
    serve({ unit: unit({ spec: undefined }) });
    draw("/app/user/work/COV-1");
    const books = await screen.findByRole("region", { name: "Books" });
    await within(books).findByText("About books.");
    expect(pages()).toEqual(["Books"]);
  });

  it("goes back to a page picked again from the item's changes, and unfolds to show it", async () => {
    serve();
    const user = userEvent.setup();
    draw("/app/user/work/COV-1");
    const books = await screen.findByRole("region", { name: "Books" });
    const openIn = () => within(screen.getByRole("region", { name: "Books" })).getByRole("link", { name: "Open in Books" });
    const change = async () => within(await screen.findByRole("list", { name: "Spec changes" })).getAllByRole("button")[0]!;
    await user.click(await change());
    await waitFor(() => expect(openIn()).toHaveAttribute("href", expect.stringContaining("/p2/")));
    await user.click(within(screen.getByRole("navigation", { name: "Pages" })).getByRole("link", { name: "New page" }));
    await waitFor(() => expect(openIn()).not.toHaveAttribute("href", expect.stringContaining("/p2/")));
    await user.click(await change());
    await waitFor(() => expect(openIn()).toHaveAttribute("href", expect.stringContaining("/p2/")));
    // Hidden, a pick shows the pane again.
    await user.click(hideBooks(books));
    expect(screen.getByRole("button", { name: "Show books" })).toBeInTheDocument();
    await user.click(await change());
    expect(await screen.findByRole("navigation", { name: "Pages" })).toBeInTheDocument();
    expect(localStorage.getItem("jam-hide:work-books")).toBe("false");
  });

  it("hides, and the browser keeps it hidden", async () => {
    serve();
    const user = userEvent.setup();
    draw("/app/user/work/COV-1");
    const books = await screen.findByRole("region", { name: "Books" });
    await user.click(hideBooks(books));
    expect(screen.queryByRole("navigation", { name: "Pages" })).toBeNull();
    expect(localStorage.getItem("jam-hide:work-books")).toBe("true");
    await user.click(screen.getByRole("button", { name: "Show books" }));
    expect(await screen.findByRole("navigation", { name: "Pages" })).toBeInTheDocument();
  });
});

describe("the Work tab's New work item…", () => {
  it("opens the New item form in a dialog, and Create opens the new unit in the tab", async () => {
    serve();
    const created: { project: string; body: unknown }[] = [];
    server.use(
      http.get("/app/user/api/projects/:p/work", () => HttpResponse.json({ items: [] })),
      http.post("/app/user/api/projects/:p/work", async ({ request, params }) => {
        created.push({ project: String(params.p), body: await request.json() });
        return HttpResponse.json(unit({ key: "COV-43", title: "Retry once", spec: undefined }), { status: 201 });
      }),
    );
    const user = userEvent.setup();
    const router = draw();
    await shown();
    await user.click(await within(tree()).findByRole("button", { name: "New work item…" }));
    const form = await screen.findByRole("dialog", { name: "New item" });
    // Two projects in scope: pick one.
    await user.click(within(form).getByRole("combobox", { name: "Project" }));
    await user.click(await screen.findByRole("option", { name: "jam" }));
    await user.type(within(form).getByRole("textbox", { name: "Title" }), "Retry once");
    await user.click(within(form).getByRole("button", { name: "Create" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/work/COV-43"));
    expect(created).toEqual([{ project: "jam", body: { title: "Retry once" } }]);
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "New item" })).toBeNull());
  });
});

describe("the Work tab on a narrow screen", () => {
  const narrow = () => {
    const was = window.matchMedia;
    window.matchMedia = ((query: string) => ({ ...was(query), matches: query === "(max-width: 900px)" })) as typeof window.matchMedia;
    return () => { window.matchMedia = was; };
  };

  it("is the unit alone, as the tabs Item and Books; a page from its changes shows Books", async () => {
    const restore = narrow();
    try {
      serve();
      const user = userEvent.setup();
      draw("/app/user/work/COV-1");
      expect(await screen.findByRole("tab", { name: "Item" })).toHaveAttribute("aria-selected", "true");
      expect(screen.getAllByRole("tab").map((t) => t.textContent)).toEqual(["Item", "Books"]);
      expect(screen.queryByRole("navigation", { name: "Work" })).toBeNull();
      const changes = await screen.findByRole("list", { name: "Spec changes" });
      await user.click(within(changes).getAllByRole("button")[0]!);
      expect(screen.getByRole("tab", { name: "Books" })).toHaveAttribute("aria-selected", "true");
      expect(await screen.findByText("New words.")).toBeInTheDocument();
    } finally {
      restore();
    }
  });

  it("with no unit, points at the drawer", async () => {
    const restore = narrow();
    try {
      serve();
      draw();
      expect(await screen.findByText("Open a work item from ☰.")).toBeInTheDocument();
      expect(screen.queryByRole("tab")).toBeNull();
    } finally {
      restore();
    }
  });
});
