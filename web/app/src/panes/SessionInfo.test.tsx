import { beforeEach, describe, expect, it } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { boot, openRail, renderApp } from "../test/render";
import { card } from "../test/card";
import type { AgentItem, ChannelRow, Conversation, RailResponse } from "../api/types";

const row = (id: string, label: string, kind: string): ChannelRow => ({
  id, label, project: "acme", kind, needsYou: false, phase: "", unread: 0, openAsks: 0, lastSeq: 1, selected: false, mission: "", session: "", ssh: false, sessionView: "",
});
const agent = (session: string, name: string, mission: string): AgentItem => ({ session, project: "acme", ssh: false, card: card({ session, name, mission }) });
const rail: RailResponse = {
  unreadTotal: 0, history: [],
  me: [row("chn_ops", "ops", "room"), row("chn_42", "ACME-42", "work")],
  work: [{ key: "ACME-42", title: "Fix the flaky login test", log: "chn_42", project: "acme", worker: { id: "ses_w", label: "acme-42", state: "working" }, state: "in-progress" }],
  agents: [agent("ses_ed", "editor", "Keep the books"), agent("ses_rb", "review-bot", "Review PRs"), agent("ses_w", "acme-42", "Fix the login test")],
};
const conv = (over: Partial<Conversation> = {}): Conversation => ({
  channelId: "chn_ops", label: "ops", kind: "room", project: "acme", phase: "", needsYou: false, sendTo: "chn_ops", finished: "",
  messages: [], lastSeq: 0, earlier: false, sessionIds: ["ses_ed", "ses_rb"], sessions: [], canJoin: false, canLeave: true, callIn: [], openAsks: [], session: "", newBoard: false, ...over,
});

function serve(c: Conversation) {
  server.use(
    http.get("/app/user/api/rail", () => HttpResponse.json(rail)),
    http.get("/app/user/api/conversations/:c", () => HttpResponse.json(c)),
    http.get("/app/user/api/conversations/:c/presence", () => HttpResponse.json({ sessions: [] })),
    http.post("/app/user/api/conversations/:c/read", () => new HttpResponse(null, { status: 204 })),
  );
}

describe("Comms", () => {
  beforeEach(() => localStorage.clear());

  it("leaves the work logs out of the rail", async () => {
    serve(conv());
    const user = userEvent.setup();
    renderApp(boot, "/app/user/");
    await openRail(user);
    const me = await screen.findByRole("list", { name: "Me" });
    expect(within(me).getByText("ops")).toBeInTheDocument();
    expect(within(me).queryByText("ACME-42")).toBeNull();
    expect(screen.queryByRole("list", { name: "Work" })).toBeNull();
    expect(screen.queryByRole("button", { name: "New item" })).toBeNull();
  });

  it("shows under the conversation the status cards of the sessions in it, each linking to its view", async () => {
    serve(conv());
    renderApp(boot, "/app/user/c/chn_ops");
    const info = await screen.findByRole("region", { name: "Session info" });
    const cards = await within(info).findAllByRole("link");
    expect(cards.map((a) => a.getAttribute("aria-label"))).toEqual(["editor", "review-bot"]);
    expect(cards[0]).toHaveAttribute("href", "/app/user/s/ses_ed");
    expect(within(info).getByText("Keep the books")).toBeInTheDocument();
    expect(screen.getByRole("separator", { name: "Resize Session info" })).toBeInTheDocument();
  });

  it("folds Session info away with Hide, and the browser keeps that", async () => {
    serve(conv());
    const { unmount } = renderApp(boot, "/app/user/c/chn_ops");
    const info = await screen.findByRole("region", { name: "Session info" });
    await within(info).findAllByRole("link");
    await userEvent.click(within(info).getByRole("button", { name: "Hide" }));
    expect(within(info).queryAllByRole("link")).toHaveLength(0);
    expect(screen.queryByRole("separator", { name: "Resize Session info" })).toBeNull();
    unmount();

    renderApp(boot, "/app/user/c/chn_ops");
    const again = await screen.findByRole("region", { name: "Session info" });
    expect(within(again).getByRole("button", { name: "Show" })).toBeInTheDocument();
    await userEvent.click(within(again).getByRole("button", { name: "Show" }));
    expect(await within(again).findAllByRole("link")).toHaveLength(2);
  });

  it("resizes Session info from the keyboard, keeping the height", async () => {
    serve(conv());
    renderApp(boot, "/app/user/c/chn_ops");
    const bar = await screen.findByRole("separator", { name: "Resize Session info" });
    bar.focus();
    await userEvent.keyboard("{ArrowUp}");
    // jsdom lays nothing out, so the height clamps to the least; it's kept.
    await waitFor(() => expect(JSON.parse(localStorage.getItem("jam-session-info")!)).toEqual({ h: 80, hidden: false }));
  });

  it("has no Session info for a conversation with no session in it", async () => {
    serve(conv({ sessionIds: [] }));
    renderApp(boot, "/app/user/c/chn_ops");
    expect(await screen.findByRole("heading", { name: "ops" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Session info" })).toBeNull();
  });

  it("opens a work log's link with its unit in the Work tab", async () => {
    serve(conv({ channelId: "chn_42", label: "ACME-42", kind: "work", sendTo: "chn_42" }));
    const { router } = renderApp(boot, "/app/user/c/chn_42");
    await waitFor(() => expect(router.state.location.pathname).toMatch(/^\/app\/user\/(w|work)\/ACME-42$/));
  });
});
