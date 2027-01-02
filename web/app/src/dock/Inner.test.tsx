import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";
import { LocalSelectionTransfer, PanelTransfer, type DockviewApi } from "dockview-react";
import { Inner, type InnerProps } from "./Inner";
import { floatAt, FLOATS_KEY, kindLayoutKey, saveAt } from "./layout";
import { theme } from "../theme";
import { BootContext } from "../BootContext";
import { boot } from "../test/render";

// The work tab's parts as placeholders: these tests are the stage's, not
// the parts' (src/work/parts.test.tsx).
vi.mock("../work/parts", () => ({
  ItemPart: ({ param }: { param: string }) => <div className="dock-stub">Item · {param}</div>,
  BooksPart: ({ param }: { param: string }) => <div className="dock-stub">Books · {param}</div>,
  LogPart: ({ param }: { param: string }) => <div className="dock-stub">Log · {param}</div>,
  WorkDetailsPart: ({ param }: { param: string }) => <div className="dock-stub">Details · {param}</div>,
  WorkSpecPart: ({ param }: { param: string }) => <div className="dock-stub">Spec · {param}</div>,
}));

let api: DockviewApi;
const mount = (props: Omit<InnerProps, "onReady">) => render(
  <MantineProvider theme={theme} env="test">
    {/* A conversation's parts fetch their data and read the location. */}
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <BootContext.Provider value={boot}>
        <MemoryRouter>
          <div style={{ width: 1000, height: 700 }}><Inner {...props} onReady={(a) => { api = a; }} /></div>
        </MemoryRouter>
      </BootContext.Provider>
    </QueryClientProvider>
  </MantineProvider>,
);
const ids = () => api.panels.map((p) => p.id).sort();

// columns is the inner dock's columns, left to right, each its groups'
// parts, top to bottom.
type Node = { type: "leaf"; data: { views: string[] } } | { type: "branch"; data: Node[] };
const views = (n: Node): string[] => (n.type === "leaf" ? n.data.views : n.data.flatMap(views));
const columns = () => (api.toJSON().grid.root as Node as { data: Node[] }).data.map(views);

// dragging says whether group takes a part dragged from the dock with id
// view (its drag data carries that dock's id).
const dragging = (view: string, group = api.groups[0]!) => {
  LocalSelectionTransfer.getInstance<PanelTransfer>().setData([new PanelTransfer(view, "x", "item")], PanelTransfer.prototype);
  return group.model.canDisplayContentOverlay(new Event("dragover") as DragEvent, "center");
};

beforeEach(() => {
  localStorage.clear();
  LocalSelectionTransfer.getInstance<PanelTransfer>().clearData(PanelTransfer.prototype);
});

