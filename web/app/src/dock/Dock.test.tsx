import { beforeEach, describe, expect, it } from "vitest";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useEffect } from "react";
import { MemoryRouter } from "react-router";
import { http, HttpResponse } from "msw";
import { BootContext } from "../BootContext";
import { boot } from "../test/render";
import { Dock, DockProvider, useDock, type DockValue } from "./Dock";
import { LAYOUT_KEY } from "./layout";
import { theme } from "../theme";
import { server } from "../test/server";

let dock: DockValue;
function Grab({ on }: { on: (d: DockValue) => void }) {
  const d = useDock();
  useEffect(() => on(d));
  return null;
}

// mount draws the dock with what its panels need: the rail's and the Work
// kinds' panels fetch their data, and read the route.
const mount = () => render(
  <MantineProvider theme={theme} env="test">
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <BootContext.Provider value={boot}>
        <MemoryRouter initialEntries={["/app/user/"]}>
          <DockProvider>
            <Grab on={(d) => { dock = d; }} />
            <div style={{ width: 1200, height: 800 }}><Dock /></div>
          </DockProvider>
        </MemoryRouter>
      </BootContext.Provider>
    </QueryClientProvider>
  </MantineProvider>,
);

const ids = () => dock.api!.panels.map((p) => p.id).sort();

beforeEach(() => {
  localStorage.clear();
  server.use(
    http.get("/app/user/api/rail", () => HttpResponse.json({ unreadTotal: 0, history: [], me: [], work: [], agents: [] })),
    http.get("/app/user/api/conversations/:c", () => new HttpResponse(null, { status: 404 })),
  );
});

describe("Dock", () => {
  it("lays out the default", async () => {
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    expect(ids()).toEqual(["rail", "session-info"]);
    expect(await screen.findByRole("button", { name: "New message" })).toBeInTheDocument();
    expect(screen.getByText("Open a conversation to see its sessions.")).toBeInTheDocument();
    expect(document.querySelector(".dockview-theme-jam")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Open a panel" }).length).toBeGreaterThan(0);
    expect(screen.getAllByRole("button", { name: "Float" }).length).toBeGreaterThan(0);
  });

  it("opens a panel once, at its place, with its followers", async () => {
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("conversation", "chn_a"));
    act(() => dock.open("conversation", "chn_a"));
    expect(ids()).toEqual(["conversation:chn_a", "rail", "session-info"]);
    expect(dock.api!.activePanel?.id).toBe("conversation:chn_a");
    const rail = dock.api!.getPanel("rail")!.group;
    expect(dock.api!.getPanel("conversation:chn_a")!.group).not.toBe(rail);

    act(() => dock.open("work-item", "COV-1"));
    expect(ids()).toEqual(["conversation:chn_a", "rail", "session-info", "work-books", "work-item", "work-log"]);
    expect(dock.api!.activePanel?.id).toBe("work-item");
    expect(dock.api!.getPanel("work-item")!.group).toBe(dock.api!.getPanel("conversation:chn_a")!.group);
    act(() => dock.open("work-item", "COV-2"));
    expect(ids().filter((id) => id.startsWith("work-item"))).toEqual(["work-item"]);
    expect(dock.api!.getPanel("work-item")!.params).toMatchObject({ param: "COV-2" });
    expect(dock.api!.getPanel("work-item")!.title).toBe("Work item · COV-2");

    act(() => dock.open("ticket", "jam/COV-2"));
    expect(dock.api!.getPanel("ticket:jam/COV-2")!.group.api.location.type).toBe("floating");

    act(() => dock.open("rail"));
    expect(dock.api!.activePanel?.id).toBe("rail");
    act(() => dock.open("conversation"));
    expect(ids()).not.toContain("conversation");
  });

  it("keeps open's identity while the active panel changes", async () => {
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    const { open, resetLayout } = dock;
    act(() => dock.open("conversation", "chn_a"));
    act(() => dock.open("rail"));
    expect(dock.follow.recent[0]).toBe("rail");
    expect(dock.open).toBe(open);
    expect(dock.resetLayout).toBe(resetLayout);
  });

  it("puts the session's tabs in one group beside the session", async () => {
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("session", "ses_a"));
    act(() => dock.open("thinking"));
    act(() => dock.open("previews"));
    const g = dock.api!.getPanel("thinking")!.group;
    expect(dock.api!.getPanel("previews")!.group).toBe(g);
    expect(g).not.toBe(dock.api!.getPanel("session:ses_a")!.group);
  });

  it("opens a panel from a group's +", async () => {
    const user = userEvent.setup();
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    const rail = dock.api!.getPanel("rail")!.group;
    await user.click(within(rail.element).getByRole("button", { name: "Open a panel" }));
    await user.click(await screen.findByRole("menuitem", { name: "Work log" }));
    expect(dock.api!.getPanel("work-log")!.group).toBe(rail);
  });

  it("lists in + what's closed when it opens, in any group", async () => {
    const user = userEvent.setup();
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    const rail = dock.api!.getPanel("rail")!.group;
    act(() => dock.api!.getPanel("session-info")!.api.close());
    act(() => dock.open("work-item", "COV-1"));
    await user.click(within(rail.element).getByRole("button", { name: "Open a panel" }));
    expect(await screen.findByRole("menuitem", { name: "Session info" })).toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: "Work log" })).toBeNull();
  });

  it("floats a group and docks it back", async () => {
    const user = userEvent.setup();
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("conversation", "chn_a"));
    const g = () => dock.api!.getPanel("conversation:chn_a")!.group;
    await user.click(within(g().element).getByRole("button", { name: "Float" }));
    expect(g().api.location.type).toBe("floating");
    await user.click(within(g().element).getByRole("button", { name: "Dock" }));
    expect(g().api.location.type).toBe("grid");
  });

  it("keeps a closed follower closed", async () => {
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("work-item", "COV-1"));
    act(() => dock.api!.getPanel("work-log")!.api.close());
    await act(async () => {});
    act(() => dock.api!.getPanel("work-item")!.api.close());
    await act(async () => {});
    act(() => dock.open("work-item", "COV-2"));
    expect(ids()).not.toContain("work-log");
    act(() => dock.open("work-log"));
    expect(ids()).toContain("work-log");
  });

  it("saves the layout and restores it", async () => {
    const first = mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("map", "jam"));
    await waitFor(() => expect(JSON.parse(localStorage.getItem(LAYOUT_KEY) ?? "{}").v).toBe(1), { timeout: 2000 });
    await waitFor(() => expect(Object.keys(JSON.parse(localStorage.getItem(LAYOUT_KEY)!).layout.panels)).toContain("map:jam"), { timeout: 2000 });
    first.unmount();
    mount();
    await waitFor(() => expect(dock.api?.getPanel("map:jam")).toBeDefined());
    expect(dock.api!.getPanel("map:jam")!.view.content.element.querySelector(".status-view")).toBeInTheDocument();
  });

  it("falls back to the default on a bad saved layout, and resets", async () => {
    localStorage.setItem(LAYOUT_KEY, JSON.stringify({ v: 1, layout: { grid: "nope" } }));
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    expect(ids()).toEqual(["rail", "session-info"]);
    act(() => dock.open("books", "jam"));
    act(() => dock.resetLayout());
    expect(localStorage.getItem(LAYOUT_KEY)).toBeNull();
    expect(ids()).toEqual(["rail", "session-info"]);
  });
});
