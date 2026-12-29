import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, render, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";
import { http, HttpResponse } from "msw";
import { useEffect } from "react";
import { server } from "../test/server";
import { card } from "../test/card";
import { theme } from "../theme";
import { BootContext } from "../BootContext";
import { boot } from "../test/render";
import { Dock, DockProvider, useDock, type DockValue } from "../dock/Dock";
import { panelsAt } from "../dock/DockRoute";
import type { Conversation, SessionActivity, SessionHead, SessionPane } from "../api/types";

const head = (id: string, label: string): SessionHead => ({
  id, label, kind: "standing", ticket: "", role: "jam-ic", project: "test", owner: "",
  state: { label, text: "is idle", tool: "", class: "idle" }, since: "4m", openAsks: 0,
  cost: "", turnCost: "", tokens: "", context: "", contextTip: "", uptime: "1h", mission: "", ssh: "",
  canRelease: false, canRestart: false, canEnd: false, canUpgrade: false, ops: false,
  canInterrupt: false, canCompact: false, canClear: false, restartLabel: "Restart", upgradeState: "", imageStale: false, channel: `chn_${id}`, card: card(),
});
const activity = (label: string): SessionActivity => ({
  messages: [], pageFirst: "", pageLast: "", earlier: false, later: false, turns: [], limited: [],
  sendTo: "", dmChannel: "", ended: false, label,
});
const pane = (id: string, tab: string): SessionPane => ({
  id, tab, previews: [{ name: `web-${id}`, port: 5173, url: "https://p.example/", frame: false }], previewsOff: false,
  boards: [], files: [], asks: [], links: [], status: [{ name: "session", value: id }], streams: [], eventsOff: false,
});
const conv = (channelId: string, session: string): Conversation => ({
  channelId, label: channelId, kind: "session", project: "test", phase: "live", needsYou: false, sendTo: channelId, finished: "",
  messages: [], lastSeq: 0, earlier: false, sessionIds: session ? [session] : [], sessions: [], canJoin: false, canLeave: false,
  callIn: [], openAsks: [], session, newBoard: false,
});

// The sessions alive; any other id 404s, as an ended session does.
const LIVE: Record<string, string> = { ses_1: "alpha", ses_2: "beta" };

function serve() {
  server.use(
    http.get("/app/user/api/sessions/:id", ({ params }) => {
      const label = LIVE[params.id as string];
      return label ? HttpResponse.json(head(params.id as string, label)) : HttpResponse.json({ error: "no such session", code: "not_found" }, { status: 404 });
    }),
    http.get("/app/user/api/sessions/:id/activity", ({ params }) => HttpResponse.json(activity(LIVE[params.id as string] ?? "gone"))),
    http.get("/app/user/api/sessions/:id/pane/:tab", ({ params }) => HttpResponse.json(pane(params.id as string, params.tab as string))),
    http.get("/app/user/api/sessions/:id/thinking", () => HttpResponse.json({ events: [], before: 0 })),
  );
}

let dock: DockValue;
function Grab() {
  const d = useDock();
  useEffect(() => { dock = d; });
  return null;
}

let client: QueryClient;
const mount = () => render(
  <MantineProvider theme={theme} env="test">
    <QueryClientProvider client={client}>
      <BootContext.Provider value={boot}>
        <MemoryRouter>
          <DockProvider>
            <Grab />
            <div style={{ width: 1200, height: 800 }}><Dock /></div>
          </DockProvider>
        </MemoryRouter>
      </BootContext.Provider>
    </QueryClientProvider>
  </MantineProvider>,
);

const panel = (id: string) => dock.api!.getPanel(id)!.view.content.element;
const ready = async () => { mount(); await waitFor(() => expect(dock.api).not.toBeNull()); };
// statusOf is the session the status panel shows, by its Status rows.
const statusOf = (id: string) => within(panel("status")).findByText(id);

beforeEach(() => {
  localStorage.clear();
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  serve();
});
afterEach(() => { localStorage.clear(); vi.unstubAllGlobals(); });

describe("the session panel", () => {
  it("shows the session's header and activity, without the pane's splitter", async () => {
    await ready();
    act(() => dock.open("session", "ses_1"));
    const p = panel("session:ses_1");
    const hd = await within(p).findByRole("region", { name: "Session" });
    expect(within(hd).getByText("alpha")).toBeInTheDocument();
    expect(within(hd).queryByRole("link", { name: "alpha" })).toBeNull();
    expect(within(hd).getAllByRole("tab").map((b) => b.textContent)).toEqual(["Thinking", "Previews", "Artifacts", "Status"]);
    expect(within(p).queryByRole("separator")).toBeNull();
    expect(within(p).queryByRole("complementary", { name: "Session pane" })).toBeNull();
  });

  it("opens the session's panels from the header's buttons, beside it in one group", async () => {
    const user = userEvent.setup();
    await ready();
    act(() => dock.open("session", "ses_1"));
    const hd = await within(panel("session:ses_1")).findByRole("region", { name: "Session" });
    await user.click(within(hd).getByRole("tab", { name: "Status" }));
    expect(await statusOf("ses_1")).toBeInTheDocument();
    await user.click(within(hd).getByRole("tab", { name: "Previews" }));
    expect(await within(panel("previews")).findByText("web-ses_1")).toBeInTheDocument();
    expect(dock.api!.getPanel("previews")!.group).toBe(dock.api!.getPanel("status")!.group);
    expect(dock.api!.getPanel("status")!.group).not.toBe(dock.api!.getPanel("session:ses_1")!.group);
    await waitFor(() => expect(within(hd).getByRole("tab", { name: "Previews" })).toHaveAttribute("aria-selected", "true"));
    expect(within(hd).getByRole("tab", { name: "Status" })).toHaveAttribute("aria-selected", "false");
  });
});

