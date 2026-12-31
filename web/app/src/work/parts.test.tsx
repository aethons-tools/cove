import { beforeEach, describe, expect, it } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { createMemoryRouter, RouterProvider } from "react-router";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { boot } from "../test/render";
import { BootContext } from "../BootContext";
import { theme } from "../theme";
import type { BookRequestEdit, Conversation, WorkUnit } from "../api/types";
import { treeView } from "../books/tree/fixtures";
import { serveTree } from "../books/tree/serve";
import { Stage, StageProvider, useStage, type StageValue } from "../dock/Stage";
import { PEEK } from "../dock/open";
import { itemFloat, withItem, withoutItem } from "./float";

// jsdom has no scrollIntoView, which a Select's dropdown calls.
Element.prototype.scrollIntoView ??= () => {};

const unit = (key: string, over: Partial<WorkUnit> = {}): WorkUnit => ({
  id: `wrk_${key}`, key, title: `Title of ${key}`, url: "", log: `chn_${key}`, project: "jam", state: "", status: "in-progress", gone: "", seq: 1,
  body: "", own: true, priority: 0, labels: [], owner: "", lane: "", blockers: [], children: [], workers: [], pullRequests: [],
  pages: [{ id: "p3", title: "Books", url: "" }],
  spec: { id: "COV-1", title: "Say more", state: "building", version: 3, url: "", changes: [
    { page: "p2", node: "n3", kind: "changed", line: "reworded" },
    { page: "p9", kind: "new-page", line: "new page" },
  ] },
  ...over,
});
const log = (key: string): Conversation => ({
  channelId: `chn_${key}`, label: key, kind: "work", project: "jam", phase: "live", needsYou: false, sendTo: `chn_${key}`, finished: "",
  messages: [], lastSeq: 0, earlier: false, sessionIds: [], sessions: [],
  canJoin: true, canLeave: false, callIn: [], openAsks: [], session: "", newBoard: false,
});

// serve answers the books of jam (serveTree, view) and the units, each as
// units has it, else unit(key).
function serve(units: Record<string, WorkUnit> = {}, view = treeView) {
  serveTree({ view });
  server.use(
    http.get("/app/user/api/work/:key", ({ params }) => HttpResponse.json(units[String(params.key)] ?? unit(String(params.key)))),
    http.get("/app/user/api/conversations/:c", ({ params }) => HttpResponse.json({ ...log(String(params.c).replace(/^chn_/, "")), lastSeq: 5 })),
    http.get("/app/user/api/conversations/:c/presence", () => HttpResponse.json({ sessions: [] })),
    http.post("/app/user/api/conversations/:c/read", ({ params }) => {
      reads.push(String(params.c));
      return new HttpResponse(null, { status: 204 });
    }),
  );
}

let reads: string[] = [];
// marksRead is whether a visibility change (the page shown again) marks
// channel read now: a conversation that isn't seen doesn't.
async function marksRead(channel: string) {
  reads = [];
  act(() => { document.dispatchEvent(new Event("visibilitychange")); });
  await new Promise((r) => setTimeout(r, 50));
  return reads.includes(channel);
}

let stage: StageValue;
function Grab() {
  const s = useStage();
  useEffect(() => { stage = s; });
  return null;
}

// Floats stands in for the stage's float registry (COV-1178): float(key)
// draws the floating work item of key, and its close takes it away.
let float: (key: string | undefined) => void;
function Floats() {
  const [key, setKey] = useState<string>();
  useEffect(() => { float = setKey; }, []);
  return <div data-testid="floats">{key && <itemFloat.Float param={key} close={() => setKey(undefined)} />}</div>;
}

let client: QueryClient;
function mount(at = "/app/user/") {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([{
    path: "*",
    element: (
      <StageProvider home="jam">
        <Grab />
        <Floats />
        <div style={{ width: 1200, height: 800 }}><Stage /></div>
      </StageProvider>
    ),
  }], { initialEntries: [at] });
  render(
    <MantineProvider theme={theme} env="test">
      <QueryClientProvider client={client}>
        <BootContext.Provider value={{ ...boot, projects: ["jam"] }}>
          <RouterProvider router={router} />
        </BootContext.Provider>
      </QueryClientProvider>
    </MantineProvider>,
  );
  return router;
}

