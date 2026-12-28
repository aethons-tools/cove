import { describe, expect, it, vi } from "vitest";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { boot, renderApp } from "../test/render";
import { POLL_MS } from "../api/client";
import type { RailResponse, TreeBooksView, WorkList, WorkUnit } from "../api/types";

// jsdom has no scrollIntoView, which a Select's dropdown calls.
Element.prototype.scrollIntoView ??= () => {};

const rail: RailResponse = {
  unreadTotal: 0, agents: [], history: [], work: [],
  me: [{ id: "chn_general", label: "general", kind: "room", project: "acme", needsYou: false, phase: "live", unread: 0, openAsks: 0, lastSeq: 1,
    selected: false, mission: "", session: "", ssh: false, sessionView: "" }],
};
const made: WorkUnit = {
  id: "wrk_acme43", key: "ACME-43", title: "Retry once", body: "", url: "", log: "", project: "acme", state: "", status: "backlog", gone: "", seq: 1,
  own: true, priority: 0, labels: [], owner: "", lane: "", blockers: [], children: [], workers: [], pullRequests: [], pages: [],
};
const items: WorkList = { items: [{ key: "ACME-40", title: "Login epic", status: "todo", priority: 0, lane: "", owner: "", parent: "", labels: [], pages: [] }] };

const books: TreeBooksView = {
  model: "tree", project: "acme", requests: [],
  books: [{ folder: "help", name: "help", title: "The manual", label: "", nav: [], public: true }],
  pages: [{ id: "p1", book: "help", path: "", label: "", title: "Signing in" }],
};

// serve answers the rail, the projects' units and books, and item_create (refuse: a
// 422 saying so); it returns the requests, by project.
function serve(refuse = "") {
  const created: { project: string; body: unknown }[] = [];
  server.use(
    http.get("/app/user/api/rail", () => HttpResponse.json(rail)),
    http.get("/app/user/api/projects/:p/work", () => HttpResponse.json(items)),
    http.get("/app/user/api/projects/:p/books", ({ params }) => HttpResponse.json({ ...books, project: String(params.p) })),
    http.post("/app/user/api/projects/:p/work", async ({ request, params }) => {
      created.push({ project: String(params.p), body: await request.json() });
      if (refuse) return HttpResponse.json({ error: refuse, code: "refused" }, { status: 422 });
      return HttpResponse.json(made, { status: 201 });
    }),
    http.get("/app/user/api/work/*", () => HttpResponse.json(made)),
    http.get("/app/user/api/conversations/:c", () => HttpResponse.json({ error: "no such conversation", code: "not_found" }, { status: 404 })),
  );
  return created;
}

describe("the rail's New item", () => {
  it("is under Work, even with no work rows, for a member of a project", async () => {
    serve();
    renderApp({ ...boot, projects: ["acme"] });
    expect(await screen.findByRole("button", { name: "New item" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Work" })).toBeInTheDocument();
  });

  it("isn't there for one in no project", async () => {
    serve();
    renderApp(boot);
    await screen.findByRole("list", { name: "Me" });
    expect(screen.queryByRole("button", { name: "New item" })).toBeNull();
  });

  it("creates a unit with item_create and opens its page", async () => {
    const created = serve();
    const user = userEvent.setup();
    const { router } = renderApp({ ...boot, projects: ["acme"] });
    await user.click(await screen.findByRole("button", { name: "New item" }));
    const form = await screen.findByRole("dialog", { name: "New item" });
    // One project: no project to pick.
    expect(within(form).queryByRole("combobox", { name: "Project" })).toBeNull();
    expect(within(form).getByRole("button", { name: "Create" })).toBeDisabled();
    await user.type(within(form).getByRole("textbox", { name: "Title" }), "Retry once");
    await user.type(within(form).getByRole("textbox", { name: "Body" }), "Just once.");
    await user.type(within(form).getByRole("combobox", { name: "Labels" }), "ci{Enter}");
    // The parent is picked by its title.
    await user.type(within(form).getByRole("combobox", { name: "Parent" }), "epic");
    await user.click(await screen.findByRole("option", { name: "ACME-40 Login epic" }));
    await user.click(within(form).getByRole("button", { name: "Create" }));
    await waitFor(() => expect(created).toEqual([{ project: "acme", body: { title: "Retry once", body: "Just once.", labels: ["ci"], parent: "ACME-40" } }]));
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/w/ACME-43"));
  });

  it("says why a project can't create one", async () => {
    const why = "project beta has no key-prefix in its work block, so Jam can't key a new unit: an operator sets work.key-prefix first";
    const created = serve(why);
    const user = userEvent.setup();
    const { router } = renderApp({ ...boot, projects: ["acme", "beta"] });
    await user.click(await screen.findByRole("button", { name: "New item" }));
    const form = await screen.findByRole("dialog", { name: "New item" });
    await user.click(within(form).getByRole("combobox", { name: "Project" }));
    await user.click(await screen.findByRole("option", { name: "beta" }));
    await user.type(within(form).getByRole("textbox", { name: "Title" }), "Retry once");
    await user.click(within(form).getByRole("button", { name: "Create" }));
    expect(await within(form).findByText(why)).toBeInTheDocument();
    expect(created.map((c) => c.project)).toEqual(["beta"]);
    expect(router.state.location.pathname).toBe("/app/user/");
  });

  it("reads the books for the Pages picker once, without polling them", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      serve();
      let reads = 0;
      server.use(http.get("/app/user/api/projects/:p/books", () => {
        reads++;
        return HttpResponse.json(books);
      }));
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
      renderApp({ ...boot, projects: ["acme"] });
      await user.click(await screen.findByRole("button", { name: "New item" }));
      const form = await screen.findByRole("dialog", { name: "New item" });
      await user.type(within(form).getByRole("combobox", { name: "Pages" }), "sign");
      expect(await screen.findByRole("option", { name: "Signing in" })).toBeInTheDocument();
      await act(async () => { await vi.advanceTimersByTimeAsync(3 * POLL_MS); });
      expect(reads).toBe(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("drops the pages picked in one project when it switches to another", async () => {
    const created = serve();
    const user = userEvent.setup();
    renderApp({ ...boot, projects: ["acme", "beta"] });
    await user.click(await screen.findByRole("button", { name: "New item" }));
    const form = await screen.findByRole("dialog", { name: "New item" });
    await user.type(within(form).getByRole("textbox", { name: "Title" }), "Retry once");
    await user.type(within(form).getByRole("combobox", { name: "Pages" }), "sign");
    await user.click(await screen.findByRole("option", { name: "Signing in" }));
    await user.click(within(form).getByRole("combobox", { name: "Project" }));
    await user.click(await screen.findByRole("option", { name: "beta" }));
    await user.click(within(form).getByRole("button", { name: "Create" }));
    await waitFor(() => expect(created).toEqual([{ project: "beta", body: { title: "Retry once" } }]));
  });
});
