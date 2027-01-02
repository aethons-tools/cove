import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { boot as memberBoot, renderApp } from "../test/render";
import { serve } from "../status/serve";
import { kindLayoutKey, LAYOUT_KEY } from "../dock/layout";
import type { Bootstrap } from "../api/types";
import { WIDE } from "./Shell";

// The user area on a wide screen (the architecture book's stage page, The
// stage and The address): the title bar with no member tabs over the
// flyout's strip and the stage, the address following the active tab, and
// Reset layout in the account menu. A narrower window keeps the routed
// pages.

// The work tab's parts as placeholders: these tests are the shell's, not
// the parts' (src/work/parts.test.tsx).
vi.mock("../work/parts", () => ({
  ItemPart: ({ param }: { param: string }) => <div>Item · {param}</div>,
  BooksPart: ({ param }: { param: string }) => <div>Books · {param}</div>,
  LogPart: ({ param }: { param: string }) => <div>Log · {param}</div>,
  WorkDetailsPart: ({ param }: { param: string }) => <div>Details · {param}</div>,
  WorkSpecPart: ({ param }: { param: string }) => <div>Spec · {param}</div>,
}));
vi.mock("../boards/BoardEditor", () => ({ default: ({ id }: { id: string }) => <div>Editor · {id}</div> }));

const boot: Bootstrap = {
  ...memberBoot,
  projects: ["jam"],
  tabs: [
    { key: "config", label: "Config", href: "/app/admin/config", badge: 0, badgeRed: false, badgeTitle: "" },
  ],
};

const real = window.matchMedia;
const screenIs = (wide: boolean) => {
  window.matchMedia = ((query: string) => ({
    matches: wide && query === WIDE, media: query, onchange: null,
    addListener: () => {}, removeListener: () => {},
    addEventListener: () => {}, removeEventListener: () => {}, dispatchEvent: () => false,
  })) as typeof window.matchMedia;
};

// stageTab is the stage's tab of param, whose id is <kind>:<param>: its
// title turns from the id to the thing's name as that loads (an inner
// dock's tabs are the parts').
const stageTabs = () => [...document.querySelectorAll<HTMLElement>(".jam-stage .dv-tab")].filter((t) => !t.closest(".jam-inner"));
const paramOf = (t: HTMLElement) => { const id = t.dataset.tabPanelId ?? ""; return id.slice(id.indexOf(":") + 1); };
const params = () => stageTabs().map(paramOf);
const stageTab = (param: string) => stageTabs().find((t) => paramOf(t) === param);

beforeEach(() => {
  localStorage.clear();
  serve();
  server.use(
    http.get("/app/user/api/rail", () => HttpResponse.json({ unreadTotal: 0, history: [], me: [], work: [], agents: [] })),
    http.get("/app/user/api/conversations/:c", () => new HttpResponse(null, { status: 404 })),
    http.get("/app/user/api/work", () => HttpResponse.json({ units: [] })),
    http.get("/app/user/api/work/:key", () => new HttpResponse(null, { status: 404 })),
    http.get("/app/user/api/boards/:id", ({ params }) => (params.id === "brd_a"
      ? HttpResponse.json({ id: "brd_a", title: "Sketch", channel: "chn_b", readOnly: false })
      : new HttpResponse(null, { status: 404 }))),
  );
});
afterEach(() => { window.matchMedia = real; });

