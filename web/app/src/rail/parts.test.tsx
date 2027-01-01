import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, useLocation } from "react-router";
import { http, HttpResponse } from "msw";
import { useEffect, useMemo, useState } from "react";
import type { DockviewApi } from "dockview-react";
import { server } from "../test/server";
import { card } from "../test/card";
import { boot } from "../test/render";
import { theme } from "../theme";
import { BootContext } from "../BootContext";
import { Inner } from "../dock/Inner";
import { TabContext, type TabParams } from "../dock/tab";
import type { TabKind } from "../dock/kinds";
import type { AgentItem, Conversation, RailResponse, SessionActivity, SessionHead, SessionPane } from "../api/types";

// The conversation and session tabs' parts (the architecture book's stage
// page, Tab kinds and Session status), in a tab's inner dock.

const agent = (session: string, name: string): AgentItem => ({ session, project: "acme", ssh: false, card: card({ session, name }) });
const rail: RailResponse = {
  unreadTotal: 0, history: [], me: [], work: [],
  agents: [agent("ses_ed", "editor"), agent("ses_rb", "review-bot"), agent("ses_x", "elsewhere")],
};
const LIVE: Record<string, string> = { ses_ed: "editor", ses_rb: "review-bot", ses_x: "elsewhere", ses_out: "outside" };
const head = (id: string): SessionHead => ({
  id, label: LIVE[id]!, kind: "standing", ticket: "", role: "jam-ic", project: "acme", owner: "",
  state: { label: id, text: "is idle", tool: "", class: "idle" }, since: "4m", openAsks: 0,
  cost: "", turnCost: "", tokens: "", context: "", contextTip: "", uptime: "1h", mission: "", ssh: "",
  canRelease: false, canRestart: false, canEnd: false, canUpgrade: false, ops: false,
  canInterrupt: false, canCompact: false, canClear: false, restartLabel: "Restart", restartWarning: "", upgradeState: "", imageStale: false, channel: `chn_${id}`, card: card(),
});
const pane = (id: string, tab: string): SessionPane => ({
  id, tab, previews: [{ name: `web-${id}`, port: 5173, url: "https://p.example/", frame: false }], previewsOff: false,
  boards: [], files: [], asks: [], links: [], status: [{ name: "session", value: `facts of ${id}` }], streams: [], eventsOff: false,
});
const activity = (label: string): SessionActivity => ({
  messages: [], pageFirst: "", pageLast: "", earlier: false, later: false, turns: [], limited: [], sendTo: "", dmChannel: "", ended: false, label,
});
const conv = (channelId: string, kind: string, sessionIds: string[], session = ""): Conversation => ({
  channelId, label: channelId, kind, project: "acme", phase: "live", needsYou: false, sendTo: channelId, finished: "",
  messages: [], lastSeq: 0, earlier: false, sessionIds, sessions: [], canJoin: false, canLeave: false,
  callIn: [], openAsks: [], session, newBoard: false,
});
const CONVS: Record<string, Conversation> = {
  chn_dm: conv("chn_dm", "dm", ["ses_rb"], "ses_rb"),
  chn_ops: conv("chn_ops", "room", ["ses_ed", "ses_rb"]),
  chn_quiet: conv("chn_quiet", "room", []),
  chn_out: conv("chn_out", "dm", ["ses_out"], "ses_out"),
  chn_new: { ...conv("chn_new", "room", ["ses_ed"]), lastSeq: 5 },
};
let reads: string[] = [];

function serve() {
  server.use(
    http.get("/app/user/api/rail", () => HttpResponse.json(rail)),
    http.get("/app/user/api/conversations/:c", ({ params }) => HttpResponse.json(CONVS[params.c as string])),
    http.get("/app/user/api/conversations/:c/presence", () => HttpResponse.json({ sessions: [] })),
    http.post("/app/user/api/conversations/:c/read", ({ params }) => { reads.push(params.c as string); return new HttpResponse(null, { status: 204 }); }),
    http.get("/app/user/api/sessions/:id", ({ params }) => HttpResponse.json(head(params.id as string))),
    http.get("/app/user/api/sessions/:id/activity", ({ params }) => HttpResponse.json(activity(LIVE[params.id as string]!))),
    http.get("/app/user/api/sessions/:id/pane/:tab", ({ params }) => HttpResponse.json(pane(params.id as string, params.tab as string))),
  );
}

let api: DockviewApi;
let params: TabParams;
let where = "";
let showTab: (on: boolean) => void;

function Where() {
  const l = useLocation();
  useEffect(() => { where = l.pathname + l.search; });
  return null;
}

// Tab holds a tab's params and whether it's in front, as the stage's tab
// panel does.
function Tab({ kind, param, peek, session, hidden }: { kind: TabKind; param: string; peek?: boolean; session?: boolean; hidden?: boolean }) {
  const [p, setP] = useState<TabParams>({ kind, param });
  const [visible, setVisible] = useState(!hidden);
  useEffect(() => { params = p; });
  useEffect(() => { showTab = setVisible; }, []);
  const tab = useMemo(() => ({ params: p, visible, setParams: (patch: Record<string, unknown>) => setP((o) => ({ ...o, ...patch })) }), [p, visible]);
  return (
    <TabContext.Provider value={tab}>
      <Inner kind={kind} param={param} peek={peek} session={session} onReady={(a) => { api = a; }} />
    </TabContext.Provider>
  );
}

