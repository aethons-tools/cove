import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { boot, renderApp } from "../test/render";
import type { Conversation, MessageRow, RailResponse, TreeBooksView, WorkList, WorkUnit } from "../api/types";
import { when } from "./WorkPanel";

const unit = (over: Partial<WorkUnit> = {}): WorkUnit => ({
  id: "wrk_acme42", key: "ACME-42", title: "Fix the flaky login test", url: "https://linear.app/acme/issue/ACME-42", log: "chn_acme42", project: "acme", state: "in-review", status: "in-review", gone: "", seq: 9,
  body: "", own: false, priority: 0, labels: [], owner: "", lane: "", blockers: [], children: [], pages: [],
  workers: [
    { session: "ses_old", label: "acme-42", started: "2026-11-15T10:00:00Z", stopped: "2026-11-15T18:30:00Z", current: false, view: "" },
    { session: "ses_new", label: "acme-42-b", started: "2026-11-16T09:12:00Z", current: true, view: "/app/user/s/ses_new" },
  ],
  pullRequests: [
    { url: "https://github.com/acme/web/pull/741", number: 741, title: "First try", state: "closed", reportedAt: "2026-11-15T12:00:00Z" },
    { url: "https://github.com/acme/web/pull/745", number: 745, title: "Fix the login test", state: "open", reportedAt: "2026-11-16T12:00:00Z" },
  ],
  ...over,
});
const rail: RailResponse = {
  unreadTotal: 0, me: [], agents: [], history: [],
  work: [{ key: "ACME-42", title: "Fix the flaky login test", log: "chn_acme42", project: "acme", worker: { id: "ses_new", label: "acme-42-b", state: "working" }, state: "in-review" }],
};
const msg = (seq: number, raw: string): MessageRow => ({
  from: "acme-42-b", body: `<p>${raw}</p>`, raw, plain: false, at: "09:00", time: "2026-11-16T09:00:00Z",
  mine: false, seq, system: false, sysText: "", card: "",
});
const log: Conversation = {
  channelId: "chn_acme42", label: "ACME-42", kind: "work", project: "acme", phase: "live", needsYou: false, sendTo: "chn_acme42", finished: "",
  messages: [msg(1, "Starting with the route.")], lastSeq: 1, earlier: false, sessionIds: [], sessions: [],
  canJoin: true, canLeave: false, callIn: [], openAsks: [], session: "", newBoard: false,
};

// serve answers the unit (null = not found), its log and the rail; it
// returns the messages posted.
function serve(u: WorkUnit | null = unit()) {
  const sent: unknown[] = [];
  server.use(
    http.get("/app/user/api/rail", () => HttpResponse.json(rail)),
    // The Work tab around the item: its tree, its saved grouping, and the
    // books pane.
    http.get("/app/user/api/work", () => HttpResponse.json({ units: [] })),
    http.get("/app/user/api/prefs/work-tree", () => HttpResponse.json({ group: "state", sort: "priority" })),
    http.get("/app/user/api/projects/:p/books", () => HttpResponse.json({ model: "tree", project: "acme", books: [], pages: [], requests: [] })),
    http.get("/app/user/api/work/*", () => (u ? HttpResponse.json(u) : HttpResponse.json({ error: "no such unit of work", code: "not_found" }, { status: 404 }))),
    http.get("/app/user/api/conversations/:c", () => HttpResponse.json(log)),
    http.get("/app/user/api/conversations/:c/presence", () => HttpResponse.json({ sessions: [] })),
    http.post("/app/user/api/conversations/:c/read", () => new HttpResponse(null, { status: 204 })),
    http.post("/app/user/api/messages", async ({ request }) => {
      sent.push(await request.json());
      return HttpResponse.json({ channel: "chn_acme42", seq: 2 }, { status: 201 });
    }),
  );
  return sent;
}

