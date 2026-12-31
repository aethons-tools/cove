import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { boot, renderApp } from "../test/render";
import { card } from "../test/card";
import { NARROW } from "../session/layout";
import * as sounds from "../sounds/sounds";
import { QueryClient } from "@tanstack/react-query";
import type { AgentItem, Bootstrap, ChannelRow, RailResponse, TreeBooksView, WorkTreeRow, WorkUnit } from "../api/types";

// The user area on a narrow screen (the architecture book's stage page,
// Narrow screens): no stage and no member tabs; ☰ opens the flyout's lists
// as a drawer, where a single click opens the thing's page and closes it.

const real = window.matchMedia;
beforeEach(() => {
  localStorage.clear();
  window.matchMedia = ((query: string) => ({
    matches: query === NARROW, media: query, onchange: null,
    addListener: () => {}, removeListener: () => {},
    addEventListener: () => {}, removeEventListener: () => {}, dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});
afterEach(() => { window.matchMedia = real; });

const chan = (id: string, label: string, kind: string, more: Partial<ChannelRow> = {}): ChannelRow => ({
  id, label, project: "jam", kind, needsYou: false, phase: "", unread: 0, openAsks: 0, lastSeq: 1, selected: false, mission: "", session: "", ssh: false, sessionView: "", ...more,
});
const agent = (session: string, name: string): AgentItem => ({ session, project: "jam", ssh: false, card: card({ session, name }) });
const railOf = (me: ChannelRow[]): RailResponse => ({ unreadTotal: 0, history: [], me, work: [], agents: [agent("ses_ed", "editor")] });
const row = (key: string, more: Partial<WorkTreeRow> = {}): WorkTreeRow => ({
  key, project: "jam", title: `Title of ${key}`, status: "todo", priority: 0, lane: "", changed: "2026-12-01T00:00:00Z", unread: 0, needsYou: false, ...more,
});
const unit: WorkUnit = {
  id: "wrk_cov1", key: "COV-1", title: "Title of COV-1", url: "", log: "", project: "jam", state: "", status: "todo", gone: "", seq: 1,
  body: "", own: false, priority: 0, labels: [], owner: "", lane: "", blockers: [], children: [], workers: [], pullRequests: [], pages: [],
};
const books: TreeBooksView = {
  model: "tree", project: "jam", pages: [], requests: [],
  books: [{ folder: "help", name: "help", title: "The help book", nav: [], public: false }],
};

const member: Bootstrap = {
  ...boot, projects: ["jam"],
  tabs: [
    { key: "config", label: "Config", href: "/app/admin/config", badge: 0, badgeRed: false, badgeTitle: "" },
  ],
};

function serve(opts: { rail?: RailResponse; units?: WorkTreeRow[] } = {}) {
  server.use(
    http.get("/app/user/api/rail", () => HttpResponse.json(opts.rail ?? railOf([chan("chn_ops", "ops", "room")]))),
    http.get("/app/user/api/work", () => HttpResponse.json({ units: opts.units ?? [row("COV-1")] })),
    http.get("/app/user/api/prefs/work-tree", () => HttpResponse.json({ group: "none", sort: "key" })),
    http.get("/app/user/api/work/:key", () => HttpResponse.json(unit)),
    http.get("/app/user/api/projects/jam/books", () => HttpResponse.json(books)),
    http.get("/app/user/api/conversations/:c", () => new HttpResponse(null, { status: 404 })),
    http.get("/app/user/api/sessions/:s/activity", () => new HttpResponse(null, { status: 404 })),
  );
}

const burger = () => screen.getByRole("button", { name: "Lists" });
const drawer = () => screen.queryByRole("dialog", { name: "Lists" });
const opens = async (user: ReturnType<typeof userEvent.setup>, list: string) => {
  await user.click(burger());
  await waitFor(() => expect(drawer()).toBeInTheDocument());
  await user.click(await within(drawer()!).findByRole("tab", { name: new RegExp(`^${list}`) }));
  return drawer()!;
};

describe("the narrow shell", () => {
  it("has ☰ and no member tabs, and keeps an admin's", async () => {
    serve();
    renderApp(member, "/app/user/work");
    expect(await screen.findByText("Open a work item from ☰.")).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Tabs" });
    expect(within(nav).queryByRole("link", { name: "Map" })).toBeNull();
    expect(within(nav).queryByRole("link", { name: "Work" })).toBeNull();
    expect(within(nav).queryByRole("link", { name: "Comms" })).toBeNull();
    expect(within(nav).getByRole("link", { name: "Config" })).toBeInTheDocument();
    expect(burger()).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByRole("link", { name: "Acme Jam" })).toHaveAttribute("href", "/app/user/");
  });

  it("opens a conversation, and an agent's session, at a single click, closing the drawer", async () => {
    serve();
    const user = userEvent.setup();
    const { router } = renderApp(member, "/app/user/work");
    let d = await opens(user, "Conversations");
    await user.click(await within(d).findByText("ops"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/c/chn_ops"));
    await waitFor(() => expect(drawer()).toBeNull());

    d = await opens(user, "Conversations");
    await user.click(await within(d).findByText("editor"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/s/ses_ed"));
    await waitFor(() => expect(drawer()).toBeNull());
  });

  it("follows a row's short link, closes, and marks the row open when the drawer opens again", async () => {
    serve({ rail: railOf([chan("chn_ops", "ops", "room", { short_id: "ops1" })]) });
    const user = userEvent.setup();
    const { router } = renderApp(member, "/app/user/work");
    let d = await opens(user, "Conversations");
    const row = await within(d).findByRole("link", { name: /ops/ });
    expect(row).toHaveAttribute("href", "/app/user/c/ops1");
    await user.click(row);
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/c/ops1"));
    await waitFor(() => expect(drawer()).toBeNull());
    d = await opens(user, "Conversations");
    await waitFor(() => expect(within(d).getByRole("link", { name: /ops/ })).toHaveAttribute("aria-current", "page"));
    // A link to the page already open closes the drawer too.
    await user.click(within(d).getByRole("link", { name: /ops/ }));
    await waitFor(() => expect(drawer()).toBeNull());
  });

  it("keeps the app badge current while the drawer is closed", async () => {
    const setAppBadge = vi.fn(async () => {});
    Object.defineProperty(navigator, "setAppBadge", { value: setAppBadge, configurable: true });
    try {
      serve({ rail: { ...railOf([chan("chn_ops", "ops", "room", { unread: 3 })]), unreadTotal: 3 } });
      renderApp(member, "/app/user/work");
      await waitFor(() => expect(setAppBadge).toHaveBeenCalledWith(3));
      expect(drawer()).toBeNull();
    } finally {
      delete (navigator as { setAppBadge?: unknown }).setAppBadge;
    }
  });

  it("chimes for a new message while the drawer is closed", async () => {
    const play = vi.spyOn(sounds, "play").mockReturnValue(true);
    try {
      serve();
      const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      renderApp(member, "/app/user/work", client);
      await waitFor(() => expect(client.getQueryData(["rail", ""])).toBeDefined());
      server.use(http.get("/app/user/api/rail", () => HttpResponse.json({ ...railOf([chan("chn_ops", "ops", "room", { unread: 2 })]), unreadTotal: 2 })));
      await client.invalidateQueries({ queryKey: ["rail"] });
      await waitFor(() => expect(play).toHaveBeenCalledWith("messages"));
      expect(drawer()).toBeNull();
    } finally {
      play.mockRestore();
    }
  });

  it("opens a book at a single click", async () => {
    serve();
    const user = userEvent.setup();
    const { router } = renderApp(member, "/app/user/work");
    const d = await opens(user, "Books");
    await user.click(await within(d).findByRole("button", { name: "The help book" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/p/jam/books/help"));
    await waitFor(() => expect(drawer()).toBeNull());
  });

  it("opens a work item at a single click, as its two tabs Item and Books", async () => {
    serve();
    const user = userEvent.setup();
    const { router } = renderApp(member, "/app/user/work");
    const d = await opens(user, "Work");
    await user.click(await within(d).findByText("COV-1"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/work/COV-1"));
    await waitFor(() => expect(drawer()).toBeNull());
    expect(await screen.findByRole("tab", { name: "Item" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getAllByRole("tab").map((t) => t.textContent)).toEqual(["Item", "Books"]);
    await user.click(screen.getByRole("tab", { name: "Books" }));
    expect(screen.getByRole("tab", { name: "Books" })).toHaveAttribute("aria-selected", "true");
  });

  it("keeps the list it showed last, and carries the needs-you dots", async () => {
    serve({ units: [row("COV-1", { needsYou: true })], rail: railOf([chan("chn_ops", "ops", "room", { needsYou: true })]) });
    const user = userEvent.setup();
    renderApp(member, "/app/user/work");
    await waitFor(() => expect(within(burger()).getByRole("img", { name: "Needs you" })).toBeInTheDocument());
    const d = await opens(user, "Work");
    await waitFor(() => expect(within(within(d).getByRole("tab", { name: /Work/ })).getByRole("img", { name: "Needs you" })).toBeInTheDocument());
    expect(within(within(d).getByRole("tab", { name: /Conversations/ })).getByRole("img", { name: "Needs you" })).toBeInTheDocument();
    expect(within(d).getByRole("tab", { name: /Books/ }).querySelector('[aria-label="Needs you"]')).toBeNull();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(drawer()).toBeNull());
    await user.click(burger());
    await waitFor(() => expect(within(drawer()!).getByRole("tab", { name: /Work/ })).toHaveAttribute("aria-selected", "true"));
  });

  it("shows the home project's map at /app/user/", async () => {
    serve();
    const { router } = renderApp(member, "/app/user/");
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/p/jam/status"));
  });
});