const ready = () => waitFor(() => expect(stage?.api).toBeTruthy());
const panel = (id: string) => {
  const p = stage.api!.getPanel(id);
  if (!p) throw new Error(`no panel ${id}`);
  return p.view.content.element;
};
// books is the books part of the work tab of key.
const books = (key: string) => {
  const el = panel(`work:${key}`).querySelector<HTMLElement>("section.wt-books");
  if (!el) throw new Error(`no books part in work:${key}`);
  return el;
};
// details is the details part of the work tab of key, and logOf the work
// log part of the tab or peek with id (each part's dock group is a region
// of its title too).
const details = (key: string) => {
  const el = panel(`work:${key}`).querySelector<HTMLElement>("section[aria-label='Details']");
  if (!el) throw new Error(`no details part in work:${key}`);
  return el;
};
const logOf = (id: string) => panel(id).querySelector<HTMLElement>("section[aria-label='Work log']");
// itemOf is the work item pane in the tab or peek with id.
const itemOf = (id: string) => panel(id).querySelector<HTMLElement>(".work-pane:has(header[aria-label='Unit of work'])");
const tocOf = (el: HTMLElement) => within(el).getByRole("navigation", { name: "Pages" });
const titles = (el: HTMLElement) => within(tocOf(el)).queryAllByRole("link").map((a) => a.textContent);

async function openWork(key: string) {
  await ready();
  act(() => stage.open("work", key));
  await waitFor(() => expect(books(key)).toBeInTheDocument());
}

beforeEach(() => { localStorage.clear(); reads = []; });

describe("a work tab's item part", () => {
  it("draws the work item pane without its work log, which is the log part, the log's actions kept in the item's header", async () => {
    serve();
    mount();
    await openWork("COV-1");
    const tab = within(panel("work:COV-1"));
    const head = await tab.findByRole("banner", { name: "Unit of work" });
    expect(head).toHaveTextContent("Title of COV-1");
    expect(await within(head).findByRole("button", { name: "Join" })).toBeInTheDocument();
    await waitFor(() => expect(logOf("work:COV-1")).not.toBeNull());
    expect(itemOf("work:COV-1")!.querySelector("section[aria-label='Work log']")).toBeNull();
    // The log part draws no header of its own.
    expect(within(logOf("work:COV-1")!).queryByRole("banner")).toBeNull();
    expect(within(logOf("work:COV-1")!).queryByRole("button", { name: "Join" })).toBeNull();
  });

  it("says so in the log part for a unit with no work log yet", async () => {
    serve({ "COV-1": unit("COV-1", { log: "" }) });
    mount();
    await openWork("COV-1");
    await waitFor(() => expect(logOf("work:COV-1")).not.toBeNull());
    expect(await within(logOf("work:COV-1")!).findByText("No work log yet.")).toBeInTheDocument();
  });

  it("shows a page its list of changes picks in the books part", async () => {
    serve({ "COV-1": unit("COV-1", { spec: { ...unit("COV-1").spec!, state: "applied" }, pages: [{ id: "p3", title: "Books", url: "" }] }) });
    const user = userEvent.setup();
    mount();
    await openWork("COV-1");
    expect(await within(books("COV-1")).findByText("About books.")).toBeInTheDocument();
    // Books's page, which no open spec changes, has its details in the details part.
    expect(await within(details("COV-1")).findByRole("complementary", { name: "Page details" })).toBeInTheDocument();
    expect(within(details("COV-1")).queryByRole("list", { name: "Open specs" })).toBeNull();
    const changes = await within(panel("work:COV-1")).findByRole("list", { name: "Spec changes" });
    await user.click(within(changes).getAllByRole("button")[0]!);
    expect(await within(books("COV-1")).findByText("Old words.")).toBeInTheDocument();
    expect(stage.api!.getPanel("work:COV-1")!.params).toMatchObject({ page: "p2", pick: 1 });
    // So do its details, with the spec that changes it.
    const specs = await within(details("COV-1")).findByRole("list", { name: "Open specs" });
    expect(within(specs).getByRole("button", { name: "COV-1" })).toBeInTheDocument();
  });

  it("shows the item with its log under it in a work peek", async () => {
    serve();
    mount();
    await ready();
    act(() => stage.open("work", "COV-1", "peek"));
    const peek = within(panel(PEEK));
    expect(await peek.findByRole("banner", { name: "Unit of work" })).toHaveTextContent("Title of COV-1");
    await waitFor(() => expect(logOf(PEEK)).not.toBeNull());
    expect(panel(PEEK).querySelector("section.wt-books")).toBeNull();
    expect(panel(PEEK).querySelector("section[aria-label='Details']")).toBeNull();
  });

  it("shows the item alone in a peek of a unit with no work log", async () => {
    serve({ "COV-1": unit("COV-1", { log: "" }) });
    mount();
    await ready();
    act(() => stage.open("work", "COV-1", "peek"));
    expect(await within(panel(PEEK)).findByRole("banner", { name: "Unit of work" })).toBeInTheDocument();
    await new Promise((r) => setTimeout(r, 200));
    expect(logOf(PEEK)).toBeNull();
    expect(within(panel(PEEK)).queryByText("No work log yet.")).toBeNull();
    // Nor does its + offer the log.
    await userEvent.setup().click(within(panel(PEEK)).getAllByRole("button", { name: "Open a part" })[0]!);
    expect(await screen.findByText("Every part is open")).toBeInTheDocument();
  });

  it("marks its work log read only while its tab is in front, and again when it comes back", async () => {
    serve();
    mount();
    await openWork("COV-1");
    await waitFor(() => expect(reads).toContain("chn_COV-1"));
    expect(await marksRead("chn_COV-1")).toBe(true);

    // Behind another tab, the log isn't seen.
    const other = stage.api!.getPanel("work:COV-1")!.group.panels.find((p) => p.id !== "work:COV-1")!;
    act(() => other.api.setActive());
    await waitFor(() => expect(stage.api!.getPanel("work:COV-1")!.api.isVisible).toBe(false));
    expect(await marksRead("chn_COV-1")).toBe(false);

    reads = [];
    act(() => stage.api!.getPanel("work:COV-1")!.api.setActive());
    await waitFor(() => expect(reads).toContain("chn_COV-1"));
  });
});