// native is a unit of Jam's own, imported from Linear, with its item's
// fields.
const native = (over: Partial<WorkUnit> = {}): WorkUnit => unit({
  url: "", own: true, status: "todo", body: "Make the login test **stop flaking**.", priority: 2, labels: ["flaky", "ci"], owner: "user:alice", lane: "attended",
  parent: { key: "ACME-40", title: "Login epic", status: "in-progress" },
  blockers: [{ key: "ACME-41", title: "Pin the browser", status: "in-progress" }],
  children: [{ key: "ACME-43", title: "Retry once", status: "done" }],
  imported: { key: "OLD-7", url: "https://linear.app/acme/issue/OLD-7" },
  ...over,
});

// books is the project's books: two pages in the help book, one in the
// architecture book.
const books: TreeBooksView = {
  model: "tree", project: "acme", requests: [],
  books: [
    { folder: "help", name: "help", title: "The manual", nav: [], public: true },
    { folder: "architecture", name: "architecture", title: "Architecture", nav: [], public: false },
  ],
  pages: [
    { id: "p1", book: "help", title: "Signing in" },
    { id: "p2", book: "help", title: "Logging out" },
    { id: "p3", book: "architecture", title: "The login route" },
  ],
};

// serveWrites answers the unit's moves and edits as the unit moved or
// edited (conflict: an edit answers 409), the project's units, and its
// books; it returns the requests.
function serveWrites(opts: { conflict?: boolean } = {}) {
  const got = { moved: [] as unknown[], edited: [] as unknown[], conflict: !!opts.conflict };
  const items: WorkList = { items: [
    { key: "ACME-40", title: "Login epic", status: "in-progress", priority: 0, lane: "", owner: "", parent: "", labels: [], pages: [] },
    { key: "ACME-41", title: "Pin the browser", status: "in-progress", priority: 0, lane: "", owner: "", parent: "", labels: [], pages: [] },
  ] };
  server.use(
    http.get("/app/user/api/projects/:p/work", () => HttpResponse.json(items)),
    http.get("/app/user/api/projects/:p/books", () => HttpResponse.json(books)),
    http.post("/app/user/api/work/*", async ({ request }) => {
      const body = await request.json() as { status: string };
      got.moved.push(body);
      return HttpResponse.json(native({ status: body.status, seq: 10 }));
    }),
    http.patch("/app/user/api/work/*", async ({ request }) => {
      const body = await request.json() as { fields: Partial<WorkUnit> };
      got.edited.push(body);
      if (got.conflict) return HttpResponse.json({ error: "unit ACME-42 moved", code: "conflict" }, { status: 409 });
      return HttpResponse.json(native({ ...body.fields, seq: 10 }));
    }),
  );
  return got;
}

const mockNarrow = () =>
  vi.spyOn(window, "matchMedia").mockImplementation((query: string) => ({
    matches: query === "(max-width: 900px)", media: query, onchange: null,
    addListener: () => {}, removeListener: () => {}, addEventListener: () => {}, removeEventListener: () => {}, dispatchEvent: () => false,
  }) as unknown as MediaQueryList);

// jsdom has no scrollIntoView, which a Select's dropdown calls.
Element.prototype.scrollIntoView ??= () => {};

afterEach(() => { vi.restoreAllMocks(); localStorage.clear(); });

