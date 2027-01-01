import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { boot } from "../test/render";
import { BootContext } from "../BootContext";
import { theme } from "../theme";
import type { Conversation, RailResponse, WorkUnit } from "../api/types";
import { byPage, counts } from "./SpecChanges";
import { InDock, inDropdown, WorkItemPane } from "./WorkItemPane";
import { statusColor, unitStatus } from "./look";

const unit = (over: Partial<WorkUnit> = {}): WorkUnit => ({
  id: "wrk_acme42", key: "ACME-42", title: "Fix the flaky login test", url: "", log: "chn_acme42", project: "acme", state: "", status: "in-progress", gone: "", seq: 9,
  body: "", own: true, priority: 0, labels: [], owner: "", lane: "", blockers: [], children: [], workers: [], pullRequests: [],
  pages: [{ id: "p1", title: "Signing in", url: "/app/user/p/acme/books/help/p1/signing-in" }],
  spec: { id: "ACME-42", title: "Say more", state: "building", version: 3, url: "/app/user/p/acme/books?v=ACME-42", changes: [
    { page: "p1", node: "n3", kind: "changed", line: "reworded a paragraph" },
    { page: "p2", kind: "new-page", line: "new page Logging out" },
  ] },
  ...over,
});
const rail: RailResponse = { unreadTotal: 0, me: [], agents: [], history: [], work: [] };
const log: Conversation = {
  channelId: "chn_acme42", label: "ACME-42", kind: "work", project: "acme", phase: "live", needsYou: false, sendTo: "chn_acme42", finished: "",
  messages: [], lastSeq: 0, earlier: false, sessionIds: [], sessions: [],
  canJoin: false, canLeave: false, callIn: [], openAsks: [], session: "", newBoard: false,
};

function serve(u = unit()) {
  server.use(
    http.get("/app/user/api/rail", () => HttpResponse.json(rail)),
    http.get("/app/user/api/work/*", () => HttpResponse.json(u)),
    http.get("/app/user/api/conversations/:c", () => HttpResponse.json(log)),
    http.get("/app/user/api/conversations/:c/presence", () => HttpResponse.json({ sessions: [] })),
    http.get("/app/user/api/projects/:p/books", () => HttpResponse.json({ model: "tree", project: "acme", books: [], pages: [], requests: [] })),
  );
}

// draw renders pane; portals stays false, as in Mantine's test env, to
// render what a pane portals inline.
const draw = (pane: React.ReactNode, portals = false) => render(
  <MantineProvider theme={theme} env={portals ? "default" : "test"}>
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <BootContext.Provider value={boot}>
        <MemoryRouter>{pane}</MemoryRouter>
      </BootContext.Provider>
    </QueryClientProvider>
  </MantineProvider>,
);

afterEach(() => { vi.restoreAllMocks(); localStorage.clear(); });

