import { act, fireEvent, render, screen } from "@testing-library/react";
import { MantineProvider } from "@mantine/core";
import { createRef } from "react";
import { TextSelection } from "prosemirror-state";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { TreeNode } from "../../../api/tree";
import { theme } from "../../../theme";
import type { TreeContext } from "../TreeDoc";
import { editorDoc } from "../fixtures";
import TreeEditor, { type TreeEditorHandle } from "./TreeEditor";

const context: TreeContext = { pageHref: () => undefined, pageTitle: () => undefined, fileUrl: (s) => `/files/${s}`, titles: new Map() };

function mount(over: Partial<React.ComponentProps<typeof TreeEditor>> = {}) {
  const handle = createRef<TreeEditorHandle>();
  const onChange = vi.fn();
  const props = { handle, initial: editorDoc, context, pages: [], addImage: async () => "a.png", onChange, ...over };
  const ui = (p: typeof props) => <MantineProvider theme={theme} env="test"><TreeEditor {...p} /></MantineProvider>;
  const r = render(ui(props));
  return { handle, onChange, container: r.container, rerender: (o: Partial<typeof props>) => r.rerender(ui({ ...props, ...o })), unmount: r.unmount };
}

const rowIds = (doc: TreeNode) => doc.content!.find((n) => n.type === "table")!.content!.map((r) => r.attrs?.id);

function cursorInFirstCell(h: React.RefObject<TreeEditorHandle | null>) {
  const view = h.current!.view()!;
  let at = -1;
  view.state.doc.descendants((n, pos) => {
    if (at < 0 && n.type.name === "table_cell") at = pos + 1;
  });
  act(() => view.dispatch(view.state.tr.setSelection(TextSelection.create(view.state.doc, at))));
}

afterEach(() => vi.useRealTimers());

