import { afterEach, describe, expect, it } from "vitest";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { http, HttpResponse } from "msw";
import { useEffect, useMemo, useState } from "react";
import { createMemoryRouter, RouterProvider } from "react-router";
import type { StatusView } from "../api/types";
import { BootContext } from "../BootContext";
import { TabContext, type TabParams } from "../dock/tab";
import { boot } from "../test/render";
import { server } from "../test/server";
import { theme } from "../theme";
import { treePages, treeView } from "./tree/fixtures";
import { serveTree } from "./tree/serve";
import { bookAt, bookRoute, DetailsPart, isTabsRoute, PagePart, TocPart } from "./parts";

// Tab stands in for a book tab's inner dock: the three parts side by side,
// under the tab's params, which setParams merges into as the stage's does.
// seen.params is the tab's params as they are now, for the test to read.
const seen: { params: TabParams } = { params: { kind: "book", param: "" } };
function Tab({ param, initial, peek = false }: { param: string; initial: Record<string, unknown>; peek?: boolean }) {
  const [p, setP] = useState<TabParams>({ kind: "book", param, pinned: true, ...initial });
  useEffect(() => { seen.params = p; });
  const tab = useMemo(() => ({
    params: p,
    setParams: (patch: Record<string, unknown>) => setP((old) => {
      const next: TabParams = { ...old, ...patch };
      for (const [k, v] of Object.entries(patch)) if (v === undefined) delete next[k];
      return next;
    }),
  }), [p]);
  return (
    <TabContext.Provider value={tab}>
      <section aria-label="Contents"><TocPart kind="book" param={param} peek={peek} /></section>
      <section aria-label="Page"><PagePart kind="book" param={param} peek={peek} /></section>
      <section aria-label="Details"><DetailsPart kind="book" param={param} peek={peek} /></section>
    </TabContext.Provider>
  );
}

const draw = (param: string, initial: Record<string, unknown> = {}, at = "/app/user/p/jam/books/help", peek = false) => {
  const router = createMemoryRouter([{ path: "*", element: <Tab param={param} initial={initial} peek={peek} /> }], { initialEntries: [at] });
  render(
    <MantineProvider theme={theme} env="test">
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <BootContext.Provider value={boot}>
          <RouterProvider router={router} />
        </BootContext.Provider>
      </QueryClientProvider>
    </MantineProvider>,
  );
  return router;
};
const part = (name: string) => within(screen.getByRole("region", { name }));
const details = async () => within(await part("Details").findByRole("complementary", { name: "Page details" }));
const at = (router: ReturnType<typeof draw>) => router.state.location.pathname + router.state.location.search;

// withFront is p3 on Next with front matter, which tells its details apart.
const withFront = { ...treePages["p3?v=next"]!, page: { ...treePages["p3?v=next"]!.page, front: [{ key: "summary", value: "About books" }] } };

// serveMap answers a status view whose map's district "usage" covers p3, and
// whose unit COV-2 names it.
function serveMap() {
  serveTree({ pages: { ...treePages, "p3?v=next": withFront } });
  const help = treeView.books[0]!;
  const district = (id: string, name: string, pages: string[]) => ({ id, name, at: [0, 0], size: [1, 1], height: 1, outside: false, teams: [], pages });
  const t = { identifier: "COV-2", title: "Unit COV-2", url: "", state: "todo", status: "ready", district: "usage", specUrl: "", changes: [],
    labels: [], owner: "", lane: "", waitsOn: [], blockers: [], pages: [{ id: "p3", title: "Books", url: "" }] };
  const status = { project: "jam", mapMissing: false, fetched: "2026-12-21T10:00:00Z", outside: [], agents: [], tickets: [t],
    map: { title: "Jam", links: [], districts: [district("usage", "Usage lot", ["p3"])] } } as unknown as StatusView;
  server.use(http.get("/app/user/api/projects/jam/status", () => HttpResponse.json(status)));
  return help;
}

afterEach(() => localStorage.clear());

