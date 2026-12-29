import { beforeEach, describe, expect, it } from "vitest";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useEffect } from "react";
import { createMemoryRouter, RouterProvider, useLocation } from "react-router";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { theme } from "../theme";
import { BootContext } from "../BootContext";
import { boot } from "../test/render";
import { Dock, DockProvider, useDock, type DockValue } from "../dock/Dock";
import { forgetStores } from "./mapState";
import { serve, ticket, view } from "./serve";

let dock: DockValue;
function Grab() {
  const d = useDock();
  useEffect(() => { dock = d; });
  return null;
}

// Here names the location, as the address bar shows it.
function Here() {
  const l = useLocation();
  return <output aria-label="Location">{l.pathname + l.search}</output>;
}

function mount(path = "/app/user/p/jam/status") {
  const router = createMemoryRouter([{
    path: "*",
    element: (
      <DockProvider>
        <Grab />
        <Here />
        <div style={{ width: 1200, height: 800 }}><Dock /></div>
      </DockProvider>
    ),
  }], { initialEntries: [path] });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <MantineProvider theme={theme} env="test">
      <QueryClientProvider client={client}><BootContext value={boot}><RouterProvider router={router} /></BootContext></QueryClientProvider>
    </MantineProvider>,
  );
}

const ready = async () => {
  mount();
  await waitFor(() => expect(dock?.api).toBeTruthy());
};
const element = (id: string) => dock.api!.getPanel(id)!.view.content.element;
const panel = (id: string) => within(element(id));
const ids = () => dock.api!.panels.map((p) => p.id).sort();
const location = () => screen.getByRole("status", { name: "Location" }).textContent;
const marker = (id: string) => panel("map:jam").getByRole("button", { name: new RegExp(`^${id} `) });

// serveOther serves the view, and another project's, with one ticket and no
// map or agents.
function serveOther() {
  serve();
  server.use(http.get("/app/user/api/projects/other/status", () => HttpResponse.json(view({
    project: "other", mapMissing: true, tickets: [ticket("OTH-1", "ready", { district: "_unplaced" })], outside: [], agents: [],
  }))));
}

beforeEach(() => {
  localStorage.clear();
  forgetStores();
});

