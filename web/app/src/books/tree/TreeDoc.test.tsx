import { MantineProvider } from "@mantine/core";
import { fireEvent, render } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { describe, expect, it, vi } from "vitest";
import type { TreeNode, TreePage } from "../../api/tree";
import fixtureJSON from "./testdata/every-node.json";
import { TreeDoc, type TreeChangeAt, type TreeContext } from "./TreeDoc";

const fixture = fixtureJSON as unknown as TreePage;

const context = (over: Partial<TreeContext> = {}): TreeContext => ({
  pageHref: (page, node) => `/app/user/p/jam/books/help/a${node ? `#${node}` : ""}` + (page === "" ? "" : ""),
  pageTitle: (page) => (page === "p1" ? "Start" : undefined),
  fileUrl: (src) => `/files/${src}`,
  titles: new Map([["COV-1", "Say more"]]),
  ...over,
});

const draw = (page: TreePage, ctx = context(), hash = "") =>
  render(
    <MantineProvider env="test">
      <MemoryRouter initialEntries={[`/app/user/p/jam/books/help/a${hash}`]}><TreeDoc page={page} context={ctx} /></MemoryRouter>
    </MantineProvider>,
  );

const page = (...content: TreeNode[]): TreePage => ({ ...fixture, doc: { type: "doc", content } });
const text = (t: string, ...marks: { type: string; attrs?: Record<string, unknown> }[]): TreeNode => ({ type: "text", text: t, marks: marks.length ? marks : undefined });
const para = (id: string, ...content: TreeNode[]): TreeNode => ({ type: "paragraph", attrs: { id }, content });