describe("a book tab's parts", () => {
  it("each draws one piece of the Books view", async () => {
    serveTree();
    draw("jam/help", { page: "p2/start" });
    expect(await part("Contents").findByRole("navigation", { name: "Pages" })).toBeInTheDocument();
    expect(part("Contents").queryByText("Old words.")).toBeNull();
    expect(await part("Page").findByText("Old words.")).toBeInTheDocument();
    expect(part("Page").queryByRole("navigation", { name: "Pages" })).toBeNull();
    expect(part("Page").queryByRole("complementary", { name: "Page details" })).toBeNull();
    expect(part("Page").queryByRole("link", { name: "Open in Books" })).toBeNull();
    const d = await details();
    expect(await d.findByText("No spec has landed on this page.")).toBeInTheDocument();
    expect(part("Details").queryByText("Old words.")).toBeNull();
    expect(part("Details").queryByRole("navigation", { name: "Pages" })).toBeNull();
  });

  it("follow one location: a click in the contents shows the page and its details, and the address follows", async () => {
    serveMap();
    const user = userEvent.setup();
    const router = draw("jam/help", { page: "p2/start" }, "/app/user/p/jam/books/help/p2/start?item=COV-7");
    await part("Page").findByText("Old words.");
    await user.click(within(await part("Contents").findByRole("navigation", { name: "Pages" })).getByRole("link", { name: "Books" }));
    expect(await part("Page").findByText("About books.")).toBeInTheDocument();
    expect(await (await details()).findByText("summary: About books")).toBeInTheDocument();
    expect(seen.params).toMatchObject({ page: "p3/books" });
    expect(seen.params.spec).toBeUndefined();
    // The address is the tab's route, and the floating work item stays open.
    expect(at(router)).toBe("/app/user/p/jam/books/help/p3/books?item=COV-7");
    await user.click(part("Page").getByRole("radio", { name: "Goal" }));
    await waitFor(() => expect(seen.params).toMatchObject({ page: "p3/books", spec: "goal" }));
  });

  it("go to a page given by its id alone, and to the book's start page with no page", async () => {
    serveTree();
    draw("jam/help", { page: "p3" });
    expect(await part("Page").findByText("About books.")).toBeInTheDocument();
    await waitFor(() => expect(seen.params.page).toBe("p3/books"));
  });

  it("open another book by its route, which opens its own tab", async () => {
    serveTree();
    const user = userEvent.setup();
    const router = draw("jam/help", { page: "p2/start" });
    await part("Page").findByText("Old words.");
    await user.selectOptions(part("Contents").getByRole("combobox", { name: "Book" }), "architecture");
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/p/jam/books/architecture"));
    expect(seen.params.page).toBe("p2/start");
  });

  it("link the district to the map tab at that district, and a unit or a spec to the floating work item", async () => {
    serveMap();
    const user = userEvent.setup();
    const router = draw("jam/help", { page: "p3/books" });
    const d = await details();
    await user.click(await d.findByRole("button", { name: "COV-2" }));
    expect(at(router)).toBe("/app/user/p/jam/books/help/p3/books?item=COV-2");
    await user.click(d.getByRole("link", { name: "Usage lot" }));
    expect(at(router)).toBe("/app/user/p/jam/status?district=usage");
    expect(seen.params.page).toBe("p3/books");
  });

  it("open an open spec from the details in the floating work item, in the version shown", async () => {
    serveTree();
    const user = userEvent.setup();
    const router = draw("jam/help", { page: "p2/start", spec: "goal" });
    const d = await details();
    await user.click(within(d.getByRole("list", { name: "Open specs" })).getByRole("button", { name: "COV-1" }));
    expect(at(router)).toBe("/app/user/p/jam/books/help/p2/start?v=goal&item=COV-1");
  });

  it("leave the address alone while the tab is behind another, and still follow their own rewrite", async () => {
    serveTree();
    const router = draw("jam/help", { page: "p3/stale" }, "/app/user/p/jam/status");
    expect(await part("Page").findByText("About books.")).toBeInTheDocument();
    await waitFor(() => expect(seen.params.page).toBe("p3/books"));
    expect(at(router)).toBe("/app/user/p/jam/status");
  });

  it("open a page that turns out to be in another book in that book's tab, and go back to their book's start", async () => {
    serveTree();
    const router = draw("jam/help", { book: "-", page: "p4" }, "/app/user/p/jam/books/-/p4");
    await waitFor(() => expect(at(router)).toBe("/app/user/p/jam/books/architecture/p4/overview"));
    expect(router.state.historyAction).toBe("REPLACE");
    expect(await part("Page").findByText("Old words.")).toBeInTheDocument();
    expect(seen.params.book).toBeUndefined();
    expect(seen.params.page).toBeUndefined();
  });

  it("go back to their book's start behind another tab, leaving the address alone", async () => {
    serveTree();
    const router = draw("jam/help", { book: "-", page: "p4" }, "/app/user/p/jam/status");
    expect(await part("Page").findByText("Old words.")).toBeInTheDocument();
    expect(at(router)).toBe("/app/user/p/jam/status");
  });

  it("of no book leave the address alone while another book's tab is in front", async () => {
    serveTree();
    const user = userEvent.setup();
    const router = draw("jam", { book: "help", page: "p2/start" }, "/app/user/p/jam/books/architecture/p4/overview");
    await part("Page").findByText("Old words.");
    await user.click(within(await part("Contents").findByRole("navigation", { name: "Pages" })).getByRole("link", { name: "Books" }));
    expect(await part("Page").findByText("About books.")).toBeInTheDocument();
    expect(seen.params).toMatchObject({ book: "help", page: "p3/books" });
    expect(at(router)).toBe("/app/user/p/jam/books/architecture/p4/overview");
  });

  it("of no book move the address while their own book's route is in front", async () => {
    serveTree();
    const user = userEvent.setup();
    const router = draw("jam", { book: "help", page: "p2/start" }, "/app/user/p/jam/books/help/p2/start");
    await part("Page").findByText("Old words.");
    await user.click(within(await part("Contents").findByRole("navigation", { name: "Pages" })).getByRole("link", { name: "Books" }));
    expect(await part("Page").findByText("About books.")).toBeInTheDocument();
    expect(at(router)).toBe("/app/user/p/jam/books/help/p3/books");
  });

  it("in a peek, move without the address, and link a unit to its card on the map", async () => {
    serveMap();
    const user = userEvent.setup();
    const router = draw("jam/help", { page: "p2/start" }, "/app/user/p/jam/books/help/p2/start", true);
    await part("Page").findByText("Old words.");
    await user.click(within(await part("Contents").findByRole("navigation", { name: "Pages" })).getByRole("link", { name: "Books" }));
    expect(await part("Page").findByText("About books.")).toBeInTheDocument();
    expect(at(router)).toBe("/app/user/p/jam/books/help/p2/start");
    const d = await details();
    await user.click(await d.findByRole("link", { name: "COV-2" }));
    expect(at(router)).toBe("/app/user/p/jam/status?ticket=COV-2");
  });
});

