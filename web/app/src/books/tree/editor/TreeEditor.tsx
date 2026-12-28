// The page editor for a tree page: ProseMirror over the schema, with the
// toolbar, ids that survive edits, and the page's change marks live against
// its base. Loaded lazily (the Books view imports it with React.lazy).
import { Button } from "@mantine/core";
import { baseKeymap, toggleMark } from "prosemirror-commands";
import { history, redo, undo } from "prosemirror-history";
import { keymap } from "prosemirror-keymap";
import { splitListItem } from "prosemirror-schema-list";
import { EditorState, Plugin, PluginKey, type Transaction } from "prosemirror-state";
import { goToNextCell, tableEditing } from "prosemirror-tables";
import { Decoration, DecorationSet, EditorView, type NodeView } from "prosemirror-view";
import type { Node as PMNode } from "prosemirror-model";
import { useImperativeHandle, useLayoutEffect, useRef, useState, type ReactNode, type Ref } from "react";
import { FloatWindow } from "../../../FloatWindow";
import type { TreeNode } from "../../../api/tree";
import type { TreePageEntry } from "../../../api/types";
import { changeTitle } from "../changes";
import { ChangeGutter, type GutterMark } from "../Gutter";
import { DiffBlock, type TreeContext } from "../TreeDoc";
import { pasteIds, uniqueIds } from "./ids";
import { changeDecorations, changeDiff, revertChange } from "./marks";
import { fromStored, schema, toStored } from "./schema";
import { Toolbar } from "./Toolbar";

export type TreeEditorHandle = { doc: () => TreeNode; view: () => EditorView | null };

type Props = {
  handle: Ref<TreeEditorHandle>;
  initial: TreeNode;
  base?: TreeNode;
  context: TreeContext;
  pages: TreePageEntry[];
  refusedNode?: string;
  addImage: (file: File) => Promise<string>;
  onChange: (doc: TreeNode) => void;
};

const { strong, em, code } = schema.marks;
const { list_item } = schema.nodes;

// altInput is the "Alt text" field under an image or a diagram. It changes
// the node's alt attr, and is kept in step with the node.
function altInput(node: PMNode, view: EditorView, getPos: () => number | undefined): HTMLInputElement {
  const input = document.createElement("input");
  input.type = "text";
  input.className = "book-alt";
  input.placeholder = "Alt text";
  input.setAttribute("aria-label", "Alt text");
  input.value = (node.attrs.alt as string | null) ?? "";
  const set = () => {
    const pos = getPos();
    if (pos === undefined) return;
    const cur = view.state.doc.nodeAt(pos);
    if (!cur || ((cur.attrs.alt as string | null) ?? "") === input.value) return;
    view.dispatch(view.state.tr.setNodeMarkup(pos, undefined, { ...cur.attrs, alt: input.value }));
  };
  input.addEventListener("input", set);
  input.addEventListener("change", set);
  return input;
}

function imageView(ctx: () => TreeContext) {
  return (node: PMNode, view: EditorView, getPos: () => number | undefined): NodeView => {
    let cur = node;
    const dom = document.createElement("figure");
    dom.className = "book-image";
    const img = document.createElement("img");
    const input = altInput(node, view, getPos);
    const paint = () => {
      img.src = ctx().fileUrl(cur.attrs.src as string);
      img.alt = (cur.attrs.alt as string | null) ?? "";
      if (input.value !== ((cur.attrs.alt as string | null) ?? "")) input.value = (cur.attrs.alt as string | null) ?? "";
    };
    dom.append(img, input);
    paint();
    return {
      dom,
      update(n) {
        if (n.type !== cur.type) return false;
        cur = n;
        paint();
        return true;
      },
      stopEvent: (e) => e.target === input,
      ignoreMutation: () => true,
      selectNode: () => dom.classList.add("ProseMirror-selectednode"),
      deselectNode: () => dom.classList.remove("ProseMirror-selectednode"),
    };
  };
}

