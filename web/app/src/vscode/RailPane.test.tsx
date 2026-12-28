import { afterEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ScopeRequest, ScopeResponse } from "../api/types";
import type { PaneState, PaneToExt } from "../bridge/protocol";
import { setTransport } from "../api/client";
import { setLiveSource } from "../live/useLiveEvents";
import { boot } from "../test/render";
import { card } from "../test/card";
import { Bridge, install } from "./bridge";
import { fakeHost, json, type Route } from "./fakeHost";
import { Pane } from "./Pane";
import { DOUBLE_CLICK_MS } from "./RailPane";

const SES_A = "ses_0abcdefghjkmnpqrstvwxyz012";
const SES_W = "ses_3abcdefghjkmnpqrstvwxyz012";
const SES_C = "ses_4abcdefghjkmnpqrstvwxyz012";
const CHN_A = "chn_0abcdefghjkmnpqrstvwxyz012";
const CHN_B = "chn_1abcdefghjkmnpqrstvwxyz012";
const CHN_NEW = "chn_2abcdefghjkmnpqrstvwxyz012";
const CHN_LOG = "chn_3abcdefghjkmnpqrstvwxyz012";
const CHN_C = "chn_4abcdefghjkmnpqrstvwxyz012";
const SES_NEW = "ses_2abcdefghjkmnpqrstvwxyz012";
const LEGACY = "legacy:old-thread";
const row = (id: string, label: string, over = {}) => ({
  id, label, project: "p", kind: "room", needsYou: false, phase: "", unread: 0, openAsks: 0, lastSeq: 1, selected: false, mission: "", session: "", ssh: false, sessionView: "", ...over,
});
const rail = {
  me: [
    row(CHN_A, "Ada", { kind: "dm", session: SES_A, ssh: true, needsYou: true, unread: 2, card: card({ session: SES_A, name: "Ada", state: "idle" }) }),
    row(CHN_B, "#design"),
  ],
  work: [{ key: "ACME-42", title: "Fix the flaky login test", log: CHN_LOG, worker: { id: SES_W, label: "acme-42", state: "waiting" }, state: "in-review", unread: 1 }],
  agents: [
    { session: SES_A, ssh: true, card: card({ session: SES_A, name: "Ada", mission: "Keep the books" }) },
    { session: SES_C, ssh: false, card: card({ session: SES_C, name: "carl", mission: "Review PRs" }) },
  ],
  history: [row(LEGACY, "old thread", { kind: "dm" })],
  unreadTotal: 2,
};
// meRow is the Me section's row named name.
const meRow = async (name: RegExp) => within(await screen.findByRole("list", { name: "Me" })).getByRole("button", { name });
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

afterEach(() => {
  setTransport();
  setLiveSource();
  vi.restoreAllMocks();
});

const recipients = { options: [{ to: "user:usr_ann", label: "Ann", kind: "person", project: "test" }] };
const roles = { roles: [{ project: "test", role: "pair", full: "" }] };

function mount(state: PaneState = { signedIn: true, target: null, windows: [] }, routes: Record<string, Route> = {}, b: Partial<typeof boot> = {}) {
  const h = fakeHost({
    "GET /app/user/api/bootstrap": json({ ...boot, newSession: true, ...b }),
    "GET /app/user/api/recipients": json(recipients),
    "GET /app/user/api/session-roles": json(roles),
    "POST /app/user/api/messages": json({ channel: CHN_NEW, seq: 1 }, 201),
    "POST /app/user/api/sessions": json({ id: SES_NEW, name: "pair-01", channel: CHN_NEW }, 201),
    "PUT /app/user/api/rail/order": { kind: "http", status: 204, contentType: "" },
    "GET /app/user/api/rail": json(rail),
    "GET /app/user/api/scope": json({ common: true, hidden: [], projects: ["p"] }),
    ...routes,
  });
  const bridge = new Bridge(h.acquireVsCodeApi(), h.win);
  install(bridge, { signIn: () => bridge.post({ type: "signIn" }) });
  render(<Pane bridge={bridge} name="rail" />);
  act(() => { h.state(state); });
  const intents = () => h.posted.filter((m): m is Extract<PaneToExt, { type: "open" }> => m.type === "open").map((m) => m.intent);
  return { h, intents };
}

