import { describe, expect, it } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryRouter, RouterProvider, useLocation } from "react-router";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { theme } from "../theme";
import type { Conversation, RailResponse, SessionActivity, SessionCard, StatusBlocker, StatusTicket, StatusView } from "../api/types";
import { Status } from "../routes/Status";
import { BootContext } from "../BootContext";
import { boot } from "../test/render";
import { treePages, treeView } from "../books/tree/fixtures";
import { serveTree } from "../books/tree/serve";

const ticket = (identifier: string, status: string, over: Partial<StatusTicket> = {}): StatusTicket => ({
  identifier, title: `Title of ${identifier}`, url: `https://linear.app/acme/issue/${identifier}`, state: "Todo", status,
  district: "intercom", pages: [], specUrl: "", changes: [], labels: [], owner: "", lane: "", waitsOn: [], blockers: [], ...over,
});

const aet66: StatusBlocker = {
  identifier: "AET-66", title: "Update the editor process pages", url: "https://linear.app/acme/issue/AET-66", state: "Backlog", team: "AET",
  satisfied: false, district: "process",
};

const view = (over: Partial<StatusView> = {}): StatusView => ({
  project: "jam", mapMissing: false, fetched: "2026-12-11T21:05:00Z",
  map: {
    title: "Jam",
    districts: [
      { id: "intercom", name: "Intercom & sessions", at: [0, 0], size: [4, 3], height: 1.2, outside: false, teams: [], pages: ["arch/usage/jam/session-*"] },
      { id: "books", name: "Books & metafore", at: [0, 3.4], size: [4, 3], height: 0.9, outside: false, teams: [], pages: ["arch/book-build"] },
      { id: "process", name: "Process (jam-config)", at: [-4.6, 0], size: [3.4, 4], height: 0.35, outside: true, teams: ["AET"], pages: [] },
    ],
    links: [["process", "intercom"]],
  },
  tickets: [
    ticket("COV-1", "plan", { district: "_unplaced" }),
    ticket("COV-2", "blocked", {
      district: "books", state: "In Progress", waitsOn: ["AET-66 (Backlog)", "request: stale"], blockers: [aet66],
    }),
    ticket("COV-3", "ready", {
      pages: [
        { label: "arch/usage/jam/session-card", title: "Session cards", url: "/app/user/p/jam/books/architecture/usage/jam/session-card" },
        { label: "ROOT/inbox/compose", title: "", url: "" },
      ],
    }),
    ticket("COV-4", "progress", { state: "In Progress" }),
    ticket("COV-7", "review", { state: "In Review" }),
    ticket("COV-8", "waiting", { district: "books", waitsOn: ["COV-4 (In Progress)"] }),
    ticket("COV-5", "done", { state: "Done" }),
    ticket("COV-6", "done", { state: "Done", district: "books" }),
  ],
  outside: [aet66],
  agents: ["j.editor", "j.pm"],
  ...over,
});

const card = (session: string, name: string): SessionCard => ({
  session, name, project: "", state: "idle", pill: "idle", tool: "", mission: "", focus: "", inits: 0,
  counts: { asks: 0, alarms: 0, previews: 0, processes: 0, subagents: 0 }, context: { used: 0, window: 0 },
});

const rail: RailResponse = {
  unreadTotal: 0, me: [], history: [],
  // The admin's rail lists another project's editor first: not the view's.
  agents: [
    { session: "o.editor", project: "other", ssh: false, card: card("o.editor", "o.editor") },
    { session: "j.editor", project: "jam", ssh: false, card: card("j.editor", "j.editor") },
    { session: "j.pm", project: "jam", ssh: false, card: card("j.pm", "j.pm") },
    { session: "ses_ticket", project: "jam", ssh: false, card: card("ses_ticket", "cov-9") },
  ],
  work: [{ key: "COV-9", title: "", log: "chn_cov9", project: "jam", worker: { id: "ses_ticket", label: "cov-9", state: "working" }, state: "in-progress" }],
};

const activity = (dm: string): SessionActivity => ({
  messages: [], pageFirst: "", pageLast: "", earlier: false, later: false, turns: [], limited: [], sendTo: "session:j.editor",
  ended: false, label: "j.editor", dmChannel: dm,
});

