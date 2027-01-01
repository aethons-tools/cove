import { beforeEach, describe, expect, it } from "vitest";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useEffect, type ReactNode } from "react";
import { createMemoryRouter, RouterProvider, useLocation } from "react-router";
import { http, HttpResponse } from "msw";
import type { ScopeResponse } from "../api/types";
import { server } from "../test/server";
import { theme } from "../theme";
import { BootContext } from "../BootContext";
import { boot } from "../test/render";
import { Stage, StageProvider, useStage, type StageValue } from "../dock/Stage";
import { forgetStores } from "./mapState";
import { routeWithout, useMapHome } from "./parts";
import { serve, ticket, view } from "./serve";

let stage: StageValue;
function Grab() {
  const s = useStage();
  useEffect(() => { stage = s; });
  return null;
}

// Here names the location, as the address bar shows it.
function Here() {
  const l = useLocation();
  return <output aria-label="Location">{l.pathname + l.search}</output>;
}

// Home shows the project the map tab opens, and gives it to the stage.
function Home({ children }: { children: (home: string | undefined) => ReactNode }) {
  const home = useMapHome();
  return <>{children(home)}</>;
}

function mount({ path = "/app/user/p/jam/status", projects = ["jam"] }: { path?: string; projects?: string[] } = {}) {
  const router = createMemoryRouter([{
    path: "*",
    element: (
      <Home>
        {(home) => (
          <StageProvider home={home}>
            <Grab />
            <Here />
            <output aria-label="Home">{home ?? ""}</output>
            <div style={{ width: 1200, height: 800 }}><Stage /></div>
          </StageProvider>
        )}
      </Home>
    ),
  }], { initialEntries: [path] });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <MantineProvider theme={theme} env="test">
      <QueryClientProvider client={client}>
        <BootContext value={{ ...boot, projects }}><RouterProvider router={router} /></BootContext>
      </QueryClientProvider>
    </MantineProvider>,
  );
}

const scope = (s: Partial<ScopeResponse>) =>
  server.use(http.get("/app/user/api/scope", () => HttpResponse.json({ common: true, hidden: [], projects: [], ...s })));

const api = () => stage.api!;
const ids = () => api().panels.map((p) => p.id).sort();
const ready = () => waitFor(() => expect(stage?.api?.panels.length).toBeGreaterThan(0));
const content = (id: string) => within(api().getPanel(id)!.view.content.element);
const tabOf = (id: string) => within(api().getPanel(id)!.view.tab.element);
const location = () => screen.getByRole("status", { name: "Location" }).textContent;
const marker = (id: string) => content("map:jam").getByRole("button", { name: new RegExp(`^${id} `) });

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

describe("the map tab's parts", () => {
  it("shows the project's map with its top bar and Map | Board, its lists on the left and its chats on the right", async () => {
    serve();
    mount();
    await ready();
    expect(ids()).toEqual(["map:jam"]);
    const map = content("map:jam");
    expect(await map.findByRole("group", { name: "Jam map" })).toBeInTheDocument();
    expect(map.getByRole("button", { name: /^Done 2$/ })).toBeInTheDocument();
    expect(map.getByRole("button", { name: "Map" })).toHaveAttribute("aria-pressed", "true");
    expect(map.getByRole("button", { name: "Board" })).toBeInTheDocument();
    expect(await map.findByRole("navigation", { name: "Work" })).toBeInTheDocument();
    expect(await map.findByRole("tab", { name: "j.editor" })).toBeInTheDocument();
    // Each is a part of the tab's inner dock.
    const parts = [...api().getPanel("map:jam")!.view.content.element.querySelectorAll(".jam-inner .dv-tab")].map((t) => t.textContent);
    expect(parts.sort()).toEqual(["Agent chats", "Map", "Status lists"]);
  });
});

describe("the map tab's project", () => {
  it("is the first of the member's projects in scope", async () => {
    serveOther();
    scope({ hidden: ["jam"], projects: ["jam", "other"] });
    mount({ projects: ["jam", "other"] });
    await waitFor(() => expect(screen.getByRole("status", { name: "Home" })).toHaveTextContent("other"));
    await ready();
    expect(ids()).toEqual(["map:other"]);
  });

  it("is their first project when none in scope is theirs", async () => {
    serve();
    scope({ hidden: ["jam", "other"], projects: ["jam", "other"] });
    mount({ projects: ["jam", "other"] });
    await waitFor(() => expect(screen.getByRole("status", { name: "Home" })).toHaveTextContent("jam"));
    await ready();
    expect(ids()).toEqual(["map:jam"]);
  });

  it("has no project menu with one project in scope", async () => {
    serve();
    scope({ hidden: ["other"], projects: ["jam", "other"] });
    mount({ projects: ["jam", "other"] });
    await ready();
    await content("map:jam").findByRole("group", { name: "Jam map" });
    expect(tabOf("map:jam").queryByRole("button", { name: "Open another project" })).toBeNull();
  });

  it("opens another project in the same tab from the tab's project menu", async () => {
    serveOther();
    const user = userEvent.setup();
    mount({ projects: ["jam", "other"] });
    await ready();
    act(() => stage.open("work", "COV-1"));
    act(() => api().getPanel("map:jam")!.api.setActive());
    const group = api().getPanel("map:jam")!.group;
    const index = group.panels.findIndex((p) => p.id === "map:jam");
    const menu = await tabOf("map:jam").findByRole("button", { name: "Open another project" });
    expect(menu.querySelector("svg.tabler-icon-chevron-down")).toHaveAttribute("width", "20");
    await user.click(menu);
    expect(await screen.findByRole("menuitem", { name: "jam" })).toHaveAttribute("aria-current", "true");
    await user.click(screen.getByRole("menuitem", { name: "other" }));
    expect(ids()).toEqual(["map:other", "work:COV-1"]);
    const moved = api().getPanel("map:other")!;
    expect(moved.group).toBe(group);
    expect(group.panels.findIndex((p) => p.id === "map:other")).toBe(index);
    const lists = await content("map:other").findByRole("navigation", { name: "Work" });
    expect(await within(lists).findByRole("button", { name: /OTH-1/ })).toBeInTheDocument();
  });
});

