import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { createMemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";
import type { TreeNode, TreePage } from "../api/tree";
import type { PublicBookExport } from "../api/types";
import { server } from "../test/server";
import { ManualApp, manualRoutes } from "./ManualApp";

const text = (t: string): TreeNode => ({ type: "text", text: t });
const doc = (...content: TreeNode[]): TreeNode => ({ type: "doc", content });
const h1 = (id: string, t: string): TreeNode => ({ type: "heading", attrs: { id, level: 1 }, content: [text(t)] });
const link = (href: string): TreeNode => ({ type: "title_link", attrs: { href, fragment: null, title: null } });

const p1: TreePage = { id: "p1", book: "help", path: "start.md", label: "help/start", title: "Welcome", doc: doc(h1("n1", "Welcome")) };
const p2: TreePage = {
  id: "p2", book: "help", path: "projects/change-a-book.md", label: "help/projects/change-a-book", title: "Change a book",
  doc: doc(
    h1("n1", "Change a book"),
    { type: "paragraph", attrs: { id: "n2" }, content: [link("page:p1#n2"), text(" and "), link("page:p404")] },
    { type: "image", attrs: { id: "n3", src: "images/a.png", alt: "A shot", title: "" } },
    { type: "paragraph", attrs: { id: "n4" }, content: [{ type: "text", text: "a file", marks: [{ type: "link", attrs: { href: "../attachments/x.html", title: null } }] }] },
    { type: "image", attrs: { id: "n5", src: "attachments/a b#c?.pdf", alt: "odd", title: "" } },
  ),
};
const book: PublicBookExport = {
  book: { folder: "help", name: "help", title: "Help", label: "help", nav: [{ page: "p1" }, { page: "p2" }], internalAreas: [], public: true },
  pages: [p1, p2],
  files: {},
};

const open = (path: string) => {
  server.use(http.get("/app/manual/book.json", () => HttpResponse.json(book)));
  const router = createMemoryRouter(manualRoutes, { basename: "/app/manual/", initialEntries: [`/app/manual${path}`] });
  render(
    <MantineProvider env="test">
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ManualApp router={router} />
      </QueryClientProvider>
    </MantineProvider>,
  );
  return router;
};

describe("ManualApp", () => {
  it("shows the start page and the nav", async () => {
    open("/");
    expect(await screen.findByRole("heading", { name: "Welcome", level: 1 })).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Pages" });
    expect(within(nav).getByRole("link", { name: "Welcome" })).toBeInTheDocument();
    expect(within(nav).getByRole("link", { name: "Change a book" })).toBeInTheDocument();
    expect(within(nav).getByRole("link", { name: "Change a book" })).toHaveAttribute("href", "/app/manual/projects/change-a-book");
    expect(document.title).toBe("Welcome · Help");
  });

  it("opens a page by its path", async () => {
    open("/projects/change-a-book");
    expect(await screen.findByRole("heading", { name: "Change a book", level: 1 })).toBeInTheDocument();
    expect(document.title).toBe("Change a book · Help");
  });

  it("links to another page of the manual at its node", async () => {
    open("/projects/change-a-book");
    await screen.findByRole("heading", { name: "Change a book", level: 1 });
    expect(document.querySelector("article.book-doc a")?.getAttribute("href")).toBe("/app/manual/#n2");
  });

  it("shows a link to a page left out of the export as broken", async () => {
    open("/projects/change-a-book");
    await screen.findByRole("heading", { name: "Change a book", level: 1 });
    expect(document.querySelector("span.broken-link")?.textContent).toBe("page:p404");
  });

  it("loads images from the manual's files", async () => {
    open("/projects/change-a-book");
    await screen.findByRole("heading", { name: "Change a book", level: 1 });
    expect(document.querySelector("img")?.getAttribute("src")).toBe("/app/manual/files/images/a.png");
  });

  it("links a file relative to the page's folder, and encodes file names", async () => {
    open("/projects/change-a-book");
    await screen.findByRole("heading", { name: "Change a book", level: 1 });
    const a = [...document.querySelectorAll("article a.book-download")];
    expect(a[0]?.getAttribute("href")).toBe("/app/manual/files/attachments/x.html");
    expect(a[1]?.getAttribute("href")).toBe("/app/manual/files/attachments/a%20b%23c%3F.pdf");
  });

  it("says when a page isn't there", async () => {
    open("/nope");
    expect(await screen.findByText("No such page in the manual.")).toBeInTheDocument();
  });
});
