import { Button, Text } from "@mantine/core";
import { useLayoutEffect, useRef, useState } from "react";
import { BookPage } from "../BookPage";
import type { RenderContext } from "../render";
import type { Mark } from "./markdown";

// ChangeMarks draws this request's changes in the page editor as
// decorations, never in the page's Markdown (books-view.md, "Editing"): a
// bar beside each block it adds or changes (a data-mark on the block's
// element, which books.css draws), and a struck-through copy where it
// deletes one, room made for it above the block after it; each with Undo.
// It sits in the page editor's wrapper, beside the editor. The marks are on
// the editor's top-level block elements, one for each block of its Markdown
// (markdown.ts blocksOf); when they don't line up, the marks list at the
// top. refused, when Save was refused on this page without naming a block,
// shows at the first mark.
export function ChangeMarks({ marks, count, render, onUndo, refused }: {
  marks: Mark[];
  count: number; // the blocks of the editor's Markdown
  render: RenderContext;
  onUndo: (m: Mark) => void;
  refused?: string;
}) {
  const own = useRef<HTMLDivElement>(null);
  const [tops, setTops] = useState<number[] | undefined>([]);
  // The marks on the blocks, and the room for the deleted copies, are set
  // on the editor's elements, and cleared before the next.
  useLayoutEffect(() => {
    const layer = own.current;
    const blocks = topBlocks(layer?.parentElement, count);
    if (!layer || !blocks) {
      setTops(undefined);
      return;
    }
    const undos: (() => void)[] = [];
    const gap = new Map<HTMLElement, number>();
    let end = 0;
    marks.forEach((m, i) => {
      const el = blocks[m.at];
      if (m.kind !== "deleted") {
        if (!el) return;
        el.dataset.mark = m.kind;
        undos.push(() => delete el.dataset.mark);
        return;
      }
      const h = (layer.querySelector<HTMLElement>(`[data-mark-index="${i}"]`)?.offsetHeight ?? 0) + 8;
      if (el) gap.set(el, (gap.get(el) ?? 0) + h);
      else end += h;
    });
    for (const [el, h] of gap) {
      const was = el.style.marginTop;
      el.style.marginTop = `${h}px`;
      undos.push(() => { el.style.marginTop = was; });
    }
    const root = blocks[0]?.parentElement;
    if (root && end) {
      const was = root.style.paddingBottom;
      root.style.paddingBottom = `${end}px`;
      undos.push(() => { root.style.paddingBottom = was; });
    }
    // Where each mark goes, once the room is made: a deleted copy above the
    // block after it (or at the end), any other beside its block.
    const top0 = layer.getBoundingClientRect().top;
    const last = blocks.at(-1);
    setTops(marks.map((m) => {
      const el = blocks[m.at];
      if (m.kind !== "deleted") return el ? el.getBoundingClientRect().top - top0 : 0;
      if (el) return el.getBoundingClientRect().top - top0 - (gap.get(el) ?? 0);
      return last ? last.getBoundingClientRect().bottom - top0 : 0;
    }));
    return () => undos.forEach((f) => f());
  }, [marks, count]);
  const listed = !tops;
  return (
    <div className={`book-marks${listed ? " book-marks-listed" : ""}`} ref={own} aria-label="Changes">
      {refused && (
        <Text size="xs" c="red" role="alert" className="book-mark-refused" style={listed ? undefined : { top: tops[0] ?? 0 }}>{refused}</Text>
      )}
      {marks.map((m, i) => (
        <div key={i} className={`book-mark book-mark-${m.kind}`} data-mark-index={i} style={listed ? undefined : { top: tops[i] ?? 0 }}>
          {m.kind === "deleted" && (
            <div className="book-mark-copy"><del><BookPage text={m.base.text} context={render} /></del></div>
          )}
          <Button size="compact-xs" variant="subtle" className="book-mark-undo" onClick={() => onUndo(m)}
            aria-label={m.kind === "added" ? "Undo: remove the added block" : m.kind === "changed" ? "Undo: put the block back as it was" : "Undo: put the deleted block back"}>
            Undo
          </Button>
        </div>
      ))}
    </div>
  );
}

// topBlocks is the top-level block elements of the editor in wrap, one for
// each of the n blocks of its Markdown: an empty paragraph writes no block.
// Undefined when they don't line up.
function topBlocks(wrap: HTMLElement | null | undefined, n: number): HTMLElement[] | undefined {
  const root = [...(wrap?.querySelectorAll<HTMLElement>("[data-lexical-editor]") ?? [])]
    .find((el) => !el.parentElement?.closest("[data-lexical-editor]"));
  if (!root) return;
  const els = [...root.children].filter((el): el is HTMLElement =>
    el instanceof HTMLElement && !(el.tagName === "P" && el.textContent === "" && !el.querySelector("img")));
  return els.length === n ? els : undefined;
}