describe("the map's floating windows", () => {
  it("floats a marker's card and a district's window over the stage, pointing the chats at them", async () => {
    serve();
    const user = userEvent.setup();
    mount();
    await ready();
    await content("map:jam").findByRole("group", { name: "Jam map" });
    await user.click(marker("COV-2"));
    const card = api().getPanel("ticket:jam/COV-2")!;
    expect(card.group.api.location.type).toBe("floating");
    expect(card.title).toBe("COV-2");
    expect(await content("ticket:jam/COV-2").findByText("Title of COV-2")).toBeInTheDocument();
    expect(content("map:jam").getByText(/^Pointing at/)).toHaveTextContent("Pointing at COV-2");

    await user.click(content("map:jam").getByRole("button", { name: "Intercom & sessions" }));
    const district = api().getPanel("district:jam/intercom")!;
    expect(district.group.api.location.type).toBe("floating");
    expect(await content("district:jam/intercom").findByText("Book pages this work touches")).toBeInTheDocument();
    expect(content("map:jam").getByText(/^Pointing at/)).toHaveTextContent("Pointing at the Intercom & sessions district");
    // A row in the window opens its ticket's card.
    await user.click(content("district:jam/intercom").getByRole("button", { name: /COV-4/ }));
    expect(ids()).toContain("ticket:jam/COV-4");
    // Clicking the ground closes the district windows.
    await user.click(api().getPanel("map:jam")!.view.content.element.querySelector("svg > rect")!);
    expect(ids().filter((id) => id.startsWith("district:"))).toEqual([]);
  });

  it("opens the windows a route names, and closing one takes its parameter off the map's route", async () => {
    serve();
    const user = userEvent.setup();
    mount({ path: "/app/user/p/jam/status?district=intercom&ticket=COV-4" });
    await ready();
    act(() => stage.float("district", "jam/intercom"));
    act(() => stage.float("ticket", "jam/COV-4"));
    expect(await content("ticket:jam/COV-4").findByText("Title of COV-4")).toBeInTheDocument();
    expect(await content("district:jam/intercom").findByText("Book pages this work touches")).toBeInTheDocument();
    // Opened by the route, the card points the chats at its ticket.
    await waitFor(() => expect(content("map:jam").getByText(/^Pointing at/)).toHaveTextContent("Pointing at COV-4"));

    await user.click(tabOf("district:jam/intercom").getByRole("button", { name: "Close tab" }));
    await waitFor(() => expect(location()).toBe("/app/user/p/jam/status?ticket=COV-4"));
    expect(api().getPanel("district:jam/intercom")).toBeUndefined();
    await user.click(tabOf("ticket:jam/COV-4").getByRole("button", { name: "Close tab" }));
    await waitFor(() => expect(location()).toBe("/app/user/p/jam/status"));
  });

  it("brings an open window forward rather than opening it twice", async () => {
    serve();
    mount();
    await ready();
    act(() => stage.float("ticket", "jam/COV-3"));
    act(() => stage.float("ticket", "jam/COV-4"));
    expect(api().activePanel?.id).toBe("ticket:jam/COV-4");
    act(() => stage.float("ticket", "jam/COV-3"));
    expect(api().activePanel?.id).toBe("ticket:jam/COV-3");
    expect(ids()).toEqual(["map:jam", "ticket:jam/COV-3", "ticket:jam/COV-4"]);
  });

  it("outlines a district while its window is open", async () => {
    serve();
    const user = userEvent.setup();
    mount();
    await ready();
    await content("map:jam").findByRole("group", { name: "Jam map" });
    const slab = () => content("map:jam").getByRole("button", { name: "Intercom & sessions" });
    await user.click(slab());
    await waitFor(() => expect(slab()).toHaveClass("sel"));
    await user.click(tabOf("district:jam/intercom").getByRole("button", { name: "Close tab" }));
    await waitFor(() => expect(slab()).not.toHaveClass("sel"));
  });
});

describe("routeWithout", () => {
  const at = (pathname: string, search = "") => ({ pathname, search });
  it("takes the parameter off the map's route", () => {
    expect(routeWithout("district", "jam", "intercom", at("/app/user/p/jam/status", "?district=intercom&ticket=COV-4"))).toBe("/app/user/p/jam/status?ticket=COV-4");
    expect(routeWithout("ticket", "jam", "COV-4", at("/app/user/p/jam", "?ticket=COV-4"))).toBe("/app/user/p/jam");
  });
  it("leaves another route, or another window's parameter, alone", () => {
    expect(routeWithout("ticket", "jam", "COV-4", at("/app/user/p/other/status", "?ticket=COV-4"))).toBeNull();
    expect(routeWithout("ticket", "jam", "COV-4", at("/app/user/p/jam/status", "?ticket=COV-5"))).toBeNull();
    expect(routeWithout("ticket", "jam", "COV-4", at("/app/user/work/COV-4"))).toBeNull();
  });
});
