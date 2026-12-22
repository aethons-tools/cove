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

const stored = {
  importers: ["coder"], writers: ["editor"], reviewer: "coder", approvers: ["alice"],
  copies: { help: { repo: "aethons-tools/cove", path: "metafore/books/help" } },
};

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
    expect(await screen.findByText("Agents that import books")).toBeInTheDocument();
    expect(screen.getByText("metafore/books/help")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Edit" }));
    expect(within(group("Agents that import books")).getByRole("checkbox", { name: "coder" })).toBeChecked();
    await user.click(within(group("Agents that import books")).getByRole("checkbox", { name: "coder" }));
    await user.click(within(group("Agents that import books")).getByRole("checkbox", { name: "editor" }));
    await user.click(within(group("Agents that write books")).getByRole("checkbox", { name: "coder" }));
    await user.selectOptions(screen.getByRole("combobox", { name: "Reviewer" }), "");
    await user.click(within(group("Approvers")).getByRole("checkbox", { name: "alice" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent).toEqual([{
      importers: ["editor"], writers: ["editor", "coder"], reviewer: "", approvers: [], copies: stored.copies,
    }]));
    // Saved: back to viewing, showing the answer.
    expect(await screen.findByRole("button", { name: "Edit" })).toBeInTheDocument();
    expect(screen.getByText("editor, coder")).toBeInTheDocument();
  });

  it("keeps a list's order when a pick is unchecked and checked again", async () => {
    tree();
    const sent: ProjectBooksSave[] = [];
    // The stored order is not the roles' order.
    const both = { ...stored, importers: ["editor", "coder"] };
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
    const editor = within(group("Agents that import books")).getByRole("checkbox", { name: "editor" });
    await user.click(editor);
    await user.click(editor);
    // A pick the project didn't have goes after the stored ones.
    await user.click(within(group("Agents that write books")).getByRole("checkbox", { name: "coder" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent).toEqual([{ ...both, writers: ["editor", "coder"] }]));
  });

  it("adds a copy and saves it with the other fields", async () => {
    const sent = saving();
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    await user.click(screen.getByRole("button", { name: "+ Add a copy" }));
    // Pasted, not typed: a keystroke each would make this test slow.
    await user.click(screen.getByRole("textbox", { name: "Book, copy 2" }));
    await user.paste("architecture");
    await user.click(screen.getByRole("textbox", { name: "Folder, architecture" }));
    await user.paste("metafore/books/architecture");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent).toEqual([{
      ...stored,
      copies: {
        help: { repo: "aethons-tools/cove", path: "metafore/books/help" },
        architecture: { repo: "aethons-tools/cove", path: "metafore/books/architecture" },
      },
    }]));
    expect(await screen.findByText("metafore/books/architecture")).toBeInTheDocument();
  });

  it("removes a copy", async () => {
    const sent = saving();
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    await user.click(screen.getByRole("button", { name: "Remove help" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(sent.map((b) => b.copies)).toEqual([{}]));
  });

  it("blocks saving a copy with no book or folder, at the field", async () => {
    tree();
    server.use(http.get("/app/admin/api/projects/acme", () => HttpResponse.json(project())));
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    await user.click(screen.getByRole("button", { name: "+ Add a copy" }));
    expect(screen.getByText("Name the book's folder")).toBeInTheDocument();
    expect(screen.getByText("Name the folder")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("shows the server's refusals at their fields, keeping the draft", async () => {
    tree();
    server.use(
      http.get("/app/admin/api/projects/acme", () => HttpResponse.json(project({ ...stored, importers: ["gone"] }))),
      http.put("/app/admin/api/projects/acme/books", () => HttpResponse.json({
        error: "books.importers: gone is not a role of project acme; books.copies.help.path: \"../x\" is not a clean relative path", code: "bad_request",
        errors: [
          { field: "importers", message: "gone is not a role of project acme" },
          { field: "copies.help.path", message: "\"../x\" is not a clean relative path" },
          { field: "approvers", message: "bob is not a member of project acme" },
        ],
      }, { status: 400 })),
    );
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    // A stored role the project no longer has stays listed.
    expect(within(group("Agents that import books")).getByRole("checkbox", { name: "gone" })).toBeChecked();
    const folder = screen.getByRole("textbox", { name: "Folder, help" });
    await user.clear(folder);
    await user.paste("../x");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Gone is not a role of project acme")).toBeInTheDocument();
    expect(screen.getByText("\"../x\" is not a clean relative path")).toBeInTheDocument();
    expect(screen.getByText("Bob is not a member of project acme")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Folder, help" })).toHaveAttribute("aria-invalid", "true");
    expect(within(group("Agents that import books")).getByRole("checkbox", { name: "gone" })).toBeChecked();
    // Changing a field drops its problem.
    await user.type(screen.getByRole("textbox", { name: "Folder, help" }), "y");
    expect(screen.queryByText("\"../x\" is not a clean relative path")).not.toBeInTheDocument();
    expect(screen.getByText("Gone is not a role of project acme")).toBeInTheDocument();
  });

  it("shows the settings, and offers no edits off a branch", async () => {
    tree();
    setBranch("");
    server.use(http.get("/app/admin/api/projects/acme", () => HttpResponse.json(project(stored))));
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("metafore/books/help")).toBeInTheDocument();
    expect(screen.getByText("alice")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Edit" })).not.toBeInTheDocument();
  });
});
