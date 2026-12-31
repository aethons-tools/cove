import { describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { render } from "@testing-library/react";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryRouter, Outlet, RouterProvider, type RouteObject } from "react-router";
import { boot, renderApp } from "../test/render";
import { BootContext } from "../BootContext";
import { routes } from "../App";
import { theme } from "../theme";
import type { Bootstrap } from "../api/types";
import { currentTab, UserTitleBar } from "./TitleBar";

const turnOn = vi.fn(async () => true);
const syncOnLoad = vi.fn(async () => false);
const signOutDevice = vi.fn(async () => {});
vi.mock("../push/push", async (orig) => {
  const real = await orig<typeof import("../push/push")>();
  const env = { nav: { serviceWorker: {}, userAgent: "x", platform: "x", maxTouchPoints: 0 }, Notification: { permission: "default" }, PushManager: {}, standalone: () => false };
  return { ...real, realEnv: () => env, syncOnLoad: (...a: unknown[]) => syncOnLoad(...(a as [])), turnOn: (...a: unknown[]) => turnOn(...(a as [])), signOutDevice: (...a: unknown[]) => signOutDevice(...(a as [])) };
});

const rail = () => server.use(http.get("/app/user/api/rail", () => HttpResponse.json({ unreadTotal: 0, me: [], work: [], agents: [], history: [] })));