describe("a unit of work's page", () => {
  it("heads the page with the ticket, linked to the tracker, and its state", async () => {
    serve();
    renderApp(boot, "/app/user/work/ACME-42");
    const head = await screen.findByRole("banner", { name: "Unit of work" });
    expect(within(head).getByRole("link", { name: "ACME-42" })).toHaveAttribute("href", "https://linear.app/acme/issue/ACME-42");
    expect(within(head).getByRole("link", { name: "Fix the flaky login test" })).toHaveAttribute("href", "https://linear.app/acme/issue/ACME-42");
    expect(within(head).getByRole("link", { name: /Linear/ })).toHaveAttribute("href", "https://linear.app/acme/issue/ACME-42");
    // Its status, in its status's color on the status view, and its state.
    expect(within(head).getAllByText("in review")).toHaveLength(2);
    expect(within(head).getByTitle("Its reported state")).toHaveTextContent("in review");
    expect(within(head).getAllByText("in review")[0]!.querySelector(".dot")).toHaveStyle({ background: "#3fd1c7" });
    // The log's membership controls stay on the page.
    expect(within(head).getByRole("button", { name: "Join" })).toBeInTheDocument();
  });

  it("shows the work log, with a composer that posts to it", async () => {
    const sent = serve();
    const user = userEvent.setup();
    renderApp(boot, "/app/user/work/ACME-42");
    expect(await screen.findByText("Starting with the route.")).toBeInTheDocument();
    await user.type(screen.getByRole("textbox", { name: "Message ACME-42" }), "ship it");
    await user.click(screen.getByRole("button", { name: /Send/ }));
    await waitFor(() => expect(sent).toEqual([{ to: "chn_acme42", body: "ship it" }]));
  });

  it("lists the agents, the current one first with its status, linked when they may be opened", async () => {
    serve();
    renderApp(boot, "/app/user/work/ACME-42");
    const agents = await screen.findByRole("list", { name: "Agents" });
    const items = within(agents).getAllByRole("listitem");
    expect(items).toHaveLength(2);
    expect(within(items[0]!).getByRole("link", { name: "acme-42-b" })).toHaveAttribute("href", "/app/user/s/ses_new");
    expect(items[0]).toHaveTextContent(`Worker now, since ${when("2026-11-16T09:12:00Z")}`);
    expect(await within(items[0]!).findByText("working")).toBeInTheDocument();
    expect(within(items[1]!).queryByRole("link")).toBeNull();
    expect(items[1]).toHaveTextContent("acme-42");
    expect(items[1]).toHaveTextContent(`${when("2026-11-15T10:00:00Z")} to ${when("2026-11-15T18:30:00Z")}`);
  });

  it("lists the pull requests with their number, title and state, each linked", async () => {
    serve();
    renderApp(boot, "/app/user/work/ACME-42");
    const prs = await screen.findByRole("list", { name: "Pull requests" });
    const items = within(prs).getAllByRole("listitem");
    expect(within(items[0]!).getByRole("link", { name: "#741" })).toHaveAttribute("href", "https://github.com/acme/web/pull/741");
    expect(items[0]).toHaveTextContent("First try");
    expect(within(items[0]!).getByText("closed")).toBeInTheDocument();
    expect(within(items[1]!).getByRole("link", { name: "#745" })).toHaveAttribute("href", "https://github.com/acme/web/pull/745");
    expect(within(items[1]!).getByText("open")).toBeInTheDocument();
  });

  it("shows its spec with its state, linked to it in the Books view, or says it has none", async () => {
    serve(unit({ spec: { id: "ACME-42", title: "Say more", state: "proposed", version: 3, url: "/app/user/p/acme/books?v=ACME-42", changes: [] } }));
    const { unmount } = renderApp(boot, "/app/user/work/ACME-42");
    const spec = await screen.findByRole("list", { name: "Spec" });
    expect(within(spec).getByRole("link", { name: "Say more" })).toHaveAttribute("href", "/app/user/p/acme/books?v=ACME-42");
    expect(within(spec).getByLabelText("Spec state")).toHaveTextContent("proposed");
    unmount();
    serve();
    renderApp(boot, "/app/user/work/ACME-42");
    expect(await screen.findByText("No spec: it changes no books.")).toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "Spec" })).toBeNull();
  });

  it("lists the spec's changes by page, each a button that shows the page in the books pane", async () => {
    serve(native({
      pages: [{ id: "p1", title: "Signing in (the unit's)", url: "/app/user/p/acme/books/help/p1/signing-in" }],
      spec: { id: "ACME-42", title: "Say more", state: "proposed", version: 3, url: "/app/user/p/acme/books?v=ACME-42", changes: [
        { page: "p2", node: "n9", kind: "added", line: 'added row "Blocked" to the table under Statuses' },
        { page: "p1", node: "n3", kind: "changed", line: "reworded a paragraph" },
        { page: "p2", node: "n4", kind: "removed", line: "removed a paragraph" },
        { page: "p2", node: "n5", kind: "added", line: "added a paragraph" },
        { page: "", kind: "nav", line: "changed the nav" },
      ] },
    }));
    server.use(http.get("/app/user/api/projects/:p/books", () => HttpResponse.json(books)));
    renderApp(boot, "/app/user/work/ACME-42");
    const list = await screen.findByRole("list", { name: "Spec changes" });
    const rows = within(list).getAllByRole("listitem");
    expect(rows).toHaveLength(2);
    // By the books' title, in the order of each page's first change.
    expect(await within(rows[0]!).findByRole("button", { name: "Logging out" })).toBeInTheDocument();
    expect(rows[0]).toHaveTextContent("2 added · 1 deleted");
    // The unit's title for a page wins.
    expect(within(rows[1]!).getByRole("button", { name: "Signing in (the unit's)" })).toBeInTheDocument();
    expect(rows[1]).toHaveTextContent("1 changed");
  });

  it("shows each pull request's CI as a chip linked to its checks, with a failing one's failed checks", async () => {
    const ci = (result: string, failed: string[] = []) => ({ result, sha: "abc123", failed, link: `https://ci.example/${result}`, changedAt: "2026-11-16T12:30:00Z" });
    const pr = (n: number, c?: ReturnType<typeof ci>) => ({ url: `https://github.com/acme/web/pull/${n}`, number: n, title: `PR ${n}`, state: "open", reportedAt: "2026-11-16T12:00:00Z", ...(c && { ci: c }) });
    serve(unit({ pullRequests: [
      // A passing chip with failed checks: only a failing chip shows them.
      pr(1, ci("passing", ["flaky"])), pr(2, ci("failing", ["lint", "test (ubuntu)"])), pr(3, ci("pending")), pr(4, ci("waiting")), pr(5, ci("none")), pr(6),
      pr(7, { ...ci("failing"), link: "" }),
    ] }));
    renderApp(boot, "/app/user/work/ACME-42");
    const items = within(await screen.findByRole("list", { name: "Pull requests" })).getAllByRole("listitem");
    const chip = (i: number, name: string) => within(items[i]!).getByRole("link", { name });
    expect(chip(0, "passing")).toHaveAttribute("href", "https://ci.example/passing");
    expect(chip(1, "failing")).toHaveAttribute("href", "https://ci.example/failing");
    expect(within(items[1]!).getByText("lint, test (ubuntu)")).toBeInTheDocument();
    expect(chip(2, "running")).toHaveAttribute("href", "https://ci.example/pending");
    expect(chip(3, "waiting")).toHaveAttribute("href", "https://ci.example/waiting");
    for (const i of [4, 5]) {
      expect(within(items[i]!).getAllByRole("link")).toHaveLength(1);
      expect(items[i]).not.toHaveTextContent(/none|passing|failing|running|waiting/);
    }
    // Each chip's colour, from its badge's CSS variables.
    const colour = (i: number, name: string) => within(items[i]!).getByText(name).closest(".mantine-Badge-root")!.getAttribute("style");
    expect(colour(0, "passing")).toContain("--mantine-color-green-");
    expect(colour(1, "failing")).toContain("--mantine-color-red-");
    expect(colour(2, "running")).toContain("--mantine-color-blue-");
    expect(colour(3, "waiting")).toContain("--mantine-color-yellow-");
    expect(items[0]).not.toHaveTextContent("flaky");
    // An empty link: the chip, but not linked.
    expect(colour(6, "failing")).not.toContain("cursor");
    expect(within(items[6]!).queryByTitle("Open its checks")).toBeNull();
    expect(within(items[0]!).getByTitle("Open its checks")).toBeInTheDocument();
  });

  it("folds the item away with Hide, and back with Show, which the browser keeps", async () => {
    serve();
    const user = userEvent.setup();
    const { unmount } = renderApp(boot, "/app/user/work/ACME-42");
    await screen.findByRole("list", { name: "Agents" });
    // The item's Hide, not the books pane's.
    await user.click(screen.getByTitle("Hide the item"));
    expect(screen.queryByRole("list", { name: "Agents" })).toBeNull();
    // The log stays.
    expect(screen.getByText("Starting with the route.")).toBeInTheDocument();
    unmount();
    renderApp(boot, "/app/user/work/ACME-42");
    await user.click(await screen.findByRole("button", { name: "Show the item" }));
    expect(screen.getByRole("list", { name: "Agents" })).toBeInTheDocument();
  });

  it("splits the item over the log with a bar the person moves, which the browser keeps", async () => {
    serve();
    const user = userEvent.setup();
    const { unmount } = renderApp(boot, "/app/user/work/ACME-42");
    const bar = await screen.findByRole("separator", { name: "Resize the item" });
    expect(bar).toHaveAttribute("aria-valuenow", "45");
    bar.focus();
    await user.keyboard("{ArrowDown}{ArrowDown}");
    expect(bar).toHaveAttribute("aria-valuenow", "55");
    expect(screen.getByRole("region", { name: "Item" }).parentElement).toHaveStyle({ flexBasis: "55%" });
    unmount();
    renderApp(boot, "/app/user/work/ACME-42");
    expect(await screen.findByRole("separator", { name: "Resize the item" })).toHaveAttribute("aria-valuenow", "55");
  });

  it("on a narrow screen, keeps the item over the log in the Item tab", async () => {
    mockNarrow();
    serve();
    renderApp(boot, "/app/user/work/ACME-42");
    expect(await screen.findByText("Starting with the route.")).toBeVisible();
    expect(screen.getByRole("list", { name: "Agents" })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Item" })).toHaveAttribute("aria-selected", "true");
  });

  it("reads a GitHub key with its slash and hash", async () => {
    serve(unit({ key: "acme/web#12", url: "https://github.com/acme/web/issues/12" }));
    let asked = "";
    server.use(http.get("/app/user/api/work/*", ({ request }) => {
      asked = new URL(request.url).pathname;
      return HttpResponse.json(unit({ key: "acme/web#12", url: "https://github.com/acme/web/issues/12" }));
    }));
    renderApp(boot, `/app/user/work/${encodeURIComponent("acme/web#12")}`);
    const head = await screen.findByRole("banner", { name: "Unit of work" });
    expect(within(head).getByRole("link", { name: "acme/web#12" })).toBeInTheDocument();
    expect(within(head).getByRole("link", { name: /GitHub/ })).toBeInTheDocument();
    expect(asked).toBe("/app/user/api/work/acme%2Fweb%2312");
  });

  it("fills the page, without Comms' rail", async () => {
    serve();
    renderApp(boot, "/app/user/work/ACME-42");
    await screen.findByRole("banner", { name: "Unit of work" });
    expect(screen.queryByRole("textbox", { name: "Look up conversations and sessions" })).toBeNull();
    expect(screen.queryByRole("button", { name: "New message" })).toBeNull();
  });

  it("opens an old link, /app/user/w/<key>, in the Work tab, its query kept", async () => {
    serve(unit({ key: "acme/web#12", url: "https://github.com/acme/web/issues/12" }));
    const { router } = renderApp(boot, `/app/user/w/${encodeURIComponent("acme/web#12")}?books=all`);
    expect(await screen.findByRole("banner", { name: "Unit of work" })).toHaveTextContent("acme/web#12");
    expect(router.state.location.pathname).toBe("/app/user/work/acme%2Fweb%2312");
    expect(router.state.location.search).toBe("?books=all");
  });

  it("shows a tracker-backed unit's status as it is, with no menu and no Edit", async () => {
    serve();
    renderApp(boot, "/app/user/work/ACME-42");
    const head = await screen.findByRole("banner", { name: "Unit of work" });
    expect(within(head).queryByRole("button", { name: /^Status/ })).toBeNull();
    expect(within(head).queryByRole("button", { name: "Edit" })).toBeNull();
  });

  it("shows a unit of Jam's own: its status as a menu, Edit, and the issue it came from", async () => {
    serve(native());
    renderApp(boot, "/app/user/work/ACME-42");
    const head = await screen.findByRole("banner", { name: "Unit of work" });
    // Its key and title aren't links: no tracker backs it.
    expect(within(head).queryByRole("link", { name: "ACME-42" })).toBeNull();
    expect(within(head).getByRole("button", { name: "Status: todo" })).toBeInTheDocument();
    expect(within(head).getByRole("button", { name: "Edit" })).toBeInTheDocument();
    expect(within(head).getByRole("link", { name: /Linear/ })).toHaveAttribute("href", "https://linear.app/acme/issue/OLD-7");
  });

  it("shows the item: its body, fields, blockers with their statuses, and children", async () => {
    serve(native());
    renderApp(boot, "/app/user/work/ACME-42");
    // The body as Markdown.
    expect((await screen.findByText("stop flaking")).tagName).toBe("STRONG");
    const fields = screen.getByLabelText("Fields");
    expect(fields).toHaveTextContent("PriorityHigh");
    expect(fields).toHaveTextContent("Labelsflakyci");
    expect(fields).toHaveTextContent("Owneruser:alice");
    expect(fields).toHaveTextContent("Laneattended");
    expect(within(fields).getByRole("link", { name: "ACME-40 Login epic" })).toHaveAttribute("href", "/app/user/work/ACME-40");
    const blockers = within(screen.getByRole("list", { name: "Blockers" })).getAllByRole("listitem");
    expect(within(blockers[0]!).getByRole("link", { name: "ACME-41 Pin the browser" })).toHaveAttribute("href", "/app/user/work/ACME-41");
    expect(blockers[0]).toHaveTextContent("in progress");
    const children = within(screen.getByRole("list", { name: "Children" })).getAllByRole("listitem");
    expect(children[0]).toHaveTextContent("ACME-43 Retry once");
    expect(children[0]).toHaveTextContent("done");
  });

  it("lists the pages it names, each linked to it in the Books view", async () => {
    serve(native({ pages: [
      { id: "p1", title: "Signing in", url: "/app/user/p/acme/books/help/p1/signing-in" },
      { id: "p9", title: "", url: "" },
    ] }));
    renderApp(boot, "/app/user/work/ACME-42");
    const pages = within(await screen.findByRole("list", { name: "Pages" })).getAllByRole("listitem");
    expect(within(pages[0]!).getByRole("link", { name: "Signing in" })).toHaveAttribute("href", "/app/user/p/acme/books/help/p1/signing-in");
    // A page no page has the id of is its id, not linked.
    expect(pages[1]).toHaveTextContent("p9");
    expect(within(pages[1]!).queryByRole("link")).toBeNull();
  });

  it("lists no pages for a unit that names none", async () => {
    serve(native());
    renderApp(boot, "/app/user/work/ACME-42");
    expect(await screen.findByText("stop flaking")).toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "Pages" })).toBeNull();
  });

  it("edits the pages, each picked by its title, as a whole list", async () => {
    serve(native({ pages: [
      { id: "p1", title: "Signing in", url: "/app/user/p/acme/books/help/p1/signing-in" },
      { id: "p9", title: "Gone", url: "" },
    ] }));
    const writes = serveWrites();
    const user = userEvent.setup();
    renderApp(boot, "/app/user/work/ACME-42");
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    const form = await screen.findByRole("dialog", { name: "Edit ACME-42" });
    // The pages it names show by their titles, one the books don't have by
    // the title the unit has for it.
    await waitFor(() => expect(form).toHaveTextContent("Signing in"));
    expect(form).toHaveTextContent("Gone");
    await user.click(within(form).getByRole("combobox", { name: "Pages" }));
    await user.type(within(form).getByRole("combobox", { name: "Pages" }), "login");
    await user.click(await screen.findByRole("option", { name: "The login route" }));
    await user.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(writes.edited).toEqual([{ fields: { pages: ["p1", "p9", "p3"] }, seq: 9 }]));
  });

  it("moves the unit with its status menu", async () => {
    serve(native());
    const moves = serveWrites();
    const user = userEvent.setup();
    renderApp(boot, "/app/user/work/ACME-42");
    await user.click(await screen.findByRole("button", { name: "Status: todo" }));
    await user.click(await screen.findByRole("menuitem", { name: "in progress" }));
    await waitFor(() => expect(moves.moved).toEqual([{ status: "in-progress" }]));
    expect(await screen.findByRole("button", { name: "Status: in progress" })).toBeInTheDocument();
  });

  it("edits the unit with one item_edit at the seq it read", async () => {
    serve(native());
    const writes = serveWrites();
    const user = userEvent.setup();
    renderApp(boot, "/app/user/work/ACME-42");
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    const form = await screen.findByRole("dialog", { name: "Edit ACME-42" });
    const title = within(form).getByRole("textbox", { name: "Title" });
    expect(title).toHaveValue("Fix the flaky login test");
    await user.clear(title);
    await user.type(title, "Fix the login test");
    await user.click(within(form).getByRole("combobox", { name: "Priority" }));
    await user.click(await screen.findByRole("option", { name: "Low" }));
    await user.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(writes.edited).toEqual([{ fields: { title: "Fix the login test", priority: 4 }, seq: 9 }]));
    const head = await screen.findByRole("banner", { name: "Unit of work" });
    expect(await within(head).findByText("Fix the login test")).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Edit ACME-42" })).toBeNull());
  });

  it("shows a new unit with no work log yet: its header, status menu, Edit and item", async () => {
    serve(native({ log: "", seq: 1 }));
    server.use(http.get("/app/user/api/conversations/:c", () => HttpResponse.json({ error: "not found", code: "not_found" }, { status: 404 })));
    const writes = serveWrites();
    const user = userEvent.setup();
    renderApp(boot, "/app/user/work/ACME-42");
    const head = await screen.findByRole("banner", { name: "Unit of work" });
    expect(within(head).getByRole("button", { name: "Status: todo" })).toBeInTheDocument();
    expect(screen.getByText("No work log yet.")).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Item" })).toHaveTextContent("Pin the browser");
    await user.click(within(head).getByRole("button", { name: "Edit" }));
    const form = await screen.findByRole("dialog", { name: "Edit ACME-42" });
    await user.clear(within(form).getByRole("textbox", { name: "Title" }));
    await user.type(within(form).getByRole("textbox", { name: "Title" }), "Retry once");
    await user.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(writes.edited).toEqual([{ fields: { title: "Retry once" }, seq: 1 }]));
  });

  it("says when someone else changed the unit meanwhile, and Reload reads it again", async () => {
    serve(native());
    const writes = serveWrites({ conflict: true });
    const user = userEvent.setup();
    renderApp(boot, "/app/user/work/ACME-42");
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    const form = await screen.findByRole("dialog", { name: "Edit ACME-42" });
    await user.type(within(form).getByRole("textbox", { name: "Title" }), "!");
    await user.click(within(form).getByRole("button", { name: "Save" }));
    expect(await within(form).findByText(/Someone changed ACME-42 since you opened it/)).toBeInTheDocument();
    expect(within(form).getByRole("button", { name: "Save" })).toBeDisabled();
    // Reload reads the unit as it is now: its fields, and its seq.
    server.use(http.get("/app/user/api/work/*", () => HttpResponse.json(native({ title: "Their title", seq: 10 }))));
    writes.conflict = false;
    await user.click(within(form).getByRole("button", { name: "Reload" }));
    const title = within(form).getByRole("textbox", { name: "Title" });
    await waitFor(() => expect(title).toHaveValue("Their title"));
    await user.type(title, " too");
    await user.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(writes.edited.at(-1)).toEqual({ fields: { title: "Their title too" }, seq: 10 }));
  });

  it("says not found to one who may not read the log", async () => {
    serve(null);
    renderApp(boot, "/app/user/work/ACME-99");
    expect(await screen.findByText("Nothing here.")).toBeInTheDocument();
  });
});