function diagramView(node: PMNode, view: EditorView, getPos: () => number | undefined): NodeView {
  let cur = node;
  const dom = document.createElement("div");
  dom.className = "book-diagram";
  const pre = document.createElement("pre");
  pre.className = "diagram";
  const contentDOM = document.createElement("code");
  pre.appendChild(contentDOM);
  const input = altInput(node, view, getPos);
  dom.append(pre, input);
  return {
    dom,
    contentDOM,
    update(n) {
      if (n.type !== cur.type) return false;
      cur = n;
      const alt = (n.attrs.alt as string | null) ?? "";
      if (input.value !== alt) input.value = alt;
      return true;
    },
    stopEvent: (e) => e.target === input,
    ignoreMutation: (m) => !contentDOM.contains(m.target),
  };
}

// softBreaks marks each "\n" of a text block, so CSS shows it as a space as
// the reader does. The text itself is never rewritten.
function softBreaks(): Plugin {
  return new Plugin({
    props: {
      decorations(state) {
        const decos: Decoration[] = [];
        state.doc.descendants((n, pos) => {
          if (!n.isText || n.text === undefined) return;
          for (let i = n.text.indexOf("\n"); i >= 0; i = n.text.indexOf("\n", i + 1)) {
            decos.push(Decoration.inline(pos + i, pos + i + 1, { class: "soft-break" }));
          }
        });
        return DecorationSet.create(state.doc, decos);
      },
    },
  });
}

// marking recomputes the change marks when the doc changes, and outlines the
// node the server refused.
const markKey = new PluginKey<{ doc: PMNode; set: DecorationSet }>("marking");

function marking(base: () => TreeNode | undefined, refused: () => string | undefined): Plugin<{ doc: PMNode; set: DecorationSet }> {
  return new Plugin({
    key: markKey,
    state: {
      init: (_c, state) => ({ doc: state.doc, set: changeDecorations(base(), state.doc) }),
      apply: (tr: Transaction, value) => (tr.docChanged ? { doc: tr.doc, set: changeDecorations(base(), tr.doc) } : value),
    },
    props: {
      decorations(state) {
        const set = markKey.getState(state)!.set;
        const id = refused();
        if (!id) return set;
        let out = set;
        state.doc.descendants((n, pos) => {
          if (n.attrs.id === id) {
            out = out.add(state.doc, [Decoration.node(pos, pos + n.nodeSize, { class: "book-refused", "data-node": id })]);
            return false;
          }
        });
        return out;
      },
    },
  });
}

