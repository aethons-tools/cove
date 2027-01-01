import { afterEach, describe, expect, it } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import type { ChannelRow, RailResponse, ScopeRequest, ScopeResponse } from "../api/types";
import { server } from "../test/server";
import { boot, openRail, renderApp } from "../test/render";
import { setLiveSource } from "../live/useLiveEvents";

const row = (id: string, label: string, project: string, over: Partial<ChannelRow> = {}): ChannelRow => ({
  id, label, project, kind: "room", needsYou: false, phase: "", unread: 0, openAsks: 0, lastSeq: 1, selected: false, mission: "", session: "", ssh: false, sessionView: "", ...over,
});
const rail = (over: Partial<RailResponse> = {}): RailResponse => ({
  unreadTotal: 0, work: [], agents: [], history: [],
  me: [row("chn_bob", "bob", "", { kind: "dm" }), row("chn_cove", "cove-room", "cove"), row("chn_jam", "jam-room", "jam")],
  ...over,
});

// serve answers the rail and the scope, and records each PUT api/scope;
// status is the PUT's answer.
function serve(r: RailResponse, s: ScopeResponse, status = 204) {
  const puts: ScopeRequest[] = [];
  let saved = s;
  server.use(
    http.get("/app/user/api/rail", () => HttpResponse.json(r)),
    http.get("/app/user/api/scope", () => HttpResponse.json(saved)),
    http.put("/app/user/api/scope", async ({ request }) => {
      const body = await request.json() as ScopeRequest;
      puts.push(body);
      if (status !== 204) return HttpResponse.json({ error: "the store is down", code: "error" }, { status });
      saved = { ...saved, ...body };
      return new HttpResponse(null, { status: 204 });
    }),
  );
  return { puts, set: (next: ScopeResponse) => { saved = next; } };
}

const scope = (over: Partial<ScopeResponse> = {}): ScopeResponse => ({ common: true, hidden: [], projects: ["cove", "jam"], ...over });
const picker = (name: RegExp | string) => screen.findByRole("button", { name });
const me = () => screen.getByRole("list", { name: "Me" });

afterEach(() => setLiveSource());

