import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryRouter, RouterProvider } from "react-router";
import { boot } from "../test/render";
import { BootContext } from "../BootContext";
import { theme } from "../theme";
import { treeView } from "../books/tree/fixtures";
import { serveTree } from "../books/tree/serve";
import { BookPane, type BookPaneProps } from "./BookPane";

// draw shows a BookPane alone, as the Work tab's books pane does, on a route
// of its own.
const draw = (props: BookPaneProps) => {
  const router = createMemoryRouter([{ path: "*", element: <BookPane {...props} /> }], { initialEntries: ["/app/user/work/COV-1"] });
  render(
    <MantineProvider theme={theme} env="test">
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <BootContext.Provider value={boot}>
          <RouterProvider router={router} />
        </BootContext.Provider>
      </QueryClientProvider>
    </MantineProvider>,
  );
  return router;
};
const tree = () => screen.getByRole("navigation", { name: "Pages" });
const doc = () => document.querySelector("article.book-doc") as HTMLElement;

afterEach(() => localStorage.clear());

describe("the book pane", () => {
  it("draws a spec's version at a page, and Edit works in it, without the route", async () => {
    serveTree();
    const user = userEvent.setup();
    const router = draw({ project: "jam", page: "p2", spec: "COV-1" });
    await waitFor(() => expect(doc().querySelector("ins.change-chg")).toHaveTextContent("New words."));
    const panel = within(screen.getByRole("complementary", { name: "Spec" }));
    expect(await panel.findByRole("button", { name: "Edit" })).toBeEnabled();
    expect(screen.queryByRole("combobox", { name: "Spec" })).toBeNull();
    expect(screen.queryByRole("complementary", { name: "Page details" })).toBeNull();
    expect(screen.getByRole("link", { name: "Open in Books" })).toHaveAttribute("href", "/app/user/p/jam/books/help/p2/start?v=COV-1");
    await user.click(within(tree()).getByRole("link", { name: "Books" }));
    expect(await screen.findByText("About books.")).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/app/user/work/COV-1");
    expect(screen.getByRole("link", { name: "Open in Books" })).toHaveAttribute("href", "/app/user/p/jam/books/help/p3/books?v=COV-1");
    await user.click(await within(screen.getByRole("complementary", { name: "Spec" })).findByRole("button", { name: "Edit" }));
    expect(await screen.findByRole("button", { name: "Save" })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/app/user/work/COV-1");
  });

  it("lists only the pages the spec changes with affectedOnly, or the pages given", async () => {
    serveTree();
    draw({ project: "jam", page: "p2", spec: "COV-1", affectedOnly: true });
    await screen.findByText("New words.");
    expect(within(tree()).getAllByRole("link").map((a) => a.textContent)).toEqual(["Start", "New page"]);
  });

  it("says so with affectedOnly for a spec that changes no page", async () => {
    const view = structuredClone(treeView);
    view.requests[0]!.changes = [];
    view.requests[0]!.added = [];
    serveTree({ view });
    draw({ project: "jam", spec: "COV-1", affectedOnly: true });
    expect(await screen.findByText("This spec changes no pages yet.")).toBeInTheDocument();
    expect(within(tree()).queryAllByRole("link")).toEqual([]);
    expect(screen.queryByText("Nothing here.")).toBeNull();
  });

  it("opens the book of the first page affectedOnly lists, given no book", async () => {
    const view = structuredClone(treeView);
    view.requests[0]!.changes = [{ page: "p4", node: "n1", kind: "changed", line: "architecture/index.md: reworded a paragraph" }];
    view.requests[0]!.added = [];
    serveTree({ view });
    draw({ project: "jam", spec: "COV-1", affectedOnly: true });
    await waitFor(() => expect(within(tree()).getAllByRole("link").map((a) => a.textContent)).toEqual(["Overview"]));
    expect(screen.queryByText("This spec changes no pages yet.")).toBeNull();
  });

  it("says so with an empty list given to affectedOnly", async () => {
    serveTree();
    draw({ project: "jam", book: "", affectedOnly: [] });
    expect(await screen.findByText("No pages to show.")).toBeInTheDocument();
  });

  it("lists the pages given to affectedOnly, for a unit with no open spec", async () => {
    serveTree();
    draw({ project: "jam", page: "p3", affectedOnly: ["p3"] });
    await screen.findByText("About books.");
    expect(within(tree()).getAllByRole("link").map((a) => a.textContent)).toEqual(["Books"]);
    expect(within(tree()).getByText("Usage")).toBeInTheDocument();
  });

  it("draws the piece part names, where its props hold it, and moves by go", async () => {
    serveTree();
    const user = userEvent.setup();
    const gone: string[] = [];
    const go = (to: string) => void gone.push(to);
    draw({ project: "jam", book: "help", page: "p2/start", part: "toc", go });
    await user.click(within(await screen.findByRole("navigation", { name: "Pages" })).getByRole("link", { name: "Books" }));
    expect(gone).toEqual(["/app/user/p/jam/books/help/p3/books"]);
    expect(screen.queryByText("Old words.")).toBeNull();
    cleanup();
    draw({ project: "jam", book: "help", page: "p2/start", spec: "goal", part: "page", go });
    expect(await screen.findByText("New words.")).toBeInTheDocument();
    expect(screen.queryByRole("navigation", { name: "Pages" })).toBeNull();
    expect(screen.queryByRole("complementary", { name: "Page details" })).toBeNull();
    cleanup();
    const items: string[] = [];
    draw({ project: "jam", book: "help", page: "p2/start", part: "details", go, onItem: (k) => void items.push(k) });
    const d = within(await screen.findByRole("complementary", { name: "Page details" }));
    await user.click(within(d.getByRole("list", { name: "Open specs" })).getByRole("button", { name: "COV-1" }));
    expect(items).toEqual(["COV-1"]);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByText("Old words.")).toBeNull();
  });
});