describe("the principal menu", () => {
  it("offers Notifications when Web Push is on, and turns it on", async () => {
    rail();
    const user = userEvent.setup();
    renderApp({ ...boot, pushKey: "BAAAAAAAAAAAAAA" });
    await user.click(await screen.findByRole("button", { name: "Account" }));
    await user.click(await screen.findByRole("menuitem", { name: "Notifications: Off" }));
    await waitFor(() => expect(turnOn).toHaveBeenCalledWith(expect.anything(), "usr_1", "BAAAAAAAAAAAAAA"));
    expect(await screen.findByRole("menuitem", { name: "Notifications: On" })).toBeInTheDocument();
  });

  it("has no Notifications item without Web Push", async () => {
    rail();
    const user = userEvent.setup();
    renderApp(boot);
    await user.click(await screen.findByRole("button", { name: "Account" }));
    await screen.findByRole("menuitem", { name: "Sounds…" });
    expect(screen.queryByRole("menuitem", { name: /Notifications/ })).toBeNull();
  });

  it("unsubscribes this device before signing out", async () => {
    rail();
    const user = userEvent.setup();
    const assign = vi.fn();
    vi.stubGlobal("location", { ...window.location, set href(v: string) { assign(v); } });
    renderApp({ ...boot, pushKey: "k" });
    await user.click(await screen.findByRole("button", { name: "Account" }));
    await user.click(await screen.findByRole("menuitem", { name: "Sign out" }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith("/app/auth/logout"));
    expect(signOutDevice).toHaveBeenCalled();
    vi.unstubAllGlobals();
  });

  it("re-syncs this device's subscription at page load, without the menu being opened", async () => {
    rail();
    syncOnLoad.mockClear();
    renderApp({ ...boot, pushKey: "k" });
    await screen.findByRole("button", { name: "Account" });
    await waitFor(() => expect(syncOnLoad).toHaveBeenCalledTimes(1));
  });

  it("account menu opens Connected apps", async () => {
    rail();
    server.use(http.get("/app/user/api/app-tokens", () => HttpResponse.json({ tokens: [] })));
    const user = userEvent.setup();
    renderApp(boot);
    await user.click(await screen.findByRole("button", { name: "Account" }));
    await user.click(await screen.findByRole("menuitem", { name: "Connected apps…" }));
    expect(await screen.findByRole("dialog", { name: "Connected apps" })).toBeInTheDocument();
    expect(await screen.findByText(/No apps are connected/)).toBeInTheDocument();
  });
});

// renderBar draws the title bar with the member tabs, as the wide shell's
// is, over the routes' pages, where /app/user/ is the dock's and draws
// nothing: a narrow screen's has ☰ in their place (NarrowShell.test.tsx).
function renderBar(b: Bootstrap, path = "/app/user/") {
  const app = routes(b)[0]!;
  const children: RouteObject[] = app.children!.map((r) => (r.index ? { index: true, element: null } : r));
  const router = createMemoryRouter([{
    path: app.path, element: <BootContext value={b}><UserTitleBar boot={b} /><Outlet /></BootContext>, children,
  }], { initialEntries: [path] });
  return Object.assign(render(
    <MantineProvider theme={theme} env="test">
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </MantineProvider>,
  ), { router });
}

// tab is a member tab as the server sends it.
const tab = (key: string, label: string, href: string) => ({ key, label, href, badge: 0, badgeRed: false, badgeTitle: "" });
const mapTab = (project: string) => tab("map", "Map", `/app/user/p/${project}/status`);
const booksTab = (project: string) => tab("books", "Books", `/app/user/p/${project}/books`);

describe("the member tabs", () => {
  it("are Map, Books, Work, and Comms, in that order, and a member lands on Comms", async () => {
    rail();
    renderBar({ ...boot, tabs: [mapTab("app"), booksTab("app"), ...boot.tabs], projects: ["app"] });
    const nav = await screen.findByRole("navigation", { name: "Tabs" });
    const links = within(nav).getAllByRole("link");
    expect(links.map((l) => l.textContent)).toEqual(["Map", "Books", "Work", "Comms"]);
    expect(links.map((l) => l.getAttribute("href"))).toEqual(["/app/user/p/app/status", "/app/user/p/app/books", "/app/user/work", "/app/user/"]);
    expect(within(nav).getByRole("link", { name: "Comms" })).toHaveAttribute("aria-current", "page");
  });

  it("Map opens a project's status view, which p/<project> redirects to, and is the current tab there", async () => {
    rail();
    server.use(http.get("/app/user/api/projects/app/status", () => HttpResponse.json({ error: "tracker: down" }, { status: 502 })));
    const { router } = renderBar({ ...boot, tabs: [mapTab("app"), ...boot.tabs] }, "/app/user/p/app");
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/p/app/status"));
    expect(await screen.findByRole("link", { name: "Map" })).toHaveAttribute("aria-current", "page");
    expect(screen.getByRole("link", { name: "Comms" })).not.toHaveAttribute("aria-current");
  });

  it("names the open tab from the path", () => {
    expect(currentTab("/app/user/p/app/books/help/p1/x")).toBe("books");
    expect(currentTab("/app/user/p/app/status")).toBe("map");
    expect(currentTab("/app/user/work")).toBe("work");
    expect(currentTab("/app/user/work/ACME-42")).toBe("work");
    expect(currentTab("/app/user/w/ACME-42")).toBe("work");
    expect(currentTab("/app/user/workshop")).toBe("comms");
    expect(currentTab("/app/user/c/chn_1")).toBe("comms");
    expect(currentTab("/app/user/")).toBe("comms");
  });
});

describe("the needs-you dots", () => {
  const unit = (key: string, project: string, needsYou: boolean) => ({ key, project, title: key, status: "todo", priority: 0, lane: "", changed: "", unread: 0, needsYou });
  const me = (id: string, project: string, kind: string, needsYou: boolean) => ({
    id, label: id, project, kind, needsYou, phase: "", unread: 0, openAsks: 0, lastSeq: 0, selected: false, mission: "", session: "", ssh: false, sessionView: "",
  });
  const dot = (name: string) => within(screen.getByRole("link", { name: new RegExp(`^${name}`) })).queryByRole("img", { name: "Needs you" });

  it("Work has one while a row of the work tree of the member's projects in scope needs the viewer", async () => {
    let asked = "";
    server.use(
      http.get("/app/user/api/rail", () => HttpResponse.json({ unreadTotal: 0, me: [me("chn_w", "acme", "work", true)], work: [], agents: [], history: [] })),
      http.get("/app/user/api/scope", () => HttpResponse.json({ common: true, hidden: ["jam"], projects: ["acme", "cove", "jam", "other"] })),
      http.get("/app/user/api/work", ({ request }) => {
        asked = new URL(request.url).search;
        return HttpResponse.json({ units: [unit("ACME-1", "acme", false), unit("COV-2", "cove", true)] });
      }),
    );
    renderBar({ ...boot, projects: ["acme", "cove", "jam"] });
    await waitFor(() => expect(dot("Work")).not.toBeNull());
    expect(asked).toBe("?project=acme&project=cove");
    // A work log needing the viewer is Work's, not Comms'.
    expect(dot("Comms")).toBeNull();
  });

  it("Work has none while no row needs the viewer", async () => {
    rail();
    let asked = 0;
    server.use(http.get("/app/user/api/work", () => { asked++; return HttpResponse.json({ units: [unit("ACME-1", "acme", false)] }); }));
    renderBar({ ...boot, projects: ["acme"] });
    await waitFor(() => expect(asked).toBeGreaterThan(0));
    expect(dot("Work")).toBeNull();
  });

  it("Work asks for no tree before the scope loads", async () => {
    rail();
    let asked = 0;
    server.use(
      http.get("/app/user/api/scope", () => new Promise<Response>(() => {})),
      http.get("/app/user/api/work", () => { asked++; return HttpResponse.json({ units: [] }); }),
    );
    renderBar({ ...boot, projects: ["acme"] });
    await screen.findByRole("link", { name: "Work" });
    await new Promise((r) => setTimeout(r, 50));
    expect(asked).toBe(0);
  });

  it("Comms has one while a conversation of the rail's Me in scope needs the viewer", async () => {
    server.use(
      http.get("/app/user/api/rail", () => HttpResponse.json({ unreadTotal: 0, me: [me("chn_dm", "", "dm", true)], work: [], agents: [], history: [] })),
    );
    renderBar(boot);
    await waitFor(() => expect(dot("Comms")).not.toBeNull());
    expect(dot("Work")).toBeNull();
  });

  it("Comms has none for a conversation out of scope (the scope picker's dot says so)", async () => {
    let asked = 0;
    server.use(
      http.get("/app/user/api/rail", () => { asked++; return HttpResponse.json({ unreadTotal: 0, me: [me("chn_r", "jam", "room", true)], work: [], agents: [], history: [] }); }),
      http.get("/app/user/api/scope", () => HttpResponse.json({ common: true, hidden: ["jam"], projects: ["jam"] })),
    );
    renderBar(boot);
    await screen.findByRole("img", { name: "Something outside your scope needs you" });
    expect(asked).toBeGreaterThan(0);
    expect(dot("Comms")).toBeNull();
  });
});

describe("the project menu on Map and Books", () => {
  it("opens another of the member's projects in scope, when more than one is", async () => {
    rail();
    server.use(http.get("/app/user/api/scope", () => HttpResponse.json({ common: true, hidden: ["cove"], projects: ["acme", "cove", "jam"] })));
    const user = userEvent.setup();
    renderBar({ ...boot, tabs: [mapTab("acme"), booksTab("acme"), ...boot.tabs], projects: ["acme", "cove", "jam"] });
    await user.click(await screen.findByRole("button", { name: "Map: open another project" }));
    expect((await screen.findAllByRole("menuitem")).map((m) => m.textContent)).toEqual(["acme", "jam"]);
    expect(screen.getByRole("menuitem", { name: "jam" })).toHaveAttribute("href", "/app/user/p/jam/status");
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: "Books: open another project" }));
    expect(await screen.findByRole("menuitem", { name: "jam" })).toHaveAttribute("href", "/app/user/p/jam/books");
  });

  it("is absent with one of the member's projects in scope", async () => {
    rail();
    server.use(http.get("/app/user/api/scope", () => HttpResponse.json({ common: true, hidden: ["jam"], projects: ["acme", "jam"] })));
    renderBar({ ...boot, tabs: [mapTab("acme"), booksTab("acme"), ...boot.tabs], projects: ["acme", "jam"] });
    await waitFor(() => expect(screen.getByRole("link", { name: "Map" })).toHaveAttribute("href", "/app/user/p/acme/status"));
    expect(screen.queryByRole("button", { name: /open another project/ })).toBeNull();
  });
});

