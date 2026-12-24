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
});