export default function TreeEditor(props: Props): ReactNode {
  const { handle, initial, base, context, pages, refusedNode, addImage, onChange } = props;
  const host = useRef<HTMLDivElement>(null);
  const editor = useRef<HTMLDivElement>(null);
  const page = useRef<HTMLDivElement>(null);
  const viewRef = useRef<EditorView | null>(null);
  const [shown, setShown] = useState<{ view: EditorView; state: EditorState } | null>(null);
  // A window on a new block names it by its position (byPos), so it holds
  // only while the doc it opened on does: any edit closes it.
  const [wins, setWins] = useState<(GutterMark & { at: { x: number; y: number }; byPos: boolean })[]>([]);

  // The latest props, for the plugins and node views made once.
  const latest = useRef({ base, context, refusedNode, onChange });
  useLayoutEffect(() => { latest.current = { base, context, refusedNode, onChange }; });

  useImperativeHandle(handle, () => ({
    doc: () => toStored(viewRef.current!.state.doc),
    view: () => viewRef.current,
  }), []);

  // onChange runs 250 ms after the last change. One still waiting when the
  // editor goes (the tree opened another page) runs then, or the page's last
  // keystrokes would be lost. This layout effect is declared before the one
  // that makes the view, so its cleanup runs while the view is still there.
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const flush = () => {
    timer.current = undefined;
    const v = viewRef.current;
    if (v) latest.current.onChange(toStored(v.state.doc));
  };
  useLayoutEffect(() => () => {
    if (timer.current === undefined) return;
    clearTimeout(timer.current);
    flush();
  }, []);

  useLayoutEffect(() => {
    const ids = new Set<string>();
    const doc = fromStored(initial);
    doc.descendants((n) => {
      if (typeof n.attrs.id === "string" && n.attrs.id !== "") ids.add(n.attrs.id);
    });
    const view = new EditorView(host.current!, {
      state: EditorState.create({
        doc,
        plugins: [
          history(),
          keymap({
            "Mod-z": undo, "Shift-Mod-z": redo,
            "Mod-b": toggleMark(strong!), "Mod-i": toggleMark(em!), "Mod-e": toggleMark(code!),
            Enter: splitListItem(list_item!), Tab: goToNextCell(1), "Shift-Tab": goToNextCell(-1),
          }),
          keymap(baseKeymap),
          tableEditing(),
          uniqueIds(),
          pasteIds(ids),
          marking(() => latest.current.base, () => latest.current.refusedNode),
          softBreaks(),
        ],
      }),
      nodeViews: { image: imageView(() => latest.current.context), diagram: diagramView },
      dispatchTransaction(tr) {
        const next = view.state.apply(tr);
        view.updateState(next);
        setShown({ view, state: next });
        if (tr.docChanged) {
          setWins((w) => (w.some((x) => x.byPos) ? w.filter((x) => !x.byPos) : w));
          clearTimeout(timer.current);
          timer.current = setTimeout(flush, 250);
        }
      },
    });
    viewRef.current = view;
    setShown({ view, state: view.state });
    return () => {
      view.destroy();
      viewRef.current = null;
    };
    // The view is made once, from the page as loaded; a new page remounts.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // A new refusal repaints the outline.
  useLayoutEffect(() => {
    const v = viewRef.current;
    if (v) v.dispatch(v.state.tr.setMeta("refused", refusedNode ?? ""));
  }, [refusedNode]);

  const close = (key: string) => setWins((w) => w.filter((x) => x.key !== key));
  // The toolbar stays above the document, which scrolls under it (books.css).
  // A window floats over the editor, not in the document's scroll area, which
  // would clip it: inEditor moves a place in the document to the editor.
  const inEditor = (at: { x: number; y: number }) => {
    const e = editor.current?.getBoundingClientRect(), p = page.current?.getBoundingClientRect();
    return e && p ? { x: at.x + p.left - e.left, y: at.y + p.top - e.top } : at;
  };
  return (
    <div ref={editor} className="book-editor">
      {shown && <Toolbar view={shown.view} state={shown.state} pages={pages} addImage={addImage} />}
      {/* A window stays where it opened, so scrolling the document under it closes it. */}
      <div className="book-editor-scroll" onScroll={() => setWins((w) => (w.length ? [] : w))}>
        <div ref={page} className="book-editor-page">
          <div ref={host} className="book-editor-doc book-doc" />
          {base && <ChangeGutter root={host} watch={shown?.state.doc} onOpen={(m, at) => setWins((w) => [...w.filter((x) => x.key !== m.key), { ...m, at: inEditor(at), byPos: m.node.startsWith("@") }])} />}
        </div>
      </div>
      {shown && wins.map((w) => {
        const diff = changeDiff(base, shown.state.doc, w.node);
        if (!diff) return null;
        // The window's Revert puts the block back as the base has it: an edit
        // like any other, which Save sends and Undo takes back.
        const revert = () => {
          const tr = revertChange(base, shown.view.state, w.node);
          if (tr) shown.view.dispatch(tr);
          close(w.key);
        };
        return (
          <FloatWindow key={w.key} title={changeTitle(w.kind, diff[0]!.type)} at={w.at} className="book-win" onClose={() => close(w.key)}>
            {diff.map((n, i) => <DiffBlock key={i} node={n} context={context} />)}
            <div className="book-win-acts">
              <Button size="compact-xs" variant="default" onClick={revert}>Revert</Button>
            </div>
          </FloatWindow>
        );
      })}
    </div>
  );
}
