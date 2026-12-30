import { beforeEach, describe, expect, it } from "vitest";
import { act, render, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useEffect } from "react";
import { MemoryRouter } from "react-router";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { boot } from "../test/render";
import { BootContext } from "../BootContext";
import { theme } from "../theme";
import type { Conversation, WorkTreeRow, WorkUnit } from "../api/types";
import { serveTree } from "../books/tree/serve";
import { Dock, DockProvider, useDock, type DockValue } from "../dock/Dock";

// jsdom has no scrollIntoView, which a Select's dropdown calls.
Element.prototype.scrollIntoView ??= () => {};

const row = (key: string): WorkTreeRow => ({
  key, project: "jam", title: `Title of ${key}`, status: "in-progress", priority: 0, lane: "", changed: "2026-12-01T00:00:00Z", unread: 0, needsYou: false,
});
const unit = (key: string): WorkUnit => ({
  id: `wrk_${key}`, key, title: `Title of ${key}`, url: "", log: `chn_${key}`, project: "jam", state: "", status: "in-progress", gone: "", seq: 1,
  body: "", own: false, priority: 0, labels: [], owner: "", lane: "", blockers: [], children: [], workers: [], pullRequests: [],
  pages: [{ id: "p3", title: "Books", url: "" }],
  spec: { id: key, title: "Say more", state: "building", version: 3, url: "", changes: [{ page: "p2", node: "n3", kind: "changed", line: "reworded" }] },
});
const log = (key: string): Conversation => ({
  channelId: `chn_${key}`, label: key, kind: "work", project: "jam", phase: "live", needsYou: false, sendTo: `chn_${key}`, finished: "",
  messages: [], lastSeq: 0, earlier: false, sessionIds: [], sessions: [],
  canJoin: true, canLeave: false, callIn: [], openAsks: [], session: "", newBoard: false,
});

function serve() {
  serveTree();
  server.use(
    http.get("/app/user/api/work", () => HttpResponse.json({ units: [row("COV-1"), row("COV-2")] })),
    http.get("/app/user/api/prefs/work-tree", () => HttpResponse.json({ group: "none", sort: "key" })),
    http.get("/app/user/api/work/:key", ({ params }) => HttpResponse.json(unit(String(params.key)))),
    http.get("/app/user/api/conversations/:c", ({ params }) => HttpResponse.json(log(String(params.c).replace(/^chn_/, "")))),
    http.get("/app/user/api/conversations/:c/presence", () => HttpResponse.json({ sessions: [] })),
    http.post("/app/user/api/conversations/:c/read", ({ params }) => {
      reads.push(String(params.c));
      return new HttpResponse(null, { status: 204 });
    }),
  );
}

let reads: string[] = [];

// withMessages serves each work log with a message, so it has something
// to mark read.
const withMessages = () => server.use(
  http.get("/app/user/api/conversations/chn_ops", () => HttpResponse.json({ ...log("ops"), kind: "room", label: "ops" })),
  http.get("/app/user/api/conversations/:c", ({ params }) => HttpResponse.json({ ...log(String(params.c).replace(/^chn_/, "")), lastSeq: 5 })),
);
// marksRead is whether a visibility change (the page shown again) marks
// channel read now: a conversation that isn't seen doesn't.
async function marksRead(channel: string) {
  reads = [];
  act(() => { document.dispatchEvent(new Event("visibilitychange")); });
  await new Promise((r) => setTimeout(r, 50));
  return reads.includes(channel);
}

let dock: DockValue;
function Grab() {
  const d = useDock();
  useEffect(() => { dock = d; });
  return null;
}

async function mount() {
  render(
    <MantineProvider theme={theme} env="test">
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <BootContext.Provider value={{ ...boot, projects: ["jam"] }}>
          <MemoryRouter initialEntries={["/app/user/work"]}>
            <DockProvider>
              <Grab />
              <div style={{ width: 1200, height: 800 }}><Dock /></div>
            </DockProvider>
          </MemoryRouter>
        </BootContext.Provider>
      </QueryClientProvider>
    </MantineProvider>,
  );
  await waitFor(() => expect(dock.api).not.toBeNull());
}

// panel is the element of the panel with id.
const panel = (id: string) => {
  const p = dock.api!.getPanel(id);
  if (!p) throw new Error(`no panel ${id}`);
  return p.view.content.element;
};

beforeEach(() => { localStorage.clear(); reads = []; });

