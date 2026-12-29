import { describe, expect, it, vi } from "vitest";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { useState } from "react";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryRouter, RouterProvider } from "react-router";
import { theme } from "../theme";
import { NewItem } from "./NewItem";
import { POLL_MS } from "../api/client";
import type { TreeBooksView, WorkList, WorkUnit } from "../api/types";

// jsdom has no scrollIntoView, which a Select's dropdown calls.
Element.prototype.scrollIntoView ??= () => {};

const made: WorkUnit = {
  id: "wrk_acme43", key: "ACME-43", title: "Retry once", body: "", url: "", log: "", project: "acme", state: "", status: "backlog", gone: "", seq: 1,
  own: true, priority: 0, labels: [], owner: "", lane: "", blockers: [], children: [], workers: [], pullRequests: [], pages: [],
};
const items: WorkList = { items: [{ key: "ACME-40", title: "Login epic", status: "todo", priority: 0, lane: "", owner: "", parent: "", labels: [], pages: [] }] };

const books: TreeBooksView = {
  model: "tree", project: "acme", requests: [],
  books: [{ folder: "help", name: "help", title: "The manual", nav: [], public: true }],
  pages: [{ id: "p1", book: "help", title: "Signing in" }],
};

// serve answers the projects' units and books, and item_create (refuse: a
// 422 saying so); it returns the requests, by project.
function serve(refuse = "") {
  const created: { project: string; body: unknown }[] = [];
  server.use(
    http.get("/app/user/api/projects/:p/work", () => HttpResponse.json(items)),
    http.get("/app/user/api/projects/:p/books", ({ params }) => HttpResponse.json({ ...books, project: String(params.p) })),
    http.post("/app/user/api/projects/:p/work", async ({ request, params }) => {
      created.push({ project: String(params.p), body: await request.json() });
      if (refuse) return HttpResponse.json({ error: refuse, code: "refused" }, { status: 422 });
      return HttpResponse.json(made, { status: 201 });
    }),
    http.get("/app/user/api/work/*", () => HttpResponse.json(made)),
  );
  return created;
}

// Host opens the form from a New item button, as the Work tab does.
function Host({ projects }: { projects: string[] }) {
  const [opened, setOpened] = useState(false);
  return (
    <>
      <button onClick={() => setOpened(true)}>New item</button>
      <NewItem projects={projects} opened={opened} onClose={() => setOpened(false)} />
    </>
  );
}

// show renders Host at /app/user/ and returns its router.
function show(projects: string[]) {
  const router = createMemoryRouter([{ path: "*", element: <Host projects={projects} /> }], { initialEntries: ["/app/user/"] });
  render(
    <MantineProvider theme={theme} env="test">
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </MantineProvider>,
  );
  return { router };
}

describe("New item", () => {
  it("creates a unit with item_create and opens its page", async () => {
    const created = serve();
    const user = userEvent.setup();
    const { router } = show(["acme"]);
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
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/work/ACME-43"));
  });

  it("says why a project can't create one", async () => {
    const why = "project beta has no key-prefix in its work block, so Jam can't key a new unit: an operator sets work.key-prefix first";
    const created = serve(why);
    const user = userEvent.setup();
    const { router } = show(["acme", "beta"]);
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
      show(["acme"]);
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
    show(["acme", "beta"]);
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