describe("the Map tab after a scope change", () => {
  it("opens the first of the member's projects in the new scope, else their first, without a reload", async () => {
    rail();
    let saved = { common: true, hidden: [] as string[], projects: ["acme", "cove", "jam"] };
    server.use(
      http.get("/app/user/api/scope", () => HttpResponse.json(saved)),
      http.put("/app/user/api/scope", async ({ request }) => {
        saved = { ...saved, ...(await request.json() as typeof saved) };
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const user = userEvent.setup();
    const tabs = [mapTab("acme"), ...boot.tabs];
    renderBar({ ...boot, tabs, projects: ["acme", "jam"] });
    const status = () => screen.getByRole("link", { name: "Map" });
    await user.click(await screen.findByRole("button", { name: /All projects/ }));
    await user.click(await screen.findByRole("checkbox", { name: "acme" }));
    // cove is in scope but not theirs: jam.
    await waitFor(() => expect(status()).toHaveAttribute("href", "/app/user/p/jam/status"));
    await user.click(screen.getByRole("checkbox", { name: "jam" }));
    // None of theirs in scope: their first.
    await waitFor(() => expect(status()).toHaveAttribute("href", "/app/user/p/acme/status"));
  });
});

describe("the Map tab before the scope loads", () => {
  const tabs = [mapTab("jam"), ...boot.tabs];

  it("keeps the server's link while the scope is pending", async () => {
    rail();
    server.use(http.get("/app/user/api/scope", () => new Promise<Response>(() => {})));
    renderBar({ ...boot, tabs, projects: ["acme", "jam"] });
    expect(await screen.findByRole("link", { name: "Map" })).toHaveAttribute("href", "/app/user/p/jam/status");
  });

  it("keeps the server's link when the scope fails to load", async () => {
    rail();
    let asked = 0;
    server.use(http.get("/app/user/api/scope", () => { asked++; return HttpResponse.json({ error: "down", code: "internal" }, { status: 500 }); }));
    renderBar({ ...boot, tabs, projects: ["acme", "jam"] });
    await waitFor(() => expect(asked).toBeGreaterThan(0));
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.getByRole("link", { name: "Map" })).toHaveAttribute("href", "/app/user/p/jam/status");
  });
});

describe("the manual button", () => {
  it("opens the manual in a new tab when the Jam carries it", async () => {
    rail();
    renderApp({ ...boot, manual: true });
    const link = await screen.findByRole("link", { name: "Manual" });
    expect(link).toHaveAttribute("href", "/app/manual/");
    expect(link).toHaveAttribute("target", "_blank");
    expect(link).toHaveAttribute("rel", "noopener");
  });

  it("is absent when the Jam has no manual", async () => {
    rail();
    renderApp({ ...boot, manual: false });
    await screen.findByRole("button", { name: "Account" });
    expect(screen.queryByRole("link", { name: "Manual" })).toBeNull();
  });
});
