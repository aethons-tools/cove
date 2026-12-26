// @vitest-environment node
import { describe, expect, it } from "vitest";
import type { BookRequest, BooksView } from "../../api/types";
import { draftFor, imagePath, ops, refusedAt, relative, resolveSrc, unsaved, type EditSession } from "./session";

const view = { model: "marks", project: "jam", commit: "", books: [], requests: [{ id: "COV-1", title: "One" }, { id: "COV-2", title: "Two" }, { id: "COV-3", title: "Three" }] } as BooksView;
const req = (id: string, config: string) => ({ id, config, files: [], findings: [], lifecycle: "draft", version: 1, title: "", moves: [] }) as BookRequest;
const loaded = new Map([
  ["COV-1", req("COV-1", "title: One\nafter: [COV-2]\n")],
  ["COV-2", req("COV-2", "title: Two\n")],
  ["COV-3", req("COV-3", "title: Three\n")],
]);
const page = "---\nid: p\n---\n# P\n\n:::mf-del{req=COV-1}\nOld.\n:::\n:::mf-ins{req=COV-1}\nOne's.\n:::\n\n" +
  ":::mf-del{req=COV-2}\nOlder.\n:::\n:::mf-ins{req=COV-2}\nTwo's.\n:::\n\n:::mf-del{req=COV-3}\nOther.\n:::\n:::mf-ins{req=COV-3}\nThree's.\n:::\n";

describe("an edit session", () => {
  it("loads a page with the request and its after applied, and marks against the page with only its after applied", () => {
    const d = draftFor(page, "COV-1", view, loaded)!;
    expect(d.front).toBe("---\nid: p\n---\n");
    expect(d.text).toContain("One's.");
    expect(d.text).toContain("Two's.");
    expect(d.text).toContain(":::mf-del{req=COV-3}\nOther.\n:::\n:::mf-ins{req=COV-3}\nThree's.\n:::"); // another open request's marks stay
    expect(d.base).toContain("Old.");
    expect(d.base).not.toContain("COV-1");
    expect(d.base).toContain("Two's.");
  });

  it("sends a page op for each page changed, with its front matter, and an add-file op for each image", () => {
    const s: EditSession = { id: "COV-1", version: 3, after: [], files: new Map([["help/images/a.png", { data: "AAAA", url: "blob:x" }]]), drafts: new Map([
      ["help/a.md", { front: "---\nid: a\n---\n", loaded: "# A\n", text: "# A\n\n![A](images/a.png)" }],
      ["help/b.md", { front: "", loaded: "# B\n", text: "# B\n" }],
    ]) };
    expect(ops(s)).toEqual([
      { op: "page", page: "help/a.md", text: "---\nid: a\n---\n# A\n\n![A](images/a.png)\n" },
      { op: "add-file", path: "help/images/a.png", data: "AAAA" },
    ]);
  });

  it("sends only the images some draft still links", () => {
    const file = { data: "AAAA", url: "blob:x" };
    const s: EditSession = { id: "COV-1", version: 3, after: [], drafts: new Map([
      ["help/start/a.md", { front: "", loaded: "# A\n", text: "# A\n\n![A](../images/a.png)\n\n![C][c]\n\n[c]: ../images/c.png\n" }],
      ["help/b.md", { front: "", loaded: "# B\n![B](images/b.png)\n", text: "# B\n" }],
    ]), files: new Map([["help/images/a.png", file], ["help/images/b.png", file], ["help/images/c.png", file]]) };
    // b.png was added to b.md, then deleted from it.
    expect(ops(s).filter((o) => o.op === "add-file").map((o) => o.path)).toEqual(["help/images/a.png", "help/images/c.png"]);
  });

  it("has nothing unsaved when the only image added was deleted from its page again", () => {
    const s: EditSession = { id: "COV-1", version: 3, after: [], drafts: new Map([
      ["help/b.md", { front: "", loaded: "# B\n", text: "# B\n" }],
    ]), files: new Map([["help/images/b.png", { data: "AAAA", url: "blob:x" }]]) };
    expect(unsaved(s)).toBe(false);
    s.drafts.get("help/b.md")!.text = "# B\n\n![B](images/b.png)\n";
    expect(unsaved(s)).toBe(true);
  });

  it("places a refusal on the page its op names, and on the mark it names", () => {
    const sent = [{ op: "page", page: "help/a.md" }, { op: "page", page: "help/b.md" }];
    expect(refusedAt("op 2 (page): it changes a block that holds COV-7's mark, and COV-7 isn't in COV-1's after: add COV-7 to after first", sent))
      .toEqual({ message: expect.any(String), page: "help/b.md", mark: { req: "COV-7" } });
    expect(refusedAt("op 1 (page): it changes a block that holds COV-2's change in a line: edit it with {op: change, page, find, text, in: COV-2}", sent))
      .toMatchObject({ mark: { req: "COV-2" } });
    expect(refusedAt("op 1 (page): it's in a table", sent)).toEqual({ message: "op 1 (page): it's in a table", page: "help/a.md" });
  });

  it("puts an added image under the book's images/, linked relative to the page", () => {
    expect(relative("usage/jam", "images/x.png")).toBe("../../images/x.png");
    expect(relative(".", "images/x.png")).toBe("images/x.png");
    expect(imagePath("help", "start/a.md", "My Shot.PNG", (p) => p === "help/images/my-shot.png"))
      .toEqual({ path: "help/images/my-shot-2.png", src: "../images/my-shot-2.png" });
    expect(resolveSrc("start/a.md", "../images/x.png")).toBe("images/x.png");
    expect(resolveSrc("start/a.md", "https://example.com/x.png")).toBeUndefined();
  });
});