const mount = (kind: TabKind, param: string, at = "/app/user/", o: { peek?: boolean; session?: boolean; hidden?: boolean } = {}) => render(
  <MantineProvider theme={theme} env="test">
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <BootContext.Provider value={boot}>
        <MemoryRouter initialEntries={[at]}>
          <Where />
          <div style={{ width: 1200, height: 800 }}><Tab kind={kind} param={param} {...o} /></div>
        </MemoryRouter>
      </BootContext.Provider>
    </QueryClientProvider>
  </MantineProvider>,
);

const ready = () => waitFor(() => expect(api).toBeDefined());
const part = (id: string) => api.getPanel(id)!.view.content.element;
// front brings the part forward in its group, which draws it, and is it.
const front = (id: string) => { act(() => api.getPanel(id)!.api.setActive()); return part(id); };
const status = () => within(part("session-status")).findByRole("region", { name: "Session status" });
const pressed = async () => (await within(await status()).findAllByRole("button", { pressed: true })).map((b) => b.getAttribute("aria-label"));

beforeEach(() => {
  localStorage.clear();
  reads = [];
  vi.stubGlobal("EventSource", class { static CLOSED = 2; readyState = 1; addEventListener() {} close() {} });
  serve();
});
afterEach(() => { vi.unstubAllGlobals(); (api as unknown) = undefined; });

describe("a conversation tab's parts", () => {
  it("shows the conversation, and the cards of its sessions in session-status", async () => {
    mount("conversation", "chn_ops");
    await ready();
    expect(await within(part("conversation")).findByText("chn_ops")).toBeInTheDocument();
    const cards = await within(await status()).findAllByRole("button", { pressed: false });
    expect(cards.map((b) => b.getAttribute("aria-label"))).toContain("review-bot");
    expect(within(await status()).queryByRole("button", { name: "elsewhere" })).toBeNull();
  });

  it("picks the agent in a DM with one, and shows its facts under its card", async () => {
    mount("conversation", "chn_dm");
    await ready();
    await waitFor(async () => expect(await pressed()).toEqual(["review-bot"]));
    expect(await within(part("session-status")).findByText("facts of ses_rb")).toBeInTheDocument();
    expect(await within(front("previews")).findByText("web-ses_rb")).toBeInTheDocument();
  });

  it("picks the first card in a room, and another on a click, for the session parts too", async () => {
    const user = userEvent.setup();
    mount("conversation", "chn_ops");
    await ready();
    await waitFor(async () => expect(await pressed()).toEqual(["editor"]));
    expect(await within(front("previews")).findByText("web-ses_ed")).toBeInTheDocument();
    expect(within(part("session-status")).getByText("facts of ses_ed")).toBeInTheDocument();

    await user.click(within(await status()).getByRole("button", { name: "review-bot" }));
    await waitFor(async () => expect(await pressed()).toEqual(["review-bot"]));
    expect(params.pick).toBe("ses_rb");
    expect(await within(front("previews")).findByText("web-ses_rb")).toBeInTheDocument();
    expect(await within(part("session-status")).findByText("facts of ses_rb")).toBeInTheDocument();
    expect(within(part("session-status")).queryByText("facts of ses_ed")).toBeNull();
  });

  it("opens a session's view from its card's name", async () => {
    const user = userEvent.setup();
    mount("conversation", "chn_ops");
    await ready();
    await user.click(await within(await status()).findByRole("button", { name: "Open review-bot's session view" }));
    expect(where).toBe("/app/user/s/ses_rb");
  });

  it("shows a session it may see with no card by its facts alone", async () => {
    mount("conversation", "chn_out");
    await ready();
    expect(await within(part("session-status")).findByText("facts of ses_out")).toBeInTheDocument();
    expect(await within(front("previews")).findByText("web-ses_out")).toBeInTheDocument();
  });

  it("shows no session parts with no session", async () => {
    mount("conversation", "chn_quiet");
    await ready();
    expect(await within(part("conversation")).findByText("chn_quiet")).toBeInTheDocument();
    await waitFor(() => expect(api.getPanel("thinking")!.group.api.isVisible).toBe(false));
    expect(api.getPanel("session-status")!.group.api.isVisible).toBe(false);
    expect(api.getPanel("conversation")!.group.api.isVisible).toBe(true);
    expect(within(front("previews")).getByText("No session you may see is in this conversation.")).toBeInTheDocument();
  });

  it("marks the conversation read only while it's on screen", async () => {
    mount("conversation", "chn_new", "/app/user/", { hidden: true });
    await ready();
    await within(part("conversation")).findByText("chn_new");
    await new Promise((r) => setTimeout(r, 50));
    expect(reads).toEqual([]);

    act(() => showTab(true));
    await waitFor(() => expect(reads).toEqual(["chn_new"]));

    // Behind another part of its group, it isn't seen either.
    reads = [];
    act(() => showTab(false));
    act(() => api.addPanel({ id: "thinking-2", component: "thinking", title: "x", params: {}, position: { referencePanel: "conversation", direction: "within" } }));
    act(() => showTab(true));
    await new Promise((r) => setTimeout(r, 50));
    expect(reads).toEqual([]);
  });

  it("shows the session parts again when the conversation closes", async () => {
    mount("conversation", "chn_quiet");
    await ready();
    await waitFor(() => expect(api.getPanel("thinking")!.group.api.isVisible).toBe(false));
    act(() => api.getPanel("conversation")!.api.close());
    expect(api.getPanel("thinking")!.group.api.isVisible).toBe(true);
    expect(api.getPanel("session-status")!.group.api.isVisible).toBe(true);
  });

  it("brings forward the part ?tab= names on its route", async () => {
    mount("conversation", "chn_ops", "/app/user/c/chn_ops?tab=artifacts");
    await ready();
    await waitFor(() => expect(api.getPanel("artifacts")!.api.isVisible).toBe(true));
    expect(api.getPanel("thinking")!.api.isVisible).toBe(false);
  });

  it("opens session-status again from ?tab=status when it was closed", async () => {
    const { unmount } = mount("conversation", "chn_ops");
    await ready();
    act(() => api.getPanel("session-status")!.api.close());
    await new Promise((r) => setTimeout(r, 700));
    unmount();
    mount("conversation", "chn_ops", "/app/user/c/chn_ops?tab=status");
    await waitFor(() => expect(api.getPanel("session-status")).toBeDefined());
    expect(api.getPanel("session-status")!.group).not.toBe(api.getPanel("conversation")!.group);
  });

  it("follows no ?tab= of another route", async () => {
    mount("conversation", "chn_ops", "/app/user/c/chn_dm?tab=artifacts");
    await ready();
    await within(part("conversation")).findByText("chn_ops");
    expect(api.getPanel("artifacts")!.api.isVisible).toBe(false);
  });

  it("works the same in a peek, with only conversation and session-status", async () => {
    const user = userEvent.setup();
    mount("conversation", "chn_ops", "/app/user/c/chn_ops?tab=artifacts", { peek: true, session: true });
    await ready();
    expect(api.panels.map((p) => p.id).sort()).toEqual(["conversation", "session-status"]);
    await waitFor(async () => expect(await pressed()).toEqual(["editor"]));
    await user.click(within(await status()).getByRole("button", { name: "review-bot" }));
    expect(await within(part("session-status")).findByText("facts of ses_rb")).toBeInTheDocument();
    expect(api.getPanel("artifacts")).toBeUndefined();
  });
});

