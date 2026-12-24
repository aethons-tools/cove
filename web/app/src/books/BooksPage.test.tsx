import { describe, expect, it } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { boot, renderApp } from "../test/render";
import type { BookPage, BookRequest, BooksView, StatusView } from "../api/types";

const check = { ready: true, conflicts: [], stale: [], blockedBy: [], notAfter: [], deadLinks: [], errors: 0 };

const books: BooksView = {
  model: "marks",
  project: "jam", commit: "b86eb3b1",
  books: [
    {
      folder: "architecture", name: "architecture", title: "Architecture", label: "arch/",
      nav: [{ path: "nav.md", text: "* [Overview](index.md)\n* Usage\n  * [](usage/books.md)\n  * :mf-ins[[Views](usage/views.md)]{req=COV-9}\n* [Site](https://example.com/)\n* [Script](javascript:alert(1))\n" }],
      pages: [
        { path: "index.md", label: "arch/index", title: "Overview" },
        { path: "usage/books.md", label: "arch/usage/books", title: "Books" },
        { path: "usage/stray.md", label: "arch/usage/stray", title: "A stray page" },
      ],
    },
    { folder: "help", name: "jam", title: "Jam manual", label: "", nav: [{ path: "nav.md", text: "* [Welcome](index.md)\n" }], pages: [{ path: "index.md", label: "index", title: "Welcome" }] },
  ],
  requests: [{ id: "COV-9", title: "The Books view", state: check }],
};

const booksText = "---\nid: usage/books\n---\n# Books\n\n:::mf-del{req=COV-9}\nOld words.\n:::\n:::mf-ins{req=COV-9}\nNew words.\n:::\n\n" +
  "See [the overview](../index.md), [gone](nowhere.md), [the mockup](../attachments/mock.html), and ![A chart](../images/chart.svg).\n\n![A photo](../images/photo.png)\n";

const pages: Record<string, BookPage> = {
  "architecture/index.md": { book: "architecture", path: "index.md", label: "arch/index", title: "Overview", text: "# Overview\n\nThe start.\n", asIs: "# Overview\n\nThe start.\n", revisions: [], requests: [] },
  "architecture/usage/books.md": {
    book: "architecture", path: "usage/books.md", label: "arch/usage/books", title: "Books", text: booksText,
    asIs: booksText.replace(":::mf-del{req=COV-9}\n", "").replace("Old words.\n:::\n:::mf-ins{req=COV-9}\nNew words.\n:::\n", "Old words.\n"),
    revisions: [{ n: 1, commit: "aaaaaaaa11", at: "2026-12-01T10:00:00Z" }, { n: 2, commit: "bbbbbbbb22", at: "2026-12-20T10:00:00Z" }],
    requests: [{ id: "COV-9", title: "The Books view", state: check }],
  },
  "help/index.md": { book: "help", path: "index.md", label: "index", title: "Welcome", text: "# Welcome\n\nHello.\n", asIs: "# Welcome\n\nHello.\n", revisions: [], requests: [] },
};

const request: BookRequest = {
  id: "COV-9", title: "The Books view", state: check, lifecycle: "approved", version: 1, findings: [], moves: ["edit", "apply", "remove"],
  config: "title: The Books view\nchangelog: The Books view.\n",
  files: [{ path: "architecture/usage/views.md", text: "# Views\n\nAll new.\n" }],
};

const status = {
  project: "jam", mapMissing: false, fetched: "2026-12-21T10:00:00Z", outside: [], agents: [],
  map: {
    title: "Jam", links: [],
    districts: [{ id: "books", name: "Books & metafore", at: [0, 0], size: [4, 3], height: 1, outside: false, teams: [], pages: ["arch/usage/*"] }],
  },
  tickets: [{
    identifier: "COV-884", title: "The Books view", url: "", state: "In Progress", status: "progress", district: "books",
    pages: [{ label: "arch/usage/books", title: "Books", url: "" }], specUrl: "", changes: [], labels: ["page:arch/usage/books"], waitsOn: [], blockers: [],
  }],
} as unknown as StatusView;

