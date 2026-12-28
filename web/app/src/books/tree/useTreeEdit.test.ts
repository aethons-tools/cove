// @vitest-environment node
import { describe, expect, it } from "vitest";
import type { TreeNode, TreePage } from "../../api/tree";
import { newPath, newTreeSession, saveBody, treeImagePath, type TreeDraft, type TreeSession } from "./useTreeEdit";

const para = (id: string, t: string): TreeNode => ({ type: "paragraph", attrs: { id }, content: [{ type: "text", text: t }] });
const doc = (...content: TreeNode[]): TreeNode => ({ type: "doc", content });
const page = (id: string, d: TreeNode): TreePage => ({ id, book: "help", path: `${id}.md`, label: id, title: id, doc: d });
const draft = (id: string, loaded: TreeNode, now = loaded): TreeDraft => ({ page: page(id, loaded), loaded, doc: now });
const session = (...drafts: [string, TreeDraft][]): TreeSession => ({
  ...newTreeSession({ id: "COV-1", version: 3, after: [] } as never), drafts: new Map(drafts),
});
const image = (src: string): TreeNode => ({ type: "image", attrs: { id: "n9", src, alt: null, title: null } });

describe("saveBody", () => {
  it("sends only the pages that changed", () => {
    const a = doc(para("n1", "One"));
    const b = doc(para("n2", "Two"));
    const s = session(["p1", draft("p1", a)], ["p2", draft("p2", b, doc(para("n2", "Two!")))]);
    expect(saveBody(s)).toEqual({ version: 3, ops: [], pages: [{ ...page("p2", b), doc: doc(para("n2", "Two!")) }] });
  });

  it("sends an added image only while a page still shows it", () => {
    const shown = doc(para("n1", "One"), image("images/a.png"));
    const s = session(["p1", draft("p1", doc(para("n1", "One")), shown)]);
    s.files.set("help/images/a.png", { data: "QQ==", url: "blob:a" });
    s.files.set("help/images/b.png", { data: "Qg==", url: "blob:b" });
    expect(saveBody(s)?.edits).toEqual([{ op: "add-file", path: "help/images/a.png", data: "QQ==" }]);
  });

  it("sends nothing when nothing changed", () => {
    const s = session(["p1", draft("p1", doc(para("n1", "One")))]);
    s.files.set("help/images/a.png", { data: "QQ==", url: "blob:a" });
    expect(saveBody(s)).toBeUndefined();
  });

  it("sends a kept page even when unchanged", () => {
    const a = doc(para("n1", "One"));
    const s = session(["p2", draft("p2", a)]);
    s.keep.add("p2");
    expect(saveBody(s)).toEqual({ version: 3, ops: [], pages: [page("p2", a)] });
  });
});

describe("treeImagePath", () => {
  it("makes the name safe and keeps it apart from those taken", () => {
    expect(treeImagePath("help", "My Shot.PNG", () => false)).toEqual({ path: "help/images/my-shot.png", src: "images/my-shot.png" });
    const taken = new Set(["help/images/a.png", "help/images/a-2.png"]);
    expect(treeImagePath("help", "a.png", (p) => taken.has(p)).src).toBe("images/a-3.png");
    expect(treeImagePath("help", "...", () => false).src).toBe("images/image.png");
  });
});

describe("newPath", () => {
  it("is the title's slug in the folder, with .md for a page", () => {
    expect(newPath("usage", "How to: Bake", ".md", () => false)).toBe("usage/how-to-bake.md");
    expect(newPath("", "Intro", ".md", () => false)).toBe("intro.md");
    expect(newPath("usage", "Deep", "", () => false)).toBe("usage/deep");
  });
  it("adds -2, -3 and so on while the path is taken", () => {
    const taken = new Set(["usage/books.md", "usage/books-2.md"]);
    expect(newPath("usage", "Books", ".md", (p) => taken.has(p))).toBe("usage/books-3.md");
    expect(newPath("", "Usage", "", (p) => p === "usage")).toBe("usage-2");
  });
  it("falls back for a title with no slug", () => {
    expect(newPath("", "!!", ".md", () => false)).toBe("page.md");
    expect(newPath("a", "…", "", () => false)).toBe("a/folder");
  });
});