describe("the work item pane", () => {
  it("calls onPage with the page a change in its spec's list of changes is on", async () => {
    serve();
    const onPage = vi.fn();
    const user = userEvent.setup();
    draw(<WorkItemPane unitKey="ACME-42" mode="pane" onPage={onPage} />);
    const rows = within(await screen.findByRole("list", { name: "Spec changes" })).getAllByRole("listitem");
    expect(rows[0]).toHaveTextContent("1 changed");
    // A page the books don't have yet (a new one) by its id.
    expect(rows[1]).toHaveTextContent("p2");
    expect(rows[1]).toHaveTextContent("1 added");
    // With onPage, a page is a button, not a link to the Books view.
    expect(within(rows[0]!).queryByRole("link")).toBeNull();
    await user.click(within(rows[0]!).getByRole("button", { name: "Signing in" }));
    await user.click(within(rows[1]!).getByRole("button", { name: "p2" }));
    expect(onPage.mock.calls).toEqual([["p1"], ["p2"]]);
  });

  it("is a pane with no Open in Work or Close in mode pane", async () => {
    serve();
    draw(<WorkItemPane unitKey="ACME-42" mode="pane" />);
    await screen.findByRole("banner", { name: "Unit of work" });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByRole("link", { name: "Open in Work" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Close" })).toBeNull();
  });

  it("draws the status menu's caret as IconChevronDown", async () => {
    serve();
    draw(<WorkItemPane unitKey="ACME-42" mode="pane" />);
    expect((await screen.findByRole("button", { name: "Status: in progress" })).querySelector("svg.tabler-icon-chevron-down")).toBeInTheDocument();
  });

  it("leaves its work log out with log false, keeping the log's actions in its header", async () => {
    serve();
    server.use(http.get("/app/user/api/conversations/:c", () => HttpResponse.json({ ...log, canJoin: true })));
    draw(<WorkItemPane unitKey="ACME-42" mode="pane" log={false} />);
    const head = await screen.findByRole("banner", { name: "Unit of work" });
    expect(head).toHaveTextContent("Fix the flaky login test");
    expect(screen.getByRole("region", { name: "Item" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Work log" })).toBeNull();
    expect(screen.queryByRole("separator")).toBeNull();
    expect(await within(head).findByRole("button", { name: "Join" })).toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: "Message ACME-42" })).toBeNull();
  });

  it("doesn't link its header to the tracker's old issue", async () => {
    serve(unit({ imported: { key: "OLD-7", url: "https://linear.app/acme/issue/OLD-7" } }));
    draw(<WorkItemPane unitKey="ACME-42" mode="pane" />);
    const head = await screen.findByRole("banner", { name: "Unit of work" });
    expect(head).toHaveTextContent("ACME-42");
    expect(within(head).queryByRole("link")).toBeNull();
    expect(head).not.toHaveTextContent("Linear");
  });

  it("in the dock, is the panel's, with Open in Work and Close, and Escape closes it only from inside", async () => {
    serve();
    const onClose = vi.fn();
    const user = userEvent.setup();
    draw(<><button type="button">Outside</button><InDock.Provider value><WorkItemPane unitKey="ACME-42" mode="dialog" onClose={onClose} /></InDock.Provider></>);
    const win = await screen.findByRole("dialog", { name: "ACME-42" });
    expect(win).not.toHaveClass("win");
    expect(within(win).getByRole("link", { name: "Open in Work" })).toHaveAttribute("href", "/app/user/work/ACME-42");
    expect(await within(win).findByRole("separator", { name: "Resize the item" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Outside" }));
    await user.keyboard("{Escape}");
    expect(onClose).not.toHaveBeenCalled();
    await user.click(within(win).getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalledTimes(1);
    await user.keyboard("{Escape}");
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it("in the dock, takes focus on a click in the panel, so Escape closes it", async () => {
    serve();
    const onClose = vi.fn();
    const user = userEvent.setup();
    draw(<><button type="button">Outside</button><InDock.Provider value><WorkItemPane unitKey="ACME-42" mode="dialog" onClose={onClose} /></InDock.Provider></>);
    const win = await screen.findByRole("dialog", { name: "ACME-42" });
    expect(win).toHaveAttribute("tabindex", "-1");
    await user.click(screen.getByRole("button", { name: "Outside" }));
    await user.click(win.querySelector(".topbar b")!);
    expect(win).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("in mode dialog, floats in a window with Open in Work and Close, and Escape closes it", async () => {
    serve();
    const onClose = vi.fn();
    const user = userEvent.setup();
    draw(<WorkItemPane unitKey="ACME-42" mode="dialog" onClose={onClose} />);
    const win = await screen.findByRole("dialog");
    expect(win).toHaveClass("win", "item-win");
    expect(await within(win).findByRole("banner", { name: "Unit of work" })).toHaveTextContent("Fix the flaky login test");
    expect(within(win).getByRole("link", { name: "Open in Work" })).toHaveAttribute("href", "/app/user/work/ACME-42");
    // The item over the log, in the dialog too.
    expect(within(win).getByRole("separator", { name: "Resize the item" })).toBeInTheDocument();
    await user.click(within(win).getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalledTimes(1);
    await user.keyboard("{Escape}");
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it("in mode dialog, leaves Escape to the Edit form while it is open", async () => {
    serve();
    server.use(http.get("/app/user/api/projects/:p/work", () => HttpResponse.json({ items: [] })));
    const onClose = vi.fn();
    const user = userEvent.setup();
    draw(<WorkItemPane unitKey="ACME-42" mode="dialog" onClose={onClose} />);
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    await screen.findByRole("dialog", { name: "Edit ACME-42" });
    await user.keyboard("{Escape}");
    expect(onClose).not.toHaveBeenCalled();
  });

  it("in mode dialog, leaves Escape to the status menu and the Call in select while they are open", async () => {
    serve();
    server.use(http.get("/app/user/api/conversations/:c", () => HttpResponse.json({ ...log, callIn: [{ to: "user:ana", label: "ana", kind: "person" }] })));
    const onClose = vi.fn();
    const user = userEvent.setup();
    draw(<WorkItemPane unitKey="ACME-42" mode="dialog" onClose={onClose} />);
    await user.click(await screen.findByRole("button", { name: "Status: in progress" }));
    await screen.findByRole("menu");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("menu")).toBeNull());
    expect(onClose).not.toHaveBeenCalled();
    await user.click(await screen.findByRole("combobox", { name: "Who to call in" }));
    await screen.findByRole("listbox");
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull());
    expect(onClose).not.toHaveBeenCalled();
    // With both closed, Escape closes the dialog.
    await user.click(screen.getByRole("dialog"));
    await user.keyboard("{Escape}");
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("portals its menus into a node with its look, in the page's scheme", async () => {
    serve();
    const user = userEvent.setup();
    const { unmount } = draw(<WorkItemPane unitKey="ACME-42" mode="dialog" onClose={() => {}} />, true);
    await user.click(await screen.findByRole("button", { name: "Status: in progress" }));
    // hidden: in jsdom every box is empty, so once Floating UI places the
    // menu its hide middleware takes the target for hidden and the menu
    // turns display: none; a visible-only query would race that.
    const menu = await screen.findByRole("menu", { hidden: true });
    const node = menu.closest(".jam-pane");
    expect(node).toHaveClass("jam-look");
    expect(node).not.toHaveAttribute("data-mantine-color-scheme");
    expect(node?.parentElement).toBe(document.body);
    expect(screen.getByRole("dialog")).not.toContainElement(menu);
    unmount();
    expect(document.body).not.toContainElement(node as HTMLElement);
  });
});

describe("what holds Escape", () => {
  const el = (html: string) => {
    const d = document.createElement("div");
    d.innerHTML = html;
    return d.firstElementChild!;
  };
  it("is an open select's input or menu's button, not an expanded disclosure toggle", () => {
    expect(inDropdown(el('<input role="combobox" aria-expanded="true">'))).toBe(true);
    expect(inDropdown(el('<button aria-haspopup="menu" aria-expanded="true">'))).toBe(true);
    expect(inDropdown(el('<input role="combobox" aria-expanded="false">'))).toBe(false);
    expect(inDropdown(el('<button aria-expanded="true">'))).toBe(false);
    expect(inDropdown(el('<button aria-haspopup="false" aria-expanded="true">'))).toBe(false);
  });
});

describe("the list of changes", () => {
  it("counts each page's blocks added, changed, and deleted, in the order of its first change", () => {
    const rows = byPage([
      { page: "p2", kind: "added", line: "" }, { page: "p1", kind: "moved", line: "" }, { page: "p2", kind: "removed", line: "" },
      { page: "p2", kind: "front", line: "" }, { page: "", kind: "nav", line: "" }, { page: "p3", kind: "removed-page", line: "" },
    ]);
    expect(rows).toEqual([
      { page: "p2", added: 1, changed: 1, deleted: 1 },
      { page: "p1", added: 0, changed: 1, deleted: 0 },
      { page: "p3", added: 0, changed: 0, deleted: 1 },
    ]);
    expect(counts(rows[0]!)).toBe("1 added · 1 changed · 1 deleted");
    expect(counts(rows[2]!)).toBe("1 deleted");
  });
});

describe("a unit's status color", () => {
  it("is the status view's, as it classifies a ticket", () => {
    expect(unitStatus("done")).toBe("done");
    expect(unitStatus("in-review")).toBe("review");
    expect(unitStatus("in-progress")).toBe("progress");
    expect(unitStatus("in-progress", "", true)).toBe("blocked");
    expect(unitStatus("needs-input")).toBe("blocked");
    expect(unitStatus("todo")).toBe("plan");
    expect(unitStatus("todo", "autonomous")).toBe("ready");
    expect(unitStatus("todo", "attended", true)).toBe("waiting");
    expect(unitStatus("backlog", "autonomous")).toBe("plan");
    expect(unitStatus("canceled")).toBeUndefined();
    expect(statusColor("in-review")).toBe("var(--st-review)");
    expect(statusColor("canceled")).toBe("var(--dim)");
  });
});