describe("the wide shell", () => {
  it("draws the flyout's strip and the stage with its map tab, under a title bar with no member tabs", async () => {
    screenIs(true);
    renderApp(boot, "/app/user/");
    await waitFor(() => expect(stageTab("jam")).toBeDefined());
    expect(screen.getByRole("toolbar", { name: "Lists" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Conversations" }).querySelector("svg.tabler-icon-messages")).toHaveAttribute("width", "20");
    expect(screen.getByRole("button", { name: "Books" }).querySelector("svg.tabler-icon-books")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Work" }).querySelector("svg.tabler-icon-list-check")).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Tabs" });
    expect([...nav.querySelectorAll("a")].map((a) => a.textContent)).toEqual(["Config"]);
    expect(screen.getByRole("link", { name: "Acme Jam" })).toHaveAttribute("href", "/app/user/");
    expect(document.querySelector(".mantine-AppShell-navbar")).toBeNull();
  });

  it("opens the route's thing in a tab, beside the map", async () => {
    screenIs(true);
    const { router } = renderApp(boot, "/app/user/c/chn_a");
    await waitFor(() => expect(params()).toEqual(expect.arrayContaining(["jam", "chn_a"])));
    expect(stageTab("chn_a")).toHaveClass("dv-active-tab");
    expect(router.state.location.pathname).toBe("/app/user/c/chn_a");
  });

  it("puts the active tab's route in the address, replacing it", async () => {
    screenIs(true);
    const user = userEvent.setup();
    const { router } = renderApp(boot, "/app/user/work/COV-1");
    await waitFor(() => expect(stageTab("COV-1")).toBeDefined());
    await waitFor(() => expect(stageTab("jam")).toBeDefined());
    await user.click(stageTab("jam")!);
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/p/jam/status"));
    expect(router.state.historyAction).toBe("REPLACE");
    await user.click(stageTab("COV-1")!);
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/work/COV-1"));
    // A link the person follows still pushes, and opens its thing.
    await act(() => router.navigate("/app/user/c/chn_a"));
    await waitFor(() => expect(stageTab("chn_a")).toHaveClass("dv-active-tab"));
    expect(router.state.historyAction).toBe("PUSH");
  });

  it("opens /app/user/work as /app/user/, with the map tab forward", async () => {
    screenIs(true);
    const { router } = renderApp(boot, "/app/user/work");
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/"));
    await waitFor(() => expect(stageTab("jam")).toHaveClass("dv-active-tab"));
  });

  it("opens a board's conversation in a tab, with the board in place of its messages", async () => {
    screenIs(true);
    const { router } = renderApp(boot, "/app/user/boards/brd_a");
    await waitFor(() => expect(stageTab("chn_b")).toHaveClass("dv-active-tab"));
    expect(await screen.findByRole("link", { name: "← Back to chat" })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/app/user/boards/brd_a");
  });

  it("resets every saved layout from the account menu, then opens the address's thing", async () => {
    screenIs(true);
    const user = userEvent.setup();
    renderApp(boot, "/app/user/c/chn_a");
    await waitFor(() => expect(stageTab("chn_a")).toBeDefined());
    localStorage.setItem(LAYOUT_KEY, "saved");
    localStorage.setItem(kindLayoutKey("conversation"), "saved");
    await user.click(screen.getByRole("button", { name: "Account" }));
    await user.click(await screen.findByRole("menuitem", { name: "Reset layout" }));
    await waitFor(() => expect(params().sort()).toEqual(["chn_a", "jam"]));
    expect(localStorage.getItem(LAYOUT_KEY)).not.toBe("saved");
    expect(localStorage.getItem(kindLayoutKey("conversation"))).not.toBe("saved");
    expect(stageTab("chn_a")).toHaveClass("dv-active-tab");
  });

  it("draws a route the stage doesn't hold as its page, keeping its address", async () => {
    screenIs(true);
    const { router } = renderApp(boot, "/app/user/new");
    expect(await screen.findByRole("heading", { name: "New message" })).toBeInTheDocument();
    expect(document.querySelector(".jam-stage-main")).toHaveAttribute("hidden");
    // The map tab arrives, and turns active, behind the page.
    await waitFor(() => expect(stageTab("jam")).toBeDefined());
    await new Promise((r) => setTimeout(r, 50));
    expect(router.state.location.pathname).toBe("/app/user/new");
  });

  it("keeps the app badge on the rail's unread total with the flyout closed", async () => {
    screenIs(true);
    const setAppBadge = vi.fn(() => Promise.resolve());
    Object.assign(navigator, { setAppBadge });
    server.use(http.get("/app/user/api/rail", () => HttpResponse.json({ unreadTotal: 3, history: [], me: [], work: [], agents: [] })));
    try {
      renderApp(boot, "/app/user/");
      await waitFor(() => expect(setAppBadge).toHaveBeenCalledWith(3));
      expect(document.querySelector(".jam-flyout section")).toBeNull();
    } finally {
      delete (navigator as { setAppBadge?: unknown }).setAppBadge;
    }
  });

  it("draws a board the person may not read as its page", async () => {
    screenIs(true);
    renderApp(boot, "/app/user/boards/brd_x");
    expect(await screen.findByText("This whiteboard isn't available to you.")).toBeInTheDocument();
    expect(document.querySelector(".jam-stage-main")).toHaveAttribute("hidden");
  });

  it("keeps a board's address while the board loads, behind the map tab turning active", async () => {
    screenIs(true);
    let answer = () => {};
    const answered = new Promise<void>((r) => { answer = r; });
    server.use(http.get("/app/user/api/boards/:id", async () => {
      await answered;
      return new HttpResponse(null, { status: 404 });
    }));
    const { router } = renderApp(boot, "/app/user/boards/brd_x");
    await waitFor(() => expect(stageTab("jam")).toHaveClass("dv-active-tab"));
    await new Promise((r) => setTimeout(r, 50));
    expect(router.state.location.pathname).toBe("/app/user/boards/brd_x");
    answer();
    expect(await screen.findByText("This whiteboard isn't available to you.")).toBeInTheDocument();
  });
});

describe("the narrow shell", () => {
  it("keeps the routed page, with ☰ and no navbar, without Reset layout", async () => {
    screenIs(false);
    const user = userEvent.setup();
    // With no project, Home points at ☰ rather than opening a map.
    renderApp(memberBoot, "/app/user/");
    expect(await screen.findByText("Open a conversation, a book, or a work item from ☰.")).toBeInTheDocument();
    expect(document.querySelector(".jam-dock")).toBeNull();
    expect(document.querySelector(".mantine-AppShell-navbar")).toBeNull();
    expect(screen.getByRole("button", { name: "Lists" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Account" }));
    await screen.findByRole("menuitem", { name: "Sounds…" });
    expect(screen.queryByRole("menuitem", { name: "Reset layout" })).toBeNull();
  });
});