function serve() {
  server.use(
    http.get("/app/user/api/rail", () => HttpResponse.json({ unreadTotal: 0, me: [], work: [], agents: [], history: [] })),
    http.get("/app/user/api/projects/jam/books", () => HttpResponse.json(books)),
    http.get("/app/user/api/projects/jam/books/requests/:id", ({ params }) => (params.id === "COV-9" ? HttpResponse.json(request) : HttpResponse.json({ error: "no" }, { status: 404 }))),
    http.get("/app/user/api/projects/jam/books/:book/pages/*", ({ params, request: r }) => {
      const path = new URL(r.url).pathname.split("/pages/")[1]!;
      const p = pages[`${String(params.book)}/${decodeURIComponent(path)}`];
      return p ? HttpResponse.json(p) : HttpResponse.json({ error: "no such page" }, { status: 404 });
    }),
    http.get("/app/user/api/projects/jam/status", () => HttpResponse.json(status)),
  );
}

const tabs = [...boot.tabs,
  { key: "status", label: "Status", href: "/app/user/p/jam/status", badge: 0, badgeRed: false, badgeTitle: "" },
  { key: "books", label: "Books", href: "/app/user/p/jam/books", badge: 0, badgeRed: false, badgeTitle: "" }];
const open = (path: string) => renderApp({ ...boot, tabs, projects: ["jam"] }, path);
const tree = () => screen.getByRole("navigation", { name: "Pages" });
const doc = () => document.querySelector("article.book-doc") as HTMLElement;