describe("the scope picker", () => {
  it("says All projects when nothing is cleared, else the checked names with Common first", async () => {
    serve(rail(), scope({ hidden: ["jam"] }));
    renderApp(boot);
    expect(await picker("Common, cove")).toBeInTheDocument();
  });

  it("draws its caret as IconChevronDown", async () => {
    serve(rail(), scope({}));
    renderApp(boot);
    expect((await picker("All projects")).querySelector("svg.tabler-icon-chevron-down")).toBeInTheDocument();
  });

  it("saves a change at once, and the rail follows it", async () => {
    const { puts } = serve(rail(), scope());
    const user = userEvent.setup();
    renderApp(boot);
    await openRail(user);
    await user.click(await picker("All projects"));
    const list = await screen.findByRole("group", { name: "Scope" });
    await user.click(within(list).getByRole("checkbox", { name: "jam" }));
    await waitFor(() => expect(puts).toEqual([{ common: true, hidden: ["jam"] }]));
    expect(await picker("Common, cove")).toBeInTheDocument();
    await waitFor(() => expect(within(me()).queryByText("jam-room")).toBeNull());
    expect(within(me()).getByText("cove-room")).toBeInTheDocument();
    expect(within(me()).getByText("bob")).toBeInTheDocument();
  });

  it("lists Common, then each project, and Show all checks them all", async () => {
    const { puts } = serve(rail(), scope({ common: false, hidden: ["cove"] }));
    const user = userEvent.setup();
    renderApp(boot);
    await user.click(await picker("jam"));
    const list = await screen.findByRole("group", { name: "Scope" });
    const boxes = within(list).getAllByRole("checkbox") as HTMLInputElement[];
    expect(boxes.map((b) => [b.labels?.[0]?.textContent, b.checked])).toEqual([["Common", false], ["cove", false], ["jam", true]]);
    await user.click(within(list).getByRole("button", { name: "Show all" }));
    await waitFor(() => expect(puts).toEqual([{ common: true, hidden: [] }]));
    expect(await picker("All projects")).toBeInTheDocument();
  });

  it("goes back to the saved scope, with a notification, when the save fails", async () => {
    const { puts } = serve(rail(), scope(), 500);
    const user = userEvent.setup();
    renderApp(boot);
    await openRail(user);
    await user.click(await picker("All projects"));
    await user.click(within(await screen.findByRole("group", { name: "Scope" })).getByRole("checkbox", { name: "Common" }));
    expect(await screen.findByText(/Couldn't save your scope: the store is down/)).toBeInTheDocument();
    expect(puts).toEqual([{ common: false, hidden: [] }]);
    expect(await picker("All projects")).toBeInTheDocument();
    expect(within(screen.getByRole("group", { name: "Scope" })).getByRole("checkbox", { name: "Common" })).toBeChecked();
    expect(within(me()).getByText("bob")).toBeInTheDocument();
  });

  it("reads the scope again on a changed signal", async () => {
    let emit: (e: string, d: string) => void = () => {};
    setLiveSource((on) => { emit = on; return () => {}; });
    const { set } = serve(rail(), scope());
    const user = userEvent.setup();
    renderApp(boot);
    await openRail(user);
    await picker("All projects");
    set(scope({ hidden: ["cove", "jam"] }));
    emit("changed", "");
    expect(await picker("Common")).toBeInTheDocument();
    await waitFor(() => expect(within(me()).queryByText("cove-room")).toBeNull());
  });

  it("shows a dot while a row out of scope needs you, on the picker and on its project's row", async () => {
    serve(rail({ me: [row("chn_bob", "bob", ""), row("chn_jam", "jam-room", "jam", { needsYou: true })] }), scope({ hidden: ["jam"] }));
    const user = userEvent.setup();
    renderApp(boot);
    const button = await picker(/^Common, cove.*Something outside your scope needs you/);
    await user.click(button);
    const list = await screen.findByRole("group", { name: "Scope" });
    const dots = within(list).getAllByRole("img", { name: "Needs you" });
    expect(dots).toHaveLength(1);
    expect(dots[0]!.parentElement).toHaveTextContent("jam");
  });

  it("shows no dot when what needs you is in scope", async () => {
    serve(rail({ me: [row("chn_jam", "jam-room", "jam", { needsYou: true })] }), scope());
    renderApp(boot);
    await picker("All projects");
    expect(screen.queryByRole("img", { name: "Something outside your scope needs you" })).toBeNull();
  });
});

describe("the rail in a scope", () => {
  it("says Nothing in your scope when the scope hides every row, with a link that opens the picker", async () => {
    serve(rail(), scope({ common: false, hidden: ["cove", "jam"] }));
    const user = userEvent.setup();
    renderApp(boot);
    await openRail(user);
    expect(await screen.findByText(/Nothing in your scope/)).toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "Me" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "Choose projects" }));
    expect(await screen.findByRole("group", { name: "Scope" })).toBeInTheDocument();
  });

  it("says Nothing in your scope though the History has rows", async () => {
    serve(rail({ history: [row("chn_old", "old-room", "jam")] }), scope({ common: false, hidden: ["cove", "jam"] }));
    const user = userEvent.setup();
    renderApp(boot);
    await openRail(user);
    expect(await screen.findByText(/Nothing in your scope/)).toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "Me" })).toBeNull();
  });

  it("holds the rows until the scope loads, so rows out of it don't flash", async () => {
    serve(rail(), scope());
    let answer: () => void = () => {};
    const loaded = new Promise<void>((r) => { answer = r; });
    server.use(http.get("/app/user/api/scope", async () => {
      await loaded;
      return HttpResponse.json(scope({ hidden: ["jam"] }));
    }));
    const user = userEvent.setup();
    renderApp(boot);
    await openRail(user);
    expect(await screen.findByRole("button", { name: "New message" })).toBeInTheDocument();
    await new Promise((r) => setTimeout(r, 100));
    expect(screen.queryByText("jam-room")).toBeNull();
    answer();
    expect(await screen.findByText("cove-room")).toBeInTheDocument();
    expect(screen.queryByText("jam-room")).toBeNull();
  });

  it("still says No conversations yet with no rows at all", async () => {
    serve(rail({ me: [] }), scope({ common: false }));
    const user = userEvent.setup();
    renderApp(boot);
    await openRail(user);
    expect(await screen.findByText(/No conversations yet/)).toBeInTheDocument();
    expect(screen.queryByText(/Nothing in your scope/)).toBeNull();
  });

  it("doesn't filter the History", async () => {
    serve(rail({ me: [], history: [row("chn_old", "old-room", "jam")] }), scope({ hidden: ["jam"] }));
    const user = userEvent.setup();
    renderApp(boot);
    await openRail(user);
    expect(await screen.findByRole("button", { name: /History/ })).toBeInTheDocument();
    expect(screen.queryByText(/Nothing in your scope/)).toBeNull();
  });
});
