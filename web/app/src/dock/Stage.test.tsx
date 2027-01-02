import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { StrictMode, useEffect, type ReactNode } from "react";
import { LocalSelectionTransfer, PanelTransfer } from "dockview-react";
import { http, HttpResponse } from "msw";
import { Stage, StageProvider, useStage, type StageValue } from "./Stage";
import { floatAt, FLOATS_KEY, kindLayoutKey, LAYOUT_KEY, saveAt, saveFloat } from "./layout";
import { PEEK } from "./open";
import { FLOAT_DEFS } from "./kinds";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryRouter, RouterProvider } from "react-router";
import { theme } from "../theme";
import { BootContext } from "../BootContext";
import { boot } from "../test/render";
import { serve } from "../status/serve";
import { server } from "../test/server";

// The work tab's parts as placeholders: these tests are the stage's, not
// the parts' (src/work/parts.test.tsx).
vi.mock("../work/parts", () => ({
  ItemPart: ({ param }: { param: string }) => <div className="dock-stub">Item · {param}</div>,
  BooksPart: ({ param }: { param: string }) => <div className="dock-stub">Books · {param}</div>,
  LogPart: ({ param }: { param: string }) => <div className="dock-stub">Log · {param}</div>,
  WorkDetailsPart: ({ param }: { param: string }) => <div className="dock-stub">Details · {param}</div>,
  WorkSpecPart: ({ param }: { param: string }) => <div className="dock-stub">Spec · {param}</div>,
}));

let stage: StageValue;
function Grab() {
  const s = useStage();
  useEffect(() => { stage = s; });
  return null;
}

// mount draws the stage under what its parts need: the bootstrap, the
// query client, and a router; under StrictMode when strict, as the dev
// server draws it.
const mount = (home = "jam", before?: ReactNode, strict = false) => {
  const router = createMemoryRouter([{
    path: "*",
    element: (
      <StageProvider home={home}>
        {before}
        <Grab />
        <div style={{ width: 1200, height: 800 }}><Stage /></div>
      </StageProvider>
    ),
  }], { initialEntries: ["/app/user/"] });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const app = (
    <MantineProvider theme={theme} env="test">
      <QueryClientProvider client={client}><BootContext value={boot}><RouterProvider router={router} /></BootContext></QueryClientProvider>
    </MantineProvider>
  );
  return render(strict ? <StrictMode>{app}</StrictMode> : app);
};

const api = () => stage.api!;
const ids = () => api().panels.map((p) => p.id).sort();
const tabOf = (id: string) => api().getPanel(id)!.view.tab.element;
const ready = () => waitFor(() => expect(stage?.api).toBeTruthy());

beforeEach(() => {
  serve();
  localStorage.clear();
  LocalSelectionTransfer.getInstance<PanelTransfer>().clearData(PanelTransfer.prototype);
});

