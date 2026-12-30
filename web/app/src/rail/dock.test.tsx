import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, render, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, useLocation } from "react-router";
import { useEffect } from "react";
import { http, HttpResponse } from "msw";
import { Dock, DockProvider, useDock, type DockValue } from "../dock/Dock";
import { LAYOUT_KEY } from "../dock/layout";
import { BootContext } from "../BootContext";
import { server } from "../test/server";
import { boot } from "../test/render";
import { card } from "../test/card";
import { theme } from "../theme";
import type { AgentItem, ChannelRow, Conversation, LookupResponse, RailResponse, SessionHead, SessionPane } from "../api/types";

const row = (id: string, label: string, kind: string): ChannelRow => ({
  id, label, project: "acme", kind, needsYou: false, phase: "", unread: 0, openAsks: 0, lastSeq: 1, selected: false, mission: "", session: "", ssh: false, sessionView: "",
});
const agent = (session: string, name: string, mission: string): AgentItem => ({ session, project: "acme", ssh: false, card: card({ session, name, mission }) });
const rail: RailResponse = {
  unreadTotal: 0, history: [], work: [],
  me: [row("chn_ops", "ops", "room"), row("chn_dm", "acme-42", "dm")],
  agents: [agent("ses_ed", "editor", "Keep the books"), agent("ses_rb", "review-bot", "Review PRs"), agent("ses_w", "acme-42", "Fix the login test")],
};
const conv = (channelId: string, label: string, over: Partial<Conversation> = {}): Conversation => ({
  channelId, label, kind: "room", project: "acme", phase: "", needsYou: false, sendTo: channelId, finished: "",
  messages: [], lastSeq: 0, earlier: false, sessionIds: [], sessions: [], canJoin: false, canLeave: true, callIn: [], openAsks: [], session: "", newBoard: false, ...over,
});
const convs: Record<string, Conversation> = {
  chn_ops: conv("chn_ops", "ops", { sessionIds: ["ses_ed", "ses_rb"] }),
  chn_dm: conv("chn_dm", "acme-42", { kind: "dm", sessionIds: ["ses_w"] }),
  chn_log: conv("chn_log", "ACME-42", { kind: "work" }),
  chn_home: conv("chn_home", "acme-42", { kind: "dm", session: "ses_w", sessionIds: ["ses_w"] }),
};

const head: SessionHead = {
  id: "ses_w", label: "acme-42", kind: "ticket", ticket: "", role: "coder", project: "acme", owner: "",
  state: { label: "acme-42", text: "is idle", tool: "", class: "idle" }, since: "4m", openAsks: 0,
  cost: "", turnCost: "", tokens: "", context: "", contextTip: "", uptime: "1h", mission: "", ssh: "",
  canRelease: false, canRestart: false, canEnd: false, canUpgrade: false, ops: false,
  canInterrupt: false, canCompact: false, canClear: false, restartLabel: "Restart", upgradeState: "", imageStale: false, channel: "chn_home", card: card(),
};
const sessionPane: SessionPane = {
  id: "ses_w", tab: "status", previews: [], previewsOff: false, boards: [], files: [], asks: [], links: [], status: [], streams: [], eventsOff: false,
};

const found: LookupResponse = {
  conversations: [{ row: row("chn_old", "old-dm", "dm"), finished: "2026-11-12T16:00:00Z", why: "ended", match: null }],
  sessions: [{ session: "ses_42", label: "acme-42", kind: "ticket", mission: "Fix the flaky login test", ended: "2026-11-12T16:05:00Z", match: null }],
};

let dock: DockValue;
let where = "";
function Grab() {
  const d = useDock();
  const loc = useLocation();
  useEffect(() => { dock = d; where = loc.pathname; });
  return null;
}

let reads: string[] = [];

const mount = (path = "/app/user/", b = boot) => render(
  <MantineProvider theme={theme} env="test">
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <BootContext.Provider value={b}>
        <MemoryRouter initialEntries={[path]}>
          <DockProvider>
            <Grab />
            <div style={{ width: 1200, height: 800 }}><Dock /></div>
          </DockProvider>
        </MemoryRouter>
      </BootContext.Provider>
    </QueryClientProvider>
  </MantineProvider>,
);

const panel = (id: string) => dock.api!.getPanel(id);
const ids = () => dock.api!.panels.map((p) => p.id).sort();
const info = () => panel("session-info")!.view.content.element;