describe("Inner", () => {
  it("lays out its kind's parts in the default arrangement", async () => {
    mount({ kind: "work", param: "COV-1" });
    await waitFor(() => expect(api).toBeDefined());
    expect(ids()).toEqual(["books", "details", "item", "log", "spec"]);
    // The log under the item, the details under the books on its right, and
    // the spec under the details.
    expect(columns()).toEqual([["item", "log"], ["books", "details", "spec"]]);
    expect(await screen.findByText("Item · COV-1")).toBeInTheDocument();
    expect(await screen.findByText("Log · COV-1")).toBeInTheDocument();
    expect(await screen.findByText("Details · COV-1")).toBeInTheDocument();
    expect(await screen.findByText("Spec · COV-1")).toBeInTheDocument();
    expect(document.querySelector(".jam-inner")?.closest(".dockview-theme-jam")).toBeInTheDocument();
  });

  it("puts a conversation's session parts in one group on its right, session-status under it", async () => {
    mount({ kind: "conversation", param: "chn_a" });
    await waitFor(() => expect(api).toBeDefined());
    expect(ids()).toEqual(["artifacts", "conversation", "previews", "session-status", "thinking", "timeline"]);
    const g = api.getPanel("thinking")!.group;
    expect(api.getPanel("timeline")!.group).toBe(g);
    expect(api.getPanel("previews")!.group).toBe(g);
    expect(api.getPanel("artifacts")!.group).toBe(g);
    expect(api.getPanel("session-status")!.group).not.toBe(g);
    expect(api.getPanel("session-status")!.group).not.toBe(api.getPanel("conversation")!.group);
  });

  it("opens a closed part from a group's +, and lists only what's closed", async () => {
    const user = userEvent.setup();
    mount({ kind: "work", param: "COV-1" });
    await waitFor(() => expect(api).toBeDefined());
    act(() => api.getPanel("books")!.api.close());
    const item = api.getPanel("item")!.group;
    await user.click(within(item.element).getByRole("button", { name: "Open a part" }));
    expect(screen.queryByRole("menuitem", { name: "Item" })).toBeNull();
    await user.click(await screen.findByRole("menuitem", { name: "Books" }));
    expect(api.getPanel("books")!.group).toBe(item);
  });

  it("takes no drag from another dock, so a part can't leave its tab", async () => {
    mount({ kind: "work", param: "COV-1" });
    await waitFor(() => expect(api).toBeDefined());
    expect(dragging(api.id)).toBe(true);
    expect(dragging("another-dock")).toBe(false);
  });

  it("saves its kind's arrangement, which a tab of the kind opened afterward takes", async () => {
    const first = mount({ kind: "work", param: "COV-1" });
    await waitFor(() => expect(api).toBeDefined());
    act(() => api.getPanel("books")!.api.close());
    await waitFor(() => expect(JSON.parse(localStorage.getItem(kindLayoutKey("work")) ?? "{}").v).toBe(2), { timeout: 2000 });
    expect(Object.keys(JSON.parse(localStorage.getItem(kindLayoutKey("work"))!).layout.panels).sort()).toEqual(["details", "item", "log", "spec"]);
    first.unmount();
    mount({ kind: "work", param: "COV-2" });
    await waitFor(() => expect(api.getPanel("item")).toBeDefined());
    expect(ids()).toEqual(["details", "item", "log", "spec"]);
    expect(await screen.findByText("Item · COV-2")).toBeInTheDocument();
  });

  it("keeps + when every part is closed, and doesn't save the empty arrangement", async () => {
    const user = userEvent.setup();
    mount({ kind: "work", param: "COV-1" });
    await waitFor(() => expect(api).toBeDefined());
    for (const p of ["books", "details", "item", "log", "spec"]) act(() => api.getPanel(p)!.api.close());
    await new Promise((r) => setTimeout(r, 700));
    expect(ids()).toEqual([]);
    expect(localStorage.getItem(kindLayoutKey("work"))).toBeNull();
    await user.click(screen.getAllByRole("button", { name: "Open a part" })[0]!);
    await user.click(await screen.findByRole("menuitem", { name: "Books" }));
    expect(ids()).toEqual(["books"]);
  });

  it("lays out the default over a saved arrangement with no parts", async () => {
    saveAt(kindLayoutKey("work"), { grid: { root: { type: "branch", data: [] }, height: 1, width: 1, orientation: "HORIZONTAL" }, panels: {} } as never);
    mount({ kind: "work", param: "COV-1" });
    await waitFor(() => expect(api).toBeDefined());
    expect(ids()).toEqual(["books", "details", "item", "log", "spec"]);
  });

  it("adds the parts a saved work arrangement predates, the log and the details, in their default places", async () => {
    // An arrangement saved before the work tab had a log and details: its
    // parts' params name no later parts.
    const first = mount({ kind: "work", param: "COV-1" });
    await waitFor(() => expect(api).toBeDefined());
    act(() => api.getPanel("log")!.api.close());
    act(() => api.getPanel("details")!.api.close());
    await waitFor(() => expect(Object.keys(JSON.parse(localStorage.getItem(kindLayoutKey("work")) ?? "{}").layout?.panels ?? {}).sort()).toEqual(["books", "item", "spec"]), { timeout: 2000 });
    first.unmount();
    const old = JSON.parse(localStorage.getItem(kindLayoutKey("work"))!) as { layout: { panels: Record<string, { params?: unknown }> } };
    for (const p of Object.values(old.layout.panels)) p.params = {};
    saveAt(kindLayoutKey("work"), old.layout as never);

    mount({ kind: "work", param: "COV-2" });
    await waitFor(() => expect(api.getPanel("log")).toBeDefined());
    expect(ids()).toEqual(["books", "details", "item", "log", "spec"]);
    expect(columns()).toEqual([["item", "log"], ["books", "details", "spec"]]);
  });

  it("adds Timeline to a session arrangement saved before it, in the pane's group", async () => {
    const first = mount({ kind: "session", param: "ses_1" });
    await waitFor(() => expect(api).toBeDefined());
    act(() => api.getPanel("timeline")!.api.close());
    await waitFor(() => expect(Object.keys(JSON.parse(localStorage.getItem(kindLayoutKey("session")) ?? "{}").layout?.panels ?? {})).not.toContain("timeline"), { timeout: 2000 });
    first.unmount();
    const old = JSON.parse(localStorage.getItem(kindLayoutKey("session"))!) as { layout: { panels: Record<string, { params?: unknown }> } };
    for (const p of Object.values(old.layout.panels)) p.params = {};
    saveAt(kindLayoutKey("session"), old.layout as never);

    mount({ kind: "session", param: "ses_2" });
    await waitFor(() => expect(api.getPanel("timeline")).toBeDefined());
    expect(api.getPanel("timeline")!.group).toBe(api.getPanel("thinking")!.group);
  });

  it("adds Timeline to a session arrangement saved before it with only Artifacts open, in Artifacts' group", async () => {
    const first = mount({ kind: "session", param: "ses_1" });
    await waitFor(() => expect(api).toBeDefined());
    for (const p of ["thinking", "previews", "timeline"]) act(() => api.getPanel(p)!.api.close());
    await waitFor(() => expect(Object.keys(JSON.parse(localStorage.getItem(kindLayoutKey("session")) ?? "{}").layout?.panels ?? {}).sort()).toEqual(["activity", "artifacts", "session-status"]), { timeout: 2000 });
    first.unmount();
    const old = JSON.parse(localStorage.getItem(kindLayoutKey("session"))!) as { layout: { panels: Record<string, { params?: unknown }> } };
    for (const p of Object.values(old.layout.panels)) p.params = {};
    saveAt(kindLayoutKey("session"), old.layout as never);

    mount({ kind: "session", param: "ses_2" });
    await waitFor(() => expect(api.getPanel("timeline")).toBeDefined());
    expect(api.getPanel("timeline")!.group).toBe(api.getPanel("artifacts")!.group);
    expect(api.getPanel("timeline")!.group).not.toBe(api.getPanel("activity")!.group);
  });

  it("keeps the log and the details closed once the person closed both", async () => {
    const first = mount({ kind: "work", param: "COV-1" });
    await waitFor(() => expect(api).toBeDefined());
    act(() => api.getPanel("log")!.api.close());
    act(() => api.getPanel("details")!.api.close());
    await waitFor(() => expect(Object.keys(JSON.parse(localStorage.getItem(kindLayoutKey("work")) ?? "{}").layout?.panels ?? {}).sort()).toEqual(["books", "item", "spec"]), { timeout: 2000 });
    first.unmount();

    mount({ kind: "work", param: "COV-2" });
    await waitFor(() => expect(api.getPanel("item")).toBeDefined());
    expect(ids()).toEqual(["books", "item", "spec"]);
  });

  it("keeps the log and the details closed once the person closed both in an arrangement saved before them", async () => {
    const first = mount({ kind: "work", param: "COV-1" });
    await waitFor(() => expect(api).toBeDefined());
    act(() => api.getPanel("log")!.api.close());
    act(() => api.getPanel("details")!.api.close());
    await waitFor(() => expect(Object.keys(JSON.parse(localStorage.getItem(kindLayoutKey("work")) ?? "{}").layout?.panels ?? {}).sort()).toEqual(["books", "item", "spec"]), { timeout: 2000 });
    first.unmount();
    // Saved before the log and the details: its parts' params name neither.
    const old = JSON.parse(localStorage.getItem(kindLayoutKey("work"))!) as { layout: { panels: Record<string, { params?: unknown }> } };
    for (const p of Object.values(old.layout.panels)) p.params = {};
    saveAt(kindLayoutKey("work"), old.layout as never);

    // Restored, it takes them; the person closes both, and they stay closed.
    const second = mount({ kind: "work", param: "COV-2" });
    await waitFor(() => expect(api.getPanel("log")).toBeDefined());
    expect(ids()).toEqual(["books", "details", "item", "log", "spec"]);
    act(() => api.getPanel("log")!.api.close());
    act(() => api.getPanel("details")!.api.close());
    await waitFor(() => expect(Object.keys(JSON.parse(localStorage.getItem(kindLayoutKey("work")) ?? "{}").layout?.panels ?? {}).sort()).toEqual(["books", "item", "spec"]), { timeout: 2000 });
    second.unmount();

    mount({ kind: "work", param: "COV-3" });
    await waitFor(() => expect(api.getPanel("item")).toBeDefined());
    expect(ids()).toEqual(["books", "item", "spec"]);
  });

  it("keeps the log closed in a saved work arrangement that has the details", async () => {
    const first = mount({ kind: "work", param: "COV-1" });
    await waitFor(() => expect(api).toBeDefined());
    act(() => api.getPanel("log")!.api.close());
    await waitFor(() => expect(Object.keys(JSON.parse(localStorage.getItem(kindLayoutKey("work")) ?? "{}").layout?.panels ?? {}).sort()).toEqual(["books", "details", "item", "spec"]), { timeout: 2000 });
    first.unmount();

    mount({ kind: "work", param: "COV-2" });
    await waitFor(() => expect(api.getPanel("item")).toBeDefined());
    expect(ids()).toEqual(["books", "details", "item", "spec"]);
  });

  it("adds the spec to a saved work arrangement from before it, under the details", async () => {
    const first = mount({ kind: "work", param: "COV-1" });
    await waitFor(() => expect(api).toBeDefined());
    act(() => api.getPanel("spec")!.api.close());
    await waitFor(() => expect(Object.keys(JSON.parse(localStorage.getItem(kindLayoutKey("work")) ?? "{}").layout?.panels ?? {}).sort()).toEqual(["books", "details", "item", "log"]), { timeout: 2000 });
    first.unmount();
    // Saved before the spec: its parts' params name the log and the details only.
    const old = JSON.parse(localStorage.getItem(kindLayoutKey("work"))!) as { layout: { panels: Record<string, { params?: unknown }> } };
    for (const p of Object.values(old.layout.panels)) p.params = { later: ["log", "details"] };
    saveAt(kindLayoutKey("work"), old.layout as never);

    const second = mount({ kind: "work", param: "COV-2" });
    await waitFor(() => expect(api.getPanel("spec")).toBeDefined());
    expect(columns()).toEqual([["item", "log"], ["books", "details", "spec"]]);
    // Closed again, it stays closed.
    act(() => api.getPanel("spec")!.api.close());
    await waitFor(() => expect(Object.keys(JSON.parse(localStorage.getItem(kindLayoutKey("work")) ?? "{}").layout?.panels ?? {}).sort()).toEqual(["books", "details", "item", "log"]), { timeout: 2000 });
    second.unmount();

    mount({ kind: "work", param: "COV-3" });
    await waitFor(() => expect(api.getPanel("item")).toBeDefined());
    expect(ids()).toEqual(["books", "details", "item", "log"]);
  });

  it("adds the spec under the books to a saved work arrangement from before it with the details closed", async () => {
    const first = mount({ kind: "work", param: "COV-1" });
    await waitFor(() => expect(api).toBeDefined());
    act(() => api.getPanel("details")!.api.close());
    act(() => api.getPanel("spec")!.api.close());
    await waitFor(() => expect(Object.keys(JSON.parse(localStorage.getItem(kindLayoutKey("work")) ?? "{}").layout?.panels ?? {}).sort()).toEqual(["books", "item", "log"]), { timeout: 2000 });
    first.unmount();
    const old = JSON.parse(localStorage.getItem(kindLayoutKey("work"))!) as { layout: { panels: Record<string, { params?: unknown }> } };
    for (const p of Object.values(old.layout.panels)) p.params = { later: ["log", "details"] };
    saveAt(kindLayoutKey("work"), old.layout as never);

    mount({ kind: "work", param: "COV-2" });
    await waitFor(() => expect(api.getPanel("spec")).toBeDefined());
    expect(columns()).toEqual([["item", "log"], ["books", "spec"]]);
  });

  it("falls back to the default on a bad saved arrangement", async () => {
    saveAt(kindLayoutKey("work"), { grid: "nope" } as never);
    mount({ kind: "work", param: "COV-1" });
    await waitFor(() => expect(api).toBeDefined());
    expect(ids()).toEqual(["books", "details", "item", "log", "spec"]);
  });

  it("shows a peek's parts only, offers only them, and saves no kind's arrangement", async () => {
    const user = userEvent.setup();
    saveAt(kindLayoutKey("conversation"), { grid: "kept" } as never);
    const first = mount({ kind: "conversation", param: "chn_a", peek: true });
    await waitFor(() => expect(api).toBeDefined());
    expect(ids()).toEqual(["conversation"]);
    await user.click(screen.getByRole("button", { name: "Open a part" }));
    expect(await screen.findByText("Every part is open")).toBeInTheDocument();
    first.unmount();

    // A work peek shows the item, with its log under it.
    saveAt(kindLayoutKey("work"), { grid: "kept" } as never);
    mount({ kind: "work", param: "COV-1", peek: true });
    await waitFor(() => expect(api.getPanel("item")).toBeDefined());
    expect(ids()).toEqual(["item", "log"]);
    expect(api.getPanel("log")!.group).not.toBe(api.getPanel("item")!.group);
    act(() => api.getPanel("log")!.api.close());
    await new Promise((r) => setTimeout(r, 700));
    expect(JSON.parse(localStorage.getItem(kindLayoutKey("conversation"))!).layout).toEqual({ grid: "kept" });
    expect(JSON.parse(localStorage.getItem(kindLayoutKey("work"))!).layout).toEqual({ grid: "kept" });
  });

  it("keeps a peek's arrangement for its thing", async () => {
    const first = mount({ kind: "work", param: "COV-1", peek: true });
    await waitFor(() => expect(api.getPanel("log")).toBeDefined());
    // The log moves beside the item, which is saved for COV-1 alone.
    act(() => api.getPanel("log")!.api.moveTo({ group: api.getPanel("item")!.group, position: "right" }));
    await waitFor(() => expect(floatAt("work:COV-1")?.layout).toBeDefined(), { timeout: 2000 });
    expect(Object.keys(floatAt("work:COV-1")!.layout!.panels).sort()).toEqual(["item", "log"]);
    expect(floatAt("work:COV-1")!.box).toBeUndefined();
    first.unmount();

    const again = mount({ kind: "work", param: "COV-1", peek: true });
    await waitFor(() => expect(api.getPanel("log")).toBeDefined());
    expect(columns()).toEqual([["item"], ["log"]]);
    again.unmount();

    // Another item's peek has its own: the default.
    mount({ kind: "work", param: "COV-2", peek: true });
    await waitFor(() => expect(api.getPanel("log")).toBeDefined());
    expect(columns()).toEqual([["item", "log"]]);
  });

  it("adds Timeline to a session peek saved before it, in the pane's group", async () => {
    const first = mount({ kind: "session", param: "ses_1", peek: true });
    await waitFor(() => expect(api.getPanel("timeline")).toBeDefined());
    act(() => api.getPanel("timeline")!.api.close());
    await waitFor(() => expect(Object.keys(floatAt("session:ses_1")?.layout?.panels ?? {})).toContain("thinking"), { timeout: 2000 });
    expect(Object.keys(floatAt("session:ses_1")!.layout!.panels)).not.toContain("timeline");
    first.unmount();
    const old = JSON.parse(localStorage.getItem(FLOATS_KEY)!) as { floats: Record<string, { layout: { panels: Record<string, { params?: unknown }> } }> };
    for (const p of Object.values(old.floats["session:ses_1"]!.layout.panels)) p.params = {};
    localStorage.setItem(FLOATS_KEY, JSON.stringify(old));

    const again = mount({ kind: "session", param: "ses_1", peek: true });
    await waitFor(() => expect(api.getPanel("timeline")).toBeDefined());
    expect(api.getPanel("timeline")!.group).toBe(api.getPanel("thinking")!.group);
    // Its parts now know Timeline, so closing it sticks.
    act(() => api.getPanel("timeline")!.api.close());
    await waitFor(() => expect(Object.values(floatAt("session:ses_1")!.layout!.panels).every((p) => (p.params as { later?: string[] } | undefined)?.later?.includes("timeline"))).toBe(true), { timeout: 2000 });
    await waitFor(() => expect(Object.keys(floatAt("session:ses_1")!.layout!.panels)).not.toContain("timeline"), { timeout: 2000 });
    again.unmount();
    mount({ kind: "session", param: "ses_1", peek: true });
    await waitFor(() => expect(api.getPanel("thinking")).toBeDefined());
    expect(api.getPanel("timeline")).toBeUndefined();
  });

  it("lays a peek out afresh on an unreadable saved value", async () => {
    localStorage.setItem(FLOATS_KEY, JSON.stringify({ v: 1, floats: { "work:COV-1": { layout: { grid: "nope" }, at: 1 } } }));
    mount({ kind: "work", param: "COV-1", peek: true });
    await waitFor(() => expect(api.getPanel("item")).toBeDefined());
    expect(ids()).toEqual(["item", "log"]);
  });
});