describe("Stage", () => {
  it("lays out the map tab alone, always pinned, with no pin button or close", async () => {
    mount();
    await ready();
    expect(ids()).toEqual(["map:jam"]);
    const tab = within(tabOf("map:jam"));
    expect(tabOf("map:jam").querySelector(".jam-stage-tab-icon .tabler-icon-map")).toBeInTheDocument();
    expect(tab.getByText("jam")).toBeInTheDocument();
    expect(tab.queryByRole("button", { name: "Pin" })).toBeNull();
    expect(tab.queryByRole("button", { name: "Close tab" })).toBeNull();
    expect(tabOf("map:jam").querySelector("[data-unpinned]")).toBeNull();
    expect(await screen.findByRole("group", { name: "Jam map" })).toBeInTheDocument();
  });

  it("opens a thing in an unpinned tab, which the next of its kind reuses", async () => {
    mount();
    await ready();
    act(() => stage.open("work", "COV-1"));
    expect(ids()).toEqual(["map:jam", "work:COV-1"]);
    expect(api().activePanel?.id).toBe("work:COV-1");
    expect(tabOf("work:COV-1").querySelector("[data-unpinned]")).toBeInTheDocument();
    expect(tabOf("work:COV-1").querySelector(".jam-stage-tab-icon .tabler-icon-square-check")).toBeInTheDocument();
    expect(within(tabOf("work:COV-1")).getByRole("button", { name: "Pin" }).querySelector(".tabler-icon-pin")).toHaveAttribute("width", "20");
    expect(await screen.findByText("Item · COV-1")).toBeInTheDocument();

    act(() => stage.open("work", "COV-2"));
    expect(ids()).toEqual(["map:jam", "work:COV-2"]);
    expect(api().getPanel("work:COV-2")!.group.panels.map((p) => p.id)).toEqual(["map:jam", "work:COV-2"]);
    expect(await screen.findByText("Item · COV-2")).toBeInTheDocument();

    act(() => stage.open("conversation", "chn_a"));
    act(() => stage.open("work", "COV-2"));
    expect(api().activePanel?.id).toBe("work:COV-2");
    expect(ids()).toEqual(["conversation:chn_a", "map:jam", "work:COV-2"]);
  });

  it("keeps a pinned tab, and opens the next of its kind beside it", async () => {
    const user = userEvent.setup();
    mount();
    await ready();
    act(() => stage.open("work", "COV-1"));
    await user.click(within(tabOf("work:COV-1")).getByRole("button", { name: "Pin" }));
    expect(api().getPanel("work:COV-1")!.params).toMatchObject({ pinned: true });
    expect(tabOf("work:COV-1").querySelector("[data-unpinned]")).toBeNull();
    expect(within(tabOf("work:COV-1")).getByRole("button", { name: "Unpin" }).querySelector(".tabler-icon-pinned")).toBeInTheDocument();
    act(() => stage.open("work", "COV-2"));
    expect(ids()).toEqual(["map:jam", "work:COV-1", "work:COV-2"]);
    await user.click(within(tabOf("work:COV-2")).getByRole("button", { name: "Close tab" }));
    expect(ids()).toEqual(["map:jam", "work:COV-1"]);
  });

  it("shows one peek, in a floating group with Open in tab and close", async () => {
    const user = userEvent.setup();
    mount();
    await ready();
    act(() => stage.open("work", "COV-1", "peek"));
    const peek = () => api().getPanel(PEEK)!;
    expect(peek().group.api.location.type).toBe("floating");
    expect(peek().params).toMatchObject({ kind: "work", param: "COV-1", peek: true });
    expect(ids()).toEqual(["map:jam", PEEK]);
    // A work peek shows its item alone.
    expect(await screen.findByText("Item · COV-1")).toBeInTheDocument();
    expect(screen.queryByText("Books · COV-1")).toBeNull();

    act(() => stage.open("conversation", "chn_a", "peek", { session: true }));
    expect(api().panels.filter((p) => p.id === PEEK)).toHaveLength(1);
    expect(peek().params).toMatchObject({ kind: "conversation", param: "chn_a", session: true });
    // Its inner dock has the conversation alone, no session status.
    expect((await within(peek().view.content.element).findAllByText("Conversation")).length).toBeGreaterThan(0);
    expect(within(peek().view.content.element).queryByText("Session status")).toBeNull();

    await user.click(within(peek().group.element).getByRole("button", { name: "Open in tab" }));
    expect(ids()).toEqual(["conversation:chn_a", "map:jam"]);
    expect(api().getPanel("conversation:chn_a")!.group.api.location.type).toBe("grid");

    act(() => stage.open("work", "COV-1", "peek"));
    await user.click(within(peek().group.element).getByRole("button", { name: "Close peek" }));
    expect(ids()).toEqual(["conversation:chn_a", "map:jam"]);
  });

  it("closes the peek on Escape", async () => {
    mount();
    await ready();
    act(() => stage.open("session", "ses_a", "peek"));
    expect(ids()).toContain(PEEK);
    fireEvent.keyDown(document, { key: "Escape" });
    expect(ids()).not.toContain(PEEK);
  });

  it("marks a conversation read only while its tab is in front", async () => {
    const reads: string[] = [];
    const rail = { unreadTotal: 0, history: [], me: [], work: [], agents: [] };
    const conv = {
      channelId: "chn_a", label: "chn_a", kind: "room", project: "jam", phase: "live", needsYou: false, sendTo: "chn_a", finished: "",
      messages: [], lastSeq: 5, earlier: false, sessionIds: [], sessions: [], canJoin: false, canLeave: false, callIn: [], openAsks: [], session: "", newBoard: false,
    };
    server.use(
      http.get("/app/user/api/rail", () => HttpResponse.json(rail)),
      http.get("/app/user/api/conversations/:c", () => HttpResponse.json(conv)),
      http.post("/app/user/api/conversations/:c/read", ({ params }) => { reads.push(params.c as string); return new HttpResponse(null, { status: 204 }); }),
    );
    mount();
    await ready();
    act(() => stage.open("conversation", "chn_a"));
    await waitFor(() => expect(reads).toEqual(["chn_a"]));

    act(() => stage.open("work", "COV-1"));
    expect(api().getPanel("conversation:chn_a")!.api.isVisible).toBe(false);
    act(() => { document.dispatchEvent(new Event("visibilitychange")); });
    await new Promise((r) => setTimeout(r, 50));
    expect(reads).toEqual(["chn_a"]);

    act(() => api().getPanel("conversation:chn_a")!.api.setActive());
    await waitFor(() => expect(reads).toEqual(["chn_a", "chn_a"]));
  });

  it("takes no drag from an inner dock, so a part can't leave its tab", async () => {
    mount();
    await ready();
    const g = api().getPanel("map:jam")!.group;
    const drag = (view: string, panel = "map") => {
      LocalSelectionTransfer.getInstance<PanelTransfer>().setData([new PanelTransfer(view, "1", panel)], PanelTransfer.prototype);
      return g.model.canDisplayContentOverlay(new Event("dragover") as DragEvent, "center");
    };
    expect(drag("an-inner-dock")).toBe(false);
    expect(drag(api().id, "map:jam")).toBe(true);
  });

  it("keeps its api through StrictMode's fake unmount, and detaches it on a real one", async () => {
    const first = mount("jam", undefined, true);
    await ready();
    expect(ids()).toEqual(["map:jam"]);
    expect(await screen.findByRole("group", { name: "Jam map" })).toBeInTheDocument();
    act(() => stage.open("book", "jam/help"));
    expect(ids()).toEqual(["book:jam/help", "map:jam"]);
    // A real unmount detaches: the layout's pending save is flushed.
    await act(() => new Promise((r) => setTimeout(r)));
    expect(localStorage.getItem(LAYOUT_KEY)).toBeNull();
    first.unmount();
    expect(Object.keys(JSON.parse(localStorage.getItem(LAYOUT_KEY) ?? "{}").layout?.panels ?? {})).toContain("book:jam/help");
  });

  it("saves its layout as v2 without the peek, and restores it", async () => {
    const first = mount();
    await ready();
    act(() => stage.open("book", "jam/help"));
    act(() => stage.open("work", "COV-1", "peek"));
    await waitFor(() => expect(Object.keys(JSON.parse(localStorage.getItem(LAYOUT_KEY) ?? "{}").layout?.panels ?? {})).toContain("book:jam/help"), { timeout: 2000 });
    const saved = JSON.parse(localStorage.getItem(LAYOUT_KEY)!);
    expect(saved.v).toBe(2);
    expect(Object.keys(saved.layout.panels).sort()).toEqual(["book:jam/help", "map:jam"]);
    first.unmount();
    mount();
    await waitFor(() => expect(stage.api?.getPanel("book:jam/help")).toBeDefined());
    expect(ids()).toEqual(["book:jam/help", "map:jam"]);
    expect(api().getPanel("book:jam/help")!.params).toMatchObject({ kind: "book", param: "jam/help", pinned: false });
  });

  it("floats a window over the stage, with its title and close, and saves none in the stage's layout", async () => {
    const first = mount();
    await ready();
    act(() => stage.open("book", "jam/help"));
    act(() => stage.float("ticket", "jam/COV-3"));
    act(() => stage.float("district", "jam/intercom"));
    const card = api().getPanel("ticket:jam/COV-3")!;
    expect(card.group.api.location.type).toBe("floating");
    expect(within(tabOf("ticket:jam/COV-3")).getByText("COV-3")).toBeInTheDocument();
    expect(within(tabOf("ticket:jam/COV-3")).queryByRole("button", { name: "Pin" })).toBeNull();
    // Docked in a group with tabs, a window is saved, and closed when it's
    // restored: its route opens it again.
    act(() => api().getPanel("district:jam/intercom")!.api.moveTo({ group: api().getPanel("book:jam/help")!.group }));
    await waitFor(() => expect(Object.keys(JSON.parse(localStorage.getItem(LAYOUT_KEY) ?? "{}").layout?.panels ?? {})).toContain("book:jam/help"), { timeout: 2000 });
    const saved = JSON.parse(localStorage.getItem(LAYOUT_KEY)!);
    expect(Object.keys(saved.layout.panels).sort()).toEqual(["book:jam/help", "district:jam/intercom", "map:jam"]);
    expect(saved.layout.floatingGroups ?? []).toEqual([]);
    first.unmount();
    mount();
    await waitFor(() => expect(stage.api?.getPanel("book:jam/help")).toBeDefined());
    expect(ids()).toEqual(["book:jam/help", "map:jam"]);
    act(() => stage.float("ticket", "jam/COV-3"));
    await userEvent.setup().click(within(tabOf("ticket:jam/COV-3")).getByRole("button", { name: "Close tab" }));
    expect(api().getPanel("ticket:jam/COV-3")).toBeUndefined();
  });

  it("keeps the saved tabs when a docked window's kind is gone, closing the window", async () => {
    const first = mount();
    await ready();
    act(() => stage.open("work", "COV-1"));
    act(() => api().getPanel("work:COV-1")!.api.updateParameters({ pinned: true }));
    act(() => stage.float("district", "jam/intercom"));
    act(() => api().getPanel("district:jam/intercom")!.api.moveTo({ group: api().getPanel("work:COV-1")!.group }));
    await waitFor(() => expect(Object.keys(JSON.parse(localStorage.getItem(LAYOUT_KEY) ?? "{}").layout?.panels ?? {})).toContain("district:jam/intercom"), { timeout: 2000 });
    first.unmount();
    // A later release drops the district kind, say.
    const saved = JSON.parse(localStorage.getItem(LAYOUT_KEY)!);
    saved.layout.panels["district:jam/intercom"].params.float = "gone";
    localStorage.setItem(LAYOUT_KEY, JSON.stringify(saved));
    mount();
    await waitFor(() => expect(stage.api?.getPanel("work:COV-1")).toBeDefined());
    expect(ids()).not.toContain("district:jam/intercom");
  });

  it("opens a window at its kind's size, and gives it close", async () => {
    const was = FLOAT_DEFS.ticket;
    FLOAT_DEFS.ticket = { ...was, size: { width: 560, height: 640 }, component: ({ close }) => <button onClick={close}>Done</button> };
    try {
      mount();
      await ready();
      act(() => stage.float("ticket", "jam/COV-3"));
      act(() => stage.float("district", "jam/intercom"));
      const sizes = (api().toJSON().floatingGroups ?? []).map((f) => [f.data?.views[0], f.position.width, f.position.height]);
      expect(sizes).toEqual([["ticket:jam/COV-3", 560, 640], ["district:jam/intercom", 420, 520]]);
      await userEvent.setup().click(within(api().getPanel("ticket:jam/COV-3")!.view.content.element).getByRole("button", { name: "Done" }));
      expect(api().getPanel("ticket:jam/COV-3")).toBeUndefined();
    } finally {
      FLOAT_DEFS.ticket = was;
    }
  });

  it("opens each window at the box saved for its thing, fitted inside the stage", async () => {
    saveFloat("ticket:jam/COV-3", { box: { x: 900, y: 500, width: 500, height: 900 } });
    saveFloat("work:COV-1", { box: { x: 30, y: 40, width: 300, height: 200 } });
    mount();
    await ready();
    act(() => api().layout(800, 600));
    act(() => stage.float("ticket", "jam/COV-3"));
    act(() => stage.float("district", "jam/intercom"));
    act(() => stage.open("work", "COV-1", "peek"));
    const at = (id: string) => (api().toJSON().floatingGroups ?? []).find((f) => f.data?.views.includes(id))?.position;
    expect(at("ticket:jam/COV-3")).toMatchObject({ left: 300, top: 0, width: 500, height: 600 });
    expect(at("district:jam/intercom")).toMatchObject({ width: 420, height: 520 });
    expect(at(PEEK)).toMatchObject({ left: 30, top: 40, width: 300, height: 200 });
    // Another thing's peek opens at the default.
    act(() => stage.open("work", "COV-2", "peek"));
    expect(at(PEEK)).toMatchObject({ width: 560, height: 640 });
  });

  it("opens a peek at its saved box no further left than the flyout's edge", async () => {
    saveFloat("work:COV-1", { box: { x: 356, y: 40, width: 300, height: 200 } });
    saveFloat("work:COV-2", { box: { x: 600, y: 40, width: 300, height: 200 } });
    mount();
    await ready();
    act(() => api().layout(1200, 800));
    const at = (id: string) => (api().toJSON().floatingGroups ?? []).find((f) => f.data?.views.includes(id))?.position;
    act(() => stage.open("work", "COV-1", "peek", { left: 500 }));
    expect(at(PEEK)).toMatchObject({ left: 500, top: 40, width: 300, height: 200 });
    act(() => stage.open("work", "COV-2", "peek", { left: 500 }));
    expect(at(PEEK)).toMatchObject({ left: 600, top: 40, width: 300, height: 200 });
  });

  it("saves a window's box for its thing when it moves, and not where it opened", async () => {
    mount();
    await ready();
    act(() => api().layout(1200, 800));
    act(() => stage.float("ticket", "jam/COV-3"));
    act(() => stage.open("work", "COV-1", "peek"));
    await new Promise((r) => setTimeout(r, 700));
    expect(localStorage.getItem(FLOATS_KEY)).toBeNull();
    // Moved, each is saved by its own id: the peek by its thing's.
    act(() => api().addFloatingGroup(api().getPanel("ticket:jam/COV-3")!.group, { x: 100, y: 50, width: 400, height: 300 }));
    act(() => api().addFloatingGroup(api().getPanel(PEEK)!.group, { x: 200, y: 60, width: 500, height: 350 }));
    await waitFor(() => expect(floatAt("work:COV-1")?.box).toEqual({ x: 200, y: 60, width: 500, height: 350 }), { timeout: 2000 });
    expect(floatAt("ticket:jam/COV-3")?.box).toEqual({ x: 100, y: 50, width: 400, height: 300 });
    expect(floatAt(PEEK)).toBeNull();
    // A window closed straight after it moves, before its save is due,
    // keeps its new box.
    act(() => api().addFloatingGroup(api().getPanel("ticket:jam/COV-3")!.group, { x: 10, y: 20, width: 400, height: 300 }));
    await act(async () => {}); // dockview's layout change, a microtask
    expect(floatAt("ticket:jam/COV-3")?.box).toEqual({ x: 100, y: 50, width: 400, height: 300 });
    act(() => api().getPanel("ticket:jam/COV-3")!.api.close());
    expect(floatAt("ticket:jam/COV-3")?.box).toEqual({ x: 10, y: 20, width: 400, height: 300 });
  });

  it("falls back to the map tab on a bad layout, and resets every saved layout", async () => {
    localStorage.setItem(LAYOUT_KEY, JSON.stringify({ v: 2, layout: { grid: "nope" } }));
    saveAt(kindLayoutKey("work"), { grid: "nope" } as never);
    mount();
    await ready();
    expect(ids()).toEqual(["map:jam"]);
    act(() => stage.open("work", "COV-1"));
    saveFloat("item:COV-1", { box: { x: 0, y: 0, width: 100, height: 100 } });
    act(() => stage.resetLayout());
    expect(localStorage.getItem(LAYOUT_KEY)).toBeNull();
    expect(localStorage.getItem(FLOATS_KEY)).toBeNull();
    expect(localStorage.getItem(kindLayoutKey("work"))).toBeNull();
    expect(ids()).toEqual(["map:jam"]);
  });

  it("always has a map tab, once its project is known", async () => {
    const first = mount("");
    await ready();
    expect(ids()).toEqual([]);
    act(() => stage.open("work", "COV-1"));
    act(() => api().getPanel("work:COV-1")!.api.updateParameters({ pinned: true }));
    await waitFor(() => expect(Object.keys(JSON.parse(localStorage.getItem(LAYOUT_KEY) ?? "{}").layout?.panels ?? {})).toEqual(["work:COV-1"]), { timeout: 2000 });
    first.unmount();
    mount();
    await waitFor(() => expect(stage.api?.getPanel("map:jam")).toBeDefined());
    expect(api().getPanel("map:jam")!.group.panels.map((p) => p.id)).toEqual(["map:jam", "work:COV-1"]);
  });

  it("shows another project in the one map tab", async () => {
    mount();
    await ready();
    act(() => stage.open("work", "COV-1"));
    act(() => stage.open("map", "other"));
    expect(ids()).toEqual(["map:other", "work:COV-1"]);
    expect(api().getPanel("map:other")!.params).toMatchObject({ pinned: true });
    expect(api().getPanel("map:other")!.group.panels.map((p) => p.id)).toEqual(["map:other", "work:COV-1"]);
  });

  it("refuses a saved layout with a tab of no kind it knows", async () => {
    const first = mount();
    await ready();
    act(() => stage.open("work", "COV-1"));
    await waitFor(() => expect(Object.keys(JSON.parse(localStorage.getItem(LAYOUT_KEY) ?? "{}").layout?.panels ?? {})).toContain("work:COV-1"), { timeout: 2000 });
    first.unmount();
    const saved = JSON.parse(localStorage.getItem(LAYOUT_KEY)!);
    saved.layout.panels["work:COV-1"].params.kind = "gone";
    localStorage.setItem(LAYOUT_KEY, JSON.stringify(saved));
    mount();
    await ready();
    expect(ids()).toEqual(["map:jam"]);
  });

  it("opens what was asked before it was drawn", async () => {
    let early: StageValue | undefined;
    function Early() {
      const s = useStage();
      useEffect(() => { if (!early) { early = s; s.open("work", "COV-9"); } });
      return null;
    }
    mount("jam", <Early />);
    await ready();
    expect(ids()).toEqual(["map:jam", "work:COV-9"]);
  });

  it("pops a tab out into its own window, probing the window on pagehide, not unload", async () => {
    // The popout is an iframe's window, filled as Dockview fills a real one;
    // vite.config.ts runs Dockview through build/dockviewUnload.ts here too.
    const frame = document.body.appendChild(document.createElement("iframe"));
    const popout = frame.contentWindow!;
    const listen = vi.spyOn(popout, "addEventListener");
    const open = vi.spyOn(window, "open").mockReturnValue(popout);
    try {
      mount();
      await ready();
      act(() => stage.open("work", "COV-1"));
      expect(await screen.findByText("Item · COV-1")).toBeInTheDocument();
      let popped!: Promise<boolean>;
      act(() => { popped = api().addPopoutGroup(api().getPanel("work:COV-1")!); });
      await waitFor(() => expect(open).toHaveBeenCalled());
      const events = listen.mock.calls.map(([e]) => e);
      expect(events).toContain("pagehide");
      expect(events).not.toContain("unload");
      await act(async () => { popout.dispatchEvent(new Event("load")); expect(await popped).toBe(true); });
      expect(api().getPanel("work:COV-1")!.api.location.type).toBe("popout");
      expect((await within(popout.document.body).findByText("Item · COV-1")).isConnected).toBe(true);
    } finally {
      open.mockRestore();
      frame.remove();
    }
  });
});
