import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { boot, renderApp } from "../test/render";
import { LAYOUT_KEY } from "../dock/layout";
import { WIDE } from "./Shell";

// The user area on a wide screen (member-tabs.md, The dock): the dock is
// the main, the title bar follows its active panel, and the account menu
// has Reset layout. A narrower window keeps the routed pages.

const real = window.matchMedia;
const screenIs = (wide: boolean) => {
  window.matchMedia = ((query: string) => ({
    matches: wide && query === WIDE, media: query, onchange: null,
    addListener: () => {}, removeListener: () => {},
    addEventListener: () => {}, removeEventListener: () => {}, dispatchEvent: () => false,
  })) as typeof window.matchMedia;
};

const tabs = () => [...document.querySelectorAll(".dv-tab")].map((t) => t.textContent?.trim() ?? "");
const tab = (title: string) => [...document.querySelectorAll<HTMLElement>(".dv-tab")].find((t) => t.textContent?.trim().startsWith(title));
const current = () => document.querySelector('nav[aria-label="Tabs"] [aria-current="page"]')?.textContent;

beforeEach(() => {
  localStorage.clear();
  server.use(
    http.get("/app/user/api/rail", () => HttpResponse.json({ unreadTotal: 0, history: [], me: [], work: [], agents: [] })),
    http.get("/app/user/api/conversations/:c", () => new HttpResponse(null, { status: 404 })),
    http.get("/app/user/api/work", () => HttpResponse.json({ units: [] })),
  );
});
afterEach(() => { window.matchMedia = real; });

describe("the wide shell", () => {
  it("draws the route's panel in the dock, with the rail as a panel", async () => {
    screenIs(true);
    renderApp(boot, "/app/user/c/chn_a");
    await waitFor(() => expect(tab("Conversation")).toBeDefined());
    expect(tabs()).toEqual(expect.arrayContaining(["Rail", "Session info"]));
    expect(document.querySelector(".mantine-AppShell-navbar")).toBeNull();
    expect(current()).toBe("Comms");
  });

  it("follows the active panel in the address and the title bar", async () => {
    screenIs(true);
    const user = userEvent.setup();
    const { router } = renderApp(boot, "/app/user/c/chn_a");
    await waitFor(() => expect(tab("Conversation")).toBeDefined());
    await user.click(screen.getByRole("link", { name: "Work" }));
    await waitFor(() => expect(tab("Work")).toBeDefined());
    expect(router.state.location.pathname).toBe("/app/user/work");
    await waitFor(() => expect(current()).toBe("Work"));
    // Comms' conversation is open: its tab brings it forward, and the dock
    // puts its route back in the address.
    await user.click(screen.getByRole("link", { name: "Comms" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/c/chn_a"));
    expect(current()).toBe("Comms");
    expect(tabs().filter((t) => t.startsWith("Conversation"))).toHaveLength(1);
  });

  it("brings back a tab whose last active panel is a follower, at its leader's address", async () => {
    screenIs(true);
    const user = userEvent.setup();
    const { router } = renderApp(boot, "/app/user/c/chn_a");
    await waitFor(() => expect(tab("Session info")).toBeDefined());
    await user.click(tab("Session info")!);
    await waitFor(() => expect(tab("Session info")).toHaveClass("dv-active-tab"));
    await act(() => router.navigate("/app/user/new"));
    expect(await screen.findByRole("heading", { name: "New message" })).toBeInTheDocument();
    await user.click(screen.getByRole("link", { name: "Comms" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/c/chn_a"));
    expect(document.querySelector(".jam-dock-main")).not.toHaveAttribute("hidden");
  });

  it("resets the layout from the account menu", async () => {
    screenIs(true);
    const user = userEvent.setup();
    renderApp(boot, "/app/user/c/chn_a");
    await waitFor(() => expect(tab("Conversation")).toBeDefined());
    tab("Session info")!.querySelector<HTMLElement>(".dv-default-tab-action")!.click();
    await waitFor(() => expect(tab("Session info")).toBeUndefined());
    localStorage.setItem(LAYOUT_KEY, "saved");
    await user.click(screen.getByRole("button", { name: "Account" }));
    await user.click(await screen.findByRole("menuitem", { name: "Reset layout" }));
    expect(localStorage.getItem(LAYOUT_KEY)).not.toBe("saved");
    await waitFor(() => expect(tabs().sort()).toEqual(["Conversation · chn_a", "Rail", "Session info"]));
  });

  it("draws a route the dock doesn't hold as its page", async () => {
    screenIs(true);
    renderApp(boot, "/app/user/new");
    expect(await screen.findByRole("heading", { name: "New message" })).toBeInTheDocument();
    expect(document.querySelector(".jam-dock-main")).toHaveAttribute("hidden");
  });
});

describe("the narrow shell", () => {
  it("keeps the routed page, with ☰ and no navbar, without Reset layout", async () => {
    screenIs(false);
    const user = userEvent.setup();
    renderApp(boot, "/app/user/");
    expect(await screen.findByText("Open a conversation, a book, or a work item from ☰.")).toBeInTheDocument();
    expect(document.querySelector(".jam-dock")).toBeNull();
    expect(document.querySelector(".mantine-AppShell-navbar")).toBeNull();
    expect(screen.getByRole("button", { name: "Lists" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Account" }));
    await screen.findByRole("menuitem", { name: "Sounds…" });
    expect(screen.queryByRole("menuitem", { name: "Reset layout" })).toBeNull();
  });
});
