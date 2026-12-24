import { describe, expect, it } from "vitest";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../../test/server";
import { boot, renderApp } from "../../test/render";
import type { BookEditOp, BookPage, BookRequest, BooksView, StatusView } from "../../api/types";

// The Books view's editor (books-view.md, "Editing"), driving the real
// MDXEditor in jsdom: New spec, the request panel, edit and Save, a
// refusal, a 409 and Reload, Write after, Edit source, team-only content
// edited in place, and the change marks with Undo.

const check = { ready: true, conflicts: [], stale: [], blockedBy: [], notAfter: [], deadLinks: [], errors: 0 };

const startText = "---\nid: start\n---\n# Start\n\n:::mf-del{req=COV-1}\nOld words.\n:::\n:::mf-ins{req=COV-1}\nNew words.\n:::\n\nPlain words here.\n\n" +
  ":::mf-del{req=COV-2}\nTheirs.\n:::\n:::mf-ins{req=COV-2}\nTheir new words.\n:::\n\n:::internal\nTeam note.\n:::\n\n:::mf-del{req=COV-1}\nGone soon.\n:::\n\nTerm\n: Its definition.\n\n" +
  ":::mf-ins{req=COV-1}\nAdded words.\n:::\n";

const view: BooksView = {
  model: "marks",
  project: "jam", commit: "c1",
  books: [{
    folder: "help", name: "jam", title: "Jam manual", label: "",
    nav: [{ path: "nav.md", text: "* [Start](start.md)\n" }],
    pages: [{ path: "start.md", label: "start", title: "Start" }],
  }],
  requests: [
    { id: "COV-1", title: "Say more", state: check, pages: ["help/start.md"] },
    { id: "COV-2", title: "Theirs", state: check, pages: ["help/start.md"] },
  ],
};

const page: BookPage = {
  book: "help", path: "start.md", label: "start", title: "Start", text: startText,
  asIs: startText, revisions: [], requests: [{ id: "COV-1", title: "Say more", state: check }, { id: "COV-2", title: "Theirs", state: check }],
};

const cov1 = (version = 3, after = ""): BookRequest => ({
  id: "COV-1", title: "Say more", lifecycle: "draft", version, state: check, moves: ["edit", "propose", "remove"],
  findings: [{ level: "decision", code: "review", file: "help/start.md", line: 6, message: "Read this one" }],
  config: `title: Say more\nchangelog: The start says more\n${after}`,
  files: [],
});
const cov2: BookRequest = {
  id: "COV-2", title: "Theirs", lifecycle: "proposed", version: 1, state: check, moves: ["edit"], findings: [],
  config: "title: Theirs\nchangelog: Theirs\n", files: [],
};

const status = { project: "jam", mapMissing: false, fetched: "2026-12-21T10:00:00Z", outside: [], agents: [], map: null,
  tickets: [{ identifier: "COV-77", title: "Explain the stages", url: "", state: "Todo", status: "todo", district: "", pages: [], specUrl: "", changes: [], labels: [], waitsOn: [], blockers: [] }],
} as unknown as StatusView;

type Posted = { path: string; body: unknown };

// serve answers the books API; edit, when given, answers each edit.
function serve(opts: { edit?: (body: { version: number; ops: BookEditOp[] }) => Response; request?: () => BookRequest } = {}) {
  const posted: Posted[] = [];
  let current = cov1();
  server.use(
    http.get("/app/user/api/rail", () => HttpResponse.json({ unreadTotal: 0, me: [], work: [], agents: [], history: [] })),
    http.get("/app/user/api/projects/jam/status", () => HttpResponse.json(status)),
    http.get("/app/user/api/projects/jam/books", () => HttpResponse.json(view)),
    http.get("/app/user/api/projects/jam/books/help/pages/*", () => HttpResponse.json(page)),
    http.get("/app/user/api/projects/jam/books/requests/:id", ({ params }) =>
      HttpResponse.json(params.id === "COV-2" ? cov2 : opts.request?.() ?? current)),
    http.post("/app/user/api/projects/jam/books/requests/:id/:move", async ({ params, request }) => {
      const body = await request.json();
      posted.push({ path: `${String(params.id)}/${String(params.move)}`, body });
      if (params.move === "edit") {
        const res = opts.edit?.(body as { version: number; ops: BookEditOp[] });
        if (res) return res;
        current = cov1(current.version + 1);
        return HttpResponse.json(current);
      }
      current = { ...current, lifecycle: "proposed", moves: ["edit"] };
      return HttpResponse.json(current);
    }),
    http.post("/app/user/api/projects/jam/books/requests", async ({ request }) => {
      const body = await request.json();
      posted.push({ path: "create", body });
      return HttpResponse.json({ ...cov1(1), id: "COV-77", title: "Explain the stages", config: "title: Explain the stages\nchangelog: The stages\n" });
    }),
  );
  return posted;
}

