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
import { UserTitleBar } from "./TitleBar";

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

// renderBar draws a narrow screen's title bar, with ☰, over the routes'
// pages, where /app/user/ draws nothing (NarrowShell.test.tsx has the rest).
function renderBar(b: Bootstrap, path = "/app/user/") {
  const app = routes(b)[0]!;
  const children: RouteObject[] = app.children!.map((r) => (r.index ? { index: true, element: null } : r));
  const router = createMemoryRouter([{
    path: app.path, element: <BootContext value={b}><UserTitleBar boot={b} drawer={{ opened: false, toggle: () => {} }} /><Outlet /></BootContext>, children,
  }], { initialEntries: [path] });
  return Object.assign(render(
    <MantineProvider theme={theme} env="test">
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </MantineProvider>,
  ), { router });
}

describe("the title bar", () => {
  it("has no member tabs, only an admin's, and the brand opens the stage", async () => {
    rail();
    const config = { key: "config", label: "Config", href: "/app/admin/config/tracking", badge: 0, badgeRed: false, badgeTitle: "" };
    renderBar({ ...boot, admin: true, tabs: [config], projects: ["app"] }, "/app/user/c/chn_1");
    const nav = await screen.findByRole("navigation", { name: "Tabs" });
    expect(within(nav).getAllByRole("link").map((l) => l.textContent)).toEqual(["Config"]);
    expect(screen.getByRole("link", { name: "Acme Jam" })).toHaveAttribute("href", "/app/user/");
  });

  it("draws ☰ as IconMenu2 at 20px", async () => {
    rail();
    renderBar(boot);
    const lists = await screen.findByRole("button", { name: "Lists" });
    expect(lists.querySelector("svg.tabler-icon-menu-2")).toHaveAttribute("width", "20");
  });
});

describe("the needs-you dot on ☰", () => {
  const unit = (key: string, project: string, needsYou: boolean) => ({ key, project, title: key, status: "todo", priority: 0, lane: "", changed: "", unread: 0, needsYou });
  const me = (id: string, project: string, kind: string, needsYou: boolean) => ({
    id, label: id, project, kind, needsYou, phase: "", unread: 0, openAsks: 0, lastSeq: 0, selected: false, mission: "", session: "", ssh: false, sessionView: "",
  });
  const dot = () => within(screen.getByRole("button", { name: "Lists" })).queryByRole("img", { name: "Needs you" });

  it("shows while a row of the work tree of the member's projects in scope needs the viewer", async () => {
    let asked = "";
    server.use(
      http.get("/app/user/api/rail", () => HttpResponse.json({ unreadTotal: 0, me: [], work: [], agents: [], history: [] })),
      http.get("/app/user/api/scope", () => HttpResponse.json({ common: true, hidden: ["jam"], projects: ["acme", "cove", "jam", "other"] })),
      http.get("/app/user/api/work", ({ request }) => {
        asked = new URL(request.url).search;
        return HttpResponse.json({ units: [unit("ACME-1", "acme", false), unit("COV-2", "cove", true)] });
      }),
    );
    renderBar({ ...boot, projects: ["acme", "cove", "jam"] });
    await waitFor(() => expect(dot()).not.toBeNull());
    expect(asked).toBe("?project=acme&project=cove");
  });

  it("is absent while no row needs the viewer, a work log in the rail included", async () => {
    let asked = 0;
    server.use(
      http.get("/app/user/api/rail", () => HttpResponse.json({ unreadTotal: 0, me: [me("chn_w", "acme", "work", true)], work: [], agents: [], history: [] })),
      http.get("/app/user/api/work", () => { asked++; return HttpResponse.json({ units: [unit("ACME-1", "acme", false)] }); }),
    );
    renderBar({ ...boot, projects: ["acme"] });
    await waitFor(() => expect(asked).toBeGreaterThan(0));
    await new Promise((r) => setTimeout(r, 50));
    expect(dot()).toBeNull();
  });

  it("asks for no work tree before the scope loads", async () => {
    rail();
    let asked = 0;
    server.use(
      http.get("/app/user/api/scope", () => new Promise<Response>(() => {})),
      http.get("/app/user/api/work", () => { asked++; return HttpResponse.json({ units: [] }); }),
    );
    renderBar({ ...boot, projects: ["acme"] });
    await screen.findByRole("button", { name: "Lists" });
    await new Promise((r) => setTimeout(r, 50));
    expect(asked).toBe(0);
  });

  it("shows while a conversation of the rail's Me in scope needs the viewer", async () => {
    server.use(
      http.get("/app/user/api/rail", () => HttpResponse.json({ unreadTotal: 0, me: [me("chn_dm", "", "dm", true)], work: [], agents: [], history: [] })),
    );
    renderBar(boot);
    await waitFor(() => expect(dot()).not.toBeNull());
  });

  it("is absent for a conversation out of scope (the scope picker's dot says so)", async () => {
    let asked = 0;
    server.use(
      http.get("/app/user/api/rail", () => { asked++; return HttpResponse.json({ unreadTotal: 0, me: [me("chn_r", "jam", "room", true)], work: [], agents: [], history: [] }); }),
      http.get("/app/user/api/scope", () => HttpResponse.json({ common: true, hidden: ["jam"], projects: ["jam"] })),
    );
    renderBar(boot);
    await screen.findByRole("img", { name: "Something outside your scope needs you" });
    expect(asked).toBeGreaterThan(0);
    expect(dot()).toBeNull();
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