describe("TreeDoc", () => {
  it("renders every node type of the Go fixture", () => {
    const { container } = draw(fixture);
    const q = (s: string) => container.querySelector(s);
    expect(q("article.book-doc h1")?.textContent).toBe("Every node");
    expect(q("ol[start='3']")).not.toBeNull();
    expect(q("input[type=checkbox][checked]")).not.toBeNull();
    expect(container.querySelectorAll("input[type=checkbox]")).toHaveLength(2);
    expect(q("input[type=checkbox]")?.hasAttribute("disabled")).toBe(true);
    expect(q("table > tbody > tr > th")).not.toBeNull();
    expect(q("td[style*='text-align']")).not.toBeNull();
    expect(container.querySelector("[data-node='n17'] code[data-lang='go']")?.textContent).toBe("package main");
    expect(q(".note")).not.toBeNull();
    expect(q("div.internal")).not.toBeNull();
    expect(q("dl dt")).not.toBeNull();
    expect(q("hr")).not.toBeNull();
    expect(q("blockquote")).not.toBeNull();
    expect(q("div.footnote#fn-1")).not.toBeNull();
    expect(q("pre.book-raw")?.textContent).toBe("<!-- a raw html comment -->");
    expect(q("figure img[src='/files/img/shot.png'][alt='A screenshot']")).not.toBeNull();
    expect(q("sup a[href='#fn-1']")).not.toBeNull();
    expect(q("br")).not.toBeNull();
    expect(q("em")?.textContent).toBe("em");
    expect(q("strong")).not.toBeNull();
    expect(q("s")?.textContent).toBe("strike");
    expect(q("span.internal")?.textContent).toBe("internal words");
    expect(q("span[data-directive='c']")?.textContent).toBe("a directive");
    expect(q("a[href='https://example.com'][target=_blank]")?.textContent).toBe("URL link");
    expect(container.querySelector("article")?.textContent).toContain("<name>");
    expect(container.querySelector("script")).toBeNull();
    expect(q("pre.book-raw script, pre.book-raw name")).toBeNull();
  });

  it("nests marks outermost-first by schema rank", () => {
    const { container } = draw(page(para("n2", text("x", { type: "link", attrs: { href: "https://x", fragment: null, title: null } }, { type: "strong" }))));
    const a = container.querySelector("a")!;
    expect(a.parentElement?.tagName).toBe("STRONG");
  });

  it("gives pointable blocks data-node and headings their id", () => {
    const { container } = draw(fixture);
    expect(document.getElementById("n2")?.tagName).toBe("H1");
    expect(container.querySelector("tr[data-node='nz']")).not.toBeNull();
    expect(container.querySelector("td[data-node]")).toBeNull();
    expect(container.querySelector("li[data-node='nd']")).not.toBeNull();
    expect(container.querySelector("[data-node='ne']")).toBeNull(); // the first paragraph of a list item
    expect(container.querySelector("[data-node='n3']")?.tagName).toBe("P");
  });

  it("renders a book link to its route with its node", () => {
    const { container } = draw(page(para("n2", text("go", { type: "link", attrs: { href: "page:p1#n4", fragment: null, title: null } }))));
    expect(container.querySelector("a")?.getAttribute("href")).toBe("/app/user/p/jam/books/help/a#n4");
  });

  it("appends a fragment that matched no heading to the route", () => {
    const { container } = draw(fixture);
    expect([...container.querySelectorAll("a")].some((a) => a.getAttribute("href")?.endsWith("/a#gone"))).toBe(true);
  });

  it("renders a link to an unknown page as a broken link", () => {
    const { container } = draw(page(para("n2", text("lost", { type: "link", attrs: { href: "page:zz", fragment: null, title: null } }))), context({ pageHref: () => undefined }));
    expect(container.querySelector("span.broken-link")?.textContent).toBe("lost");
    expect(container.querySelector("a")).toBeNull();
  });

  it("renders a javascript: URL as text", () => {
    const { container } = draw(page(para("n2", text("click", { type: "link", attrs: { href: "javascript:alert(1)", fragment: null, title: null } }))));
    expect(container.querySelector("a")).toBeNull();
    expect(container.querySelector("article")?.textContent).toBe("click");
  });

  it("gives a diagram its alt text", () => {
    const { container } = draw(fixture);
    expect(container.querySelector("[aria-label='A flow']")).not.toBeNull();
    expect(container.querySelector("[alt='Diagram']")).toBeNull();
    expect(container.querySelector("[aria-label='Diagram']")).toBeNull();
  });

  it("links an svg image as a download", () => {
    const { container } = draw(page({ type: "image", attrs: { id: "n2", src: "img/a.svg", alt: "Flow", title: null } }));
    expect(container.querySelector("img")).toBeNull();
    const a = container.querySelector("a.book-download");
    expect(a?.getAttribute("href")).toBe("/files/img/a.svg");
    expect(a?.textContent).toBe("Flow");
  });

  it("renders a title link with the target page's title", () => {
    const tl = (href: string): TreeNode => ({ type: "title_link", attrs: { href, fragment: null, title: null } });
    const { container, unmount } = draw(page(para("n2", tl("page:p1"))));
    expect(container.querySelector("a")?.textContent).toBe("Start");
    unmount();
    const r = draw(page(para("n2", tl("page:p1"))), context({ pageHref: () => undefined }));
    expect(r.container.querySelector("span.broken-link")?.textContent).toBe("page:p1");
    expect(r.container.querySelector("a")).toBeNull();
    r.unmount();
    const d = draw(page(para("n2", tl("old.md"))));
    expect(d.container.querySelector("span.broken-link")?.textContent).toBe("old.md");
    expect(d.container.querySelector("a")).toBeNull();
    d.unmount();
    const u = draw(page(para("n2", tl("https://example.com/"))));
    expect(u.container.querySelector("article")?.textContent).toBe("https://example.com/");
    expect(u.container.querySelector(".broken-link")).toBeNull();
  });

  it("shows a soft break as a space", () => {
    const { container } = draw(page(para("n2", text("a\nb"))));
    expect(container.querySelector("p")?.textContent).toBe("a\nb");
    expect(container.querySelector("br")).toBeNull();
    expect(container.querySelector("article")?.style.whiteSpace).toBe("normal");
  });

  const changes = () => page(
    { type: "paragraph", attrs: { id: "n2", change: "new", req: "COV-1" }, content: [text("a")] },
    { type: "paragraph", attrs: { id: "n3", change: "changed", req: "COV-1" }, content: [text("b", { type: "ins", attrs: { req: "COV-1" } }), text(" "), text("c", { type: "del", attrs: { req: "COV-1" } }), text("d", { type: "ins", attrs: { req: "COV-1" } }, { type: "em" })] },
    { type: "table", attrs: { id: "n4" }, content: [{ type: "table_row", attrs: { id: "n5", change: "old", req: "COV-1" }, content: [{ type: "table_cell", attrs: { id: "n6", align: null }, content: [text("x")] }] }] },
  );

  it("draws a request's changes as the page will read", () => {
    const { container } = draw(changes());
    const p = container.querySelector("p.change-new[data-req='COV-1']");
    expect(p?.getAttribute("title")).toBe("Say more");
    // b replaces nothing: new, green; d replaces c: changed, orange; c is gone.
    expect(container.querySelector("ins.change-ins[data-req='COV-1']")?.textContent).toBe("b");
    expect(container.querySelector("ins.change-chg > em")?.textContent).toBe("d");
    expect(container.querySelector("del")).toBeNull();
    expect(container.querySelector("[data-node='n3']")?.textContent).toBe("b d");
    expect(container.querySelector("p[data-node='n3']")?.className).toBe("");
    // The removed row is only a place for its mark.
    const row = container.querySelector("tr.change-gone[data-change='delete']");
    expect(row?.getAttribute("data-change-node")).toBe("n5");
    expect(row?.textContent).toBe("");
  });

  it("marks each change in the gutter, each icon a button", () => {
    const { container } = draw(changes());
    const marks = [...container.querySelectorAll(".book-gutter-mark")].map((m) => m.className.replace("book-gutter-mark ", ""));
    expect(marks).toEqual(["gutter-insert", "gutter-change", "gutter-delete"]);
    expect(container.querySelector(".gutter-insert button")?.getAttribute("aria-label")).toBe("Insertion: show the diff");
    expect(container.querySelector(".gutter-change button")?.getAttribute("aria-label")).toBe("Change: show the diff");
    expect(container.querySelector(".gutter-delete button")?.getAttribute("aria-label")).toBe("Deletion: show the diff");
  });

  it("opens a change's diff in a floating window, with its actions", () => {
    const actions = vi.fn((at: TreeChangeAt) => <button type="button" onClick={at.close}>Revert</button>);
    const { container, getByRole } = render(
      <MantineProvider env="test">
        <MemoryRouter><TreeDoc page={changes()} context={context()} actions={actions} /></MemoryRouter>
      </MantineProvider>,
    );
    fireEvent.click(container.querySelector(".gutter-change button")!);
    const win = getByRole("dialog", { name: "Changed paragraph · Say more" });
    expect(win.querySelector("del.change-del")?.textContent).toBe("c");
    expect(win.querySelector("ins.change-ins > em")?.textContent).toBe("d");
    expect(actions).toHaveBeenCalledWith(expect.objectContaining({ req: "COV-1", node: "n3" }));
    fireEvent.click(container.querySelector(".gutter-delete button")!);
    const del = getByRole("dialog", { name: "Removed row · Say more" });
    expect(del.querySelector("table tr.change-old")?.textContent).toBe("x");
    fireEvent.click(win.querySelector("button:not(.x)")!);
    expect(container.querySelectorAll("[role=dialog]")).toHaveLength(1);
    fireEvent.click(del.querySelector("button.x")!);
    expect(container.querySelectorAll("[role=dialog]")).toHaveLength(0);
    fireEvent.click(container.querySelector(".gutter-insert button")!);
    expect(getByRole("dialog", { name: "Added paragraph · Say more" }).querySelector("p.change-new")?.textContent).toBe("a");
    expect(actions).toHaveBeenLastCalledWith(expect.objectContaining({ req: "COV-1", node: "n2" }));
  });

  it("draws a page with no changes without a gutter", () => {
    const { container } = draw(page(para("n2", text("a"))));
    expect(container.querySelector(".book-gutter")).toBeNull();
  });

  it("marks a page the request adds", () => {
    const p = page(para("n2", text("a")));
    p.doc.attrs = { change: "new", req: "COV-1" };
    const { container } = draw(p);
    expect(container.querySelector("article.change-new[data-change='insert']")).not.toBeNull();
    expect(container.querySelectorAll(".gutter-insert")).toHaveLength(1);
    expect(container.querySelector(".gutter-insert button")).toBeNull();
  });

  it("shows a page the request removes whole, struck through", () => {
    // The books API marks a removed page on its doc only.
    const p = page(para("n2", text("a")));
    p.doc.attrs = { change: "old", req: "COV-1" };
    const { container } = draw(p);
    expect(container.querySelector("article.book-doc.change-old[data-req='COV-1']")?.textContent).toBe("a");
    expect(container.querySelector(".book-gutter")).toBeNull();
  });

  it("draws a changed code block as it will read, and its diff", () => {
    const code: TreeNode = { type: "code_block", attrs: { id: "n2", language: "go", change: "changed", req: "COV-1" },
      content: [text("x := "), text("foo()", { type: "del", attrs: { req: "COV-1" } }), text("bar()", { type: "ins", attrs: { req: "COV-1" } })] };
    const { container, getByRole } = draw(page(code));
    expect(container.querySelector("article code[data-lang='go']")?.textContent).toBe("x := bar()");
    expect(container.querySelector("article code ins.change-chg")?.textContent).toBe("bar()");
    fireEvent.click(container.querySelector(".gutter-change button")!);
    const win = getByRole("dialog", { name: "Changed code block · Say more" });
    expect(win.querySelector("code del.change-del")?.textContent).toBe("foo()");
    expect(win.querySelector("code ins.change-ins")?.textContent).toBe("bar()");
  });

  it("gives a diagram its source as it will read, and shows its diff as source", () => {
    const diagram: TreeNode = { type: "diagram", attrs: { id: "n2", alt: "A flow", change: "changed", req: "COV-1" },
      content: [text("graph TD; "), text("A-->B", { type: "del", attrs: { req: "COV-1" } }), text("A-->C", { type: "ins", attrs: { req: "COV-1" } })] };
    const { container, getByRole } = draw(page(diagram));
    expect(container.querySelector("article [data-node='n2']")?.textContent).not.toContain("A-->B");
    fireEvent.click(container.querySelector(".gutter-change button")!);
    const win = getByRole("dialog", { name: "Changed diagram · Say more" });
    expect(win.querySelector("pre del.change-del")?.textContent).toBe("A-->B");
  });

  it("offers each request that changes a block its own actions", () => {
    const actions = vi.fn((at: TreeChangeAt) => <button type="button">{`Revert ${at.req}`}</button>);
    const doc = page({ type: "paragraph", attrs: { id: "n2", change: "changed", req: "COV-1" },
      content: [text("a", { type: "del", attrs: { req: "COV-1" } }), text("b", { type: "ins", attrs: { req: "COV-1" } }), text(" c"), text("d", { type: "ins", attrs: { req: "COV-2" } })] });
    const { container, getByRole } = render(
      <MantineProvider env="test">
        <MemoryRouter><TreeDoc page={doc} context={context({ titles: new Map([["COV-1", "Say more"], ["COV-2", "Say less"]]) })} actions={actions} /></MemoryRouter>
      </MantineProvider>,
    );
    fireEvent.click(container.querySelector(".gutter-change button")!);
    const win = getByRole("dialog", { name: "Changed paragraph · Say more · Say less" });
    expect([...win.querySelectorAll(".book-win-acts button")].map((b) => b.textContent)).toEqual(["Revert COV-1", "Revert COV-2"]);
    expect(actions).toHaveBeenCalledWith(expect.objectContaining({ req: "COV-2", node: "n2", several: true }));
  });

  it("offers a container block only the requests that change it, not those of the blocks under it", () => {
    const actions = vi.fn((at: TreeChangeAt) => <button type="button">{`Revert ${at.req}`}</button>);
    const item: TreeNode = { type: "list_item", attrs: { id: "n3", checked: true, change: "changed", req: "COV-1" },
      content: [{ type: "paragraph", attrs: { id: "n4", change: "changed", req: "COV-2" }, content: [text("a"), text("b", { type: "ins", attrs: { req: "COV-2" } })] }] };
    const doc = page({ type: "bullet_list", attrs: { id: "n2", tight: true }, content: [item] });
    const { container, getByRole } = render(
      <MantineProvider env="test">
        <MemoryRouter><TreeDoc page={doc} context={context({ titles: new Map([["COV-1", "Say more"], ["COV-2", "Say less"]]) })} actions={actions} /></MemoryRouter>
      </MantineProvider>,
    );
    fireEvent.click(container.querySelector("li > .book-gutter-mark button, .gutter-change button")!);
    const win = getByRole("dialog", { name: "Changed item · Say more" });
    expect([...win.querySelectorAll(".book-win-acts button")].map((b) => b.textContent)).toEqual(["Revert COV-1"]);
  });

  it("says Revert moves back a moved block whose words change", () => {
    const doc = page({ ...para("n2", text("a"), text("b", { type: "del", attrs: { req: "COV-1" } })), attrs: { id: "n2", change: "moved", req: "COV-1" } });
    const { container, getByRole } = render(
      <MantineProvider env="test">
        <MemoryRouter><TreeDoc page={doc} context={context()} actions={() => <button type="button">Revert</button>} /></MemoryRouter>
      </MantineProvider>,
    );
    fireEvent.click(container.querySelector(".gutter-change button")!);
    expect(getByRole("dialog").querySelector(".book-win-note")?.textContent).toBe("This block moved too: Revert also moves it back.");
  });

  it("marks a moved block whose words change as a change", () => {
    const doc = page({ ...para("n2", text("a"), text("b", { type: "del", attrs: { req: "COV-1" } })), attrs: { id: "n2", change: "moved", req: "COV-1" } });
    const { container } = draw(doc);
    expect(container.querySelector(".gutter-change button")).not.toBeNull();
  });

  it("marks a moved block in the gutter", () => {
    const doc = page({ type: "bullet_list", attrs: { id: "n2", tight: true }, content: [{ type: "list_item", attrs: { id: "n3", checked: null, change: "moved", req: "COV-1" }, content: [para("n4", text("m"))] }] });
    const { container } = draw(doc);
    expect(container.querySelectorAll("li[data-change='move'][data-req='COV-1']")).toHaveLength(1);
    expect(container.querySelector(".gutter-move [role=img]")?.getAttribute("aria-label")).toBe("Move");
  });

  it("scrolls the node a #hash names into view", () => {
    const scroll = vi.fn();
    Element.prototype.scrollIntoView = scroll;
    const { container } = draw(fixture, context(), "#n6");
    expect(scroll).toHaveBeenCalledTimes(1);
    expect(scroll.mock.contexts[0]).toBe(container.querySelector("[data-node='n6']"));
  });

  it("ignores a hash that is no node id", () => {
    const scroll = vi.fn();
    Element.prototype.scrollIntoView = scroll;
    draw(fixture, context(), "#gone");
    expect(scroll).not.toHaveBeenCalled();
  });

  describe("pointing", () => {
    const drawPointing = (pointAt: (at: unknown) => void, ...content: TreeNode[]) =>
      render(
        <MantineProvider env="test">
          <MemoryRouter><TreeDoc page={page(...content)} context={context()} pointAt={pointAt} /></MemoryRouter>
        </MantineProvider>,
      );

    it("points at a clicked change by its node", () => {
      const at = vi.fn();
      const { container } = drawPointing(at, para("n7", text("Old", { type: "del", attrs: { req: "COV-1" } }), text("New", { type: "ins", attrs: { req: "COV-1" } })));
      fireEvent.mouseUp(container.querySelector("ins.change-chg")!);
      expect(at).toHaveBeenCalledWith({ request: "COV-1", nodes: ["n7", "n7"] });
    });

    it("points at a block that is a change by its own node", () => {
      const at = vi.fn();
      const { container } = drawPointing(at, { ...para("n7", text("Row")), attrs: { id: "n7", change: "new", req: "COV-1" } });
      fireEvent.mouseUp(container.querySelector("p.change-new")!);
      expect(at).toHaveBeenCalledWith({ request: "COV-1", nodes: ["n7", "n7"] });
    });

    it("points at a selection by its first and last nodes", () => {
      const at = vi.fn();
      const { container } = drawPointing(at, para("n7", text("Each release")), para("n8", text("middle")), para("n9", text("Ends here")));
      const ps = container.querySelectorAll("p");
      const range = document.createRange();
      range.setStart(ps[0]!.firstChild!, 5);
      range.setEnd(ps[2]!.firstChild!, 4);
      window.getSelection()!.removeAllRanges();
      window.getSelection()!.addRange(range);
      fireEvent.mouseUp(ps[2]!);
      window.getSelection()!.removeAllRanges();
      expect(at).toHaveBeenCalledOnce();
      expect(at.mock.calls[0]![0]).toMatchObject({ nodes: ["n7", "n9"] });
      expect((at.mock.calls[0]![0] as { text: string }).text).toContain("release");
    });

    it("points at nothing for a click outside a change", () => {
      const at = vi.fn();
      const { container } = drawPointing(at, para("n7", text("Plain")));
      fireEvent.mouseUp(container.querySelector("p")!);
      expect(at).not.toHaveBeenCalled();
    });
  });

  it("links a book file from the book's root as a download, wherever the page is", () => {
    const link = (href: string) => text("file", { type: "link", attrs: { href, title: null } });
    const sub = { ...page(para("n1", link("attachments/x.html"), link("inbox/y.pdf?a=1#b"), link("#top"), link("../out.pdf"))), path: "inbox/composer.md" };
    const { container } = draw(sub);
    const a = [...container.querySelectorAll("a")];
    expect(a[0]!.getAttribute("href")).toBe("/files/attachments/x.html");
    expect(a[0]!.classList.contains("book-download")).toBe(true);
    expect(a[0]!.getAttribute("download")).toBe("x.html");
    expect(a[1]!.getAttribute("href")).toBe("/files/inbox/y.pdf");
    expect(a[2]!.getAttribute("href")).toBe("#top");
    expect(a[3]!.classList.contains("book-download")).toBe(false);
  });

  it("shows a relative .md link as broken: it names no page", () => {
    const link = (href: string) => text("old", { type: "link", attrs: { href, title: null } });
    const { container } = draw(page(para("n1", link("other.md#part"))));
    expect(container.querySelector("a")).toBeNull();
    expect(container.querySelector(".broken-link")!.textContent).toBe("old");
  });
});
