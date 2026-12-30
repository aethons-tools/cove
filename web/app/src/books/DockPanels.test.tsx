import { beforeEach, describe, expect, it } from "vitest";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useEffect } from "react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { boot } from "../test/render";
import { BootContext } from "../BootContext";
import { theme } from "../theme";
import { Dock, DockProvider, useDock, type DockValue } from "../dock/Dock";
import { leaderOf } from "../dock/follow";
import { treePages, treeView } from "./tree/fixtures";
import { serveTree } from "./tree/serve";

let dock: DockValue;
function Grab() {
  const d = useDock();
  useEffect(() => { dock = d; });
  return null;
}

// mount draws the dock alone, on a route of its own.
const mount = () => {
  const router = createMemoryRouter([{
    path: "*",
    element: <DockProvider><Grab /><div style={{ width: 1200, height: 800 }}><Dock /></div></DockProvider>,
  }], { initialEntries: ["/app/user/"] });
  return { router, ...render(
    <MantineProvider theme={theme} env="test">
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <BootContext.Provider value={boot}>
          <RouterProvider router={router} />
        </BootContext.Provider>
      </QueryClientProvider>
    </MantineProvider>,
  ) };
};

const withFront = (value: string) => ({ ...treePages["p2?v=next"]!, page: { ...treePages["p2?v=next"]!.page, front: [{ key: "summary", value }] } });

// serve answers jam's books, whose start page's summary is "Jam start", and
// acme's, the same books with "Acme start".
function serve() {
  serveTree({ pages: { ...treePages, "p2?v=next": withFront("Jam start") } });
  server.use(
    http.get("/app/user/api/projects/acme/books", () => HttpResponse.json({ ...treeView, project: "acme" })),
    http.get("/app/user/api/projects/acme/books/pages/:id/history", () => HttpResponse.json({ specs: [] })),
    http.get("/app/user/api/projects/acme/books/pages/:id", ({ params }) => HttpResponse.json(params.id === "p2" ? withFront("Acme start") : treePages[`${String(params.id)}?v=next`])),
    http.get("/app/user/api/projects/acme/status", () => HttpResponse.json({ error: "no" }, { status: 404 })),
  );
}

const ids = () => dock.api!.panels.map((p) => p.id).sort();
const booksPanel = () => document.querySelector(".books-dock") as HTMLElement;
const detailsPanel = () => document.querySelector(".books-dock-details") as HTMLElement;
// details is the page details, in the page-details panel.
async function details() {
  const d = await screen.findByRole("complementary", { name: "Page details" });
  expect(d.closest(".books-dock-details")).not.toBeNull();
  return d;
}

beforeEach(() => localStorage.clear());