describe("a work tab's books part", () => {
  it("draws the spec's version with the pages it changes, and all of them while Affected pages only is off, on the route too", async () => {
    serve();
    const user = userEvent.setup();
    const router = mount("/app/user/work/COV-1");
    await openWork("COV-1");
    await waitFor(() => expect(titles(books("COV-1"))).toEqual(["Start", "New page"]));
    expect(await within(books("COV-1")).findByText("New words.")).toBeInTheDocument();
    await user.click(within(tocOf(books("COV-1"))).getByRole("link", { name: "Start" }));
    await waitFor(() => expect(within(books("COV-1")).getByRole("link", { name: "Open in Books" })).toHaveAttribute("href", "/app/user/p/jam/books/help/p2/start?v=COV-1"));

    await user.click(within(books("COV-1")).getByRole("checkbox", { name: "Affected pages only" }));
    await waitFor(() => expect(titles(books("COV-1"))).toEqual(["Start", "Books", "New page"]));
    expect(router.state.location.search).toBe("?books=all");
    expect(stage.api!.getPanel("work:COV-1")!.params).toMatchObject({ books: "all" });

    await user.click(within(books("COV-1")).getByRole("checkbox", { name: "Affected pages only" }));
    await waitFor(() => expect(titles(books("COV-1"))).toEqual(["Start", "New page"]));
    expect(router.state.location.search).toBe("");
  });

  it("opens with Affected pages only off on a route with ?books=all", async () => {
    serve();
    mount("/app/user/work/COV-1?books=all");
    await openWork("COV-1");
    await waitFor(() => expect(within(books("COV-1")).getByRole("checkbox", { name: "Affected pages only" })).not.toBeChecked());
    await waitFor(() => expect(titles(books("COV-1"))).toEqual(["Start", "Books", "New page"]));
  });

  it("draws a spec's version once the unit has an open spec, and the books as they are once it has none", async () => {
    let u = unit("COV-1", { spec: undefined });
    serve();
    server.use(http.get("/app/user/api/work/:key", () => HttpResponse.json(u)));
    mount();
    await openWork("COV-1");
    expect(await within(books("COV-1")).findByText("About books.")).toBeInTheDocument();
    // The pane's own rewrite of the page's route holds the place in the tab.
    await waitFor(() => expect(stage.api!.getPanel("work:COV-1")!.params?.at).toMatchObject({ book: "help", version: "next" }));
    expect(titles(books("COV-1"))).toEqual(["Books"]);

    u = unit("COV-1");
    await act(() => client.invalidateQueries({ queryKey: ["work", "COV-1"] }));
    await waitFor(() => expect(titles(books("COV-1"))).toEqual(["Start", "New page"]));
    expect(await within(books("COV-1")).findByText("New words.")).toBeInTheDocument();

    u = unit("COV-1", { spec: { ...unit("COV-1").spec!, state: "applied" } });
    await act(() => client.invalidateQueries({ queryKey: ["work", "COV-1"] }));
    await waitFor(() => expect(titles(books("COV-1"))).toEqual(["Books"]));
  });

  it("lists the unit's pages for a unit with no open spec", async () => {
    serve({ "COV-1": unit("COV-1", { spec: undefined }) });
    mount();
    await openWork("COV-1");
    expect(await within(books("COV-1")).findByText("About books.")).toBeInTheDocument();
    expect(titles(books("COV-1"))).toEqual(["Books"]);
  });

  it("opens a unit from the details in the floating work item, which Escape closes, not the tab", async () => {
    serve({ "COV-1": unit("COV-1", { spec: undefined, pages: [{ id: "p2", title: "Start", url: "" }] }) });
    const user = userEvent.setup();
    mount();
    await openWork("COV-1");
    const specs = await within(details("COV-1")).findByRole("list", { name: "Open specs" });
    await user.click(within(specs).getByRole("button", { name: "COV-1" }));
    await waitFor(() => expect(stage.api!.getPanel("item:COV-1")?.group.api.location.type).toBe("floating"));
    const w = within(panel("item:COV-1"));
    await user.click(await w.findByRole("banner", { name: "Unit of work" }));
    // The only work item dialog is the stage's float's, not the book pane's own.
    expect(screen.getAllByRole("dialog", { name: "COV-1" }).every((d) => d.contains(panel("item:COV-1")) || panel("item:COV-1").contains(d))).toBe(true);
    await user.keyboard("{Escape}");
    await waitFor(() => expect(stage.api!.getPanel("item:COV-1")).toBeUndefined());
    expect(stage.api!.getPanel("work:COV-1")).toBeDefined();
  });

  it("says so for a spec that changes no page", async () => {
    const view = structuredClone(treeView);
    view.requests[0]!.changes = [];
    view.requests[0]!.added = [];
    serve({}, view);
    mount();
    await openWork("COV-1");
    expect(await within(books("COV-1")).findByText("This spec changes no pages yet.")).toBeInTheDocument();
  });

  it("says so for a unit with no pages and no open spec", async () => {
    serve({ "COV-1": unit("COV-1", { spec: undefined, pages: [] }) });
    mount();
    await openWork("COV-1");
    expect(await within(books("COV-1")).findByText("No pages to show.")).toBeInTheDocument();
  });

  it("says so for a book with none of the pages", async () => {
    serve({ "COV-1": unit("COV-1", { spec: undefined, pages: [{ id: "p4", title: "Overview", url: "" }] }) });
    mount();
    await openWork("COV-1");
    expect(await within(books("COV-1")).findByText("The start.")).toBeInTheDocument();
    await userEvent.setup().selectOptions(within(books("COV-1")).getByRole("combobox", { name: "Book" }), "help");
    expect(await within(books("COV-1")).findByText("None of these pages are in this book.")).toBeInTheDocument();
  });
});

