// @vitest-environment node
import { describe, expect, it } from "vitest";
import type { TreeBook, TreePageEntry } from "../../api/types";
import { treeNav } from "./nav";

const page = (id: string, path: string, title: string, book = "help"): TreePageEntry => ({ id, book, path, label: path, title });
const pages = [page("p1", "start.md", "Start"), page("p2", "usage/books.md", "Usage books"), page("p3", "stray.md", "Stray"), page("p4", "a.md", "Aaa"), page("px", "x.md", "Other book", "arch")];
const book = (nav: TreeBook["nav"]): TreeBook => ({ folder: "help", name: "help", title: "Help", label: "", nav, internalAreas: [], public: true });

describe("treeNav", () => {
  it("lists nav entries by page, headings without one, and the rest under other", () => {
    const { navs, other } = treeNav(book([{ page: "p1" }, { title: "Usage", children: [{ page: "p2", title: "Books!" }] }]), pages, new Map());
    expect(navs).toEqual([[
      { title: "Start", path: "start.md", items: [] },
      { title: "Usage", items: [{ title: "Books!", path: "usage/books.md", items: [] }] },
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
});