describe("the Books view's panels", () => {
  it("open a books panel at its location, with the page details in a panel below it", async () => {
    serve();
    const user = userEvent.setup();
    const { router } = mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("books", "jam", { at: "/app/user/p/jam/books/help/p3/books" }));
    expect(ids()).toEqual(["books:jam", "page-details", "rail", "session-info"]);
    await waitFor(() => expect(booksPanel()).not.toBeNull());
    expect(await within(booksPanel()).findByText("About books.")).toBeInTheDocument();
    expect(await details()).toBeInTheDocument();
    expect(within(booksPanel()).queryByRole("complementary", { name: "Page details" })).toBeNull();
    expect(dock.api!.getPanel("page-details")!.group).not.toBe(dock.api!.getPanel("books:jam")!.group);

    // A link in the panel moves it, and the address with it while it's active.
    await user.click(within(within(booksPanel()).getByRole("navigation", { name: "Pages" })).getByRole("link", { name: "Start" }));
    expect(await within(booksPanel()).findByText("Hello.")).toBeInTheDocument();
    expect(dock.api!.getPanel("books:jam")!.params).toMatchObject({ at: "/app/user/p/jam/books/help/p2/start" });
    expect(router.state.location.pathname).toBe("/app/user/p/jam/books/help/p2/start");
    expect(await within(await details()).findByText("summary: Jam start")).toBeInTheDocument();

    // open with another location moves it too.
    act(() => dock.open("books", "jam", { at: "/app/user/p/jam/books/architecture" }));
    expect(await within(booksPanel()).findByRole("link", { name: "Overview" })).toBeInTheDocument();

    // A spec in the details opens its work item in a floating item panel.
    act(() => dock.open("books", "jam", { at: "/app/user/p/jam/books/help/p2/start" }));
    await user.click(await within(await details()).findByRole("button", { name: "COV-1" }));
    expect(ids()).toContain("item:COV-1");
    expect(dock.api!.getPanel("item:COV-1")!.group.api.location.type).toBe("floating");
  });

  it("show the page details of the books panel that was active last", async () => {
    serve();
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("books", "jam", { at: "/app/user/p/jam/books/help/p2/start" }));
    expect(await within(await details()).findByText("summary: Jam start")).toBeInTheDocument();
    act(() => dock.open("books", "acme", { at: "/app/user/p/acme/books/help/p2/start" }));
    expect(await within(await details()).findByText("summary: Acme start")).toBeInTheDocument();
    expect(within(detailsPanel()).queryByText("summary: Jam start")).toBeNull();

    act(() => dock.open("books", "jam"));
    expect(await within(await details()).findByText("summary: Jam start")).toBeInTheDocument();
    expect(within(detailsPanel()).queryByText("summary: Acme start")).toBeNull();

    // With the leader closed, the details follow the books panel active before it.
    act(() => dock.api!.getPanel("books:jam")!.api.close());
    expect(await within(await details()).findByText("summary: Acme start")).toBeInTheDocument();
    act(() => dock.api!.getPanel("books:acme")!.api.close());
    expect(await within(detailsPanel()).findByText("Open a page in Books to see its details.")).toBeInTheDocument();
  });

  it("close the page details with ×, and reopen them from +", async () => {
    serve();
    const user = userEvent.setup();
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("books", "jam", { at: "/app/user/p/jam/books/help/p2/start" }));
    expect(await details()).toBeInTheDocument();

    const tab = [...document.querySelectorAll<HTMLElement>(".dv-tab")].find((t) => t.textContent?.includes("Page details"))!;
    await user.click(tab.querySelector<HTMLElement>(".dv-default-tab-action")!);
    await waitFor(() => expect(ids()).not.toContain("page-details"));
    expect(screen.queryByRole("complementary", { name: "Page details" })).toBeNull();
    expect(await within(booksPanel()).findByText("Hello.")).toBeInTheDocument();
    // The books route opens the panel again, but not the details the person closed.
    act(() => dock.open("books", "jam", { at: "/app/user/p/jam/books/help/p3/books" }));
    expect(ids()).not.toContain("page-details");

    await user.click(screen.getAllByRole("button", { name: "Open a panel" })[0]!);
    await user.click(await screen.findByRole("menuitem", { name: "Page details" }));
    expect(ids()).toContain("page-details");
    expect(await details()).toBeInTheDocument();
  });

  it("come back where they were with the saved layout", async () => {
    serve();
    const first = mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("books", "jam", { at: "/app/user/p/jam/books/help/p2/start" }));
    expect(await within(await details()).findByText("summary: Jam start")).toBeInTheDocument();
    first.unmount();

    mount();
    await waitFor(() => expect(dock.api?.getPanel("books:jam")).toBeTruthy());
    expect(await within(booksPanel()).findByText("Hello.")).toBeInTheDocument();
    expect(await within(await details()).findByText("summary: Jam start")).toBeInTheDocument();
  });

  it("follow the dock's leader of the page details after a reload", async () => {
    serve();
    const first = mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("books", "jam", { at: "/app/user/p/jam/books/help/p2/start" }));
    act(() => dock.open("books", "acme", { at: "/app/user/p/acme/books/help/p2/start" }));
    expect(await within(await details()).findByText("summary: Acme start")).toBeInTheDocument();
    first.unmount();

    mount();
    await waitFor(() => expect(dock.api?.getPanel("books:acme")).toBeTruthy());
    expect(leaderOf(dock.follow, "page-details")).toBe("books:acme");
    expect(await within(await details()).findByText("summary: Acme start")).toBeInTheDocument();
    // Activating the other books panel moves the details with the dock's leader.
    act(() => dock.api!.getPanel("books:jam")!.api.setActive());
    expect(leaderOf(dock.follow, "page-details")).toBe("books:jam");
    expect(await within(await details()).findByText("summary: Jam start")).toBeInTheDocument();
  });
});