// specOf is the spec part of the work tab of key, and specPanelIn the spec
// panel in el.
const specOf = (key: string) => {
  const el = panel(`work:${key}`).querySelector<HTMLElement>("section[aria-label='Spec']");
  if (!el) throw new Error(`no spec part in work:${key}`);
  return el;
};
const specPanelIn = (el: HTMLElement) => within(el).queryByRole("complementary", { name: "Spec" });

describe("a work tab's spec part", () => {
  it("draws the spec panel, which the books part leaves out while the spec part is open, and draws again once it's closed", async () => {
    serve();
    mount();
    await openWork("COV-1");
    await waitFor(() => expect(specPanelIn(specOf("COV-1"))).toBeInTheDocument());
    expect(await within(books("COV-1")).findByText("New words.")).toBeInTheDocument();
    expect(specPanelIn(books("COV-1"))).toBeNull();

    // The spec part's tab's ×, in the inner dock.
    const tab = [...panel("work:COV-1").querySelectorAll<HTMLElement>(".dv-tab")].find((t) => t.querySelector(".dv-default-tab-content")?.textContent === "Spec");
    fireEvent.click(tab!.querySelector(".dv-default-tab-action")!);
    await waitFor(() => expect(panel("work:COV-1").querySelector("section[aria-label='Spec']")).toBeNull());
    await waitFor(() => expect(specPanelIn(books("COV-1"))).toBeInTheDocument());
  });

  it("edits the page in the books part with Edit, and saves it with Save", async () => {
    serve();
    const { posted } = serveTree();
    const user = userEvent.setup();
    mount();
    await openWork("COV-1");
    await user.click(await within(specOf("COV-1")).findByRole("button", { name: "Edit" }));
    // The editor is in the books part, its spec panel still in the spec part.
    await waitFor(() => expect(books("COV-1").querySelector(".book-editor-doc .ProseMirror")).toBeInTheDocument());
    expect(specPanelIn(books("COV-1"))).toBeNull();
    const cell = [...books("COV-1").querySelectorAll(".book-editor-doc td")].find((c) => c.textContent === "two")!;
    (books("COV-1").querySelector(".book-editor-doc .ProseMirror") as HTMLElement).focus();
    window.getSelection()!.setBaseAndExtent(cell.firstChild!, 0, cell.firstChild!, 0);
    act(() => { document.dispatchEvent(new Event("selectionchange")); });
    await user.click(within(books("COV-1")).getByRole("button", { name: "Add row after" }));
    const save = await waitFor(() => { const b = within(specOf("COV-1")).getByRole("button", { name: "Save" }); expect(b).toBeEnabled(); return b; });
    await user.click(save);
    await waitFor(() => expect(posted).toHaveLength(1));
    expect(posted[0]!.path).toBe("/COV-1/edit");
    expect((posted[0]!.body as BookRequestEdit).pages![0]).toMatchObject({ id: "p2", book: "help" });
    await waitFor(() => expect(books("COV-1").querySelector(".book-editor-doc")).toBeNull());
  });

  it("says so for a unit with no open spec", async () => {
    serve({ "COV-1": unit("COV-1", { spec: undefined }) });
    mount();
    await openWork("COV-1");
    expect(await within(specOf("COV-1")).findByText("This work item has no open spec.")).toBeInTheDocument();
  });
});

