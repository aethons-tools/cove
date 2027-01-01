import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";
import { useEffect } from "react";
import { http, HttpResponse } from "msw";
import { LocalSelectionTransfer, PanelTransfer } from "dockview-react";
import { Flyout } from "./Flyout";
import { Stage, StageProvider, useStage, type StageValue } from "./Stage";
import { PEEK } from "./open";
import { BootContext } from "../BootContext";
import { server } from "../test/server";
import { boot } from "../test/render";
import { card } from "../test/card";
import { theme } from "../theme";
import type { AgentItem, ChannelRow, LookupResponse, RailResponse, TreeBooksView, WorkTreeRow } from "../api/types";

const chan = (id: string, label: string, kind: string, more: Partial<ChannelRow> = {}): ChannelRow => ({
  id, label, project: "jam", kind, needsYou: false, phase: "", unread: 0, openAsks: 0, lastSeq: 1, selected: false, mission: "", session: "", ssh: false, sessionView: "", ...more,
});
const agent = (session: string, name: string): AgentItem => ({ session, project: "jam", ssh: false, card: card({ session, name }) });
const railOf = (me: ChannelRow[]): RailResponse => ({
  unreadTotal: 0, history: [],
  me,
  work: [{ key: "COV-7", title: "Fix the login", log: "chn_log7", project: "jam", worker: { id: "ses_w", label: "jam-7", state: "working" }, state: "" }],
  agents: [agent("ses_ed", "editor")],
});
const rail = railOf([
  chan("chn_ops", "ops", "room"),
  chan("chn_dm", "jam-42", "dm", { session: "ses_42" }),
  chan("chn_log", "COV-5", "work"),
]);
const found: LookupResponse = {
  conversations: [
    { row: chan("chn_old", "old-dm", "dm"), finished: "2026-11-12T16:00:00Z", why: "ended", match: null },
    { row: chan("chn_oldlog", "COV-3", "work"), title: "An old unit", finished: "2026-11-12T16:00:00Z", why: "done", match: null },
  ],
  sessions: [{ session: "ses_old", label: "old-agent", kind: "ticket", mission: "An old mission", ended: "2026-11-12T16:05:00Z", match: null }],
};
const unit = (key: string, more: Partial<WorkTreeRow> = {}): WorkTreeRow => ({
  key, project: "jam", title: `Title of ${key}`, status: "todo", priority: 0, lane: "", changed: "2026-12-01T00:00:00Z", unread: 0, needsYou: false, ...more,
});
const booksOf = (project: string, folders: string[]): TreeBooksView => ({
  model: "tree", project, pages: [], requests: [],
  books: folders.map((f) => ({ folder: f, name: f, title: `The ${f} book`, nav: [], public: false })),
});

let stage: StageValue;
function Grab() {
  const s = useStage();
  useEffect(() => { stage = s; });
  return null;
}

const mount = () => render(
  <MantineProvider theme={theme} env="test">
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <BootContext.Provider value={{ ...boot, projects: ["jam", "acme"] }}>
        <MemoryRouter initialEntries={["/app/user/"]}>
          <StageProvider home="jam">
            <Grab />
            <button type="button">Outside</button>
            <div style={{ display: "flex", width: 1200, height: 800 }}>
              <Flyout />
              <div style={{ flex: 1 }}><Stage /></div>
            </div>
          </StageProvider>
        </MemoryRouter>
      </BootContext.Provider>
    </QueryClientProvider>
  </MantineProvider>,
);

const ids = () => stage.api!.panels.map((p) => p.id).sort();
const peek = () => stage.api!.getPanel(PEEK)?.params;
const toolbar = () => screen.getByRole("toolbar", { name: "Lists" });
const button = (name: string) => within(toolbar()).getByRole("button", { name });
const list = (name: string) => screen.queryByRole("region", { name });