const tabs = [...boot.tabs, { key: "books", label: "Books", href: "/app/user/p/jam/books", badge: 0, badgeRed: false, badgeTitle: "" }];
const open = (path: string) => renderApp({ ...boot, tabs, projects: ["jam"] }, path);
const panel = () => screen.getByRole("complementary", { name: "Spec" });
const editorRoot = () => document.querySelector(".book-editor [data-lexical-editor]") as HTMLElement;

// startEditing opens COV-1 on the start page and turns on edit mode.
async function startEditing(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await within(await screen.findByRole("complementary", { name: "Spec" })).findByRole("button", { name: "Edit" }));
  await waitFor(() => expect(editorRoot()).not.toBeNull(), { timeout: 10_000 });
  await within(editorRoot()).findByText("Plain words here.");
}

// typeAt puts the caret at the end of el's text and types text there, as a
// person would after clicking at the end of a line.
async function typeAt(user: ReturnType<typeof userEvent.setup>, el: HTMLElement, text: string) {
  await user.click(el);
  const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
  let last: Text | null = null;
  for (let n = walker.nextNode(); n; n = walker.nextNode()) last = n as Text;
  const range = document.createRange();
  range.setStart(last!, last!.length);
  range.collapse(true);
  const sel = window.getSelection()!;
  sel.removeAllRanges();
  sel.addRange(range);
  await act(async () => {
    document.dispatchEvent(new Event("selectionchange"));
    await new Promise((r) => setTimeout(r, 20));
  });
  await user.keyboard(text);
}

const editsOf = (posted: Posted[]) => posted.filter((p) => p.path.endsWith("/edit")).map((p) => p.body as { version: number; ops: BookEditOp[] });