describe("the Work tab's panels", () => {
  it("draws the work tree at the dock's left edge, the work item selected", async () => {
    serve();
    await mount();
    act(() => dock.open("work-tree"));
    const tree = await within(panel("work-tree")).findByRole("navigation", { name: "Work" });
    expect(await within(tree).findByRole("link", { name: /COV-2/ })).toBeInTheDocument();
    expect(dock.api!.getPanel("work-tree")!.group).toBe(dock.api!.getPanel("rail")!.group);
    act(() => dock.open("work-item", "COV-2"));
    await waitFor(() => expect(within(tree).getByRole("link", { name: /COV-2/ })).toHaveClass("on"));
  });

  it("draws the work item without its log, the log under it and the books beside it, following the item", async () => {
    serve();
    await mount();
    act(() => dock.open("work-item", "COV-1"));
    const item = panel("work-item");
    expect(await within(item).findByRole("banner", { name: "Unit of work" })).toHaveTextContent("Title of COV-1");
    expect(within(item).queryByRole("region", { name: "Work log" })).toBeNull();

    const logOf = () => within(panel("work-log")).findByRole("region", { name: "Work log" });
    expect(await within(await logOf()).findByText(/COV-1/)).toBeInTheDocument();
    expect(await within(await logOf()).findByRole("button", { name: "Join" })).toBeInTheDocument();
    const books = () => within(panel("work-books")).getByRole("region", { name: "Books" });
    await waitFor(() => expect(books()).toBeInTheDocument());
    // Closed with ×, not hidden.
    expect(within(books()).queryByRole("button", { name: "Hide" })).toBeNull();
    expect(within(books()).getByRole("checkbox", { name: "Affected pages only" })).toBeChecked();

    act(() => dock.open("work-item", "COV-2"));
    expect(await within(panel("work-item")).findByRole("banner", { name: "Unit of work" })).toHaveTextContent("Title of COV-2");
    await waitFor(async () => expect(within(await logOf()).getByText(/COV-2/)).toBeInTheDocument());
  });

  it("says what to open in a follower with no work item", async () => {
    serve();
    await mount();
    act(() => dock.open("work-log"));
    expect(await within(panel("work-log")).findByText("Open a work item to see its work log.")).toBeInTheDocument();
    act(() => dock.open("work-books"));
    expect(await within(panel("work-books")).findByText("Open a work item to see its books.")).toBeInTheDocument();
  });

  it("shows a page the item's list of changes picks in the books, opening them again if closed", async () => {
    serve();
    const user = userEvent.setup();
    await mount();
    act(() => dock.open("work-item", "COV-1"));
    const changes = await within(panel("work-item")).findByRole("list", { name: "Spec changes" });
    act(() => dock.api!.getPanel("work-books")!.api.close());
    await act(async () => {});
    expect(dock.api!.getPanel("work-books")).toBeUndefined();
    await user.click(within(changes).getAllByRole("button")[0]!);
    await waitFor(() => expect(dock.api!.getPanel("work-books")).toBeDefined());
    expect(within(panel("work-books")).getByRole("region", { name: "Books" })).toBeInTheDocument();
  });

  it("floats the work item dialog, with its log, docks it with ⧉, and closes it with Close", async () => {
    serve();
    const user = userEvent.setup();
    await mount();
    act(() => dock.open("books", "jam"));
    act(() => dock.open("item", "COV-1"));
    const p = () => dock.api!.getPanel("item:COV-1")!;
    expect(p().group.api.location.type).toBe("floating");
    const win = await within(panel("item:COV-1")).findByRole("dialog", { name: "COV-1" });
    expect(within(win).getByRole("link", { name: "Open in Work" })).toHaveAttribute("href", "/app/user/work/COV-1");
    expect(await within(win).findByRole("region", { name: "Work log" })).toBeInTheDocument();

    await user.click(within(p().group.element).getByRole("button", { name: "Dock" }));
    expect(p().group.api.location.type).toBe("grid");
    expect(p().group).toBe(dock.api!.getPanel("books:jam")!.group);

    await user.click(within(panel("item:COV-1")).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(dock.api!.getPanel("item:COV-1")).toBeUndefined());
  });

  it("marks the work log read only while it's in front of its group, and again when it comes back", async () => {
    serve();
    withMessages();
    await mount();
    act(() => dock.open("work-item", "COV-1"));
    await waitFor(() => expect(reads).toContain("chn_COV-1"));
    expect(await marksRead("chn_COV-1")).toBe(true);

    // Behind another tab, the log isn't seen.
    act(() => dock.open("conversation", "chn_ops", { group: dock.api!.getPanel("work-log")!.group }));
    await waitFor(() => expect(dock.api!.getPanel("work-log")!.api.isVisible).toBe(false));
    expect(await marksRead("chn_COV-1")).toBe(false);

    reads = [];
    act(() => dock.api!.getPanel("work-log")!.api.setActive());
    await waitFor(() => expect(reads).toContain("chn_COV-1"));
  });

  it("marks the item panel's log read only while it's in front of its group, and again when it comes back", async () => {
    serve();
    withMessages();
    const user = userEvent.setup();
    await mount();
    act(() => dock.open("books", "jam"));
    act(() => dock.open("item", "COV-1"));
    await waitFor(() => expect(reads).toContain("chn_COV-1"));
    const p = () => dock.api!.getPanel("item:COV-1")!;
    await user.click(within(p().group.element).getByRole("button", { name: "Dock" }));
    expect(p().group).toBe(dock.api!.getPanel("books:jam")!.group);

    // Behind the books panel, the item's log isn't seen.
    act(() => dock.api!.getPanel("books:jam")!.api.setActive());
    await waitFor(() => expect(p().api.isVisible).toBe(false));
    expect(await marksRead("chn_COV-1")).toBe(false);

    reads = [];
    act(() => p().api.setActive());
    await waitFor(() => expect(reads).toContain("chn_COV-1"));
  });
});