describe("the session's four panels", () => {
  it("each shows its tab of the session", async () => {
    const urls: string[] = [];
    vi.stubGlobal("EventSource", class { static CLOSED = 2; readyState = 1; constructor(u: string) { urls.push(u); } addEventListener() {} close() {} });
    await ready();
    act(() => dock.open("session", "ses_1"));
    act(() => dock.open("thinking"));
    expect(await within(panel("thinking")).findByRole("log", { name: "Session events" })).toBeInTheDocument();
    expect(urls).toContain("/app/user/session/ses_1/thinking/events");
    act(() => dock.open("previews"));
    expect(await within(panel("previews")).findByText("web-ses_1")).toBeInTheDocument();
    act(() => dock.open("artifacts"));
    expect(await within(panel("artifacts")).findByText("Nothing shared here yet.")).toBeInTheDocument();
    act(() => dock.open("status"));
    expect(await statusOf("ses_1")).toBeInTheDocument();
    expect(within(panel("status")).getByText("alpha")).toBeInTheDocument();
  });

  it("follow the session panel that was active last", async () => {
    await ready();
    act(() => dock.open("session", "ses_1"));
    act(() => dock.open("status"));
    expect(await statusOf("ses_1")).toBeInTheDocument();
    act(() => dock.open("session", "ses_2"));
    expect(await statusOf("ses_2")).toBeInTheDocument();
    act(() => dock.open("session", "ses_1"));
    expect(await statusOf("ses_1")).toBeInTheDocument();
    act(() => dock.api!.getPanel("session:ses_1")!.api.close());
    expect(await statusOf("ses_2")).toBeInTheDocument();
  });

  it("follow the last active session when they open after it became a hidden tab", async () => {
    await ready();
    act(() => dock.open("session", "ses_1"));
    act(() => dock.open("previews"));
    expect(await within(panel("previews")).findByText("web-ses_1")).toBeInTheDocument();
    act(() => dock.open("session", "ses_2"));
    expect(await within(panel("previews")).findByText("web-ses_2")).toBeInTheDocument();
    // Status opens from + in the sessions' group, which hides ses_2.
    const group = dock.api!.getPanel("session:ses_2")!.group;
    act(() => dock.open("status", undefined, { group }));
    expect(dock.api!.getPanel("session:ses_2")!.api.isVisible).toBe(false);
    expect(await statusOf("ses_2")).toBeInTheDocument();
    expect(within(panel("previews")).getByText("web-ses_2")).toBeInTheDocument();
  });

  it("follow the visible session after a reload with the rail active", async () => {
    const first = mount();
    await waitFor(() => expect(dock.api).not.toBeNull());
    act(() => dock.open("session", "ses_1"));
    act(() => dock.open("status"));
    expect(await statusOf("ses_1")).toBeInTheDocument();
    act(() => dock.open("rail"));
    first.unmount();
    mount();
    await waitFor(() => expect(dock.api?.getPanel("status")).toBeDefined());
    expect(dock.api!.activePanel?.id).toBe("rail");
    expect(await statusOf("ses_1")).toBeInTheDocument();
    const hd = await within(panel("session:ses_1")).findByRole("region", { name: "Session" });
    expect(within(hd).getByRole("tab", { name: "Status" })).toHaveAttribute("aria-selected", "true");
  });

  it("say why when the session's header fails to load", async () => {
    server.use(http.get("/app/user/api/sessions/:id", () => HttpResponse.json({ error: "the server broke", code: "internal" }, { status: 500 })));
    await ready();
    act(() => dock.open("session", "ses_1"));
    act(() => dock.open("status"));
    expect(await within(panel("status")).findByText("the server broke")).toBeInTheDocument();
  });

  it("follow a conversation panel that is a session's home, and pass over one that isn't", async () => {
    client.setQueryData(["conversation", "chn_home"], { pages: [conv("chn_home", "ses_2")], pageParams: [0] });
    client.setQueryData(["conversation", "chn_room"], { pages: [conv("chn_room", "")], pageParams: [0] });
    await ready();
    act(() => dock.open("session", "ses_1"));
    act(() => dock.open("status"));
    expect(await statusOf("ses_1")).toBeInTheDocument();
    act(() => dock.open("conversation", "chn_home"));
    expect(await statusOf("ses_2")).toBeInTheDocument();
    act(() => dock.open("session", "ses_1"));
    expect(await statusOf("ses_1")).toBeInTheDocument();
    act(() => dock.open("conversation", "chn_room"));
    await act(async () => {});
    expect(await statusOf("ses_1")).toBeInTheDocument();
  });

  it("say what to open with no session to follow, and when it has ended", async () => {
    await ready();
    act(() => dock.open("status"));
    expect(await within(panel("status")).findByText("Open a session, or its conversation, to see its status.")).toBeInTheDocument();
    act(() => dock.open("session", "ses_gone"));
    expect(await within(panel("status")).findByText("That session has ended.")).toBeInTheDocument();
  });

  it("open from ?tab= on a session's route", async () => {
    await ready();
    act(() => { for (const r of panelsAt({ pathname: "/app/user/s/ses_2", search: "?tab=artifacts" })) dock.open(r.kind, r.param); });
    expect(dock.api!.activePanel?.id).toBe("artifacts");
    expect(await within(panel("artifacts")).findByText("Nothing shared here yet.")).toBeInTheDocument();
    expect(dock.api!.getPanel("artifacts")!.group).not.toBe(dock.api!.getPanel("session:ses_2")!.group);
    act(() => dock.open("status"));
    expect(await statusOf("ses_2")).toBeInTheDocument();
  });
});