describe("the status view's panels", () => {
  it("opens the map with its top bar, the lists left of it and the chats right of it", async () => {
    serve();
    await ready();
    act(() => dock.open("map", "jam"));
    expect(ids()).toEqual(["agent-chats", "map:jam", "rail", "session-info", "status-lists"]);
    const map = dock.api!.getPanel("map:jam")!.group;
    expect(dock.api!.getPanel("status-lists")!.group).not.toBe(map);
    expect(dock.api!.getPanel("agent-chats")!.group).not.toBe(map);
    expect(await panel("map:jam").findByRole("group", { name: "Jam map" })).toBeInTheDocument();
    expect(panel("map:jam").getByRole("button", { name: /^Done 2$/ })).toBeInTheDocument();
    expect(panel("map:jam").getByRole("button", { name: "Board" })).toBeInTheDocument();
    // The lists and the chats are their own panels, not the map's.
    expect(panel("map:jam").queryByRole("navigation", { name: "Work" })).toBeNull();
    expect(await panel("status-lists").findByRole("navigation", { name: "Work" })).toBeInTheDocument();
    expect(await panel("agent-chats").findByRole("tab", { name: "j.editor" })).toBeInTheDocument();
  });

  it("says what to open in the lists and chats while no map is open", async () => {
    serve();
    await ready();
    act(() => dock.open("status-lists"));
    act(() => dock.open("agent-chats"));
    expect(panel("status-lists").getByText("Open a project's map to see its status lists.")).toBeInTheDocument();
    expect(panel("agent-chats").getByText("Open a project's map to see its agent chats.")).toBeInTheDocument();
    act(() => dock.open("map", "jam"));
    expect(await panel("status-lists").findByRole("navigation", { name: "Work" })).toBeInTheDocument();
  });

  it("opens a marker's card and a district's window as floating panels, pointing the chats at them", async () => {
    serve();
    const user = userEvent.setup();
    await ready();
    act(() => dock.open("map", "jam"));
    await panel("map:jam").findByRole("group", { name: "Jam map" });
    await user.click(marker("COV-2"));
    expect(dock.api!.getPanel("ticket:jam/COV-2")!.group.api.location.type).toBe("floating");
    expect(await panel("ticket:jam/COV-2").findByText("Title of COV-2")).toBeInTheDocument();
    expect(panel("ticket:jam/COV-2").getByText("Books & metafore")).toBeInTheDocument();
    expect(await panel("agent-chats").findByText("COV-2")).toBeInTheDocument();
    expect(panel("agent-chats").getByText(/^Pointing at/)).toHaveTextContent("Pointing at COV-2");

    await user.click(marker("AET-66"));
    expect(await panel("ticket:jam/AET-66").findByText("Blocker")).toBeInTheDocument();

    await user.click(panel("map:jam").getByRole("button", { name: "Intercom & sessions" }));
    const district = dock.api!.getPanel("district:jam/intercom")!;
    expect(district.group.api.location.type).toBe("floating");
    expect(await panel("district:jam/intercom").findByText("Book pages this work touches")).toBeInTheDocument();
    expect(panel("agent-chats").getByText(/^Pointing at/)).toHaveTextContent("Pointing at the Intercom & sessions district");
    // A row in the window opens its ticket's card.
    await user.click(panel("district:jam/intercom").getByRole("button", { name: /COV-4/ }));
    expect(ids()).toContain("ticket:jam/COV-4");
  });

  it("opens a row's card from the lists, and asks the editor in the chats from a card", async () => {
    serve();
    const user = userEvent.setup();
    await ready();
    act(() => dock.open("map", "jam"));
    const lists = await panel("status-lists").findByRole("navigation", { name: "Work" });
    await user.click(within(lists).getByRole("button", { name: /COV-3/ }));
    expect(await panel("ticket:jam/COV-3").findByText("Title of COV-3")).toBeInTheDocument();
    await panel("agent-chats").findByRole("tab", { name: "j.editor" });
    await user.click(panel("ticket:jam/COV-3").getByRole("button", { name: "Ask the editor" }));
    expect(panel("agent-chats").getByRole("textbox", { name: "Message j.editor" })).toHaveValue("What's the state of COV-3?");
  });

  it("follows the map that was active last", async () => {
    serveOther();
    await ready();
    act(() => dock.open("map", "jam"));
    expect(await panel("status-lists").findByRole("button", { name: /COV-3/ })).toBeInTheDocument();
    act(() => dock.open("map", "other"));
    expect(await panel("status-lists").findByRole("button", { name: /OTH-1/ })).toBeInTheDocument();
    expect(panel("status-lists").queryByRole("button", { name: /COV-3/ })).toBeNull();
    expect(await panel("agent-chats").findByText("No agents are running for you to talk to.")).toBeInTheDocument();
    act(() => dock.open("map", "jam"));
    expect(await panel("status-lists").findByRole("button", { name: /COV-3/ })).toBeInTheDocument();
    // Closing the map they follow falls back to another open map.
    act(() => dock.api!.getPanel("map:jam")!.api.close());
    expect(await panel("status-lists").findByRole("button", { name: /OTH-1/ })).toBeInTheDocument();
  });

  it("opens a follower at the map that was active last, after switching maps", async () => {
    serveOther();
    await ready();
    act(() => dock.open("map", "jam"));
    expect(await panel("status-lists").findByRole("button", { name: /COV-3/ })).toBeInTheDocument();
    act(() => dock.api!.getPanel("status-lists")!.api.close());
    act(() => dock.api!.getPanel("agent-chats")!.api.close());
    await act(async () => {});
    act(() => dock.open("map", "other"));
    act(() => dock.open("rail"));
    act(() => dock.open("status-lists"));
    act(() => dock.open("agent-chats"));
    expect(await panel("status-lists").findByRole("button", { name: /OTH-1/ })).toBeInTheDocument();
    expect(panel("status-lists").queryByRole("button", { name: /COV-3/ })).toBeNull();
    expect(await panel("agent-chats").findByText("No agents are running for you to talk to.")).toBeInTheDocument();
  });

  it("takes a closed district's or ticket's parameter off the map's route", async () => {
    serve();
    mount("/app/user/p/jam/status?district=intercom&ticket=COV-4");
    await waitFor(() => expect(dock?.api).toBeTruthy());
    act(() => dock.open("map", "jam"));
    act(() => dock.open("district", "jam/intercom"));
    act(() => dock.open("ticket", "jam/COV-4"));
    expect(await panel("ticket:jam/COV-4").findByText("Title of COV-4")).toBeInTheDocument();
    // Opened by the route, the card points the chats at its ticket.
    await waitFor(() => expect(panel("agent-chats").getByText(/^Pointing at/)).toHaveTextContent("Pointing at COV-4"));

    act(() => dock.api!.getPanel("district:jam/intercom")!.api.close());
    await waitFor(() => expect(location()).toBe("/app/user/p/jam/status?ticket=COV-4"));
    act(() => dock.api!.getPanel("ticket:jam/COV-4")!.api.close());
    await waitFor(() => expect(location()).toBe("/app/user/p/jam/status"));
  });

  it("closes the district windows when the person clicks the ground", async () => {
    serve();
    const user = userEvent.setup();
    await ready();
    act(() => dock.open("map", "jam"));
    await panel("map:jam").findByRole("group", { name: "Jam map" });
    await user.click(panel("map:jam").getByRole("button", { name: "Intercom & sessions" }));
    await user.click(panel("map:jam").getByRole("button", { name: "Books & metafore" }));
    expect(ids()).toEqual(expect.arrayContaining(["district:jam/books", "district:jam/intercom"]));
    await user.click(element("map:jam").querySelector("svg > rect")!);
    expect(ids().filter((id) => id.startsWith("district:"))).toEqual([]);
  });
});
