import { describe, expect, it } from "vitest";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse } from "msw";
import type { TreeNode } from "../../api/tree";
import type { BookRequestEdit } from "../../api/types";
import { boot, renderApp } from "../../test/render";
import { treeGoal, treePages, treeRequest } from "./fixtures";
import { serveTree } from "./serve";

// The tree view's editor: edit a request, save whole goal pages with ids kept,
// the 409 and the refusals, pages added and removed, and Keep the page as shown.

const tabs = [...boot.tabs, { key: "books", label: "Books", href: "/app/user/p/jam/books", badge: 0, badgeRed: false, badgeTitle: "" }];
const open = (path: string) => renderApp({ ...boot, tabs, projects: ["jam"] }, path);
const url = "/app/user/p/jam/books/help/start?v=COV-1";
const panel = () => within(screen.getByRole("complementary", { name: "Spec" }));
const stale = { level: "decision", code: "stale", file: "", line: 0, page: "p2", node: "n7", message: "Another change landed on n7." };
const request = (over: Record<string, unknown> = {}) => ({ ...treeRequest(3), ...over }) as ReturnType<typeof treeRequest>;

async function startEditing(user: ReturnType<typeof userEvent.setup>) {
  await screen.findByLabelText("Spec state");
  await user.click(await panel().findByRole("button", { name: "Edit" }));
  await screen.findByRole("button", { name: "Add row after" });
}

// cursorInCell puts the editor's cursor in the body cell with text, as a
// selection change in the DOM.
function cursorInCell(text: string) {
  const cell = [...document.querySelectorAll(".book-editor-doc td")].find((c) => c.textContent === text)!;
  const node = cell.firstChild!;
  (document.querySelector(".book-editor-doc .ProseMirror") as HTMLElement).focus();
  window.getSelection()!.setBaseAndExtent(node, 0, node, 0);
  act(() => { document.dispatchEvent(new Event("selectionchange")); });
}

const ids = (n: TreeNode, out: string[] = []): string[] => {
  if (typeof n.attrs?.id === "string" && n.attrs.id) out.push(n.attrs.id);
  for (const c of n.content ?? []) ids(c, out);
  return out;
};

