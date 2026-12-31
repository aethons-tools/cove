import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";
import { LocalSelectionTransfer, PanelTransfer, type DockviewApi } from "dockview-react";
import { Inner, type InnerProps } from "./Inner";
import { kindLayoutKey, saveAt } from "./layout";
import { theme } from "../theme";
import { BootContext } from "../BootContext";
import { boot } from "../test/render";

// The work tab's parts as placeholders: these tests are the stage's, not
// the parts' (src/work/parts.test.tsx).
vi.mock("../work/parts", () => ({
  ItemPart: ({ param }: { param: string }) => <div className="dock-stub">Item · {param}</div>,
  BooksPart: ({ param }: { param: string }) => <div className="dock-stub">Books · {param}</div>,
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
    expect(ids()).toEqual(["books", "item"]);
    expect(api.getPanel("books")!.group).not.toBe(api.getPanel("item")!.group);
    expect(await screen.findByText("Item · COV-1")).toBeInTheDocument();
    expect(document.querySelector(".jam-inner")?.closest(".dockview-theme-jam")).toBeInTheDocument();
  });

  it("puts a conversation's session parts in one group on its right, session-status under it", async () => {
    mount({ kind: "conversation", param: "chn_a" });
    await waitFor(() => expect(api).toBeDefined());
    expect(ids()).toEqual(["artifacts", "conversation", "previews", "session-status", "thinking"]);
    const g = api.getPanel("thinking")!.group;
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
    await user.click(screen.getByRole("button", { name: "Open a part" }));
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
    expect(Object.keys(JSON.parse(localStorage.getItem(kindLayoutKey("work"))!).layout.panels)).toEqual(["item"]);
    first.unmount();
    mount({ kind: "work", param: "COV-2" });
    await waitFor(() => expect(api.getPanel("item")).toBeDefined());
    expect(ids()).toEqual(["item"]);
    expect(await screen.findByText("Item · COV-2")).toBeInTheDocument();
  });

  it("keeps + when every part is closed, and doesn't save the empty arrangement", async () => {
    const user = userEvent.setup();
    mount({ kind: "work", param: "COV-1" });
    await waitFor(() => expect(api).toBeDefined());
    act(() => api.getPanel("books")!.api.close());
    act(() => api.getPanel("item")!.api.close());
    await new Promise((r) => setTimeout(r, 700));
    expect(ids()).toEqual([]);
    expect(localStorage.getItem(kindLayoutKey("work"))).toBeNull();
    await user.click(screen.getByRole("button", { name: "Open a part" }));
    await user.click(await screen.findByRole("menuitem", { name: "Books" }));
    expect(ids()).toEqual(["books"]);
  });

  it("lays out the default over a saved arrangement with no parts", async () => {
    saveAt(kindLayoutKey("work"), { grid: { root: { type: "branch", data: [] }, height: 1, width: 1, orientation: "HORIZONTAL" }, panels: {} } as never);
    mount({ kind: "work", param: "COV-1" });
    await waitFor(() => expect(api).toBeDefined());
    expect(ids()).toEqual(["books", "item"]);
  });

  it("falls back to the default on a bad saved arrangement", async () => {
    saveAt(kindLayoutKey("work"), { grid: "nope" } as never);
    mount({ kind: "work", param: "COV-1" });
    await waitFor(() => expect(api).toBeDefined());
    expect(ids()).toEqual(["books", "item"]);
  });

  it("shows a peek's parts only, offers only them, and saves nothing", async () => {
    const user = userEvent.setup();
    saveAt(kindLayoutKey("conversation"), { grid: "kept" } as never);
    const first = mount({ kind: "conversation", param: "chn_a", peek: true });
    await waitFor(() => expect(api).toBeDefined());
    expect(ids()).toEqual(["conversation"]);
    await user.click(screen.getByRole("button", { name: "Open a part" }));
    expect(await screen.findByText("Every part is open")).toBeInTheDocument();
    first.unmount();

    mount({ kind: "conversation", param: "chn_a", peek: true, session: true });
    await waitFor(() => expect(api.getPanel("session-status")).toBeDefined());
    expect(ids()).toEqual(["conversation", "session-status"]);
    act(() => api.getPanel("session-status")!.api.close());
    await new Promise((r) => setTimeout(r, 700));
    expect(JSON.parse(localStorage.getItem(kindLayoutKey("conversation"))!).layout).toEqual({ grid: "kept" });

    mount({ kind: "work", param: "COV-1", peek: true });
    await waitFor(() => expect(api.getPanel("item")).toBeDefined());
    expect(ids()).toEqual(["item"]);
  });
});