describe("TreeEditor", () => {
  it("loads the page and gives it back unchanged", () => {
    const { handle, container } = mount();
    expect(handle.current!.doc()).toEqual(editorDoc);
    expect(container.querySelector(".book-editor-doc h1")?.textContent).toBe("Title");
  });

  it("keeps the toolbar and a change's window out of the document's scroll area, the gutter in it", () => {
    const { handle, container } = mount({ base: editorDoc });
    const scroll = container.querySelector(".book-editor-scroll")!;
    expect(scroll.contains(screen.getByRole("toolbar", { name: "Formatting" }))).toBe(false);
    expect(scroll.querySelector(".book-editor-doc")).not.toBeNull();
    expect(scroll.querySelector(".book-gutter")).not.toBeNull();
    cursorInFirstCell(handle);
    fireEvent.click(screen.getByRole("button", { name: "Add row after" }));
    fireEvent.click(screen.getByRole("button", { name: "Insertion: show the diff" }));
    expect(scroll.contains(screen.getByRole("dialog", { name: "Added row" }))).toBe(false);
    // Scrolling the document would leave the window off its change: it closes.
    fireEvent.scroll(scroll);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("adds a row with the toolbar, the new row without an id", () => {
    const { handle } = mount({ base: editorDoc });
    cursorInFirstCell(handle);
    fireEvent.click(screen.getByRole("button", { name: "Add row after" }));
    expect(rowIds(handle.current!.doc())).toEqual(["n5", "n6", undefined]);
  });

  it("marks the new row as new", () => {
    const { handle, container } = mount({ base: editorDoc });
    expect(container.querySelectorAll("tr.change-new")).toHaveLength(0);
    cursorInFirstCell(handle);
    fireEvent.click(screen.getByRole("button", { name: "Add row after" }));
    expect(container.querySelectorAll("tr.change-new")).toHaveLength(1);
    // A window on a new block, named by its position, closes on any edit.
    fireEvent.click(screen.getByRole("button", { name: "Insertion: show the diff" }));
    expect(screen.getByRole("dialog", { name: "Added row" })).toBeInTheDocument();
    const view = handle.current!.view()!;
    act(() => view.dispatch(view.state.tr.insertText("x", 1)));
    expect(screen.queryByRole("dialog")).toBeNull();
    // Its insertion opens the row, and Revert takes it out again.
    fireEvent.click(screen.getByRole("button", { name: "Insertion: show the diff" }));
    expect(screen.getByRole("dialog", { name: "Added row" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Revert" }));
    expect(rowIds(handle.current!.doc())).toEqual(["n5", "n6"]);
  });

  it("draws a change as the page will read, and reverts it from its diff window", () => {
    // The page edited replaces a word and removes the table's second row.
    const initial: TreeNode = {
      ...editorDoc,
      content: editorDoc.content!.map((n) => n.attrs?.id === "n2" ? { ...n, content: [{ type: "text", text: "Some letters." }] }
        : n.attrs?.id === "n3" ? { ...n, content: n.content!.slice(0, 1) } : n),
    };
    const { handle, container } = mount({ initial, base: editorDoc });
    expect(container.querySelector("ins.change-chg")?.textContent).toBe("letters.");
    expect(container.querySelector(".book-editor-doc del")).toBeNull();
    expect(container.querySelector("tr.change-gone[data-change-node='n6']")).not.toBeNull();
    const marks = [...container.querySelectorAll(".book-gutter-mark")].map((m) => m.className.replace("book-gutter-mark ", ""));
    expect(marks).toEqual(["gutter-change", "gutter-delete"]);

    fireEvent.click(screen.getByRole("button", { name: "Change: show the diff" }));
    const win = screen.getByRole("dialog", { name: "Changed paragraph" });
    expect(win.querySelector("del.change-del")?.textContent).toBe("words.");
    expect(win.querySelector("ins.change-ins")?.textContent).toBe("letters.");
    fireEvent.click(screen.getByRole("button", { name: "Revert" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(handle.current!.doc().content![1]).toEqual(editorDoc.content![1]);

    fireEvent.click(screen.getByRole("button", { name: "Deletion: show the diff" }));
    expect(screen.getByRole("dialog", { name: "Removed row" }).querySelector("tr.change-old")?.textContent).toBe("12");
    fireEvent.click(screen.getByRole("button", { name: "Revert" }));
    expect(handle.current!.doc()).toEqual(editorDoc);
    expect(container.querySelector(".book-gutter-mark")).toBeNull();
  });

  it("tells onChange after typing, debounced", () => {
    vi.useFakeTimers();
    const { handle, onChange } = mount();
    const view = handle.current!.view()!;
    act(() => view.dispatch(view.state.tr.insertText("x", 2)));
    expect(onChange).not.toHaveBeenCalled();
    act(() => { vi.advanceTimersByTime(250); });
    expect(onChange).toHaveBeenCalledTimes(1);
    expect(onChange.mock.calls[0]![0].content[0].content[0].text).toBe("Txitle");
  });

  it("tells onChange of a change still waiting when the editor goes", () => {
    vi.useFakeTimers();
    const { handle, onChange, unmount } = mount();
    const view = handle.current!.view()!;
    act(() => view.dispatch(view.state.tr.insertText("x", 2)));
    unmount();
    expect(onChange).toHaveBeenCalledTimes(1);
  });

  it("outlines the refused node", () => {
    const { container, rerender } = mount({ refusedNode: "n2" });
    expect(container.querySelector("p.book-refused")?.textContent).toBe("Some words.");
    rerender({ refusedNode: undefined });
    expect(container.querySelector(".book-refused")).toBeNull();
  });

  it("shows a soft break as a space and saves it unchanged", () => {
    const initial: TreeNode = { type: "doc", content: [{ type: "paragraph", attrs: { id: "n1" }, content: [{ type: "text", text: "a\nb" }] }] };
    const { handle, container } = mount({ initial });
    expect(container.querySelector("span.soft-break")?.textContent).toBe("\n");
    expect(container.querySelector(".book-editor-doc br")).toBeNull();
    expect(handle.current!.doc()).toEqual(initial);
  });

  it("edits a diagram's and an image's alt text", () => {
    const initial: TreeNode = {
      type: "doc",
      content: [
        { type: "diagram", attrs: { id: "n1", alt: "" }, content: [{ type: "text", text: "graph TD" }] },
        { type: "image", attrs: { id: "n2", src: "a.png", alt: null, title: null } },
      ],
    };
    const { handle, container } = mount({ initial });
    const inputs = screen.getAllByLabelText("Alt text");
    expect(inputs).toHaveLength(2);
    expect(container.querySelector("img")?.getAttribute("src")).toBe("/files/a.png");
    fireEvent.input(inputs[0]!, { target: { value: "Flow" } });
    fireEvent.input(inputs[1]!, { target: { value: "A picture" } });
    const doc = handle.current!.doc();
    expect(doc.content![0]!.attrs?.alt).toBe("Flow");
    expect(doc.content![0]!.content![0]!.text).toBe("graph TD");
    expect(doc.content![1]!.attrs?.alt).toBe("A picture");
  });

  it("turns a paragraph into a heading and a team-only block", () => {
    const { handle } = mount();
    const view = handle.current!.view()!;
    act(() => view.dispatch(view.state.tr.setSelection(TextSelection.create(view.state.doc, 9))));
    fireEvent.click(screen.getByRole("button", { name: "Heading 2" }));
    expect(handle.current!.doc().content![1]).toMatchObject({ type: "heading", attrs: { id: "n2", level: 2 } });
    fireEvent.click(screen.getByRole("button", { name: "Team-only block" }));
    expect(handle.current!.doc().content![1]!.type).toBe("internal");
  });

  describe("Enter and paste", () => {
    const endOf = (h: React.RefObject<TreeEditorHandle | null>, id: string) => {
      const view = h.current!.view()!;
      let at = -1;
      view.state.doc.descendants((n, pos) => {
        if (n.attrs.id === id) at = pos + n.nodeSize - 1;
      });
      act(() => view.dispatch(view.state.tr.setSelection(TextSelection.create(view.state.doc, at))));
      return view;
    };
    const paste = (h: React.RefObject<TreeEditorHandle | null>, data: Record<string, string>) => {
      const view = h.current!.view()!;
      act(() => {
        fireEvent.paste(view.dom, {
          clipboardData: { types: Object.keys(data), getData: (t: string) => data[t] ?? "" },
        });
      });
      return h.current!.doc();
    };
    const blocks = (d: TreeNode) => d.content!.map((n) => [n.type, n.attrs?.id]);

    it("makes a paragraph with no id on Enter at the end of a paragraph", () => {
      const { handle } = mount();
      const view = endOf(handle, "n2");
      act(() => { fireEvent.keyDown(view.dom, { key: "Enter" }); });
      expect(blocks(handle.current!.doc()).slice(0, 3)).toEqual([["heading", "n1"], ["paragraph", "n2"], ["paragraph", undefined]]);
    });

    it("pastes plain text as paragraphs", () => {
      const { handle } = mount();
      endOf(handle, "n2");
      const d = paste(handle, { "text/plain": "hello\n\nworld" });
      // "hello" joins the paragraph the cursor is in; "world" is a new paragraph.
      expect(blocks(d)).toEqual([["heading", "n1"], ["paragraph", "n2"], ["paragraph", undefined], ["table", "n3"]]);
      expect(d.content![1]!.content![0]!.text).toBe("Some words.hello");
      expect(d.content![2]!.content![0]!.text).toBe("world");
    });

    it("pastes HTML keeping strong, em, links and lists", () => {
      const { handle } = mount();
      endOf(handle, "n2");
      const html = '<p>a <strong>bold</strong> <em>it</em> <a href="https://x.test" title="X">link</a></p><ul><li><p>one</p></li><li><p>two</p></li></ul>';
      const d = paste(handle, { "text/html": html, "text/plain": "a bold it link one two" });
      const json = JSON.stringify(d);
      expect(json).toContain('{"type":"strong"}');
      expect(json).toContain('{"type":"em"}');
      expect(json).toContain('"href":"https://x.test"');
      const list = d.content!.find((n) => n.type === "bullet_list");
      expect(list?.content).toHaveLength(2);
      expect(d.content!.filter((n) => n.type === "heading")).toHaveLength(1);
    });

    it("keeps the id of a block cut from the page and pasted back, and drops another page's", () => {
      const { handle } = mount();
      const view = handle.current!.view()!;
      // Cut n2: take it out of the doc.
      let from = -1, size = 0;
      view.state.doc.descendants((n, pos) => {
        if (n.attrs.id === "n2") { from = pos; size = n.nodeSize; }
      });
      act(() => view.dispatch(view.state.tr.delete(from, from + size)));
      endOf(handle, "n1");
      const d = paste(handle, { "text/html": '<p data-pm-slice="0 0 []" data-id="n2">Some words.</p><p data-id="n99">Elsewhere.</p>', "text/plain": "" });
      const ids = d.content!.filter((n) => n.type === "paragraph").map((n) => n.attrs?.id);
      expect(ids).toContain("n2");
      expect(ids).not.toContain("n99");
    });
  });
});