const dm: Conversation = {
  channelId: "chn_dm", label: "j.editor", kind: "dm", project: "jam", phase: "live", needsYou: false, sendTo: "session:j.editor", finished: "",
  messages: [{ from: "j.editor", body: "<p>Morning. Part B is close.</p>", raw: "Morning. Part B is close.", plain: false, at: "09:00",
    time: "2026-12-11T09:00:00Z", mine: false, seq: 1, system: false, sysText: "", card: "" }],
  lastSeq: 1, earlier: false, sessionIds: [], sessions: [], canJoin: false, canLeave: false, callIn: [], openAsks: [], session: "", newBoard: false,
};

// serve answers the view (or a refusal), the rail, and the agents' dms;
// it returns the messages posted.
function serve(v: StatusView | { status: number; error: string } = view()) {
  const sent: unknown[] = [];
  server.use(
    http.get("/app/user/api/projects/:project/status", () => ("error" in v
      ? HttpResponse.json({ error: v.error }, { status: v.status })
      : HttpResponse.json(v))),
    http.get("/app/user/api/rail", () => HttpResponse.json(rail)),
    http.get("/app/user/api/sessions/:s/activity", ({ params }) => HttpResponse.json(activity(params.s === "j.editor" ? "chn_dm" : ""))),
    http.get("/app/user/api/conversations/:c", () => HttpResponse.json(dm)),
    http.post("/app/user/api/messages", async ({ request }) => {
      sent.push(await request.json());
      return HttpResponse.json({ channel: "chn_dm", seq: 2 }, { status: 201 });
    }),
  );
  return sent;
}

// BooksStub stands in for the Books view: it names the route it is at.
function BooksStub() {
  return <p>Books view {useLocation().pathname}</p>;
}

function renderStatus(project = "jam", search = "") {
  const router = createMemoryRouter([
    { path: "/app/user/p/:project/status", element: <Status /> },
    { path: "/app/user/p/:project/books/*", element: <BooksStub /> },
  ], { initialEntries: [`/app/user/p/${project}/status${search}`] });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return Object.assign(render(
    <MantineProvider theme={theme} env="test">
      <QueryClientProvider client={client}><BootContext value={boot}><RouterProvider router={router} /></BootContext></QueryClientProvider>
    </MantineProvider>,
  ), { refetchStatus: () => client.refetchQueries({ queryKey: ["status", project] }) });
}

const map = () => screen.getByRole("group", { name: "Jam map" });
const marker = (id: string) => within(map()).queryByRole("button", { name: new RegExp(`^${id} `) });
const meter = (name: string) => screen.getByRole("button", { name: new RegExp(`^${name} \\d+$`) });