function serve(opts: { rail?: RailResponse; units?: WorkTreeRow[] } = {}) {
  server.use(
    http.get("/app/user/api/rail", () => HttpResponse.json(opts.rail ?? rail)),
    http.get("/app/user/api/lookup", () => HttpResponse.json(found)),
    http.get("/app/user/api/work", () => HttpResponse.json({ units: opts.units ?? [unit("COV-1"), unit("COV-2")] })),
    http.get("/app/user/api/prefs/work-tree", () => HttpResponse.json({ group: "none", sort: "key" })),
    http.get("/app/user/api/projects/jam/books", () => HttpResponse.json(booksOf("jam", ["help", "architecture"]))),
    http.get("/app/user/api/projects/acme/books", () => HttpResponse.json(booksOf("acme", ["guide"]))),
    http.get("/app/user/api/projects/:p/work", () => HttpResponse.json([])),
    http.post("/app/user/api/projects/:p/work", () => HttpResponse.json({ key: "COV-8", project: "jam", title: "Retry once" })),
  );
}

beforeEach(() => {
  localStorage.clear();
  LocalSelectionTransfer.getInstance<PanelTransfer>().clearData(PanelTransfer.prototype);
});

describe("Flyout", () => {
  it("opens at a list from its button, and closes on that button or a click outside it", async () => {
    serve();
    const user = userEvent.setup();
    mount();
    await waitFor(() => expect(stage?.api).toBeTruthy());
    expect(list("Books")).toBeNull();

    await user.click(button("Books"));
    expect(list("Books")).toBeInTheDocument();
    expect(button("Books")).toHaveAttribute("aria-pressed", "true");
    await user.click(button("Work"));
    expect(list("Books")).toBeNull();
    expect(list("Work")).toBeInTheDocument();
    await user.click(button("Work"));
    expect(list("Work")).toBeNull();

    await user.click(button("Conversations"));
    await within(list("Conversations")!).findByText("ops");
    await user.click(screen.getByRole("button", { name: "Outside" }));
    expect(list("Conversations")).toBeNull();

    // What Mantine portals out of the flyout counts as inside it.
    await user.click(button("Books"));
    const portal = document.body.appendChild(Object.assign(document.createElement("div"), { textContent: "Portaled" }));
    portal.setAttribute("data-portal", "true");
    await user.click(portal);
    expect(list("Books")).toBeInTheDocument();
    portal.remove();

    // Escape in the flyout closes it, and not the peek.
    await user.click(button("Work"));
    await user.click(await within(list("Work")!).findByText("COV-1"));
    expect(peek()).toBeDefined();
    await user.keyboard("{Escape}");
    expect(list("Work")).toBeNull();
    expect(peek()).toBeDefined();
  });

  it("lists the books grouped by project: a click selects one, a double-click opens its tab and closes the flyout", async () => {
    serve();
    const user = userEvent.setup();
    mount();
    await waitFor(() => expect(stage?.api).toBeTruthy());
    await user.click(button("Books"));
    const books = list("Books")!;
    const jam = within(books).getByRole("region", { name: "jam" });
    expect(await within(jam).findByText("The help book")).toBeInTheDocument();
    expect(within(jam).getByText("The architecture book")).toBeInTheDocument();
    expect(await within(within(books).getByRole("region", { name: "acme" })).findByText("The guide book")).toBeInTheDocument();

    await user.click(within(jam).getByText("The help book"));
    expect(within(jam).getByText("The help book").closest("button")).toHaveAttribute("data-active");
    expect(ids()).toEqual(["map:jam"]);
    expect(list("Books")).toBeInTheDocument();

    await user.dblClick(within(jam).getByText("The architecture book"));
    expect(ids()).toEqual(["book:jam/architecture", "map:jam"]);
    expect(stage.api!.activePanel?.id).toBe("book:jam/architecture");
    expect(list("Books")).toBeNull();

    // Enter opens the book that has the focus.
    await user.click(button("Books"));
    within(list("Books")!).getByText("The guide book").closest("button")!.focus();
    await user.keyboard("{Enter}");
    expect(stage.api!.activePanel?.id).toBe("book:acme/guide");
    expect(list("Books")).toBeNull();
  });

  it("lists the work tree: a click peeks at a unit and keeps the flyout open, a double-click opens its tab", async () => {
    serve();
    const user = userEvent.setup();
    mount();
    await waitFor(() => expect(stage?.api).toBeTruthy());
    await user.click(button("Work"));
    const work = list("Work")!;
    await user.click(await within(work).findByText("COV-1"));
    expect(peek()).toMatchObject({ kind: "work", param: "COV-1", peek: true });
    expect(list("Work")).toBeInTheDocument();
    // The peek opens to the flyout's right, not over its list.
    expect(stage.api!.toJSON().floatingGroups?.[0]?.position).toMatchObject({ left: 356 });
    await user.click(within(work).getByText("COV-2"));
    expect(peek()).toMatchObject({ kind: "work", param: "COV-2" });
    expect(within(work).getByRole("button", { name: "New work item…" })).toBeInTheDocument();

    await user.dblClick(within(work).getByText("COV-1"));
    expect(ids()).toEqual(["map:jam", "work:COV-1"]);
    expect(peek()).toBeUndefined();
    expect(list("Work")).toBeNull();

    // Create opens the new unit in a tab.
    await user.click(button("Work"));
    await user.click(within(list("Work")!).getByRole("button", { name: "New work item…" }));
    // Escape in the form closes the form, not the flyout.
    await user.click(within(await screen.findByRole("dialog", { name: "New item" })).getByRole("textbox", { name: "Title" }));
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "New item" })).toBeNull());
    expect(list("Work")).toBeInTheDocument();
    await user.click(within(list("Work")!).getByRole("button", { name: "New work item…" }));
    const form = await screen.findByRole("dialog", { name: "New item" });
    await user.type(within(form).getByRole("textbox", { name: "Title" }), "Retry once");
    await user.click(within(form).getByRole("button", { name: "Create" }));
    await waitFor(() => expect(stage.api!.activePanel?.id).toBe("work:COV-8"));
    expect(list("Work")).toBeNull();
  });

  it("lists the conversations and agents without work logs: a click peeks, a double-click opens a tab", async () => {
    serve();
    const user = userEvent.setup();
    mount();
    await waitFor(() => expect(stage?.api).toBeTruthy());
    await user.click(button("Conversations"));
    const convs = list("Conversations")!;
    const me = await within(convs).findByRole("list", { name: "Me" });
    expect(within(me).getByText("ops")).toBeInTheDocument();
    expect(within(me).queryByText("COV-5")).toBeNull();
    expect(within(convs).queryByRole("list", { name: "Work" })).toBeNull();
    expect(within(convs).queryByText("Fix the login")).toBeNull();

    await user.click(within(me).getByText("ops"));
    expect(peek()).toMatchObject({ kind: "conversation", param: "chn_ops", session: false });
    expect(list("Conversations")).toBeInTheDocument();
    await user.click(within(me).getByText("jam-42"));
    expect(peek()).toMatchObject({ kind: "conversation", param: "chn_dm", session: true });
    await user.click(within(within(convs).getByRole("list", { name: "Agents" })).getByRole("link", { name: "editor" }));
    expect(peek()).toMatchObject({ kind: "session", param: "ses_ed" });

    await user.dblClick(within(me).getByText("ops"));
    expect(ids()).toEqual(["conversation:chn_ops", "map:jam"]);
    expect(peek()).toBeUndefined();
    expect(list("Conversations")).toBeNull();

    // Its looking up leaves out finished work logs.
    await user.click(button("Conversations"));
    await user.type(within(list("Conversations")!).getByRole("textbox", { name: "Look up conversations and sessions" }), "old");
    const finished = await within(list("Conversations")!).findByRole("list", { name: "Finished conversations" });
    // The words looked up are highlighted, in marks of their own.
    expect(within(finished).getByRole("link", { name: /dm/ })).toBeInTheDocument();
    expect(within(finished).queryByRole("link", { name: /COV-3/ })).toBeNull();
    await user.dblClick(within(finished).getByRole("link", { name: /dm/ }));
    expect(stage.api!.activePanel?.id).toBe("conversation:chn_old");

    await user.click(button("Conversations"));
    await user.type(within(list("Conversations")!).getByRole("textbox", { name: "Look up conversations and sessions" }), "old");
    const ended = await within(list("Conversations")!).findByRole("list", { name: "Ended sessions" });
    await user.dblClick(within(ended).getByRole("link", { name: /agent/ }));
    expect(stage.api!.activePanel?.id).toBe("session:ses_old");
  });

  it("opens an agent's session in a tab on a double-click on its card", async () => {
    serve();
    const user = userEvent.setup();
    mount();
    await waitFor(() => expect(stage?.api).toBeTruthy());
    await user.click(button("Conversations"));
    const agents = await within(list("Conversations")!).findByRole("list", { name: "Agents" });
    await user.dblClick(within(agents).getByRole("link", { name: "editor" }));
    expect(stage.api!.activePanel?.id).toBe("session:ses_ed");
    expect(peek()).toBeUndefined();
    expect(list("Conversations")).toBeNull();
  });

  it("shows no dot while nothing needs the viewer, nor for a work log that does", async () => {
    serve({ rail: railOf([chan("chn_ops", "ops", "room"), chan("chn_log", "COV-5", "work", { needsYou: true })]) });
    const user = userEvent.setup();
    mount();
    await waitFor(() => expect(stage?.api).toBeTruthy());
    // Once the tree and the rail have answered:
    await user.click(button("Work"));
    await within(list("Work")!).findByText("COV-1");
    await user.click(button("Conversations"));
    await within(list("Conversations")!).findByText("ops");
    expect(within(button("Work")).queryByRole("img", { name: "Needs you" })).toBeNull();
    expect(within(button("Conversations")).queryByRole("img", { name: "Needs you" })).toBeNull();
  });

  it("dots Work while a unit needs the viewer, and Conversations while a Me row does", async () => {
    serve({ rail: railOf([chan("chn_ops", "ops", "room", { needsYou: true })]), units: [unit("COV-1", { needsYou: true })] });
    mount();
    expect(await within(button("Work")).findByRole("img", { name: "Needs you" })).toBeInTheDocument();
    expect(await within(button("Conversations")).findByRole("img", { name: "Needs you" })).toBeInTheDocument();
    expect(within(button("Books")).queryByRole("img", { name: "Needs you" })).toBeNull();
  });
});

