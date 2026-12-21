import { describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { boot, renderApp } from "../test/render";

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

describe("the Status tab", () => {
  it("opens a project's status view, which p/<project> redirects to, and is the current tab there", async () => {
    rail();
    server.use(http.get("/app/user/api/projects/app/status", () => HttpResponse.json({ error: "tracker: down" }, { status: 502 })));
    const tabs = [...boot.tabs, { key: "status", label: "Status", href: "/app/user/p/app/status", badge: 0, badgeRed: false, badgeTitle: "" }];
    const { router } = renderApp({ ...boot, tabs }, "/app/user/p/app");
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/p/app/status"));
    expect(await screen.findByRole("link", { name: "Status" })).toHaveAttribute("aria-current", "page");
    expect(screen.getByRole("link", { name: "Inbox" })).not.toHaveAttribute("aria-current");
  });
});

describe("the Status tab after a scope change", () => {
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
    const tabs = [...boot.tabs, { key: "status", label: "Status", href: "/app/user/p/acme/status", badge: 0, badgeRed: false, badgeTitle: "" }];
    renderApp({ ...boot, tabs, projects: ["acme", "jam"] });
    const status = () => screen.getByRole("link", { name: "Status" });
    await user.click(await screen.findByRole("button", { name: /All projects/ }));
    await user.click(await screen.findByRole("checkbox", { name: "acme" }));
    // cove is in scope but not theirs: jam.
    await waitFor(() => expect(status()).toHaveAttribute("href", "/app/user/p/jam/status"));
    await user.click(screen.getByRole("checkbox", { name: "jam" }));
    // None of theirs in scope: their first.
    await waitFor(() => expect(status()).toHaveAttribute("href", "/app/user/p/acme/status"));
  });
});

describe("the Status tab before the scope loads", () => {
  const tabs = [...boot.tabs, { key: "status", label: "Status", href: "/app/user/p/jam/status", badge: 0, badgeRed: false, badgeTitle: "" }];

  it("keeps the server's link while the scope is pending", async () => {
    rail();
    server.use(http.get("/app/user/api/scope", () => new Promise<Response>(() => {})));
    renderApp({ ...boot, tabs, projects: ["acme", "jam"] });
    expect(await screen.findByRole("link", { name: "Status" })).toHaveAttribute("href", "/app/user/p/jam/status");
  });

  it("keeps the server's link when the scope fails to load", async () => {
    rail();
    let asked = 0;
    server.use(http.get("/app/user/api/scope", () => { asked++; return HttpResponse.json({ error: "down", code: "internal" }, { status: 500 }); }));
    renderApp({ ...boot, tabs, projects: ["acme", "jam"] });
    await waitFor(() => expect(asked).toBeGreaterThan(0));
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.getByRole("link", { name: "Status" })).toHaveAttribute("href", "/app/user/p/jam/status");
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