describe("a book tab's routes", () => {
  it("set the tab's param and its location", () => {
    expect(bookAt("/app/user/p/jam/books/help/p2/start", "?v=COV-1&item=COV-2", "#n3"))
      .toEqual({ param: "jam/help", params: { page: "p2/start", spec: "COV-1", hash: "#n3" } });
    expect(bookAt("/app/user/p/jam/books/help")).toEqual({ param: "jam/help", params: {} });
    expect(bookAt("/app/user/p/jam/books")).toEqual({ param: "jam", params: {} });
    expect(bookAt("/app/user/p/jam/books/-/p2")).toEqual({ param: "jam", params: { book: "-", page: "p2" } });
    expect(bookAt("/app/user/p/jam/status")).toBeNull();
    expect(bookAt("/app/user/work/COV-1")).toBeNull();
  });

  it("are the tab's own: its book's, or for a tab of no book, the book it shows", () => {
    expect(isTabsRoute("jam/help", {}, "/app/user/p/jam/books/help/p2/start")).toBe(true);
    expect(isTabsRoute("jam/help", {}, "/app/user/p/jam/books/architecture")).toBe(false);
    expect(isTabsRoute("jam", { book: "help" }, "/app/user/p/jam/books/help/p2/start")).toBe(true);
    expect(isTabsRoute("jam", { book: "help" }, "/app/user/p/jam/books/architecture/p4")).toBe(false);
    expect(isTabsRoute("jam", { book: "help" }, "/app/user/p/jam/books")).toBe(false);
    expect(isTabsRoute("jam", {}, "/app/user/p/jam/books")).toBe(true);
    expect(isTabsRoute("jam", { book: "-", page: "p2" }, "/app/user/p/jam/books/-/p2")).toBe(true);
    expect(isTabsRoute("jam", { book: "help" }, "/app/user/p/other/books/help")).toBe(false);
    expect(isTabsRoute("jam", { book: "help" }, "/app/user/p/jam/status")).toBe(false);
  });

  it("are the tab's route again", () => {
    expect(bookRoute("jam/help", { page: "p2/start", spec: "COV-1", hash: "#n3" })).toBe("/app/user/p/jam/books/help/p2/start?v=COV-1#n3");
    expect(bookRoute("jam/help", {})).toBe("/app/user/p/jam/books/help");
    expect(bookRoute("jam", { book: "-", page: "p2" })).toBe("/app/user/p/jam/books/-/p2");
    expect(bookRoute("jam", {})).toBe("/app/user/p/jam/books");
  });
});