describe("the floating work item", () => {
  const BOOK = "/app/user/p/jam/books/help/p2/start";
  const win = () => within(screen.getByTestId("floats")).findByRole("dialog", { name: "COV-2" });
  const gone = () => waitFor(() => expect(within(screen.getByTestId("floats")).queryByRole("dialog")).toBeNull());

  it("is defined for the stage's float registry", () => {
    expect(itemFloat.id("COV-2")).toBe("item:COV-2");
    expect(itemFloat.title("COV-2")).toBe("COV-2");
    expect(itemFloat.search).toBe("item");
  });

  it("draws the work item pane with its work log, and keeps ?item= on the book's routes", async () => {
    serve();
    const router = mount(BOOK);
    await ready();
    act(() => float("COV-2"));
    const w = await win();
    expect(await within(w).findByRole("region", { name: "Work log" })).toBeInTheDocument();
    expect(within(w).queryByRole("link", { name: "Open in Work" })).toBeNull();
    await waitFor(() => expect(router.state.location.search).toBe("?item=COV-2"));

    // The book's own route drops it, and it comes back.
    await act(() => router.navigate("/app/user/p/jam/books/help/p3/books?v=COV-1"));
    await waitFor(() => expect(router.state.location.search).toBe("?v=COV-1&item=COV-2"));
  });

  it("opens the unit in a work tab with Open in tab, and closes", async () => {
    serve();
    const user = userEvent.setup();
    const router = mount(BOOK);
    await ready();
    act(() => float("COV-2"));
    await user.click(within(await win()).getByRole("button", { name: "Open in tab" }));
    await gone();
    await waitFor(() => expect(stage.api!.activePanel?.id).toBe("work:COV-2"));
    expect(router.state.location.search).toBe("");
  });

  it("closes with Close, taking ?item= off the route", async () => {
    serve();
    const user = userEvent.setup();
    const router = mount(BOOK);
    await ready();
    act(() => float("COV-2"));
    const w = await win();
    await waitFor(() => expect(router.state.location.search).toBe("?item=COV-2"));
    await user.click(within(w).getByRole("button", { name: "Close" }));
    await gone();
    expect(router.state.location.search).toBe("");
  });

  it("closes with Escape, but not while its status menu is open", async () => {
    serve();
    const user = userEvent.setup();
    mount(BOOK);
    await ready();
    act(() => float("COV-2"));
    const w = await win();
    await user.click(await within(w).findByRole("button", { name: /^Status:/ }));
    expect(await screen.findByRole("menu")).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
    expect(within(screen.getByTestId("floats")).getByRole("dialog", { name: "COV-2" })).toBeInTheDocument();

    await user.click(within(w).getByRole("banner", { name: "Unit of work" }));
    await user.keyboard("{Escape}");
    await gone();
  });

  it("takes the Escape that closes it, so an open peek stays", async () => {
    serve();
    const user = userEvent.setup();
    mount(BOOK);
    await ready();
    act(() => stage.open("work", "COV-1", "peek"));
    expect(await within(panel(PEEK)).findByRole("banner", { name: "Unit of work" })).toBeInTheDocument();
    act(() => float("COV-2"));
    await user.click(await within(await win()).findByRole("banner", { name: "Unit of work" }));
    await user.keyboard("{Escape}");
    await gone();
    expect(stage.api!.getPanel(PEEK)).toBeDefined();
  });

  it("leaves another unit's ?item= on the route", async () => {
    serve();
    const user = userEvent.setup();
    const router = mount(BOOK);
    await ready();
    act(() => float("COV-2"));
    const w = await win();
    await waitFor(() => expect(router.state.location.search).toBe("?item=COV-2"));
    await act(() => router.navigate(`${BOOK}?item=COV-3`));
    await new Promise((r) => setTimeout(r, 50));
    expect(router.state.location.search).toBe("?item=COV-3");
    await user.click(within(w).getByRole("button", { name: "Close" }));
    await gone();
    expect(router.state.location.search).toBe("?item=COV-3");
  });

  it("puts ?item= on a book's route only, and takes only its own off", () => {
    expect(withItem("/app/user/p/jam/books/help/p2/start?v=COV-1#n3", "COV-2")).toBe("/app/user/p/jam/books/help/p2/start?v=COV-1&item=COV-2#n3");
    expect(withItem("/app/user/p/jam/books?item=COV-2", "COV-2")).toBe("/app/user/p/jam/books?item=COV-2");
    expect(withItem("/app/user/p/jam/books?item=COV-3", "COV-2")).toBe("/app/user/p/jam/books?item=COV-3");
    expect(withoutItem("/app/user/p/jam/books?item=COV-2", "COV-2")).toBe("/app/user/p/jam/books");
    expect(withoutItem("/app/user/p/jam/books?item=COV-3", "COV-2")).toBe("/app/user/p/jam/books?item=COV-3");
    expect(withItem("/app/user/work/COV-1", "COV-2")).toBe("/app/user/work/COV-1");
    expect(withItem("/app/user/p/jam/status", "COV-2")).toBe("/app/user/p/jam/status");
  });
});