// Each drives MDXEditor in jsdom: slower than a page render under a parallel run.
describe("editing a request in the Books view", { timeout: 30_000 }, () => {
  it("creates a spec with New spec, and shows it in the spec panel", async () => {
    const posted = serve();
    const user = userEvent.setup();
    const { router } = open("/app/user/p/jam/books/help/start");
    await screen.findByText("Plain words here.");
    await user.click(screen.getByRole("button", { name: "New spec" }));
    const dialog = await screen.findByRole("dialog", { name: "New spec" });
    await user.type(within(dialog).getByLabelText(/Work item/, { selector: "input" }), "COV-77");
    await user.type(within(dialog).getByRole("textbox", { name: "Title" }), "Explain the stages");
    await user.type(within(dialog).getByRole("textbox", { name: /Changelog/ }), "The stages");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));
    await waitFor(() => expect(router.state.location.search).toBe("?v=COV-77"));
    expect(posted).toContainEqual({ path: "create", body: { unit: "COV-77", title: "Explain the stages", changelog: "The stages" } });
  });

  it("shows the request panel: state, Check and findings, changelog, pages, conversation, and the moves allowed", async () => {
    const posted = serve();
    const user = userEvent.setup();
    open("/app/user/p/jam/books/help/start?v=COV-1");
    const p = await screen.findByRole("complementary", { name: "Spec" });
    expect(await within(p).findByText("draft")).toBeInTheDocument();
    expect(within(p).getByText("ready")).toBeInTheDocument();
    expect(within(p).getByText("Read this one")).toBeInTheDocument();
    expect(within(p).getByText("The start says more")).toBeInTheDocument();
    expect(within(p).getByRole("link", { name: "help/start.md" })).toHaveAttribute("href", "/app/user/p/jam/books/help/start?v=COV-1");
    expect(within(p).getByRole("link", { name: "Work item" })).toHaveAttribute("href", "/app/user/w/COV-1");
    expect(within(p).getByRole("button", { name: "Edit" })).toBeInTheDocument();
    expect(within(p).getByRole("button", { name: "Propose" })).toBeInTheDocument();
    expect(within(p).queryByRole("button", { name: "Approve" })).toBeNull();
    await user.click(within(p).getByRole("button", { name: "Propose" }));
    await waitFor(() => expect(posted.map((x) => x.path)).toContain("COV-1/propose"));
  });

  it("edits the page as it looks and saves it as one page op with the version read, front matter and all", async () => {
    const posted = serve();
    const user = userEvent.setup();
    open("/app/user/p/jam/books/help/start?v=COV-1");
    await startEditing(user);
    // The request's text is in the page, and another request's is locked.
    expect(within(editorRoot()).getByText("New words.")).toBeInTheDocument();
    expect(within(editorRoot()).queryByText("Old words.")).toBeNull();
    const save = within(panel()).getByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    await typeAt(user, within(editorRoot()).getByText("Plain words here."), " And more.");
    await waitFor(() => expect(save).toBeEnabled());
    await user.click(save);
    await waitFor(() => expect(editsOf(posted)).toHaveLength(1));
    const [edit] = editsOf(posted);
    expect(edit!.version).toBe(3);
    expect(edit!.ops).toHaveLength(1);
    expect(edit!.ops[0]).toMatchObject({ op: "page", page: "help/start.md" });
    const text = edit!.ops[0]!.text!;
    expect(text.startsWith("---\nid: start\n---\n# Start\n\nNew words.\n")).toBe(true);
    expect(text).toContain("Plain words here. And more.");
    expect(text).toContain(":::mf-del{req=COV-2}\nTheirs.\n:::"); // the locked blocks, as they were
    expect(text).toContain(":::mf-ins{req=COV-2}\nTheir new words.\n:::");
    expect(text).toContain("Term\n: Its definition.");
    // Save ends edit mode.
    await waitFor(() => expect(within(panel()).getByRole("button", { name: "Edit" })).toBeInTheDocument());
  });

  it("keeps the last keystrokes when another page opens at once", async () => {
    const posted = serve();
    // A second page in the book.
    const otherText = "---\nid: other\n---\n# Other\n\nOther words.\n";
    const other: BookPage = { ...page, path: "other.md", label: "other", title: "Other", text: otherText, asIs: otherText, requests: [] };
    const book = view.books[0]!;
    server.use(
      http.get("/app/user/api/projects/jam/books", () => HttpResponse.json({
        ...view, books: [{ ...book, nav: [{ path: "nav.md", text: "* [Start](start.md)\n* [Other](other.md)\n" }], pages: [...book.pages, { path: "other.md", label: "other", title: "Other" }] }],
      })),
      http.get("/app/user/api/projects/jam/books/help/pages/other.md", () => HttpResponse.json(other)),
    );
    const user = userEvent.setup();
    const { router } = open("/app/user/p/jam/books/help/start?v=COV-1");
    await startEditing(user);
    await typeAt(user, within(editorRoot()).getByText("Plain words here."), " And more.");
    // Inside the editor's 250 ms wait.
    await act(() => router.navigate("/app/user/p/jam/books/help/other?v=COV-1"));
    await waitFor(() => expect(within(editorRoot()).getByText("Other words.")).toBeInTheDocument(), { timeout: 10_000 });
    const save = within(panel()).getByRole("button", { name: "Save" });
    await waitFor(() => expect(save).toBeEnabled());
    await user.click(save);
    await waitFor(() => expect(editsOf(posted)).toHaveLength(1));
    const ops = editsOf(posted)[0]!.ops;
    expect(ops.map((o) => o.page)).toEqual(["help/start.md"]);
    expect(ops[0]!.text).toContain("Plain words here. And more.");
  });

  it("edits team-only content in place, and Save reads a nested editor that hasn't lost focus", async () => {
    const posted = serve();
    const user = userEvent.setup();
    open("/app/user/p/jam/books/help/start?v=COV-1");
    await startEditing(user);
    const frame = within(editorRoot()).getByText("Team only").closest(".book-team-only") as HTMLElement;
    await typeAt(user, within(editorRoot()).getByText("Plain words here."), " Top.");
    const save = within(panel()).getByRole("button", { name: "Save" });
    await waitFor(() => expect(save).toBeEnabled());
    // The nested editor still has the focus when Save is pressed.
    await typeAt(user, within(frame).getByText("Team note."), " Inside.");
    await user.click(save);
    await waitFor(() => expect(editsOf(posted)).toHaveLength(1));
    const text = editsOf(posted)[0]!.ops[0]!.text!;
    expect(text).toContain("Plain words here. Top.");
    expect(text).toContain(":::internal\nTeam note. Inside.\n:::");
  });

  it("shows a refusal at its block, with Save off until the page changes", async () => {
    serve({ edit: () => HttpResponse.json({ error: "op 1 (page): it's in a table", code: "refused" }, { status: 422 }) });
    const user = userEvent.setup();
    open("/app/user/p/jam/books/help/start?v=COV-1");
    await startEditing(user);
    await typeAt(user, within(editorRoot()).getByText("Plain words here."), " X");
    const save = within(panel()).getByRole("button", { name: "Save" });
    await waitFor(() => expect(save).toBeEnabled());
    await user.click(save);
    const alert = await within(document.querySelector(".book-editor") as HTMLElement).findByRole("alert");
    expect(alert).toHaveTextContent("it's in a table");
    expect(save).toBeDisabled();
    await typeAt(user, within(editorRoot()).getByText(/Plain words here/), "Y");
    await waitFor(() => expect(save).toBeEnabled());
  });

  it("shows a refusal that names another request's mark at the block that holds it", async () => {
    serve({ edit: () => HttpResponse.json({ error: "op 1 (page): it changes a block that holds COV-2's mark, and COV-2 isn't in COV-1's after: add COV-2 to after first, with {op: fields, after}", code: "refused" }, { status: 422 }) });
    const user = userEvent.setup();
    open("/app/user/p/jam/books/help/start?v=COV-1");
    await startEditing(user);
    await typeAt(user, within(editorRoot()).getByText("Plain words here."), " X");
    const save = within(panel()).getByRole("button", { name: "Save" });
    await waitFor(() => expect(save).toBeEnabled());
    await user.click(save);
    const locked = within(editorRoot()).getAllByText("COV-2 changes this · locked")[0]!.closest(".book-locked") as HTMLElement;
    expect(await within(locked).findByRole("alert")).toHaveTextContent("COV-2's mark");
  });

  it("adds and removes a page from the tree's page menu, with the changes so far", async () => {
    const posted = serve();
    const user = userEvent.setup();
    const { router } = open("/app/user/p/jam/books/help/start?v=COV-1");
    await startEditing(user);
    const tree = screen.getByRole("navigation", { name: "Pages" });
    await user.click(within(tree).getByRole("button", { name: "Page menu: Start" }));
    await user.click(await screen.findByRole("menuitem", { name: "Add page" }));
    const dialog = await screen.findByRole("dialog", { name: "Add page" });
    await user.type(within(dialog).getByRole("textbox", { name: "Title" }), "The glossary");
    expect(within(dialog).getByRole("textbox", { name: /Path/ })).toHaveValue("the-glossary.md");
    await user.click(within(dialog).getByRole("button", { name: "Add page" }));
    await waitFor(() => expect(editsOf(posted)).toHaveLength(1));
    expect(editsOf(posted)[0]).toEqual({ version: 3, ops: [{ op: "add-page", path: "help/the-glossary.md", text: "# The glossary\n" }] });
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/p/jam/books/help/the-glossary"));
    await user.click(within(tree).getByRole("button", { name: "Page menu: Start" }));
    await user.click(await screen.findByRole("menuitem", { name: "Remove page" }));
    await user.click(within(await screen.findByRole("dialog", { name: "Remove page" })).getByRole("button", { name: "Remove page" }));
    await waitFor(() => expect(editsOf(posted)).toHaveLength(2));
    expect(editsOf(posted)[1]).toEqual({ version: 4, ops: [{ op: "remove-page", path: "help/start.md" }] });
  });

  it("says someone else saved the request on a 409, and Reload edits it afresh", async () => {
    let version = 3;
    serve({
      edit: () => HttpResponse.json({ error: "request COV-1 has moved on to version 4", code: "conflict", version: 4 }, { status: 409 }),
      request: () => cov1(version),
    });
    const user = userEvent.setup();
    open("/app/user/p/jam/books/help/start?v=COV-1");
    await startEditing(user);
    await typeAt(user, within(editorRoot()).getByText("Plain words here."), " Mine.");
    const save = within(panel()).getByRole("button", { name: "Save" });
    await waitFor(() => expect(save).toBeEnabled());
    version = 4;
    await user.click(save);
    expect(await within(panel()).findByText("Someone else saved this spec")).toBeInTheDocument();
    await user.click(within(panel()).getByRole("button", { name: "Reload" }));
    await waitFor(() => expect(within(editorRoot()).getByText("Plain words here.")).toBeInTheDocument());
    expect(within(panel()).queryByText("Someone else saved this spec")).toBeNull();
    expect(within(panel()).getByText(/version 4/)).toBeInTheDocument();
  });

  it("locks another request's block, and Write after adds it to after and goes on editing", async () => {
    const posted = serve();
    const user = userEvent.setup();
    open("/app/user/p/jam/books/help/start?v=COV-1");
    await startEditing(user);
    // Its mf-del and its mf-ins are each a block, locked, and drawn with
    // that request's change marked.
    const [removes, adds] = within(editorRoot()).getAllByText("COV-2 changes this · locked").map((l) => l.closest(".book-locked") as HTMLElement);
    expect(within(removes!).getByText("Theirs.").closest("del")).not.toBeNull();
    const locked = adds!;
    expect(within(locked).getByText("Their new words.").closest("ins")).not.toBeNull();
    await user.click(within(locked).getByRole("button", { name: "Write after" }));
    await waitFor(() => expect(editsOf(posted)).toHaveLength(1));
    expect(editsOf(posted)[0]).toEqual({ version: 3, ops: [{ op: "fields", after: ["COV-2"] }] });
    // Still in edit mode, on the request as it is now.
    await waitFor(() => expect(within(panel()).getByText(/version 4/)).toBeInTheDocument());
    expect(within(panel()).getByRole("button", { name: "Save" })).toBeInTheDocument();
  });

  it("edits a definition list's Markdown with Edit source", async () => {
    const posted = serve();
    const user = userEvent.setup();
    open("/app/user/p/jam/books/help/start?v=COV-1");
    await startEditing(user);
    const locked = within(editorRoot()).getByText("Its definition.").closest(".book-locked") as HTMLElement;
    await user.click(within(locked).getByRole("button", { name: "Edit source" }));
    const source = within(locked).getByRole("textbox", { name: "Markdown source" });
    await user.clear(source);
    await user.type(source, "Term\n: A better definition.");
    await user.click(within(locked).getByRole("button", { name: "Done" }));
    const save = within(panel()).getByRole("button", { name: "Save" });
    await waitFor(() => expect(save).toBeEnabled());
    await user.click(save);
    await waitFor(() => expect(editsOf(posted)).toHaveLength(1));
    expect(editsOf(posted)[0]!.ops[0]!.text).toContain("Term\n: A better definition.\n");
  });

  it("marks the request's changes beside their blocks, and Undo puts the base's block back", async () => {
    const posted = serve();
    const user = userEvent.setup();
    open("/app/user/p/jam/books/help/start?v=COV-1");
    await startEditing(user);
    // COV-1 changes Old words., deletes Gone soon., and adds a block at the end.
    const mark = (text: string) => within(editorRoot()).getByText(text).closest("[data-mark]");
    await waitFor(() => expect(mark("New words.")).toHaveAttribute("data-mark", "changed"));
    expect(mark("Added words.")).toHaveAttribute("data-mark", "added");
    expect(mark("Plain words here.")).toBeNull();
    const copy = document.querySelector(".book-mark-deleted") as HTMLElement;
    expect(within(copy).getByText("Gone soon.").closest("del")).not.toBeNull();
    expect(within(editorRoot()).queryByText("Gone soon.")).toBeNull();
    // The marks are decorations: none is in the page's Markdown.
    const undos = () => screen.getAllByRole("button", { name: /^Undo:/ });
    expect(undos()).toHaveLength(3);
    await user.click(screen.getByRole("button", { name: "Undo: put the block back as it was" }));
    await waitFor(() => expect(within(editorRoot()).getByText("Old words.")).toBeInTheDocument());
    expect(within(editorRoot()).queryByText("New words.")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Undo: put the deleted block back" }));
    await waitFor(() => expect(within(editorRoot()).getByText("Gone soon.")).toBeInTheDocument());
    await waitFor(() => expect(undos()).toHaveLength(1));
    const save = within(panel()).getByRole("button", { name: "Save" });
    await waitFor(() => expect(save).toBeEnabled());
    await user.click(save);
    await waitFor(() => expect(editsOf(posted)).toHaveLength(1));
    const text = editsOf(posted)[0]!.ops[0]!.text!;
    expect(text).toContain("# Start\n\nOld words.\n");
    expect(text).toContain(":::\n\nGone soon.\n\nTerm\n: Its definition.\n\nAdded words.\n");
    expect(text).not.toContain("New words.");
    expect(text).not.toMatch(/Undo|data-mark/);
  });
});
