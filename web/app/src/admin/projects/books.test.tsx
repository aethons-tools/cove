import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../../test/server";
import { adminBoot, renderAdmin } from "../test/render";
import { ADMIN } from "../paths";
import { project } from "./fixtures";
import { setBranch } from "../branch/branch";
import type { ProjectBooksSave } from "../api/types";

const tree = () => server.use(http.get("/app/admin/api/tree", () => HttpResponse.json({ nodes: [] })));
const at = ADMIN + "config/projects/acme/books";
const group = (name: string) => screen.getByRole("group", { name });

const stored = { writers: ["editor"], reviewer: "coder", approvers: ["alice"] };

// The config edits show on a branch.
beforeEach(() => setBranch("jam/test"));
afterEach(() => setBranch(""));

describe("project books", () => {
  // saving serves acme's stored settings and records each save.
  const saving = () => {
    tree();
    const sent: ProjectBooksSave[] = [];
    server.use(
      http.get("/app/admin/api/projects/acme", () => HttpResponse.json(project(stored))),
      http.put("/app/admin/api/projects/acme/books", async ({ request }) => {
        const body = await request.json() as ProjectBooksSave;
        sent.push(body);
        return HttpResponse.json(project(body));
      }),
    );
    return sent;
  };

  it("edits the agents, reviewer and approvers and saves them in one request", async () => {
    const sent = saving();
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    // Viewing: each field's value, in the same place its input takes.
    expect(await screen.findByText("Agents that write books")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Edit" }));
    expect(within(group("Agents that write books")).getByRole("checkbox", { name: "editor" })).toBeChecked();
    await user.click(within(group("Agents that write books")).getByRole("checkbox", { name: "coder" }));
    await user.selectOptions(screen.getByRole("combobox", { name: "Reviewer" }), "");
    await user.click(within(group("Approvers")).getByRole("checkbox", { name: "alice" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent).toEqual([{ writers: ["editor", "coder"], reviewer: "", approvers: [] }]));
    // Saved: back to viewing, showing the answer.
    expect(await screen.findByRole("button", { name: "Edit" })).toBeInTheDocument();
    expect(screen.getByText("editor, coder")).toBeInTheDocument();
  });

  it("shows no importers or copies", async () => {
    const sent = saving();
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("Agents that write books")).toBeInTheDocument();
    expect(screen.queryByText("Agents that import books")).toBeNull();
    expect(screen.queryByText("Copies")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Edit" }));
    expect(screen.queryByText("Copies")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(Object.keys(sent[0] ?? {}).sort()).toEqual(["approvers", "reviewer", "writers"]);
  });

  it("keeps a list's order when a pick is unchecked and checked again", async () => {
    tree();
    const sent: ProjectBooksSave[] = [];
    // The stored order is not the roles' order.
    const both = { ...stored, writers: ["editor", "coder"] };
    server.use(
      http.get("/app/admin/api/projects/acme", () => HttpResponse.json(project(both))),
      http.put("/app/admin/api/projects/acme/books", async ({ request }) => {
        const body = await request.json() as ProjectBooksSave;
        sent.push(body);
        return HttpResponse.json(project(body));
      }),
    );
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    const editor = within(group("Agents that write books")).getByRole("checkbox", { name: "editor" });
    await user.click(editor);
    await user.click(editor);
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent).toEqual([both]));
  });

  it("shows the server's refusals at their fields, keeping the draft", async () => {
    tree();
    server.use(
      http.get("/app/admin/api/projects/acme", () => HttpResponse.json(project({ ...stored, writers: ["gone"] }))),
      http.put("/app/admin/api/projects/acme/books", () => HttpResponse.json({
        error: "books.writers: gone is not a role of project acme; books.approvers: bob is not a member of project acme", code: "bad_request",
        errors: [
          { field: "writers", message: "gone is not a role of project acme" },
          { field: "approvers", message: "bob is not a member of project acme" },
        ],
      }, { status: 400 })),
    );
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    // A stored role the project no longer has stays listed.
    expect(within(group("Agents that write books")).getByRole("checkbox", { name: "gone" })).toBeChecked();
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Gone is not a role of project acme")).toBeInTheDocument();
    expect(screen.getByText("Bob is not a member of project acme")).toBeInTheDocument();
    expect(within(group("Agents that write books")).getByRole("checkbox", { name: "gone" })).toBeChecked();
    // Changing a field drops its problem.
    await user.click(within(group("Agents that write books")).getByRole("checkbox", { name: "editor" }));
    expect(screen.queryByText("Gone is not a role of project acme")).not.toBeInTheDocument();
    expect(screen.getByText("Bob is not a member of project acme")).toBeInTheDocument();
  });

  it("shows the settings, and offers no edits off a branch", async () => {
    tree();
    setBranch("");
    server.use(http.get("/app/admin/api/projects/acme", () => HttpResponse.json(project(stored))));
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("alice")).toBeInTheDocument();
    expect(screen.getByText("editor")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Edit" })).not.toBeInTheDocument();
  });
});
