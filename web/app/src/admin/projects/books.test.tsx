import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../../test/server";
import { adminBoot, renderAdmin } from "../test/render";
import { ADMIN } from "../paths";
import { project } from "./fixtures";
import { setBranch } from "../branch/branch";

const tree = () => server.use(http.get("/app/admin/api/tree", () => HttpResponse.json({ nodes: [] })));
const at = ADMIN + "config/projects/acme/books";

// The config edits show on a branch.
beforeEach(() => setBranch("jam/test"));
afterEach(() => setBranch(""));

describe("project books", () => {
  it("picks the roles that import books and saves them", async () => {
    tree();
    const sent: unknown[] = [];
    server.use(
      http.get("/app/admin/api/projects/acme", () => HttpResponse.json(project({ importers: ["coder"] }))),
      http.put("/app/admin/api/projects/acme/books", async ({ request }) => {
        const body = await request.json() as { importers: string[] };
        sent.push(body);
        return HttpResponse.json(project({ importers: body.importers }));
      }),
    );
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("Agents that import books")).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "coder" })).toBeChecked();
    expect(screen.getByRole("checkbox", { name: "editor" })).not.toBeChecked();
    await user.click(screen.getByRole("checkbox", { name: "coder" }));
    await user.click(screen.getByRole("checkbox", { name: "editor" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent).toEqual([{ importers: ["editor"] }]));
    await waitFor(() => expect(screen.getByRole("checkbox", { name: "editor" })).toBeChecked());
    expect(screen.getByRole("checkbox", { name: "coder" })).not.toBeChecked();
  });

  it("shows a refused save, keeping the picks", async () => {
    tree();
    server.use(
      http.get("/app/admin/api/projects/acme", () => HttpResponse.json(project({ importers: ["gone"] }))),
      http.put("/app/admin/api/projects/acme/books", () => HttpResponse.json(
        { error: "books.importers: gone is not a role of project acme", code: "bad_request" }, { status: 400 })),
    );
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    // A stored role the project no longer has stays listed.
    expect(await screen.findByRole("checkbox", { name: "gone" })).toBeChecked();
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/gone is not a role of project acme/)).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "gone" })).toBeChecked();
  });

  it("shows the importers, and offers no edits off a branch", async () => {
    tree();
    setBranch("");
    server.use(http.get("/app/admin/api/projects/acme", () => HttpResponse.json(project({ importers: ["editor"] }))));
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("editor")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });
});