describe("the flyout's handle", () => {
  // jsdom's window is 1024 pixels wide, so the width runs from 240 to 512.
  const handle = () => screen.getByRole("separator", { name: "Resize the list" });
  const width = () => list("Work")!.style.width;
  const peekLeft = () => stage.api!.toJSON().floatingGroups?.find((f) => f.data?.views.includes(PEEK))?.position;
  const drag = (from: number, to: number) => {
    fireEvent.pointerDown(handle(), { button: 0, clientX: from, pointerId: 1 });
    fireEvent.pointerMove(document, { clientX: to, pointerId: 1 });
  };
  let view: ReturnType<typeof mount>;
  const opened = async () => {
    serve();
    const user = userEvent.setup();
    view = mount();
    await waitFor(() => expect(stage?.api).toBeTruthy());
    await user.click(button("Work"));
    return user;
  };

  it("opens 340 pixels wide, and a drag sets the width within its bounds, saved when it ends", async () => {
    await opened();
    expect(width()).toBe("340px");
    expect(handle()).toHaveAttribute("aria-orientation", "vertical");
    expect(handle()).toHaveAttribute("aria-valuenow", "340");
    expect(handle()).toHaveAttribute("aria-valuemin", "240");
    expect(handle()).toHaveAttribute("aria-valuemax", "512");

    drag(340, 400);
    expect(width()).toBe("400px");
    expect(localStorage.getItem("jam-flyout-width")).toBeNull();
    fireEvent.pointerMove(document, { clientX: 900, pointerId: 1 });
    expect(width()).toBe("512px");
    fireEvent.pointerMove(document, { clientX: 0, pointerId: 1 });
    expect(width()).toBe("240px");
    fireEvent.pointerMove(document, { clientX: 300, pointerId: 1 });
    fireEvent.pointerUp(document, { pointerId: 1 });
    expect(width()).toBe("300px");
    expect(localStorage.getItem("jam-flyout-width")).toBe("300");
    // The drag is over: a move changes nothing.
    fireEvent.pointerMove(document, { clientX: 500, pointerId: 1 });
    expect(width()).toBe("300px");
  });

  it("ends a drag, unsaved, when the flyout closes or goes", async () => {
    localStorage.setItem("jam-flyout-width", "400");
    const user = await opened();
    await user.click(await within(list("Work")!).findByText("COV-1"));
    drag(400, 420);
    expect(peekLeft()).toMatchObject({ left: 436 });
    await user.keyboard("{Escape}");
    expect(list("Work")).toBeNull();
    fireEvent.pointerMove(document, { clientX: 520, pointerId: 1 });
    fireEvent.pointerUp(document, { pointerId: 1 });
    expect(peekLeft()).toMatchObject({ left: 436 });
    expect(localStorage.getItem("jam-flyout-width")).toBe("400");

    await user.click(button("Work"));
    drag(400, 450);
    view.unmount();
    fireEvent.pointerUp(document, { pointerId: 1 });
    expect(localStorage.getItem("jam-flyout-width")).toBe("400");
  });

  it("goes back to 340 pixels on a double-click", async () => {
    const user = await opened();
    drag(340, 450);
    fireEvent.pointerUp(document, { pointerId: 1 });
    await user.dblClick(handle());
    expect(width()).toBe("340px");
    expect(localStorage.getItem("jam-flyout-width")).toBe("340");
  });

  it("steps 16 pixels on the arrow keys, within its bounds", async () => {
    const user = await opened();
    handle().focus();
    await user.keyboard("{ArrowRight}");
    expect(width()).toBe("356px");
    expect(localStorage.getItem("jam-flyout-width")).toBe("356");
    await user.keyboard("{ArrowLeft}{ArrowLeft}");
    expect(width()).toBe("324px");
    for (let i = 0; i < 10; i++) await user.keyboard("{ArrowLeft}");
    expect(width()).toBe("240px");
    expect(handle()).toHaveAttribute("aria-valuenow", "240");
  });

  it("opens at the saved width, clamped, one for every list; at 340 pixels for one it can't read", async () => {
    localStorage.setItem("jam-flyout-width", "420");
    const user = await opened();
    expect(width()).toBe("420px");
    await user.click(button("Books"));
    expect(list("Books")!.style.width).toBe("420px");
    await user.click(button("Books"));

    localStorage.setItem("jam-flyout-width", "9000");
    await user.click(button("Work"));
    expect(width()).toBe("512px");
    await user.click(button("Work"));

    localStorage.setItem("jam-flyout-width", "12");
    await user.click(button("Work"));
    expect(width()).toBe("240px");
    await user.click(button("Work"));

    localStorage.setItem("jam-flyout-width", "wide");
    await user.click(button("Work"));
    expect(width()).toBe("340px");
  });

  it("opens a peek 16 pixels to the right of its width, and moves an open one with the edge", async () => {
    localStorage.setItem("jam-flyout-width", "400");
    const user = await opened();
    await user.click(await within(list("Work")!).findByText("COV-1"));
    expect(peekLeft()).toMatchObject({ left: 416 });
    drag(400, 460);
    expect(peekLeft()).toMatchObject({ left: 476 });
    fireEvent.pointerUp(document, { pointerId: 1 });
    await user.dblClick(handle());
    expect(peekLeft()).toMatchObject({ left: 356 });
  });

  it("puts the peek back where it was when a drag narrows the flyout again", async () => {
    // Give the stage and the peek boxes, so dockview keeps the peek inside
    // the stage, 600 pixels wide, as it does in a browser: its left edge
    // goes no further than 500.
    const rect = vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
      if (!this.classList.contains("dv-resize-container")) return DOMRect.fromRect({ width: 600, height: 600 });
      return DOMRect.fromRect({ x: Number.parseFloat((this as HTMLElement).style.left) || 0, width: 120, height: 300 });
    });
    try {
      localStorage.setItem("jam-flyout-width", "400");
      const user = await opened();
      await user.click(await within(list("Work")!).findByText("COV-1"));
      expect(peekLeft()).toMatchObject({ left: 416 });
      drag(400, 900);
      expect(peekLeft()).toMatchObject({ left: 500 });
      fireEvent.pointerMove(document, { clientX: 400, pointerId: 1 });
      fireEvent.pointerUp(document, { pointerId: 1 });
      expect(peekLeft()).toMatchObject({ left: 416 });
    } finally {
      rect.mockRestore();
    }
  });
});