describe("the status view", () => {
  it("shows a meter per status with its count, and a meter hides and shows its markers", async () => {
    serve();
    const user = userEvent.setup();
    renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    expect(meter("Done")).toHaveTextContent("Done 2");
    expect(meter("In review")).toHaveTextContent("In review 1");
    expect(meter("In progress")).toHaveTextContent("In progress 1");
    expect(meter("Ready")).toHaveTextContent("Ready 1");
    expect(meter("Ready, blocked")).toHaveTextContent("Ready, blocked 1");
    expect(meter("Blocked")).toHaveTextContent("Blocked 1");
    expect(meter("Needs planning")).toHaveTextContent("Needs planning 1");
    expect([...document.querySelectorAll(".meters .meter")].map((m) => m.textContent?.replace(/ \d+$/, ""))).toEqual(
      ["Done", "In review", "In progress", "Ready", "Ready, blocked", "Blocked", "Needs planning"]);
    expect(marker("COV-5")).not.toBeNull();
    await user.click(meter("Done"));
    expect(meter("Done")).toHaveAttribute("aria-pressed", "false");
    expect(marker("COV-5")).toBeNull();
    expect(marker("COV-6")).toBeNull();
    expect(marker("COV-4")).not.toBeNull();
    await user.click(meter("Done"));
    expect(marker("COV-5")).not.toBeNull();
  });

  it("lists the tickets in the order of the morning", async () => {
    serve();
    renderStatus();
    const lists = await screen.findByRole("navigation", { name: "Work" });
    const ids = within(lists).getAllByRole("button").map((b) => b.querySelector(".id")?.textContent);
    expect(ids).toEqual(["COV-5", "COV-6", "COV-7", "COV-4", "COV-3", "COV-8", "COV-2", "COV-1"]);
  });

  it("says on a blocked row what it waits on", async () => {
    serve();
    renderStatus();
    const blocked = await screen.findByRole("list", { name: "Blocked" });
    expect(within(blocked).getByText("waits on AET-66 (Backlog), request: stale")).toHaveStyle({ color: "#ff5a5a" });
  });

  it("says on a ready, blocked row what it waits on, in its status's color", async () => {
    serve();
    renderStatus();
    const waiting = await screen.findByRole("list", { name: "Ready, blocked" });
    expect(within(waiting).getByText("waits on COV-4 (In Progress)")).toHaveStyle({ color: "#ff9f43" });
  });

  it("opens a marker's card, with Open in Linear linking to the ticket", async () => {
    serve();
    const user = userEvent.setup();
    renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    await user.click(marker("COV-2")!);
    const c = screen.getByRole("dialog", { name: "COV-2" });
    expect(within(c).getByText("Title of COV-2")).toBeInTheDocument();
    expect(within(c).getByText("Books & metafore")).toBeInTheDocument();
    expect(within(c).getByRole("link", { name: "Open in Linear" })).toHaveAttribute("href", "https://linear.app/acme/issue/COV-2");
    // What it waits on, each with its state.
    expect(within(c).getByRole("link", { name: /AET-66/ })).toHaveAttribute("href", "https://linear.app/acme/issue/AET-66");
    expect(within(c).getByText("Backlog")).toBeInTheDocument();
    expect(within(c).getByText("request: stale")).toBeInTheDocument();
  });

  it("shows a unit's owner and lane, opens its page in the Jam app, and names a blocker of another project without a link", async () => {
    const oth1: StatusBlocker = { identifier: "OTH-1", title: "", url: "", state: "in-progress", team: "OTH", satisfied: false, district: "" };
    const min1: StatusBlocker = { identifier: "MIN-1", title: "Mine", url: "/app/user/w/MIN-1", state: "todo", team: "MIN", satisfied: false, district: "" };
    serve(view({ tickets: [ticket("COV-1", "waiting", {
      url: "/app/user/w/COV-1", state: "todo", owner: "user:ann", lane: "attended", blockers: [oth1, min1], waitsOn: ["OTH-1 (in-progress)", "MIN-1 (todo)"],
    })] }));
    const user = userEvent.setup();
    renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    await user.click(marker("COV-1")!);
    const c = screen.getByRole("dialog", { name: "COV-1" });
    expect(within(c).getByText("user:ann")).toBeInTheDocument();
    expect(within(c).getByText("attended")).toBeInTheDocument();
    expect(within(c).getByRole("link", { name: "Open" })).toHaveAttribute("href", "/app/user/w/COV-1");
    expect(within(c).getByText("OTH-1")).toBeInTheDocument();
    expect(within(c).getByText("in-progress")).toBeInTheDocument();
    expect(within(c).queryByRole("link", { name: /OTH-1/ })).toBeNull();
    expect(within(c).getByRole("link", { name: /MIN-1/ })).toHaveAttribute("href", "/app/user/w/MIN-1");
  });

  it("says a unit with no lane is picked up by nobody, and shows no lane for a tracker-backed ticket", async () => {
    serve(view({ tickets: [ticket("COV-1", "plan", { state: "todo", url: "/app/user/w/COV-1" }), ticket("COV-2", "ready")] }));
    const user = userEvent.setup();
    renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    await user.click(marker("COV-1")!);
    expect(within(screen.getByRole("dialog", { name: "COV-1" })).getByText("none: nobody picks it up")).toBeInTheDocument();
    await user.click(marker("COV-2")!);
    const c = screen.getByRole("dialog", { name: "COV-2" });
    expect(within(c).queryByText("Lane")).toBeNull();
    expect(within(c).queryByText("none: nobody picks it up")).toBeNull();
  });

  it("lists a ticket's spec changes on its card, each opening the Books view at its node", async () => {
    const line = 'added row "Blocked" to the table under Statuses';
    serve(view({ tickets: [ticket("COV-1", "ready", { specUrl: "/app/user/p/jam/books?v=COV-1", changes: [{ page: "p2", node: "n9", kind: "added", line }] })] }));
    const user = userEvent.setup();
    renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    await user.click(marker("COV-1")!);
    const c = screen.getByRole("dialog", { name: "COV-1" });
    const list = within(c).getByRole("list", { name: "Changes" });
    expect(within(list).getByRole("link", { name: line })).toHaveAttribute("href", "/app/user/p/jam/books/-/p2?v=COV-1#n9");
  });

  it("shows no Changes on a ticket without them", async () => {
    serve();
    const user = userEvent.setup();
    renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    await user.click(marker("COV-2")!);
    const c = screen.getByRole("dialog", { name: "COV-2" });
    expect(within(c).queryByRole("list", { name: "Changes" })).toBeNull();
    expect(within(c).queryByText("Changes")).toBeNull();
  });

  it("shows a planned ticket's open blockers on its card, though it waits on nothing", async () => {
    serve(view({ tickets: [ticket("COV-1", "plan", { state: "Backlog", blockers: [aet66] })] }));
    const user = userEvent.setup();
    renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    await user.click(marker("COV-1")!);
    const c = screen.getByRole("dialog", { name: "COV-1" });
    expect(within(c).getByText("Waits on")).toBeInTheDocument();
    expect(within(c).getByRole("link", { name: /AET-66/ })).toHaveAttribute("href", "https://linear.app/acme/issue/AET-66");
  });

  it("shows no Waits on for a done ticket, though a blocker is open", async () => {
    serve(view({ tickets: [ticket("COV-5", "done", { state: "Done", blockers: [aet66] })] }));
    const user = userEvent.setup();
    renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    await user.click(marker("COV-5")!);
    const c = screen.getByRole("dialog", { name: "COV-5" });
    expect(within(c).queryByText("Waits on")).toBeNull();
    expect(within(c).queryByRole("link", { name: /AET-66/ })).toBeNull();
  });

  it("opens a district's window with its tickets and its pages", async () => {
    serve();
    const user = userEvent.setup();
    renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    await user.click(within(map()).getByRole("button", { name: "Intercom & sessions" }));
    const w = screen.getByRole("dialog", { name: "Intercom & sessions" });
    for (const id of ["COV-3", "COV-4", "COV-5"]) expect(within(w).getByText(id)).toBeInTheDocument();
    expect(within(w).queryByText("COV-2")).toBeNull();
    expect(within(w).getByRole("link", { name: "Session cards" })).toHaveAttribute("href", "/app/user/p/jam/books/architecture/usage/jam/session-card");
    // A page in none of the project's books is plain text.
    expect(within(w).getByText("ROOT/inbox/compose").closest("a")).toBeNull();
    // A ticket in the window opens its card.
    await user.click(within(w).getByText("COV-4"));
    expect(screen.getByRole("dialog", { name: "COV-4" })).toBeInTheDocument();
  });

  it("opens a district's window from ?district=, and a ticket's card from ?ticket=", async () => {
    serve();
    const { unmount } = renderStatus("jam", "?district=intercom");
    expect(await screen.findByRole("dialog", { name: "Intercom & sessions" })).toBeInTheDocument();
    unmount();
    renderStatus("jam", "?ticket=COV-4");
    expect(await screen.findByRole("dialog", { name: "COV-4" })).toBeInTheDocument();
  });

  it("shows the error when the API fails", async () => {
    serve({ status: 502, error: "tracker: linear: HTTP 500" });
    renderStatus();
    expect(await screen.findByText(/tracker: linear: HTTP 500/)).toBeInTheDocument();
    expect(screen.queryByRole("group", { name: /map/ })).toBeNull();
  });

  it("keeps the last answer when a refresh fails, and says so", async () => {
    let fail = false;
    server.use(http.get("/app/user/api/projects/:project/status", () => (fail
      ? HttpResponse.json({ error: "tracker: Linear answered 500" }, { status: 502 })
      : HttpResponse.json(view()))));
    const client = renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    fail = true;
    await client.refetchStatus();
    expect(await screen.findByRole("alert")).toHaveTextContent("Couldn't refresh: tracker: Linear answered 500 — the view shows the last answer.");
    expect(screen.getByRole("group", { name: "Jam map" })).toBeInTheDocument();
  });

  it("updates an open card when a refresh changes its ticket", async () => {
    let v = view();
    server.use(http.get("/app/user/api/projects/:project/status", () => HttpResponse.json(v)));
    const user = userEvent.setup();
    const client = renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    await user.click(marker("COV-3")!);
    v = view({ tickets: v.tickets.map((t) => (t.identifier === "COV-3" ? { ...t, state: "In Progress", status: "progress" } : t)) });
    await client.refetchStatus();
    expect(await within(screen.getByRole("dialog", { name: "COV-3" })).findByText("In Progress")).toBeInTheDocument();
  });

  it("closes a card whose ticket a refresh drops, and keeps it closed", async () => {
    let v = view();
    serve();
    server.use(http.get("/app/user/api/projects/:project/status", () => HttpResponse.json(v)));
    const user = userEvent.setup();
    const client = renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    const chats = screen.getByRole("complementary", { name: "Agents" });
    await within(chats).findByText("Morning. Part B is close.");
    await user.click(marker("COV-3")!);
    expect(within(chats).getByText("COV-3")).toBeInTheDocument();
    v = view({ tickets: v.tickets.filter((t) => t.identifier !== "COV-3") });
    await client.refetchStatus();
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "COV-3" })).toBeNull());
    expect(within(chats).getByText("Pointing at nothing: click the map to point")).toBeInTheDocument();
    v = view();
    await client.refetchStatus();
    await waitFor(() => expect(marker("COV-3")).not.toBeNull());
    expect(screen.queryByRole("dialog", { name: "COV-3" })).toBeNull();
  });

  it("titles a district's window with its live name, and closes it when a refresh drops the district", async () => {
    let v = view();
    serve();
    server.use(http.get("/app/user/api/projects/:project/status", () => HttpResponse.json(v)));
    const user = userEvent.setup();
    const client = renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    const chats = screen.getByRole("complementary", { name: "Agents" });
    await within(chats).findByText("Morning. Part B is close.");
    await user.click(within(map()).getByRole("button", { name: "Books & metafore" }));
    expect(within(chats).getByText("the Books & metafore district")).toBeInTheDocument();
    expect(screen.getByRole("dialog", { name: "Books & metafore" })).toBeInTheDocument();
    const rename = (name: string) => view({ map: { ...view().map!, districts: view().map!.districts.map((d) => (d.id === "books" ? { ...d, name } : d)) } });
    v = rename("Books");
    await client.refetchStatus();
    expect(await screen.findByRole("dialog", { name: "Books" })).toBeInTheDocument();
    expect(within(chats).getByText("the Books district")).toBeInTheDocument();
    v = view({ map: { ...v.map!, districts: v.map!.districts.filter((d) => d.id !== "books") } });
    await client.refetchStatus();
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Books" })).toBeNull());
    expect(within(chats).getByText("Pointing at nothing: click the map to point")).toBeInTheDocument();
    v = rename("Books");
    await client.refetchStatus();
    await within(map()).findByRole("button", { name: "Books" });
    expect(screen.queryByRole("dialog", { name: "Books" })).toBeNull();
  });

  it("stops pointing at a ticket a refresh drops, with its card closed", async () => {
    serve();
    let v = view();
    server.use(http.get("/app/user/api/projects/:project/status", () => HttpResponse.json(v)));
    const user = userEvent.setup();
    const client = renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    const chats = screen.getByRole("complementary", { name: "Agents" });
    await within(chats).findByText("Morning. Part B is close.");
    await user.click(marker("COV-3")!);
    await user.click(within(screen.getByRole("dialog", { name: "COV-3" })).getByRole("button", { name: "Close" }));
    expect(within(chats).getByText("COV-3")).toBeInTheDocument();
    v = view({ tickets: v.tickets.filter((t) => t.identifier !== "COV-3") });
    await client.refetchStatus();
    await waitFor(() => expect(within(chats).getByText("Pointing at nothing: click the map to point")).toBeInTheDocument());
    v = view();
    await client.refetchStatus();
    await waitFor(() => expect(marker("COV-3")).not.toBeNull());
    expect(within(chats).getByText("Pointing at nothing: click the map to point")).toBeInTheDocument();
  });

  it("keeps pointing at a ticket without a URL when a refresh drops the open district", async () => {
    serve();
    const linkless = (v: StatusView) => ({ ...v, tickets: v.tickets.map((t) => (t.identifier === "COV-1" ? { ...t, url: "" } : t)) });
    let v = linkless(view());
    server.use(http.get("/app/user/api/projects/:project/status", () => HttpResponse.json(v)));
    const user = userEvent.setup();
    const client = renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    const chats = screen.getByRole("complementary", { name: "Agents" });
    await within(chats).findByText("Morning. Part B is close.");
    await user.click(within(map()).getByRole("button", { name: "Books & metafore" }));
    await user.click(marker("COV-1")!);
    v = linkless(view({ map: { ...v.map!, districts: v.map!.districts.filter((d) => d.id !== "books") } }));
    await client.refetchStatus();
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Books & metafore" })).toBeNull());
    expect(within(chats).getByText("COV-1")).toBeInTheDocument();
  });

  it("offers Ask the editor only when there is an editor", async () => {
    serve();
    server.use(http.get("/app/user/api/rail", () => HttpResponse.json({ ...rail, agents: rail.agents.filter((a) => a.session !== "j.editor") })));
    const user = userEvent.setup();
    renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    await within(screen.getByRole("complementary", { name: "Agents" })).findByRole("tab", { name: "j.pm" });
    await user.click(marker("COV-3")!);
    expect(within(screen.getByRole("dialog", { name: "COV-3" })).queryByRole("button", { name: "Ask the editor" })).toBeNull();
  });

  it("says when the project has no map, with every ticket on the lot", async () => {
    const v = view({ map: undefined, mapMissing: true, outside: [] });
    serve({ ...v, tickets: v.tickets.map((t) => ({ ...t, district: "_unplaced" })) });
    const user = userEvent.setup();
    renderStatus();
    expect(await screen.findByRole("note")).toHaveTextContent("This project has no map yet");
    await user.click(within(screen.getByRole("group", { name: "jam map" })).getByRole("button", { name: "Not on any page" }));
    const w = screen.getByRole("dialog", { name: "Not on any page" });
    for (const id of ["COV-1", "COV-2", "COV-3", "COV-4", "COV-5", "COV-6"]) expect(within(w).getByText(id)).toBeInTheDocument();
  });

  it("sends a chat message pointing at the ticket last clicked", async () => {
    const sent = serve();
    const user = userEvent.setup();
    renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    // The tabs are the view's agents: no ticket session, none of another project.
    const chats = screen.getByRole("complementary", { name: "Agents" });
    expect(await within(chats).findAllByRole("tab")).toHaveLength(2);
    expect(within(chats).queryByRole("tab", { name: "cov-9" })).toBeNull();
    expect(within(chats).queryByRole("tab", { name: "o.editor" })).toBeNull();
    expect(await within(chats).findByText("Morning. Part B is close.")).toBeInTheDocument();
    await user.click(marker("COV-4")!);
    expect(within(chats).getByText("COV-4")).toBeInTheDocument();
    await user.type(within(chats).getByRole("textbox", { name: "Message j.editor" }), "Is this close?");
    await user.click(within(chats).getByRole("button", { name: "Send" }));
    await waitFor(() => expect(sent).toEqual([{ to: "session:j.editor", body: "Is this close?\n\nPointing at: COV-4 https://linear.app/acme/issue/COV-4" }]));
  });

  it("asks the editor from a card", async () => {
    serve();
    const user = userEvent.setup();
    renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    const chats = screen.getByRole("complementary", { name: "Agents" });
    await user.click(await within(chats).findByRole("tab", { name: "j.pm" }));
    await user.click(marker("COV-3")!);
    await user.click(screen.getByRole("button", { name: "Ask the editor" }));
    expect(within(chats).getByRole("tab", { name: "j.editor" })).toHaveAttribute("aria-selected", "true");
    expect(within(chats).getByRole("textbox", { name: "Message j.editor" })).toHaveValue("What's the state of COV-3?");
  });

  it("draws an outside blocker on its district, and its card names what it blocks", async () => {
    serve();
    const user = userEvent.setup();
    renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    const pin = marker("AET-66")!;
    expect(pin.closest("[data-district]")).toHaveAttribute("data-district", "process");
    await user.click(pin);
    const c = screen.getByRole("dialog", { name: "AET-66" });
    expect(within(c).getByText("Process (jam-config)")).toBeInTheDocument();
    expect(within(c).getByText("COV-2")).toBeInTheDocument();
  });

  it("shows a ticket's title as text", async () => {
    const v = view();
    v.tickets[2] = { ...v.tickets[2]!, title: "<img src=x onerror=alert(1)>" };
    serve(v);
    const user = userEvent.setup();
    const { container } = renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    await user.click(marker("COV-3")!);
    expect(within(screen.getByRole("dialog", { name: "COV-3" })).getByText("<img src=x onerror=alert(1)>")).toBeInTheDocument();
    expect(container.querySelector("img")).toBeNull();
    expect(document.querySelector("img[src=x]")).toBeNull();
  });

  it("opens the project's Books view from Books", async () => {
    serve();
    const user = userEvent.setup();
    renderStatus();
    const books = await screen.findByRole("link", { name: "Books" });
    expect(books).toHaveAttribute("href", "/app/user/p/jam/books");
    expect(books).not.toHaveAttribute("target");
    await user.click(books);
    expect(await screen.findByText("Books view /app/user/p/jam/books")).toBeInTheDocument();
  });

  it("opens a card's page at its route in the Books view", async () => {
    serve();
    const user = userEvent.setup();
    renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    await user.click(marker("COV-3")!);
    const c = screen.getByRole("dialog", { name: "COV-3" });
    expect(within(c).getByText("ROOT/inbox/compose").closest("a")).toBeNull();
    await user.click(within(c).getByRole("link", { name: "Session cards" }));
    expect(await screen.findByText("Books view /app/user/p/jam/books/architecture/usage/jam/session-card")).toBeInTheDocument();
  });
});