describe("the rail pane", () => {
  it("renders Me, Work, Agents, and History in order, under New message and New session", async () => {
    mount();
    const me = await screen.findByRole("list", { name: "Me" });
    expect(screen.getAllByRole("heading").map((h) => h.textContent)).toEqual(["Me", "Work", "Agents", "History (before the upgrade)"]);
    expect(within(me).getAllByRole("listitem").map((li) => li.textContent)).toEqual([expect.stringContaining("Ada"), expect.stringContaining("#design")]);
    expect(within(screen.getByRole("list", { name: "Work" })).getByText("ACME-42")).toBeInTheDocument();
    expect(within(screen.getByRole("list", { name: "Agents" })).getAllByRole("listitem")).toHaveLength(2);
    expect(screen.getByRole("button", { name: "New message" })).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "New session" })).toBeInTheDocument();
  });

  it("keeps the Work section and Me's work logs, having no Work tab", async () => {
    mount(undefined, { "GET /app/user/api/rail": json({ ...rail, me: [...rail.me, row(CHN_LOG, "ACME-42", { kind: "work" })] }) });
    const me = await screen.findByRole("list", { name: "Me" });
    expect(within(me).getByText("ACME-42")).toBeInTheDocument();
    expect(within(screen.getByRole("list", { name: "Work" })).getByText("ACME-42")).toBeInTheDocument();
  });

  it("a Me row shows its session's state or its kind, the needs-you dot, and its unread", async () => {
    mount();
    const ada = await meRow(/Ada/);
    expect(within(ada).getByText("idle")).toBeInTheDocument();
    expect(within(ada).getByLabelText("Needs you")).toBeInTheDocument();
    expect(within(ada).getByLabelText("2 unread")).toBeInTheDocument();
    const design = await meRow(/#design/);
    expect(within(design).getByText("room")).toBeInTheDocument();
    expect(within(design).queryByLabelText("Needs you")).toBeNull();
  });

  it("Unread keeps the Me rows with unread or needing you; All shows them all again", async () => {
    mount({ signedIn: true, target: null, windows: [] }, { "GET /app/user/api/rail": json({ ...rail, me: [...rail.me, row(CHN_C, "#ops", { unread: 1 })] }) });
    const me = await screen.findByRole("list", { name: "Me" });
    await userEvent.click(screen.getByRole("radio", { name: "Unread" }));
    expect(within(me).queryByText("#design")).toBeNull();
    expect(within(me).getByText("Ada")).toBeInTheDocument();
    expect(within(me).getByText("#ops")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("radio", { name: "All" }));
    expect(within(me).getByText("#design")).toBeInTheDocument();
  });

  it("nothing in any section says how to start", async () => {
    mount(undefined, { "GET /app/user/api/rail": json({ me: [], work: [], agents: [], history: [], unreadTotal: 0 }) });
    expect(await screen.findByText("No conversations yet. Start one with New message.")).toBeInTheDocument();
  });

  it("a work row opens its log; its worker opens the worker's session tab", async () => {
    const { intents } = mount();
    await userEvent.click(await screen.findByRole("button", { name: /ACME-42/ }));
    await sleep(DOUBLE_CLICK_MS + 50);
    expect(intents()).toEqual([{ kind: "go", channel: CHN_LOG, session: SES_W }]);
    await userEvent.click(screen.getByRole("button", { name: "Open acme-42's session view" }));
    await vi.waitFor(() => expect(intents()).toHaveLength(2));
    expect(intents()[1]).toEqual({ kind: "sessionTab", id: SES_W });
    expect(within(screen.getByRole("list", { name: "Work" })).getByLabelText("1 unread")).toBeInTheDocument();
  });

  it("a card's click opens its session's tab; a double-click its studio window, when it may SSH", async () => {
    const { intents } = mount();
    const agents = await screen.findByRole("list", { name: "Agents" });
    await userEvent.click(within(agents).getByRole("button", { name: /carl/ }));
    await vi.waitFor(() => expect(intents()).toEqual([{ kind: "sessionTab", id: SES_C }]));
    await userEvent.dblClick(within(agents).getByRole("button", { name: /Ada/ }));
    await sleep(DOUBLE_CLICK_MS * 2);
    expect(intents()[1]).toEqual({ kind: "session", id: SES_A });
    expect(intents()).toHaveLength(2);
    await userEvent.dblClick(within(agents).getByRole("button", { name: /carl/ }));
    await vi.waitFor(() => expect(intents()).toHaveLength(3));
    expect(intents()[2]).toEqual({ kind: "sessionTab", id: SES_C });
  });

  it("the active session tab's card is highlighted", async () => {
    mount({ signedIn: true, target: null, windows: [], activeSession: SES_C });
    const agents = await screen.findByRole("list", { name: "Agents" });
    expect(within(agents).getByRole("button", { name: /carl/ })).toHaveAttribute("data-active", "true");
    expect(within(agents).getByRole("button", { name: /Ada/ })).not.toHaveAttribute("data-active");
  });

  it("History is collapsed; opened, its row goes to the legacy conversation", async () => {
    const { intents } = mount();
    const toggle = await screen.findByRole("button", { name: "History (before the upgrade)" });
    expect(screen.queryByRole("button", { name: /old thread/ })).toBeNull();
    await userEvent.click(toggle);
    await userEvent.click(await screen.findByRole("button", { name: /old thread/ }));
    await sleep(DOUBLE_CLICK_MS + 50);
    expect(intents()).toEqual([{ kind: "go", channel: LEGACY, session: "" }]);
  });

  it("dragging a Me row onto another moves it there and saves Me's order", async () => {
    // The server serves the order it saved.
    let served = rail;
    const { h } = mount(undefined, {
      "GET /app/user/api/rail": () => json(served),
      "PUT /app/user/api/rail/order": () => {
        served = { ...rail, me: [rail.me[1]!, rail.me[0]!] };
        return { kind: "http", status: 204, contentType: "" };
      },
    });
    const me = await screen.findByRole("list", { name: "Me" });
    const [ada, design] = within(me).getAllByRole("listitem");
    fireEvent.dragStart(design!);
    fireEvent.dragOver(ada!);
    fireEvent.drop(ada!);
    await vi.waitFor(() => expect(within(me).getAllByRole("listitem").map((li) => li.textContent)).toEqual([expect.stringContaining("#design"), expect.stringContaining("Ada")]));
    await vi.waitFor(() => expect(h.requests).toContainEqual(expect.objectContaining({ method: "PUT", path: "/app/user/api/rail/order", json: { section: "me", ids: [CHN_B, CHN_A] } })));
  });

  it("dragging a card saves Agents' order", async () => {
    const { h } = mount();
    const agents = await screen.findByRole("list", { name: "Agents" });
    const [ada, carl] = within(agents).getAllByRole("listitem");
    fireEvent.dragStart(ada!);
    fireEvent.dragOver(carl!);
    fireEvent.drop(carl!);
    await vi.waitFor(() => expect(h.requests).toContainEqual(expect.objectContaining({ method: "PUT", path: "/app/user/api/rail/order", json: { section: "agents", ids: [SES_C, SES_A] } })));
  });

  it("highlights the active conversation, and follows it", async () => {
    const { h } = mount({ signedIn: true, target: null, windows: [], active: CHN_B });
    const design = (await screen.findByText("#design")).closest("button")!;
    expect(design).toHaveAttribute("data-active");
    expect(await meRow(/Ada/)).not.toHaveAttribute("data-active");
    act(() => { h.state({ signedIn: true, target: null, windows: [], active: CHN_A }); });
    await vi.waitFor(async () => expect(await meRow(/Ada/)).toHaveAttribute("data-active"));
    expect(screen.getByText("#design").closest("button")).not.toHaveAttribute("data-active");
  });

  it("no newSession in the bootstrap: no New session button", async () => {
    mount(undefined, {}, { newSession: false });
    expect(await meRow(/Ada/)).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "New message" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "New session" })).toBeNull();
  });

  it("New message: pick, write, send, then go to the new conversation", async () => {
    const { intents } = mount();
    await userEvent.click(await screen.findByRole("button", { name: "New message" }));
    await userEvent.click(await screen.findByRole("button", { name: /Ann/ }));
    expect(await screen.findByText("to Ann")).toBeInTheDocument();
    await userEvent.type(screen.getByRole("textbox", { name: "Message Ann" }), "hello Ann");
    await userEvent.click(screen.getByRole("button", { name: /Send/ }));
    await vi.waitFor(() => expect(intents()).toEqual([{ kind: "go", channel: CHN_NEW, session: "" }]));
    await vi.waitFor(() => expect(screen.queryByText("to Ann")).toBeNull());
  });

  it("the message composer fills the pane and takes the focus", async () => {
    mount();
    await userEvent.click(await screen.findByRole("button", { name: "New message" }));
    await userEvent.click(await screen.findByRole("button", { name: /Ann/ }));
    await screen.findByText("to Ann");
    expect(document.querySelector("[data-full-screen]")).not.toBeNull();
    await vi.waitFor(() => expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "Message Ann" })));
  });

  it("New session: start, then go to its conversation", async () => {
    const { intents } = mount();
    await userEvent.click(await screen.findByRole("button", { name: "New session" }));
    await userEvent.click(await screen.findByRole("radio", { name: "pair" }));
    await userEvent.click(screen.getByRole("button", { name: "Start" }));
    await vi.waitFor(() => expect(intents()).toEqual([{ kind: "go", channel: CHN_NEW, session: SES_NEW }]));
  });

  it("cancelling the picker or the message posts nothing", async () => {
    const { intents } = mount();
    await userEvent.click(await screen.findByRole("button", { name: "New message" }));
    await screen.findByRole("button", { name: /Ann/ });
    await userEvent.keyboard("{Escape}");
    await vi.waitFor(() => expect(screen.queryByRole("button", { name: /Ann/ })).toBeNull());
    await userEvent.click(screen.getByRole("button", { name: "New message" }));
    await userEvent.click(await screen.findByRole("button", { name: /Ann/ }));
    await screen.findByText("to Ann");
    await userEvent.keyboard("{Escape}");
    await vi.waitFor(() => expect(screen.queryByText("to Ann")).toBeNull());
    await sleep(DOUBLE_CLICK_MS + 50);
    expect(intents()).toEqual([]);
  });

  it("a failed send keeps the message open and posts nothing", async () => {
    const { intents } = mount(undefined, { "POST /app/user/api/messages": json({ error: "boom", code: "internal" }, 500) });
    await userEvent.click(await screen.findByRole("button", { name: "New message" }));
    await userEvent.click(await screen.findByRole("button", { name: /Ann/ }));
    await userEvent.type(await screen.findByRole("textbox", { name: "Message Ann" }), "hello");
    await userEvent.click(screen.getByRole("button", { name: /Send/ }));
    await sleep(300);
    expect(screen.getByText("to Ann")).toBeInTheDocument();
    expect(intents()).toEqual([]);
  });

  it("a click posts go after DOUBLE_CLICK_MS", async () => {
    const { intents } = mount();
    await userEvent.click(await meRow(/Ada/));
    expect(intents()).toEqual([]);
    await sleep(DOUBLE_CLICK_MS + 50);
    expect(intents()).toEqual([{ kind: "go", channel: CHN_A, session: SES_A }]);
  });

  it("a double-click on an SSH-able session posts session, and no go", async () => {
    const { intents } = mount();
    await userEvent.dblClick(await meRow(/Ada/));
    await sleep(DOUBLE_CLICK_MS * 2);
    expect(intents()).toEqual([{ kind: "session", id: SES_A }]);
  });

  it("a double-click on a row without a session posts go once", async () => {
    const { intents } = mount();
    await userEvent.dblClick(await meRow(/#design/));
    await sleep(DOUBLE_CLICK_MS * 2);
    expect(intents()).toEqual([{ kind: "go", channel: CHN_B, session: "" }]);
  });

  it("▣ marks the Me rows and cards whose session has a window", async () => {
    mount({ signedIn: true, target: null, windows: [SES_A] });
    const ada = await meRow(/Ada/);
    expect(screen.getAllByLabelText("Has a window open")).toHaveLength(2);
    expect(ada).toContainElement(screen.getAllByLabelText("Has a window open")[0]!);
    expect(within(screen.getByRole("list", { name: "Agents" })).getAllByLabelText("Has a window open")).toHaveLength(1);
  });

  describe("the scope picker", () => {
    // scopedRail has rows in p, in web, and in Common.
    const scopedRail = {
      ...rail,
      me: [...rail.me, row(CHN_C, "#web", { project: "web" }), row(CHN_NEW, "bob", { kind: "dm", project: "" })],
      work: [{ ...rail.work[0]!, project: "p" }, { ...rail.work[0]!, key: "WEB-1", log: CHN_NEW, project: "web" }],
      agents: [{ ...rail.agents[0]!, project: "p" }, { ...rail.agents[1]!, project: "web" }],
    };
    // serve answers the rail and the scope, saving each PUT api/scope.
    const serve = (scope: ScopeResponse, r: unknown = scopedRail) => {
      let saved = scope;
      const routes: Record<string, Route> = {
        "GET /app/user/api/rail": json(r),
        "GET /app/user/api/scope": () => json(saved),
        "PUT /app/user/api/scope": (req) => {
          saved = { ...saved, ...(req.json as ScopeRequest) };
          return { kind: "http", status: 204, contentType: "" };
        },
      };
      return { routes, set: (s: ScopeResponse) => { saved = s; } };
    };
    const scope = (over: Partial<ScopeResponse> = {}): ScopeResponse => ({ common: true, hidden: [], projects: ["p", "web"], ...over });
    const list = (name: string) => screen.getByRole("list", { name });
    // scopeList is the open picker's list. The pane's real MantineProvider
    // hides a popover whose target has no size, as everything in jsdom.
    const scopeList = () => screen.findByRole("group", { name: "Scope", hidden: true });

    it("sits at the top of the rail, and limits Me, Work, and Agents to the scope, but not the History", async () => {
      mount(undefined, serve(scope({ common: false, hidden: ["web"] })).routes);
      const picker = await screen.findByRole("button", { name: "p" });
      expect(picker.compareDocumentPosition(screen.getByRole("button", { name: "New message" })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      const me = await screen.findByRole("list", { name: "Me" });
      expect(within(me).getByText("Ada")).toBeInTheDocument();
      expect(within(me).queryByText("#web")).toBeNull();
      expect(within(me).queryByText("bob")).toBeNull();
      expect(within(list("Work")).getByText("ACME-42")).toBeInTheDocument();
      expect(within(list("Work")).queryByText("WEB-1")).toBeNull();
      expect(within(list("Agents")).queryByRole("button", { name: /carl/ })).toBeNull();
      expect(within(list("Agents")).getByRole("button", { name: /Ada/ })).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "History (before the upgrade)" })).toBeInTheDocument();
    });

    it("a change saves the scope, and the rows follow it", async () => {
      const { h } = mount(undefined, serve(scope()).routes);
      await userEvent.click(await screen.findByRole("button", { name: "All projects" }));
      await userEvent.click(within(await scopeList()).getByRole("checkbox", { name: "web", hidden: true }));
      await vi.waitFor(() => expect(h.requests).toContainEqual(expect.objectContaining({ method: "PUT", path: "/app/user/api/scope", json: { common: true, hidden: ["web"] } })));
      await vi.waitFor(() => expect(within(list("Me")).queryByText("#web")).toBeNull());
      expect(within(list("Me")).getByText("bob")).toBeInTheDocument();
      expect(within(list("Work")).queryByText("WEB-1")).toBeNull();
      expect(within(list("Agents")).queryByRole("button", { name: /carl/ })).toBeNull();
      expect(screen.getByRole("button", { name: "Common, p" })).toBeInTheDocument();
    });

    it("follows a change from another client on the changed signal", async () => {
      const s = serve(scope());
      const { h } = mount(undefined, s.routes);
      expect(await screen.findByRole("button", { name: "All projects" })).toBeInTheDocument();
      expect(within(list("Me")).getByText("#web")).toBeInTheDocument();
      s.set(scope({ hidden: ["web"] }));
      act(() => { h.live("changed"); });
      expect(await screen.findByRole("button", { name: "Common, p" })).toBeInTheDocument();
      await vi.waitFor(() => expect(within(list("Me")).queryByText("#web")).toBeNull());
    });

    it("with every row out of scope, says Nothing in your scope, whose link opens the picker", async () => {
      mount(undefined, serve(scope({ common: false, hidden: ["p", "web"] }), { ...scopedRail, history: [] }).routes);
      expect(await screen.findByText(/Nothing in your scope/)).toBeInTheDocument();
      expect(screen.queryByRole("list", { name: "Me" })).toBeNull();
      expect(screen.queryByRole("group", { name: "Scope", hidden: true })).toBeNull();
      await userEvent.click(screen.getByRole("button", { name: "Choose projects" }));
      expect(await scopeList()).toBeInTheDocument();
    });

    it("says Nothing in your scope with every row but the History out of scope", async () => {
      mount(undefined, serve(scope({ common: false, hidden: ["p", "web"] })).routes);
      expect(await screen.findByText(/Nothing in your scope/)).toBeInTheDocument();
      expect(screen.queryByRole("list", { name: "Me" })).toBeNull();
    });

    it("with only Me's rows out of scope, Me says Nothing in your scope", async () => {
      const meOut = { ...scopedRail, me: [row(CHN_C, "#web", { project: "web" })] };
      mount(undefined, serve(scope({ hidden: ["web"] }), meOut).routes);
      expect(await screen.findByRole("list", { name: "Work" })).toBeInTheDocument();
      expect(screen.getByText(/Nothing in your scope/)).toBeInTheDocument();
      expect(screen.queryByText("No conversations.")).toBeNull();
    });

    it("holds the rows until the scope loads, so rows out of it don't flash", async () => {
      let answer: (r: ReturnType<typeof json>) => void = () => {};
      const { h } = mount(undefined, {
        ...serve(scope()).routes,
        "GET /app/user/api/scope": () => new Promise((r) => { answer = r; }),
      });
      await vi.waitFor(() => expect(h.requests).toContainEqual(expect.objectContaining({ path: "/app/user/api/rail" })));
      await sleep(50);
      expect(screen.queryByText("#web")).toBeNull();
      act(() => answer(json(scope({ hidden: ["web"] }))));
      expect(await screen.findByRole("list", { name: "Me" })).toBeInTheDocument();
      expect(screen.queryByText("#web")).toBeNull();
    });
  });

  it("signed out shows Sign in", async () => {
    const { h } = mount({ signedIn: false, target: null });
    expect(await screen.findByText("Sign in to Jam to see your conversations.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "New message" })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Sign in" }));
    expect(h.posted).toContainEqual({ type: "signIn" });
  });
});
