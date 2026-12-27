import { useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import type { ChangeKind } from "./changes";

// A change on the page, as the gutter marks it: each element under the page
// with data-change (its kind), data-change-node (the node changed), and
// data-req (the request that changed it).
export type GutterMark = { key: string; kind: ChangeKind; node: string; req?: string; title?: string; top: number; height: number };

// WIN_WIDTH is a diff window's width (books.css, .book-win).
const WIN_WIDTH = 460;

const ICONS: Record<ChangeKind, string> = { insert: "+", change: "~", delete: "−", move: "↕" };
const LABELS: Record<ChangeKind, string> = { insert: "Insertion", change: "Change", delete: "Deletion", move: "Move" };

// marksIn reads the changes under root, placed against the gutter.
function marksIn(root: HTMLElement, gutter: HTMLElement): GutterMark[] {
  const at = gutter.getBoundingClientRect().top;
  const els = [...(root.matches("[data-change]") ? [root] : []), ...root.querySelectorAll<HTMLElement>("[data-change]")];
  return els.map((el, i) => {
    const r = el.getBoundingClientRect();
    return {
      key: `${i}:${el.dataset.changeNode ?? ""}`,
      kind: el.dataset.change as ChangeKind,
      node: el.dataset.changeNode ?? "",
      req: el.dataset.req,
      title: el.title || undefined,
      top: r.top - at,
      height: r.height,
    };
  });
}

// ChangeGutter is the gutter on the right of the page (books-view.md,
// "Drawing a page"): a bar level with each change under root, and its icon.
// Each icon but a move's is a button, as is none for a whole page: onOpen
// opens its diff at a place in the gutter's positioned parent. watch is
// anything whose change can move the page, so the gutter measures again.
export function ChangeGutter({ root, watch, onOpen }: {
  root: RefObject<HTMLElement | null>;
  watch?: unknown;
  onOpen: (m: GutterMark, at: { x: number; y: number }) => void;
}): ReactNode {
  const ref = useRef<HTMLDivElement>(null);
  const [marks, setMarks] = useState<GutterMark[]>([]);
  useLayoutEffect(() => {
    const el = root.current;
    const gutter = ref.current;
    if (!el || !gutter) return;
    const measure = () => setMarks(marksIn(el, gutter));
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [root, watch]);
  // A window opens over the page, just under its change, its right edge by
  // the gutter: placed in the gutter's positioned parent, as the gutter is.
  const open = (m: GutterMark) => () => onOpen(m, { x: Math.max(0, (ref.current?.offsetLeft ?? 0) - WIN_WIDTH - 8), y: Math.max(0, m.top + 22) });
  return (
    <div ref={ref} className="book-gutter" aria-label="Changes on this page">
      {marks.map((m) => (
        <div key={m.key} className={`book-gutter-mark gutter-${m.kind}`} style={{ top: m.top, height: m.kind === "delete" ? undefined : m.height }}>
          <span className="book-gutter-bar" />
          {m.kind !== "move" && m.node !== ""
            ? <button type="button" className="book-gutter-icon" aria-label={`${LABELS[m.kind]}: show the diff`} title={m.title} onClick={open(m)}>{ICONS[m.kind]}</button>
            : <span className="book-gutter-icon" role="img" aria-label={LABELS[m.kind]} title={m.title}>{ICONS[m.kind]}</span>}
        </div>
      ))}
    </div>
  );
}