describe("the status view's Board", () => {
  // The tree project's books, with the Books page labeled as COV-3's page.
  const cardLabel = "arch/usage/jam/session-card";
  const serveBooks = () => {
    const pages = Object.fromEntries(Object.entries(treePages).map(([k, v]) =>
      [k, k.startsWith("p3?") ? { ...v, page: { ...v.page, label: cardLabel }, ...(v.overlay && { overlay: { ...v.overlay, label: cardLabel } }) } : v]));
    const view = { ...treeView, pages: treeView.pages.map((p) => (p.id === "p3" ? { ...p, label: cardLabel } : p)) };
    const asked: string[] = [];
    serveTree({ view, pages });
    server.use(http.get("/app/user/api/projects/jam/books", () => {
      asked.push("books");
      return HttpResponse.json(view);
    }));
    return asked;
  };
  const board = () => document.querySelector<HTMLElement>(".status-view .board")!;
  const toBoard = async (user: ReturnType<typeof userEvent.setup>) => {
    await screen.findByRole("group", { name: "Jam map" });
    await user.click(screen.getByRole("button", { name: "Board" }));
    await within(board()).findByText("Old words.");
  };
  const chats = () => screen.getByRole("complementary", { name: "Agents" });

  it("shows the Books view in the map's place, with the chats over it", async () => {
    serveBooks();
    serve();
    const user = userEvent.setup();
    renderStatus();
    await toBoard(user);
    expect(screen.getByRole("button", { name: "Board" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.queryByRole("group", { name: "Jam map" })).toBeNull();
    expect(screen.queryByRole("navigation", { name: "Work" })).toBeNull();
    expect(within(board()).getByRole("navigation", { name: "Pages" })).toBeInTheDocument();
    expect(chats()).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Map" }));
    expect(screen.getByRole("group", { name: "Jam map" })).toBeInTheDocument();
    expect(screen.getByRole("navigation", { name: "Work" })).toBeInTheDocument();
  });

  it("mounts the Books view when the Board first shows it", async () => {
    const asked = serveBooks();
    serve();
    renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    expect(board()).toBeNull();
    expect(asked).toEqual([]);
  });

  it("keeps both mounted, so the Books view keeps its page and the map its windows, and stays on the status page", async () => {
    serveBooks();
    serve();
    const user = userEvent.setup();
    renderStatus();
    await toBoard(user);
    await user.click(within(board()).getByRole("link", { name: "Books" }));
    await within(board()).findByText("About books.");
    expect(screen.queryByText(/^Books view/)).toBeNull();
    await user.click(screen.getByRole("button", { name: "Map" }));
    await user.click(marker("COV-3")!);
    expect(screen.getByRole("dialog", { name: "COV-3" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Board" }));
    expect(screen.queryByRole("dialog", { name: "COV-3" })).toBeNull();
    expect(within(board()).getByText("About books.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Map" }));
    expect(screen.getByRole("dialog", { name: "COV-3" })).toBeInTheDocument();
  });

  it("opens the map at a ticket the Books view links to", async () => {
    serveBooks();
    serve();
    const user = userEvent.setup();
    renderStatus();
    await toBoard(user);
    await user.click(within(board()).getByRole("link", { name: "Books" }));
    await user.click(await within(board()).findByRole("link", { name: "COV-3" }));
    expect(screen.getByRole("button", { name: "Map" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByRole("dialog", { name: "COV-3" })).toBeInTheDocument();
    expect(within(chats()).getByText("COV-3")).toBeInTheDocument();
  });

  it("points the chats at the page shown, with no request on Next, and sends it as the last line", async () => {
    serveBooks();
    const sent = serve();
    const user = userEvent.setup();
    renderStatus();
    await toBoard(user);
    await within(chats()).findByText("Morning. Part B is close.");
    expect(within(chats()).getByText("help/start.md")).toBeInTheDocument();
    await user.type(within(chats()).getByRole("textbox", { name: "Message j.editor" }), "Say when");
    await user.click(within(chats()).getByRole("button", { name: "Send" }));
    await waitFor(() => expect(sent).toEqual([{ to: "session:j.editor", body: "Say when\n\nPointing at: help/start.md" }]));
  });

  it("points the chats at a selection, by its nodes in the page", async () => {
    serveBooks();
    serve();
    const user = userEvent.setup();
    renderStatus();
    await toBoard(user);
    const text = within(board()).getByText("Hello.").firstChild!;
    const range = document.createRange();
    range.setStart(text, 0);
    range.setEnd(text, 5);
    window.getSelection()!.removeAllRanges();
    window.getSelection()!.addRange(range);
    fireEvent.mouseUp(within(board()).getByText("Hello."));
    expect(within(chats()).getByText('help/start.md#n2 "Hello"')).toBeInTheDocument();
    window.getSelection()!.removeAllRanges();
  });

  it("points the chats at a change, in its request, by its nodes in the page with the request applied", async () => {
    serveBooks();
    serve();
    const user = userEvent.setup();
    renderStatus();
    await toBoard(user);
    await user.selectOptions(within(board()).getByRole("combobox", { name: "Spec" }), "COV-1");
    await within(board()).findByText("New words.");
    expect(within(chats()).getByText("COV-1 help/start.md")).toBeInTheDocument();
    fireEvent.mouseUp(within(board()).getByText("New words."));
    expect(within(chats()).getByText("COV-1 help/start.md#n3")).toBeInTheDocument();
    expect(screen.queryByText(/^Books view/)).toBeNull();
  });

  it("points the chats at the target of the view on screen", async () => {
    serveBooks();
    serve();
    const user = userEvent.setup();
    renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    await user.click(marker("COV-3")!);
    await within(chats()).findByText("COV-3");
    await user.click(screen.getByRole("button", { name: "Board" }));
    await within(chats()).findByText("help/start.md");
    expect(within(chats()).queryByText("COV-3")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Map" }));
    expect(within(chats()).getByText("COV-3")).toBeInTheDocument();
    expect(within(chats()).queryByText("help/start.md")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Board" }));
    expect(within(chats()).getByText("help/start.md")).toBeInTheDocument();
  });

  it("sends a node point to the agent chats", async () => {
    serveTree();
    const sent = serve();
    const user = userEvent.setup();
    renderStatus();
    await screen.findByRole("group", { name: "Jam map" });
    await user.click(screen.getByRole("button", { name: "Board" }));
    await within(board()).findByText("Old words.");
    await user.selectOptions(within(board()).getByRole("combobox", { name: "Spec" }), "COV-1");
    const row = await waitFor(() => {
      const el = board().querySelector<HTMLElement>("tr.change-new");
      expect(el).not.toBeNull();
      return el!;
    });
    fireEvent.mouseUp(within(row).getByText("two"));
    expect(within(chats()).getByText("COV-1 help/start.md#n7")).toBeInTheDocument();
    await user.type(within(chats()).getByRole("textbox", { name: "Message j.editor" }), "Is this close?");
    await user.click(within(chats()).getByRole("button", { name: "Send" }));
    await waitFor(() => expect(sent).toEqual([{ to: "session:j.editor", body: "Is this close?\n\nPointing at: COV-1 help/start.md#n7" }]));
  });
});
