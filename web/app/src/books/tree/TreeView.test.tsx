import { describe, expect, it } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../../test/server";
import { boot, renderApp } from "../../test/render";
import { serveTree, treeView } from "./fixtures";

const tabs = [...boot.tabs, { key: "books", label: "Books", href: "/app/user/p/jam/books", badge: 0, badgeRed: false, badgeTitle: "" }];
const open = (path: string) => renderApp({ ...boot, tabs, projects: ["jam"] }, path);
const tree = () => screen.getByRole("navigation", { name: "Pages" });
const doc = () => document.querySelector("article.book-doc") as HTMLElement;

describe("the Books view on a tree project", () => {
  it("shows the as-is page on Next", async () => {
    serveTree();
    open("/app/user/p/jam/books");
    expect(await screen.findByText("Old words.")).toBeInTheDocument();
    expect(doc().querySelector(".change-new, ins, del")).toBeNull();
    expect(within(tree()).getByRole("link", { name: "Start" })).toHaveAttribute("aria-current", "page");
    expect(within(tree()).getByRole("link", { name: "Books" })).toHaveAttribute("href", "/app/user/p/jam/books/help/usage/books");
    const panel = screen.getByRole("complementary", { name: "Page" });
    expect(within(panel).getByText("start")).toBeInTheDocument();
    expect(within(panel).getByRole("link", { name: "COV-1" })).toHaveAttribute("href", "/app/user/p/jam/books/help/start?v=COV-1");
    expect(within(panel).queryByText("Revisions")).toBeNull();
  });

  it("shows a request's overlay with its marks", async () => {
    serveTree();
    open("/app/user/p/jam/books/help/start?v=COV-1");
    const ins = await waitFor(() => {
      const el = doc().querySelector("ins.change-ins");
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    expect(ins).toHaveTextContent("New words.");
    expect(doc().querySelector("tr.change-new")).not.toBeNull();
    expect(screen.getByRole("complementary", { name: "Spec" })).toHaveTextContent("Say more");
  });

  it("shows the overlay on Goal", async () => {
    serveTree();
    const user = userEvent.setup();
    const { router } = open("/app/user/p/jam/books/help/start");
    await screen.findByText("Old words.");
    await user.click(screen.getByText("Goal"));
    await waitFor(() => expect(doc().querySelector("ins.change-ins")).not.toBeNull());
    expect(router.state.location.search).toBe("?v=goal");
  });

  it("lists the page a request adds, marked new, and opens it", async () => {
    serveTree();
    const user = userEvent.setup();
    const { router } = open("/app/user/p/jam/books/help/start?v=COV-1");
    await screen.findByText("New words.");
    const link = within(tree()).getByRole("link", { name: "New page" });
    expect(link.closest("li")).toHaveClass("mark-new");
    await user.click(link);
    expect(await screen.findByText("All new.")).toBeInTheDocument();
    expect(doc()).toHaveClass("change-new");
    expect(router.state.location.pathname + router.state.location.search).toBe("/app/user/p/jam/books/help/new?v=COV-1");
  });

  it("is not found for a page the version doesn't have", async () => {
    serveTree();
    open("/app/user/p/jam/books/help/new");
    expect(await screen.findByText("Nothing here.")).toBeInTheDocument();
  });

  it("opens a page by id and rewrites the URL to its path", async () => {
    serveTree();
    const { router } = open("/app/user/p/jam/books/-/p2?v=COV-1#n9");
    await screen.findByText("New words.");
    expect(router.state.location.pathname).toBe("/app/user/p/jam/books/help/start");
    expect(router.state.location.search).toBe("?v=COV-1");
    expect(router.state.location.hash).toBe("#n9");
  });

  it("opens a page a request adds by id, and is not found for an unknown id", async () => {
    serveTree();
    const { router, unmount } = open("/app/user/p/jam/books/-/p9?v=COV-1");
    await screen.findByText("All new.");
    expect(router.state.location.pathname).toBe("/app/user/p/jam/books/help/new");
    unmount();
    open("/app/user/p/jam/books/-/nope");
    expect(await screen.findByText("Nothing here.")).toBeInTheDocument();
  });

  it("says so when the project has no books, without book_import", async () => {
    serveTree();
    server.use(http.get("/app/user/api/projects/jam/books", () => HttpResponse.json({ ...treeView, books: [], pages: [], requests: [] })));
    open("/app/user/p/jam/books");
    expect(await screen.findByText("This project has no books in Jam yet.")).toBeInTheDocument();
  });
});