beforeEach(() => {
  localStorage.clear();
  reads = [];
  server.use(
    http.get("/app/user/api/rail", () => HttpResponse.json(rail)),
    http.get("/app/user/api/conversations/:c", ({ params }) => HttpResponse.json(convs[params.c as string])),
    http.get("/app/user/api/conversations/:c/presence", () => HttpResponse.json({ sessions: [] })),
    http.post("/app/user/api/conversations/:c/read", ({ params }) => {
      reads.push(params.c as string);
      return new HttpResponse(null, { status: 204 });
    }),
    http.get("/app/user/api/lookup", () => HttpResponse.json(found)),
  );
});

afterEach(() => { vi.restoreAllMocks(); });

describe("the rail's dock panels", () => {
  it("draws the rail, whose row opens its conversation's panel in place of navigating", async () => {
    const user = userEvent.setup();
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    const me = await within(panel("rail")!.view.content.element).findByRole("list", { name: "Me" });
    await user.click(within(me).getByText("ops"));
    expect(ids()).toEqual(["conversation:chn_ops", "rail", "session-info"]);
    expect(dock.api!.activePanel?.id).toBe("conversation:chn_ops");
    expect(where).toBe("/app/user/");
    const pane = panel("conversation:chn_ops")!.view.content.element;
    expect(await within(pane).findByRole("textbox")).toBeInTheDocument();

    await user.click(within(me).getByText("acme-42"));
    expect(dock.api!.activePanel?.id).toBe("conversation:chn_dm");
    await user.click(within(me).getByText("ops"));
    expect(ids()).toEqual(["conversation:chn_dm", "conversation:chn_ops", "rail", "session-info"]);
    expect(dock.api!.activePanel?.id).toBe("conversation:chn_ops");
    await waitFor(() => expect(within(me).getByText("ops").closest("a")).toHaveAttribute("data-active"));
  });

  it("opens a session's panel from its card", async () => {
    const user = userEvent.setup();
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    const agents = await within(panel("rail")!.view.content.element).findByRole("list", { name: "Agents" });
    await user.click(within(agents).getByRole("link", { name: "editor" }));
    expect(dock.api!.activePanel?.id).toBe("session:ses_ed");
    expect(where).toBe("/app/user/");
  });

  it("shows in Session info the sessions of the last active conversation", async () => {
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    expect(within(info()).getByText("Open a conversation to see its sessions.")).toBeInTheDocument();

    act(() => dock.open("conversation", "chn_ops"));
    const names = async () => (await within(info()).findAllByRole("link")).map((a) => a.getAttribute("aria-label"));
    await waitFor(async () => expect(await names()).toEqual(["editor", "review-bot"]));
    expect(within(info()).getByRole("link", { name: "editor" })).toHaveAttribute("href", "/app/user/s/ses_ed");

    act(() => dock.open("conversation", "chn_dm"));
    await waitFor(async () => expect(await names()).toEqual(["acme-42"]));

    // Another kind's panel leaves Session info on the last conversation.
    act(() => dock.open("rail"));
    act(() => dock.open("conversation", "chn_ops"));
    await waitFor(async () => expect(await names()).toEqual(["editor", "review-bot"]));
    act(() => dock.open("rail"));
    expect(await names()).toEqual(["editor", "review-bot"]);

    act(() => panel("conversation:chn_ops")!.api.close());
    await waitFor(async () => expect(await names()).toEqual(["acme-42"]));
  });

  it("finds the last active conversation for a Session info opened again", async () => {
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("conversation", "chn_ops"));
    act(() => dock.open("session", "ses_ed"));
    expect(panel("session:ses_ed")!.group).toBe(panel("conversation:chn_ops")!.group);
    act(() => panel("session-info")!.api.close());
    await act(async () => {});
    act(() => dock.open("session-info"));
    expect((await within(info()).findAllByRole("link")).map((a) => a.getAttribute("aria-label"))).toEqual(["editor", "review-bot"]);
  });

  it("follows the conversation in front of its group after a reload, with the rail active", async () => {
    const first = mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("conversation", "chn_ops"));
    act(() => dock.open("rail"));
    await waitFor(() => expect(Object.keys(JSON.parse(localStorage.getItem(LAYOUT_KEY) ?? "{}").layout?.panels ?? {})).toContain("conversation:chn_ops"), { timeout: 2000 });
    first.unmount();

    mount();
    await waitFor(() => expect(panel("conversation:chn_ops")).toBeDefined());
    expect(dock.api!.activePanel?.id).toBe("rail");
    expect((await within(info()).findAllByRole("link")).map((a) => a.getAttribute("aria-label"))).toEqual(["editor", "review-bot"]);
    const me = await within(panel("rail")!.view.content.element).findByRole("list", { name: "Me" });
    await waitFor(() => expect(within(me).getByText("ops").closest("a")).toHaveAttribute("data-active"));
  });

  it("opens a lookup result's panel, and leaves a click with a modifier to the browser", async () => {
    const user = userEvent.setup();
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    const rail = panel("rail")!.view.content.element;
    await user.type(within(rail).getByRole("textbox", { name: "Look up conversations and sessions" }), "acme");
    const conv = await within(rail).findByRole("link", { name: /old-dm/ });
    expect(conv).toHaveAttribute("href", "/app/user/c/chn_old");
    await user.keyboard("{Control>}");
    await user.click(conv);
    await user.keyboard("{/Control}");
    expect(panel("conversation:chn_old")).toBeUndefined();

    await user.click(conv);
    expect(dock.api!.activePanel?.id).toBe("conversation:chn_old");
    await user.click(within(rail).getByRole("link", { name: /Fix the flaky login test/ }));
    expect(dock.api!.activePanel?.id).toBe("session:ses_42");
    expect(where).toBe("/app/user/");
  });

  it("draws a session's home under the session's header, whose tabs open their panels", async () => {
    server.use(
      http.get("/app/user/api/sessions/:s", () => HttpResponse.json(head)),
      http.get("/app/user/api/sessions/:s/pane/:tab", () => HttpResponse.json(sessionPane)),
    );
    const user = userEvent.setup();
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("conversation", "chn_home"));
    const pane = panel("conversation:chn_home")!.view.content.element;
    expect(await within(pane).findByRole("textbox")).toBeInTheDocument();
    await user.click(await within(pane).findByRole("tab", { name: "Status" }));
    await waitFor(() => expect(panel("status")).toBeDefined());
    expect(panel("status")!.group).not.toBe(panel("conversation:chn_home")!.group);
    expect(within(pane).queryByRole("complementary", { name: "Session pane" })).toBeNull();
  });

  it("marks read only the conversation in front of its group, with the dock drawn", async () => {
    const withMessage = (c: Conversation) => ({ ...c, lastSeq: 5 });
    server.use(http.get("/app/user/api/conversations/:c", ({ params }) => HttpResponse.json(withMessage(convs[params.c as string]!))));
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("conversation", "chn_ops"));
    await waitFor(() => expect(reads).toContain("chn_ops"));
    act(() => dock.open("conversation", "chn_dm"));
    await waitFor(() => expect(reads).toContain("chn_dm"));
    reads = [];
    act(() => { document.dispatchEvent(new Event("visibilitychange")); });
    await waitFor(() => expect(reads).toEqual(["chn_dm"]));
  });

  it("marks nothing read under a page that hides the dock", async () => {
    server.use(http.get("/app/user/api/conversations/:c", ({ params }) => HttpResponse.json({ ...convs[params.c as string]!, lastSeq: 5 })));
    mount("/app/user/new");
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("conversation", "chn_ops"));
    expect(await within(panel("conversation:chn_ops")!.view.content.element).findByRole("textbox")).toBeInTheDocument();
    act(() => { document.dispatchEvent(new Event("visibilitychange")); });
    await new Promise((r) => setTimeout(r, 100));
    expect(reads).toEqual([]);
  });

  it("claims push focus for the conversation in front of its group, and none under a page that hides the dock", async () => {
    vi.spyOn(document, "hasFocus").mockReturnValue(true);
    const focus: (string | null)[] = [];
    server.use(http.post("/app/user/push/focus", async ({ request }) => {
      focus.push(((await request.json()) as { channel: string | null }).channel);
      return new HttpResponse(null, { status: 204 });
    }));
    const { unmount } = mount("/app/user/", { ...boot, pushFocus: true });
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("conversation", "chn_ops"));
    await waitFor(() => expect(focus.at(-1)).toBe("chn_ops"));
    act(() => dock.open("conversation", "chn_dm"));
    await waitFor(() => expect(focus.at(-1)).toBe("chn_dm"));
    // Back in front, the first claims it again.
    act(() => panel("conversation:chn_ops")!.api.setActive());
    await waitFor(() => expect(focus.at(-1)).toBe("chn_ops"));
    unmount();

    focus.length = 0;
    mount("/app/user/new", { ...boot, pushFocus: true });
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("conversation", "chn_ops"));
    expect(await within(panel("conversation:chn_ops")!.view.content.element).findByRole("textbox")).toBeInTheDocument();
    await new Promise((r) => setTimeout(r, 100));
    expect(focus.filter((c) => c !== null)).toEqual([]);
  });

  it("opens a work log with its unit", async () => {
    mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("conversation", "chn_log"));
    await waitFor(() => expect(panel("conversation:chn_log")).toBeUndefined());
    expect(panel("work-item")!.params).toMatchObject({ param: "ACME-42" });
  });
});