describe("a session tab's parts", () => {
  it("shows the session's header and activity, its card and facts, and its pane's tabs", async () => {
    mount("session", "ses_ed");
    await ready();
    const hd = await within(part("activity")).findByRole("region", { name: "Session" });
    expect(within(hd).getByText("editor")).toBeInTheDocument();
    await waitFor(async () => expect(await pressed()).toEqual(["editor"]));
    expect(await within(part("session-status")).findByText("facts of ses_ed")).toBeInTheDocument();
    expect(await within(front("previews")).findByText("web-ses_ed")).toBeInTheDocument();
  });

  it("brings a part forward from the header's buttons, or opens it again once closed", async () => {
    const user = userEvent.setup();
    mount("session", "ses_ed");
    await ready();
    const hd = await within(part("activity")).findByRole("region", { name: "Session" });
    await user.click(within(hd).getByRole("tab", { name: "Previews" }));
    await waitFor(() => expect(api.getPanel("previews")!.api.isVisible).toBe(true));
    await waitFor(() => expect(within(hd).getByRole("tab", { name: "Previews" })).toHaveAttribute("aria-selected", "true"));

    const group = api.getPanel("thinking")!.group;
    act(() => api.getPanel("artifacts")!.api.close());
    await user.click(within(hd).getByRole("tab", { name: "Artifacts" }));
    await waitFor(() => expect(api.getPanel("artifacts")?.api.isVisible).toBe(true));
    expect(api.getPanel("artifacts")!.group).toBe(group);

    act(() => api.getPanel("session-status")!.api.close());
    await user.click(within(hd).getByRole("tab", { name: "Status" }));
    await waitFor(() => expect(api.getPanel("session-status")).toBeDefined());
    expect(api.getPanel("session-status")!.group).not.toBe(api.getPanel("activity")!.group);
  });

  it("brings forward the part ?tab= names on its route", async () => {
    mount("session", "ses_ed", "/app/user/s/ses_ed?tab=previews");
    await ready();
    await waitFor(() => expect(api.getPanel("previews")!.api.isVisible).toBe(true));
  });

  it("shows the facts alone of a session with no card", async () => {
    mount("session", "ses_out");
    await ready();
    expect(await within(part("session-status")).findByText("facts of ses_out")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "outside" })).toBeNull();
  });
});