describe("the Books view", () => {
  it("opens the first book's start page, with its tree, and is the Books tab", async () => {
    serve();
    open("/app/user/p/jam/books");
    expect(await screen.findByText("The start.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Books" , current: "page" })).toHaveAttribute("href", "/app/user/p/jam/books");
    expect(screen.getByRole("link", { name: "Status" })).not.toHaveAttribute("aria-current");
    const t = tree();
    expect(within(t).getByRole("link", { name: "Overview" })).toHaveAttribute("aria-current", "page");
    // A nav entry with no text shows its page's title; a heading entry is text.
    expect(within(t).getByRole("link", { name: "Books" })).toHaveAttribute("href", "/app/user/p/jam/books/architecture/usage/books");
    expect(within(t).getByText("Usage")).toBeInTheDocument();
    // In Next, an insert's entry isn't there yet; a page no nav lists is under Other pages.
    expect(within(t).queryByText("Views")).toBeNull();
    expect(within(t).getByText("Other pages")).toBeInTheDocument();
    expect(within(t).getByRole("link", { name: "A stray page" })).toBeInTheDocument();
    // A web link stays; a URL that isn't http, https or mailto is its title alone.
    expect(within(t).getByRole("link", { name: "Site" })).toHaveAttribute("href", "https://example.com/");
    expect(within(t).getByText("Script").closest("a")).toBeNull();
  });

  it("opens a page at a malformed #fragment without failing", async () => {
    serve();
    open("/app/user/p/jam/books/architecture/index#%zz");
    expect(await screen.findByText("The start.")).toBeInTheDocument();
  });

  it("switches books, and opens a page from the tree", async () => {
    serve();
    const user = userEvent.setup();
    const { router } = open("/app/user/p/jam/books/architecture/index");
    await screen.findByText("The start.");
    await user.click(within(tree()).getByRole("link", { name: "Books" }));
    expect(await screen.findByText("Old words.")).toBeInTheDocument();
    expect(within(tree()).getByRole("link", { name: "Books" })).toHaveAttribute("aria-current", "page");
    await user.selectOptions(screen.getByRole("combobox", { name: "Book" }), "help");
    expect(await screen.findByText("Hello.")).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/app/user/p/jam/books/help");
  });

  it("renders links between pages as routes, a link to no page as broken text, and files as downloads", async () => {
    serve();
    open("/app/user/p/jam/books/architecture/usage/books");
    await screen.findByText("Old words.");
    expect(within(doc()).getByRole("link", { name: "the overview" })).toHaveAttribute("href", "/app/user/p/jam/books/architecture/index");
    const gone = within(doc()).getByText("gone");
    expect(gone.closest("a")).toBeNull();
    expect(gone).toHaveClass("broken-link");
    expect(gone).toHaveAttribute("title", "link to a page that isn't there: nowhere.md");
    const mock = within(doc()).getByRole("link", { name: "the mockup" });
    expect(mock).toHaveAttribute("href", "/app/user/api/projects/jam/books/architecture/files/attachments/mock.html");
    expect(mock).toHaveAttribute("download", "mock.html");
    // An SVG is a download too; a raster image loads from the books API.
    expect(within(doc()).getByRole("link", { name: "A chart" })).toHaveAttribute("download", "chart.svg");
    expect(within(doc()).getByRole("img", { name: "A photo" })).toHaveAttribute("src", "/app/user/api/projects/jam/books/architecture/files/images/photo.png");
  });

  it("shows Next as-is, and Goal with each request's changes marked, and the pages it adds", async () => {
    serve();
    const user = userEvent.setup();
    const { router } = open("/app/user/p/jam/books/architecture/usage/books");
    expect(await screen.findByText("Old words.")).toBeInTheDocument();
    expect(doc().querySelector(".overlay-changed, .overlay-new")).toBeNull();
    await user.click(screen.getByText("Goal"));
    const changed = await waitFor(() => {
      const el = doc().querySelector("div.overlay-changed");
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    expect(changed).toHaveAttribute("data-req", "COV-9");
    expect(within(changed).getByText("COV-9: The Books view")).toBeInTheDocument();
    expect(within(changed).getByText("New words.").closest("ins")).not.toBeNull();
    expect(screen.queryByText("Old words.")).toBeNull();
    expect(router.state.location.search).toBe("?v=goal");
    // The page the request adds shows in the tree, in its place, marked new, and all in green.
    const views = within(tree()).getByRole("link", { name: "Views" });
    expect(views.closest("li")).toHaveClass("mark-new");
    await user.click(views);
    expect(await screen.findByText("All new.")).toBeInTheDocument();
    expect(screen.getByText("All new.").closest("div.overlay-new")).not.toBeNull();
    expect(router.state.location.pathname + router.state.location.search).toBe("/app/user/p/jam/books/architecture/usage/views?v=goal");
    await user.click(screen.getByText("Next"));
    await waitFor(() => expect(screen.queryByText("All new.")).toBeNull());
  });

  it("applies one request from the picker", async () => {
    serve();
    const user = userEvent.setup();
    const { router } = open("/app/user/p/jam/books/architecture/usage/books");
    await screen.findByText("Old words.");
    await user.selectOptions(screen.getByRole("combobox", { name: "Spec" }), "COV-9");
    expect(await screen.findByText("New words.")).toBeInTheDocument();
    expect(router.state.location.search).toBe("?v=COV-9");
  });

  it("shows the page's label, district, tickets, requests, and revisions", async () => {
    serve();
    open("/app/user/p/jam/books/architecture/usage/books");
    const panel = await screen.findByRole("complementary", { name: "Page" });
    expect(within(panel).getByText("arch/usage/books")).toBeInTheDocument();
    expect(await within(panel).findByRole("link", { name: "Books & metafore" })).toHaveAttribute("href", "/app/user/p/jam/status?district=books");
    expect(within(panel).getByRole("link", { name: "COV-884" })).toHaveAttribute("href", "/app/user/p/jam/status?ticket=COV-884");
    expect(within(panel).getByRole("link", { name: "COV-9" })).toHaveAttribute("href", "/app/user/p/jam/books/architecture/usage/books?v=COV-9");
    expect(within(panel).getByText("ready")).toBeInTheDocument();
    const revs = within(panel).getAllByText(/^(aaaaaaaa|bbbbbbbb)$/).map((e) => e.textContent);
    expect(revs).toEqual(["bbbbbbbb", "aaaaaaaa"]);
  });

  it("says so when the project has no books, and is not found for a book it doesn't have", async () => {
    serve();
    server.use(http.get("/app/user/api/projects/jam/books", () => HttpResponse.json({ ...books, books: [], requests: [] })));
    const { unmount } = open("/app/user/p/jam/books");
    expect(await screen.findByText(/no books in Jam yet/)).toBeInTheDocument();
    unmount();
    serve();
    open("/app/user/p/jam/books/nope/index");
    expect(await screen.findByText("Nothing here.")).toBeInTheDocument();
  });
});
