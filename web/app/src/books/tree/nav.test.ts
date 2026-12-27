// @vitest-environment node
import { describe, expect, it } from "vitest";
import type { TreeBook, TreePageEntry } from "../../api/types";
import { liveNav, placeOf, requestNav, treeNav, withEntry } from "./nav";

const page = (id: string, path: string, title: string, book = "help"): TreePageEntry => ({ id, book, path, label: path, title });
const pages = [page("p1", "start.md", "Start"), page("p2", "usage/books.md", "Usage books"), page("p3", "stray.md", "Stray"), page("p4", "a.md", "Aaa"), page("px", "x.md", "Other book", "arch")];
const book = (nav: TreeBook["nav"]): TreeBook => ({ folder: "help", name: "help", title: "Help", label: "", nav, internalAreas: [], public: true });

describe("treeNav", () => {
  it("lists nav entries by page, headings without one, and the rest under other", () => {
    const { navs, other } = treeNav(book([{ page: "p1" }, { title: "Usage", children: [{ page: "p2", title: "Books!" }] }]), pages, new Map());
    expect(navs).toEqual([[
      { title: "Start", path: "start.md", items: [] },
      { title: "Usage", items: [{ title: "Books!", path: "usage/books.md", items: [] }], at: [1], folder: "usage" },
    ]]);
    expect(other).toEqual([{ title: "Aaa", path: "a.md", items: [] }, { title: "Stray", path: "stray.md", items: [] }]);
  });

  it("renders a url entry as an external link", () => {
    const { navs } = treeNav(book([{ url: "https://example.com", title: "Site" }, { url: "javascript:alert(1)", title: "Script" }]), [], new Map());
    expect(navs).toEqual([[{ title: "Site", url: "https://example.com", items: [] }, { title: "Script", items: [] }]]);
    expect(navs[0]![1]).not.toHaveProperty("url");
  });

  it("drops an entry for a page that isn't there and has no title", () => {
    expect(treeNav(book([{ page: "gone" }]), pages, new Map()).navs).toEqual([[]]);
  });

  it("marks added and removed pages", () => {
    const { navs, other } = treeNav(book([{ page: "p1" }]), pages, new Map([["p1", "old"], ["p3", "new"]]));
    expect(navs[0]![0]).toMatchObject({ path: "start.md", mark: "old" });
    expect(other.find((i) => i.path === "stray.md")).toMatchObject({ mark: "new" });
    expect(other.find((i) => i.path === "a.md")).not.toHaveProperty("mark");
  });

  it("gives each heading its place and folder, empty ones too", () => {
    const nav = book([
      { title: "Guides", children: [{ title: "Deep Dive", children: [] }, { page: "p1" }] },
      { title: "Empty Folder" },
      { title: "Named" },
      { page: "p2", children: [{ title: "Under a page" }] },
    ]);
    const { navs } = treeNav(nav, pages, new Map(), nav.nav, (place) => (place === "2" ? "my-name" : undefined));
    const [guides, empty, named, books] = navs[0]!;
    // A folder with a page is the page's folder; one without is its title's slug in its parent's.
    expect(guides).toMatchObject({ at: [0], folder: "", items: [{ title: "Deep Dive", items: [], at: [0, 0], folder: "deep-dive" }, { path: "start.md" }] });
    expect(empty).toEqual({ title: "Empty Folder", items: [], at: [1], folder: "empty-folder" });
    expect(named).toMatchObject({ at: [2], folder: "my-name" });
    expect(books).not.toHaveProperty("at");
    expect(books!.items[0]).toMatchObject({ at: [3, 0], folder: "under-a-page" });
  });

  it("draws the nav it is given", () => {
    const { navs } = treeNav(book([{ page: "p1" }]), pages, new Map(), [{ title: "New" }]);
    expect(navs).toEqual([[{ title: "New", items: [], at: [0], folder: "new" }]]);
  });
});

describe("withEntry", () => {
  const nav = [{ page: "p1" }, { title: "Usage", children: [{ title: "Deep" }] }];

  it("adds an entry at the top", () => {
    expect(withEntry(nav, [], { title: "More" })).toEqual([...nav, { title: "More" }]);
  });

  it("adds an entry last in a folder, and in a folder in it", () => {
    expect(withEntry(nav, [1], { page: "p9" })).toEqual([{ page: "p1" }, { title: "Usage", children: [{ title: "Deep" }, { page: "p9" }] }]);
    expect(withEntry(nav, [1, 0], { title: "Deeper" })).toEqual([{ page: "p1" }, { title: "Usage", children: [{ title: "Deep", children: [{ title: "Deeper" }] }] }]);
    expect(nav[1]).toEqual({ title: "Usage", children: [{ title: "Deep" }] });
  });
});

describe("requestNav", () => {
  it("is the book's last nav edit, if any", () => {
    const edits = [{ op: "nav", book: "help", nav: [{ page: "p1" }] }, { op: "nav", book: "arch", nav: [] }, { op: "nav", book: "help", nav: [{ title: "T" }], base: "b" }];
    expect(requestNav(edits, "help")).toEqual({ op: "nav", book: "help", nav: [{ title: "T" }], base: "b" });
    expect(requestNav([{ op: "add-page", book: "help" }], "help")).toBeUndefined();
  });
});

describe("liveNav", () => {
  it("takes out the entries of pages not live, their children in their place", () => {
    const nav = [{ page: "p1" }, { page: "gone", children: [{ page: "p2" }, { title: "T" }] }, { title: "Usage", children: [{ page: "gone" }] }];
    expect(liveNav(nav, (id) => id !== "gone")).toEqual([{ page: "p1" }, { page: "p2" }, { title: "T" }, { title: "Usage", children: [] }]);
  });
});

describe("placeOf", () => {
  it("finds an entry by identity", () => {
    const deep = { title: "Deep" };
    expect(placeOf([{ page: "p1" }, { title: "Usage", children: [{ page: "p2" }, deep] }], deep)).toEqual([1, 1]);
    expect(placeOf([{ title: "Deep" }], deep)).toBeUndefined();
  });
});