describe("editing a spec on a tree project", () => {
  it("edits a request and saves its whole goal page with ids kept", async () => {
    const { posted } = serveTree({ request: request() });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    cursorInCell("two");
    await user.click(screen.getByRole("button", { name: "Add row after" }));
    const save = panel().getByRole("button", { name: "Save" });
    await waitFor(() => expect(save).toBeEnabled());
    await user.click(save);
    await waitFor(() => expect(posted).toHaveLength(1));
    expect(posted[0]!.path).toBe("/COV-1/edit");
    const body = posted[0]!.body as BookRequestEdit;
    expect(body).toMatchObject({ version: 3, ops: [] });
    expect(body.pages).toHaveLength(1);
    expect(body.pages![0]).toMatchObject({ id: "p2", book: "help", path: "start.md" });
    const doc = body.pages![0]!.doc;
    const rows = (d: TreeNode) => d.content!.find((n) => n.type === "table")!.content!;
    expect(rows(doc).map((r) => r.attrs?.id)).toEqual(["n5", "n6", "n7", undefined]);
    // The doc is the goal's, with one row more and no id twice.
    expect(rows(doc).slice(0, 3)).toEqual(rows(treeGoal.doc));
    const all = ids(doc);
    expect(new Set(all).size).toBe(all.length);
    expect(body.edits).toBeUndefined();
    await waitFor(() => expect(screen.queryByRole("button", { name: "Save" })).toBeNull());
  });

  it("a 409 keeps the draft and offers Reload", async () => {
    let gets = 0;
    const { posted } = serveTree({
      request: () => { gets++; return request({ version: gets > 1 ? 4 : 3 }); },
      answer: () => HttpResponse.json({ error: "request COV-1 has moved on to version 4", code: "conflict", version: 4 }, { status: 409 }),
    });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    cursorInCell("two");
    await user.click(screen.getByRole("button", { name: "Add row after" }));
    await user.click(await waitFor(() => { const b = panel().getByRole("button", { name: "Save" }); expect(b).toBeEnabled(); return b; }));
    expect(await panel().findByText("Someone else saved this spec")).toBeInTheDocument();
    expect(document.querySelectorAll(".book-editor-doc tr")).toHaveLength(4);
    expect(posted).toHaveLength(1);
    const before = gets;
    await user.click(panel().getByRole("button", { name: "Reload" }));
    await waitFor(() => expect(gets).toBeGreaterThan(before));
    await waitFor(() => expect(panel().queryByText("Someone else saved this spec")).toBeNull());
    await waitFor(() => expect(document.querySelectorAll(".book-editor-doc tr")).toHaveLength(3));
    expect(panel().getByText(/version 4/)).toBeInTheDocument();
  });

  it("shows a refusal at its node", async () => {
    const message = "row n7 can't be there";
    serveTree({
      request: request(),
      answer: () => HttpResponse.json({ error: message, code: "refused", findings: [{ level: "error", code: "", file: "", line: 0, page: "p2", node: "n7", message }] }, { status: 422 }),
    });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    cursorInCell("two");
    await user.click(screen.getByRole("button", { name: "Add row after" }));
    await user.click(await waitFor(() => { const b = panel().getByRole("button", { name: "Save" }); expect(b).toBeEnabled(); return b; }));
    expect(await panel().findByText(message)).toBeInTheDocument();
    await waitFor(() => expect(document.querySelector("[data-node=n7].book-refused")).not.toBeNull());
    expect(panel().getByRole("button", { name: "Save" })).toBeDisabled();
    // An edit on that page clears it.
    cursorInCell("one");
    await user.click(screen.getByRole("button", { name: "Add row after" }));
    await waitFor(() => expect(panel().queryByText(message)).toBeNull());
    expect(document.querySelector(".book-refused")).toBeNull();
  });

  it("adds a page and opens it", async () => {
    const { posted } = serveTree({ request: request() });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    await user.click(screen.getByRole("button", { name: "Page menu: Start" }));
    await user.click(await screen.findByText("Add page"));
    await user.type(await screen.findByLabelText("Title"), "New thing");
    await user.click(screen.getByRole("button", { name: "Add page" }));
    await waitFor(() => expect(posted).toHaveLength(1));
    expect(posted[0]!.body).toEqual({ version: 3, ops: [{ op: "add-page", path: "help/new-thing.md", text: "# New thing\n" }] });
  });

  it("removes a page", async () => {
    const { posted } = serveTree({ request: request() });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    await user.click(screen.getByRole("button", { name: "Page menu: Start" }));
    await user.click(await screen.findByText("Remove page"));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Remove page" }));
    await waitFor(() => expect(posted).toHaveLength(1));
    expect(posted[0]!.body).toEqual({ version: 3, ops: [{ op: "remove-page", page: "p2" }] });
  });

  it("sends the changes so far with an added page", async () => {
    const { posted } = serveTree({ request: request() });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    cursorInCell("two");
    await user.click(screen.getByRole("button", { name: "Add row after" }));
    await user.click(screen.getByRole("button", { name: "Page menu: Books" }));
    await user.click(await screen.findByText("Add page"));
    await user.type(await screen.findByLabelText("Title"), "More");
    await user.click(screen.getByRole("button", { name: "Add page" }));
    await waitFor(() => expect(posted).toHaveLength(1));
    const body = posted[0]!.body as BookRequestEdit;
    expect(body.ops).toEqual([{ op: "add-page", path: "help/usage/more.md", text: "# More\n" }]);
    expect(body.pages).toHaveLength(1);
    expect(body.edits).toBeUndefined();
  });

  it("cancels without sending", async () => {
    const { posted } = serveTree({ request: request() });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    cursorInCell("two");
    await user.click(screen.getByRole("button", { name: "Add row after" }));
    // Edit mode lays the page out to scroll the editor in its own panel (books.css).
    expect(document.querySelector(".books-editing .book-editor")).not.toBeNull();
    await user.click(panel().getByRole("button", { name: "Cancel" }));
    expect(await panel().findByRole("button", { name: "Edit" })).toBeInTheDocument();
    expect(posted).toEqual([]);
    expect(document.querySelector(".book-editor")).toBeNull();
    expect(document.querySelector(".books-editing")).toBeNull();
  });

  it("notes that a page the request adds is all new", async () => {
    serveTree({ request: request() });
    const user = userEvent.setup();
    open("/app/user/p/jam/books/help/new?v=COV-1");
    await screen.findByLabelText("Spec state");
    await user.click(await panel().findByRole("button", { name: "Edit" }));
    expect(await screen.findByText("This request adds this page: it's all new.")).toBeInTheDocument();
  });

  it("a stale refusal lists the stale changes", async () => {
    let refused = false;
    const { posted } = serveTree({
      request: () => request(refused ? { findings: [stale] } : {}),
      answer: () => {
        refused = true;
        return HttpResponse.json({ error: "stale", code: "conflict", findings: [stale] }, { status: 409 });
      },
    });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    cursorInCell("two");
    await user.click(screen.getByRole("button", { name: "Add row after" }));
    await user.click(await waitFor(() => { const b = panel().getByRole("button", { name: "Save" }); expect(b).toBeEnabled(); return b; }));
    expect(await panel().findByRole("button", { name: "Drop this change" })).toBeInTheDocument();
    expect(panel().getByText(/Some of this request's changes no longer apply/)).toBeInTheDocument();
    expect(posted).toHaveLength(1);
    expect(document.querySelectorAll(".book-editor-doc tr")).toHaveLength(4);
  });

  it("shows a refused drop while editing", async () => {
    const { posted } = serveTree({
      request: request({ findings: [stale] }),
      answer: () => HttpResponse.json({ error: "version moved on", code: "conflict" }, { status: 409 }),
    });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    await user.click(await panel().findByRole("button", { name: "Drop this change" }));
    await waitFor(() => expect(posted).toHaveLength(1));
    expect(await panel().findByRole("alert")).toBeInTheDocument();
  });

  it("keeping a page resends it whole", async () => {
    const { posted } = serveTree({ request: request({ findings: [stale] }) });
    const user = userEvent.setup();
    open(url);
    await screen.findByLabelText("Spec state");
    await user.click(await panel().findByRole("button", { name: "Keep the page as shown" }));
    const save = await waitFor(() => { const b = panel().getByRole("button", { name: "Save" }); expect(b).toBeEnabled(); return b; });
    fireEvent.click(save);
    await waitFor(() => expect(posted).toHaveLength(1));
    const body = posted[0]!.body as BookRequestEdit;
    expect(body.pages).toHaveLength(1);
    expect(body.pages![0]!.id).toBe("p2");
    expect(body.pages![0]!.doc).toEqual(treeGoal.doc);
  });

  it("says so when the page to keep doesn't load", async () => {
    const pages = Object.fromEntries(Object.entries(treePages).filter(([k]) => k !== "p3?v=COV-1"));
    const onP3 = { ...stale, page: "p3", node: "n11", message: "Another change landed on n11." };
    const { posted } = serveTree({ pages, request: request({ findings: [onP3] }) });
    const user = userEvent.setup();
    open(url);
    await screen.findByLabelText("Spec state");
    await user.click(await panel().findByRole("button", { name: "Keep the page as shown" }));
    expect(await panel().findByRole("alert")).toHaveTextContent(/no such page/);
    expect(posted).toHaveLength(0);
  });
});
