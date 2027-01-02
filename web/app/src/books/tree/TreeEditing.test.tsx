import { describe, expect, it } from "vitest";
import { act, createEvent, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import type { TreeNode } from "../../api/tree";
import type { BookRequestEdit } from "../../api/types";
import { boot, renderApp } from "../../test/render";
import { treeGoal, treePages, treeRequest, treeView } from "./fixtures";
import { serveTree } from "./serve";
import { server } from "../../test/server";

// The tree view's editor: edit a request, save whole goal pages with ids kept,
// the 409 and the refusals, pages added and removed, and Keep the page as shown.

const open = (path: string) => renderApp({ ...boot, projects: ["jam"] }, path);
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

// The tree's rows: a page's link and a heading.
const link = (name: string) => within(screen.getByRole("navigation", { name: "Pages" })).getByRole("link", { name });
const heading = (name: string) => within(screen.getByRole("navigation", { name: "Pages" })).getByText(name);

// drag drags the row of from onto the row of to, landing before it, after it
// or into it by the pointer's height on a row 20px high; it says whether the
// row took the drop.
function drag(from: HTMLElement, to: HTMLElement, where: "before" | "after" | "into"): boolean {
  const src = from.closest(".book-tree-row")!;
  const dst = to.closest(".book-tree-row") as HTMLElement;
  dst.getBoundingClientRect = () => ({ top: 0, height: 20, bottom: 20, left: 0, right: 200, width: 200, x: 0, y: 0, toJSON: () => ({}) });
  const clientY = { before: 2, into: 10, after: 18 }[where];
  const dataTransfer = { setData: () => {}, effectAllowed: "", dropEffect: "" };
  fireEvent.dragStart(src, { dataTransfer });
  // jsdom's drag events carry no pointer: the height is set on each.
  const at = (e: Event) => Object.defineProperty(e, "clientY", { value: clientY });
  const took = !fireEvent(dst, at(createEvent.dragOver(dst, { dataTransfer })));
  fireEvent(dst, at(createEvent.drop(dst, { dataTransfer })));
  fireEvent.dragEnd(src, { dataTransfer });
  return took;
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
    expect(body.pages![0]).toMatchObject({ id: "p2", book: "help" });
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

  it("adds a page to its book and opens it by its id", async () => {
    // The request already adds p9: the new page is the add-page it didn't have.
    const p9 = { op: "add-page", page: "p9", book: "help" };
    let added = false;
    const { posted } = serveTree({
      request: () => request(added ? { version: 4, edits: [p9, { op: "add-page", page: "p10", book: "help" }] } : { edits: [p9] }),
      answer: (_, body) => {
        if (body.ops[0]?.op === "add-page") added = true;
        return undefined;
      },
    });
    const user = userEvent.setup();
    const { router } = open(url);
    await startEditing(user);
    await user.click(screen.getByRole("button", { name: "Page menu: Start" }));
    await user.click(await screen.findByText("Add page"));
    await user.type(await screen.findByLabelText("Title"), "New thing");
    await user.click(screen.getByRole("button", { name: "Add page" }));
    await waitFor(() => expect(posted).toHaveLength(1));
    expect(posted[0]!.body).toEqual({ version: 3, ops: [{ op: "add-page", book: "help", text: "# New thing\n" }] });
    await waitFor(() => expect(router.state.location.pathname + router.state.location.search).toBe("/app/user/p/jam/books/help/p10/new-thing?v=COV-1"));
  });

  it("offers New folder and Add page at the top of the tree and on each folder only while editing", async () => {
    serveTree({ request: request() });
    const user = userEvent.setup();
    open(url);
    await screen.findByLabelText("Spec state");
    expect(screen.queryByRole("button", { name: "Book menu: Jam manual" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Folder menu: Usage" })).toBeNull();
    await startEditing(user);
    await user.click(screen.getByRole("button", { name: "Book menu: Jam manual" }));
    expect(await screen.findByRole("menuitem", { name: "New folder" })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: "Add page" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Folder menu: Usage" })).toBeInTheDocument();
  });

  it("adds a top-level folder with the nav edit", async () => {
    const { posted } = serveTree({ request: request() });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    await user.click(screen.getByRole("button", { name: "Book menu: Jam manual" }));
    await user.click(await screen.findByRole("menuitem", { name: "New folder" }));
    await user.type(await screen.findByLabelText("Title"), "How to guides");
    // The form asks only for the title.
    expect(within(screen.getByRole("dialog")).getAllByRole("textbox")).toHaveLength(1);
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "New folder" }));
    await waitFor(() => expect(posted).toHaveLength(1));
    expect(posted[0]!.body).toEqual({
      version: 3, ops: [],
      edits: [{ op: "nav", book: "help", nav: [{ page: "p2" }, { title: "Usage", children: [{ page: "p3" }] }, { title: "How to guides" }] }],
    });
  });

  it("adds a folder inside a folder", async () => {
    const { posted } = serveTree({ request: request() });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    await user.click(screen.getByRole("button", { name: "Folder menu: Usage" }));
    await user.click(await screen.findByRole("menuitem", { name: "New folder" }));
    await user.type(await screen.findByLabelText("Title"), "Deep");
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "New folder" }));
    await waitFor(() => expect(posted).toHaveLength(1));
    expect((posted[0]!.body as BookRequestEdit).edits).toEqual([
      { op: "nav", book: "help", nav: [{ page: "p2" }, { title: "Usage", children: [{ page: "p3" }, { title: "Deep" }] }] },
    ]);
  });

  it("adds a page in a folder and lists it under the folder's heading", async () => {
    let added = false;
    const { posted } = serveTree({
      request: () => request(added ? { version: 4, edits: [{ op: "add-page", page: "p10", book: "help" }] } : {}),
      answer: (_, body) => {
        if (body.ops[0]?.op === "add-page") added = true;
        return undefined;
      },
    });
    const user = userEvent.setup();
    const { router } = open(url);
    await startEditing(user);
    await user.click(screen.getByRole("button", { name: "Folder menu: Usage" }));
    await user.click(await screen.findByRole("menuitem", { name: "Add page" }));
    await user.type(await screen.findByLabelText("Title"), "More");
    expect(within(screen.getByRole("dialog")).getAllByRole("textbox")).toHaveLength(1);
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add page" }));
    await waitFor(() => expect(posted).toHaveLength(2));
    expect(posted[0]!.body).toEqual({ version: 3, ops: [{ op: "add-page", book: "help", text: "# More\n" }] });
    expect(posted[1]!.body).toEqual({
      version: 4, ops: [],
      edits: [{ op: "nav", book: "help", nav: [{ page: "p2" }, { title: "Usage", children: [{ page: "p3" }, { page: "p10" }] }] }],
    });
    // It opens by its id.
    await waitFor(() => expect(router.state.location.pathname + router.state.location.search).toBe("/app/user/p/jam/books/help/p10/more?v=COV-1"));
  });

  it("adds a page at the top of the book and lists it last in the nav", async () => {
    let added = false;
    const { posted } = serveTree({
      request: () => request(added ? { version: 4, edits: [{ op: "add-page", page: "p10", book: "help" }] } : {}),
      answer: (_, body) => {
        if (body.ops[0]?.op === "add-page") added = true;
        return undefined;
      },
    });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    await user.click(screen.getByRole("button", { name: "Book menu: Jam manual" }));
    await user.click(await screen.findByRole("menuitem", { name: "Add page" }));
    await user.type(await screen.findByLabelText("Title"), "Intro");
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add page" }));
    await waitFor(() => expect(posted).toHaveLength(2));
    expect(posted[0]!.body).toEqual({ version: 3, ops: [{ op: "add-page", book: "help", text: "# Intro\n" }] });
    expect((posted[1]!.body as BookRequestEdit).edits).toEqual([
      { op: "nav", book: "help", nav: [{ page: "p2" }, { title: "Usage", children: [{ page: "p3" }] }, { page: "p10" }] },
    ]);
  });

  it("shows the request's nav: an empty folder, which takes a folder and a page", async () => {
    const nav = [{ page: "p2" }, { title: "Usage", children: [{ page: "p3" }] }, { title: "Guides" }];
    const { posted } = serveTree({ request: request({ edits: [{ op: "nav", book: "help", nav }] }) });
    const user = userEvent.setup();
    open(url);
    await screen.findByLabelText("Spec state");
    expect(within(screen.getByRole("navigation", { name: "Pages" })).getByText("Guides")).toBeInTheDocument();
    await startEditing(user);
    await user.click(screen.getByRole("button", { name: "Folder menu: Guides" }));
    await user.click(await screen.findByRole("menuitem", { name: "Add page" }));
    await user.type(await screen.findByLabelText("Title"), "One");
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add page" }));
    await waitFor(() => expect(posted).toHaveLength(1));
    expect((posted[0]!.body as BookRequestEdit).ops).toEqual([{ op: "add-page", book: "help", text: "# One\n" }]);
    await user.click(screen.getByRole("button", { name: "Folder menu: Guides" }));
    await user.click(await screen.findByRole("menuitem", { name: "New folder" }));
    await user.type(await screen.findByLabelText("Title"), "Inner");
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "New folder" }));
    await waitFor(() => expect(posted).toHaveLength(2));
    expect((posted[1]!.body as BookRequestEdit).edits).toEqual([{ op: "nav", book: "help", nav: [...nav.slice(0, 2), { title: "Guides", children: [{ title: "Inner" }] }] }]);
  });

  it("leaves the pages the request removes out of the nav it sends", async () => {
    const [entry] = treeView.requests;
    const view = { ...treeView, requests: [{ ...entry!, changes: [...entry!.changes, { page: "p3", kind: "removed-page", line: "help/usage/books.md: removed" }] }] };
    const { posted } = serveTree({ view, request: request() });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    await user.click(screen.getByRole("button", { name: "Folder menu: Usage" }));
    await user.click(await screen.findByRole("menuitem", { name: "New folder" }));
    await user.type(await screen.findByLabelText("Title"), "Deep");
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "New folder" }));
    await waitFor(() => expect(posted).toHaveLength(1));
    expect((posted[0]!.body as BookRequestEdit).edits).toEqual([{ op: "nav", book: "help", nav: [{ page: "p2" }, { title: "Usage", children: [{ title: "Deep" }] }] }]);
  });

  it("sends the base of the request's nav edit with a nav it changes", async () => {
    const nav = [{ page: "p2" }, { title: "Guides" }];
    const { posted } = serveTree({ request: request({ edits: [{ op: "nav", book: "help", nav, base: "abc123" }] }) });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    await user.click(screen.getByRole("button", { name: "Folder menu: Guides" }));
    await user.click(await screen.findByRole("menuitem", { name: "New folder" }));
    await user.type(await screen.findByLabelText("Title"), "Inner");
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "New folder" }));
    await waitFor(() => expect(posted).toHaveLength(1));
    expect((posted[0]!.body as BookRequestEdit).edits).toEqual([{ op: "nav", book: "help", nav: [{ page: "p2" }, { title: "Guides", children: [{ title: "Inner" }] }], base: "abc123" }]);
  });

  it("removing a page the request's nav edit lists sends the nav without it", async () => {
    const nav = [{ page: "p2" }, { title: "Usage", children: [{ page: "p3" }, { page: "p9" }] }];
    const { posted } = serveTree({ request: request({ edits: [{ op: "nav", book: "help", nav, base: "abc123" }] }) });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    await user.click(screen.getByRole("button", { name: "Page menu: New page" }));
    await user.click(await screen.findByText("Remove page"));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Remove page" }));
    await waitFor(() => expect(posted).toHaveLength(1));
    expect(posted[0]!.body).toEqual({
      version: 3, ops: [{ op: "remove-page", page: "p9" }],
      edits: [{ op: "nav", book: "help", nav: [{ page: "p2" }, { title: "Usage", children: [{ page: "p3" }] }], base: "abc123" }],
    });
  });

  it("removing a page the request's nav edit doesn't list sends no nav edit", async () => {
    const nav = [{ page: "p2" }, { title: "Usage", children: [{ page: "p3" }] }];
    const { posted } = serveTree({ request: request({ edits: [{ op: "nav", book: "help", nav, base: "abc123" }] }) });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    await user.click(screen.getByRole("button", { name: "Page menu: New page" }));
    await user.click(await screen.findByText("Remove page"));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Remove page" }));
    await waitFor(() => expect(posted).toHaveLength(1));
    expect(posted[0]!.body).toEqual({ version: 3, ops: [{ op: "remove-page", page: "p9" }] });
  });

  it("removing a page sends no nav edit when only pages that aren't live would leave the nav", async () => {
    const nav = [{ page: "p2" }, { title: "Usage", children: [{ page: "p3" }, { page: "p77" }] }];
    const { posted } = serveTree({ request: request({ edits: [{ op: "nav", book: "help", nav, base: "abc123" }] }) });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    await user.click(screen.getByRole("button", { name: "Page menu: New page" }));
    await user.click(await screen.findByText("Remove page"));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Remove page" }));
    await waitFor(() => expect(posted).toHaveLength(1));
    expect(posted[0]!.body).toEqual({ version: 3, ops: [{ op: "remove-page", page: "p9" }] });
  });

  it("shows a refused nav edit after Add page in a folder", async () => {
    const message = "the nav names p1, which isn't a page of help";
    let added = false;
    const { posted } = serveTree({
      request: () => request(added ? { version: 4, edits: [{ op: "add-page", page: "p10", book: "help" }] } : {}),
      answer: (_, body) => {
        if (body.ops[0]?.op === "add-page") {
          added = true;
          return undefined;
        }
        return HttpResponse.json({ error: message, code: "refused", findings: [] }, { status: 422 });
      },
    });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    await user.click(screen.getByRole("button", { name: "Folder menu: Usage" }));
    await user.click(await screen.findByRole("menuitem", { name: "Add page" }));
    await user.type(await screen.findByLabelText("Title"), "More");
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add page" }));
    await waitFor(() => expect(posted).toHaveLength(2));
    expect(await panel().findByText(message)).toBeInTheDocument();
    expect(panel().getByText(/version 4/)).toBeInTheDocument();
  });

  it("adds a page to the book from a new folder's menu", async () => {
    let nav: unknown;
    const { posted } = serveTree({
      request: () => request(nav ? { version: 4, edits: [{ op: "nav", book: "help", nav }] } : {}),
      answer: (_, body) => {
        nav = body.edits?.[0]?.nav ?? nav;
        return undefined;
      },
    });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    await user.click(screen.getByRole("button", { name: "Book menu: Jam manual" }));
    await user.click(await screen.findByRole("menuitem", { name: "New folder" }));
    await user.type(await screen.findByLabelText("Title"), "Usage!");
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "New folder" }));
    await user.click(await screen.findByRole("button", { name: "Folder menu: Usage!" }));
    await user.click(await screen.findByRole("menuitem", { name: "Add page" }));
    await user.type(await screen.findByLabelText("Title"), "Bake");
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add page" }));
    await waitFor(() => expect(posted).toHaveLength(2));
    expect((posted[1]!.body as BookRequestEdit).ops).toEqual([{ op: "add-page", book: "help", text: "# Bake\n" }]);
  });

  it("adds two pages with the same title, each a page of its own", async () => {
    const view = structuredClone(treeView);
    const { posted } = serveTree({
      view,
      request: request(),
      answer: (_, body) => {
        // The page added shows in the view, as the request's.
        const op = body.ops[0];
        if (op?.op === "add-page") view.requests[0]!.added.push({ id: `p${10 + posted.length}`, book: "help", title: "Books" });
        return undefined;
      },
    });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    const add = async () => {
      // The tree can redraw as the last add's answers come in, taking the
      // button clicked with it: click the one that's there until the menu opens.
      await waitFor(async () => {
        if (!screen.queryByText("Add page")) await user.click(screen.getAllByRole("button", { name: "Page menu: Books" })[0]!);
        expect(screen.getByText("Add page")).toBeInTheDocument();
      });
      await user.click(screen.getByText("Add page"));
      await user.type(await screen.findByLabelText("Title"), "Books");
      await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Add page" }));
    };
    await add();
    await waitFor(() => expect(posted).toHaveLength(1));
    await waitFor(() => expect(within(screen.getByRole("navigation", { name: "Pages" })).getAllByText("Books")).toHaveLength(2));
    await add();
    await waitFor(() => expect(posted).toHaveLength(2));
    expect(posted.map((p) => (p.body as BookRequestEdit).ops[0])).toEqual([
      { op: "add-page", book: "help", text: "# Books\n" },
      { op: "add-page", book: "help", text: "# Books\n" },
    ]);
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
    expect(body.ops).toEqual([{ op: "add-page", book: "help", text: "# More\n" }]);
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
    open("/app/user/p/jam/books/help/p9/new-page?v=COV-1");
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

  it("drops a stale nav edit, which names no node, by the book its finding names", async () => {
    // The message doesn't name the book as its title: the finding's book does.
    const staleNav = { level: "decision", code: "stale", file: "", line: 0, book: "help", message: "the book's nav moved on" };
    const { posted } = serveTree({ request: request({ findings: [staleNav], edits: [{ op: "nav", book: "help", nav: [{ page: "p2" }], base: "h" }] }) });
    const user = userEvent.setup();
    open(url);
    await screen.findByLabelText("Spec state");
    await user.click(await panel().findByRole("button", { name: "Drop this change" }));
    await waitFor(() => expect(posted).toHaveLength(1));
    expect(posted[0]!.body).toEqual({ version: 3, ops: [{ op: "drop", book: "help" }] });
    expect(panel().queryByRole("button", { name: "Keep the page as shown" })).toBeNull();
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

  it("opens the editor written after the spec when Jam refused Write after", async () => {
    // Written after COV-2, n3 reads COV-2's words, and COV-1's change to it,
    // stale there, is left out.
    const p2 = treePages["p2?v=COV-1"]!;
    const para = (t: string) => ({ type: "paragraph", attrs: { id: "n3" }, content: [{ type: "text", text: t }] });
    const at = (doc: TreeNode, t: string): TreeNode => ({ ...doc, content: doc.content!.map((n) => (n.attrs?.id === "n3" ? para(t) : n)) });
    const after = { ...p2, goal: { ...p2.goal!, doc: at(p2.goal!.doc, "COV-2's words.") }, base: { ...p2.base!, doc: at(p2.base!.doc, "COV-2's words.") } };
    const onN3 = { ...stale, node: "n3", message: "Another change landed on n3." };
    const state = { ready: false, conflicts: ["COV-2"], stale: [], blockedBy: [], notAfter: [], deadLinks: [], errors: 0 };
    const { posted } = serveTree({
      pages: { ...treePages, "p2?v=COV-1&after=COV-2": after },
      request: request({ state }),
      answer: (_, body) => (body.pages ? undefined : HttpResponse.json({ error: "request COV-1 has stale edits", code: "conflict", findings: [onN3] }, { status: 409 })),
    });
    const user = userEvent.setup();
    open(url);
    await screen.findByLabelText("Spec state");
    await user.click(await panel().findByRole("button", { name: "Write after COV-2" }));
    await screen.findByRole("button", { name: "Add row after" });
    const editor = document.querySelector(".book-editor-doc") as HTMLElement;
    await waitFor(() => expect(editor).toHaveTextContent("COV-2's words."));
    expect(editor).not.toHaveTextContent("New words.");
    expect(panel().getByText(/Saving writes this spec after COV-2/)).toBeInTheDocument();
    expect(within(panel().getByRole("alert", { name: "Write after refused" })).getByRole("link", { name: onN3.message })).toBeInTheDocument();
    await user.click(panel().getByRole("button", { name: "Keep the page as shown" }));
    const save = await waitFor(() => { const b = panel().getByRole("button", { name: "Save" }); expect(b).toBeEnabled(); return b; });
    fireEvent.click(save);
    await waitFor(() => expect(posted).toHaveLength(2));
    const body = posted[1]!.body as BookRequestEdit;
    expect(body).toMatchObject({ version: 3, ops: [{ op: "fields", after: ["COV-2"] }] });
    expect(body.pages).toHaveLength(1);
    expect(body.pages![0]!.doc).toEqual(after.goal.doc);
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
  it("moves pages and folders from their menus, with the nav edit", async () => {
    let nav: unknown;
    const { posted } = serveTree({
      request: () => request(nav ? { version: 4, edits: [{ op: "nav", book: "help", nav }] } : {}),
      answer: (_, body) => {
        nav = body.edits?.[0]?.nav ?? nav;
        return undefined;
      },
    });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    const moves = async (menu: string, item: string) => {
      await user.click(screen.getByRole("button", { name: menu }));
      await user.click(await screen.findByRole("menuitem", { name: item }));
    };
    // Start is first: it moves only down.
    await user.click(screen.getByRole("button", { name: "Page menu: Start" }));
    expect(await screen.findByRole("menuitem", { name: "Move up" })).toBeDisabled();
    await user.click(screen.getByRole("menuitem", { name: "Move down" }));
    await waitFor(() => expect(posted).toHaveLength(1));
    expect(posted[0]!.body).toEqual({ version: 3, ops: [], edits: [{ op: "nav", book: "help", nav: [{ title: "Usage", children: [{ page: "p3" }] }, { page: "p2" }] }] });
    await moves("Folder menu: Usage", "Move down");
    await waitFor(() => expect(posted).toHaveLength(2));
    expect(posted[1]!.body).toEqual({ version: 4, ops: [], edits: [{ op: "nav", book: "help", nav: [{ page: "p2" }, { title: "Usage", children: [{ page: "p3" }] }] }] });
    // Move to… puts Books at the top level, last.
    await moves("Page menu: Books", "Move to…");
    const dialog = within(await screen.findByRole("dialog", { name: "Move to" }));
    expect(dialog.getByRole("button", { name: "Usage" })).toBeInTheDocument();
    await user.click(dialog.getByRole("button", { name: "Top level" }));
    await waitFor(() => expect(posted).toHaveLength(3));
    expect((posted[2]!.body as BookRequestEdit).edits).toEqual([{ op: "nav", book: "help", nav: [{ page: "p2" }, { title: "Usage", children: [] }, { page: "p3" }] }]);
  });

  it("lists a page from Other pages in a folder by Move to…", async () => {
    const { posted } = serveTree({ request: request() });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    await user.click(screen.getByRole("button", { name: "Page menu: New page" }));
    expect(await screen.findByRole("menuitem", { name: "Move down" })).toBeDisabled();
    await user.click(screen.getByRole("menuitem", { name: "Move to…" }));
    await user.click(within(await screen.findByRole("dialog", { name: "Move to" })).getByRole("button", { name: "Usage" }));
    await waitFor(() => expect(posted).toHaveLength(1));
    expect((posted[0]!.body as BookRequestEdit).edits).toEqual([{ op: "nav", book: "help", nav: [{ page: "p2" }, { title: "Usage", children: [{ page: "p3" }, { page: "p9" }] }] }]);
  });

  it("moves by dragging, and the tree shows the request's nav after", async () => {
    let nav: unknown;
    const { posted } = serveTree({
      request: () => request(nav ? { version: 4, edits: [{ op: "nav", book: "help", nav }] } : {}),
      answer: (_, body) => {
        nav = body.edits?.[0]?.nav ?? nav;
        return undefined;
      },
    });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    // Start into Usage, after Books.
    drag(link("Start"), heading("Usage"), "into");
    await waitFor(() => expect(posted).toHaveLength(1));
    expect(posted[0]!.body).toEqual({ version: 3, ops: [], edits: [{ op: "nav", book: "help", nav: [{ title: "Usage", children: [{ page: "p3" }, { page: "p2" }] }] }] });
    await waitFor(() => expect(link("Start").closest("li")!.parentElement!.closest("li")).toHaveTextContent("Usage"));
    // Start out to the top level, before Usage; New page from Other pages after Books.
    drag(link("Start"), heading("Usage"), "before");
    await waitFor(() => expect(posted).toHaveLength(2));
    expect((posted[1]!.body as BookRequestEdit).edits).toEqual([{ op: "nav", book: "help", nav: [{ page: "p2" }, { title: "Usage", children: [{ page: "p3" }] }] }]);
    await waitFor(() => expect(link("Start").closest("li")!.parentElement!.closest("li")).toBeNull());
    drag(link("New page"), link("Books"), "after");
    await waitFor(() => expect(posted).toHaveLength(3));
    expect((posted[2]!.body as BookRequestEdit).edits).toEqual([{ op: "nav", book: "help", nav: [{ page: "p2" }, { title: "Usage", children: [{ page: "p3" }, { page: "p9" }] }] }]);
  });

  it("moves a folder with its pages, and refuses a folder into itself or a folder under it", async () => {
    const nav = [{ page: "p2" }, { title: "Usage", children: [{ page: "p3" }, { title: "Deep" }] }];
    const { posted } = serveTree({ request: request({ edits: [{ op: "nav", book: "help", nav }] }) });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    expect(drag(heading("Usage"), heading("Deep"), "into")).toBe(false);
    expect(drag(heading("Usage"), heading("Usage"), "into")).toBe(false);
    expect(heading("Usage").closest("li")!.className).not.toMatch(/drop-/);
    expect(posted).toHaveLength(0);
    // Move to… offers neither.
    await user.click(screen.getByRole("button", { name: "Folder menu: Usage" }));
    await user.click(await screen.findByRole("menuitem", { name: "Move to…" }));
    const dialog = within(await screen.findByRole("dialog", { name: "Move to" }));
    expect(dialog.queryByRole("button", { name: "Usage" })).toBeNull();
    expect(dialog.queryByRole("button", { name: "Deep" })).toBeNull();
    await user.click(dialog.getByRole("button", { name: "Cancel" }));
    drag(heading("Usage"), link("Start"), "before");
    await waitFor(() => expect(posted).toHaveLength(1));
    expect((posted[0]!.body as BookRequestEdit).edits).toEqual([{ op: "nav", book: "help", nav: [nav[1], nav[0]] }]);
  });

  it("drags a row as a type of its own, not as text the editor would take", async () => {
    serveTree({ request: request() });
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    const types: string[] = [];
    fireEvent.dragStart(link("Start").closest(".book-tree-row")!, { dataTransfer: { setData: (t: string) => types.push(t), effectAllowed: "" } });
    expect(types).toEqual(["application/x-cove-tree"]);
  });

  it("ignores a tree edit while one saves, and its menus offer none", async () => {
    serveTree({ request: request() });
    const posted: unknown[] = [];
    let answer!: () => void;
    server.use(http.post("/app/user/api/projects/jam/books/requests/:id/:move", async ({ request: r }) => {
      posted.push(await r.json());
      await new Promise<void>((done) => { answer = done; });
      return HttpResponse.json(request({ version: 4 }));
    }));
    const user = userEvent.setup();
    open(url);
    await startEditing(user);
    // A New folder dialog opened before the save sends nothing during it.
    await user.click(screen.getByRole("button", { name: "Folder menu: Usage" }));
    await user.click(await screen.findByRole("menuitem", { name: "New folder" }));
    await user.type(await screen.findByLabelText("Title"), "Late");
    drag(link("Start"), heading("Usage"), "into");
    await waitFor(() => expect(posted).toHaveLength(1));
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "New folder" }));
    drag(link("Books"), link("Start"), "before");
    await user.click(screen.getByRole("button", { name: "Page menu: Books" }));
    expect(await screen.findByRole("menuitem", { name: "Remove page" })).toBeDisabled();
    expect(screen.getByRole("menuitem", { name: "Add page" })).toBeDisabled();
    expect(screen.queryByRole("menuitem", { name: "Move down" })).toBeNull();
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("button", { name: "Folder menu: Usage" }));
    expect(await screen.findByRole("menuitem", { name: "New folder" })).toBeDisabled();
    expect(screen.getByRole("menuitem", { name: "Add page" })).toBeDisabled();
    await user.keyboard("{Escape}");
    act(() => answer());
    // Once it has saved, the menus offer moves again.
    await waitFor(() => expect(panel().getByRole("button", { name: "Save" })).not.toHaveAttribute("data-loading"));
    await user.click(screen.getByRole("button", { name: "Page menu: Books" }));
    expect(await screen.findByRole("menuitem", { name: "Move down" })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: "Add page" })).toBeEnabled();
    expect(posted).toHaveLength(1);
  });

  it("drags nothing while not editing", async () => {
    serveTree({ request: request() });
    open(url);
    await screen.findByLabelText("Spec state");
    expect(within(screen.getByRole("navigation", { name: "Pages" })).getByRole("link", { name: "Start" }).closest("[draggable=true]")).toBeNull();
  });
});
