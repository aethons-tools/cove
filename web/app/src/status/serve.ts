import { http, HttpResponse } from "msw";
import type { Conversation, RailResponse, SessionActivity, SessionCard, StatusBlocker, StatusTicket, StatusView } from "../api/types";
import { server } from "../test/server";

// Fixtures for the status view's tests, the page's and the stage's parts':
// the jam project's view with a ticket of each status, the rail with its
// agents, and serve, which answers them.

export const ticket = (identifier: string, status: string, over: Partial<StatusTicket> = {}): StatusTicket => ({
  identifier, title: `Title of ${identifier}`, url: `https://linear.app/acme/issue/${identifier}`, state: "Todo", status,
  district: "intercom", pages: [], specUrl: "", changes: [], labels: [], owner: "", lane: "", own: false, waitsOn: [], blockers: [], ...over,
});

export const aet66: StatusBlocker = {
  identifier: "AET-66", title: "Update the editor process pages", url: "https://linear.app/acme/issue/AET-66", state: "Backlog", team: "AET",
  satisfied: false, district: "process",
};

export const view = (over: Partial<StatusView> = {}): StatusView => ({
  project: "jam", mapMissing: false, canEditMap: false, fetched: "2026-12-11T21:05:00Z",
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
        { id: "p3", title: "Session cards", url: "/app/user/p/jam/books/help/p3/session-cards" },
        { id: "p9no", title: "p9no", url: "" },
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

export const card = (session: string, name: string): SessionCard => ({
  session, name, project: "", state: "idle", pill: "idle", tool: "", mission: "", focus: "", inits: 0,
  counts: { asks: 0, alarms: 0, previews: 0, processes: 0, subagents: 0 }, context: { used: 0, window: 0 },
});

export const rail: RailResponse = {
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

export const activity = (dm: string): SessionActivity => ({
  messages: [], pageFirst: "", pageLast: "", earlier: false, later: false, turns: [], limited: [], sendTo: "session:j.editor",
  ended: false, label: "j.editor", dmChannel: dm,
});

export const dm: Conversation = {
  channelId: "chn_dm", label: "j.editor", kind: "dm", project: "jam", phase: "live", needsYou: false, sendTo: "session:j.editor", finished: "",
  messages: [{ from: "j.editor", body: "<p>Morning. Part B is close.</p>", raw: "Morning. Part B is close.", plain: false, at: "09:00",
    time: "2026-12-11T09:00:00Z", mine: false, seq: 1, system: false, sysText: "", card: "" }],
  lastSeq: 1, earlier: false, sessionIds: [], sessions: [], canJoin: false, canLeave: false, callIn: [], openAsks: [], session: "", newBoard: false,
};

// serve answers the view (or a refusal), the rail, and the agents' dms;
// it returns the messages posted.
export function serve(v: StatusView | { status: number; error: string } = view()) {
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

