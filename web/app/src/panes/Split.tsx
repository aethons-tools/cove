import { useRef, useState, type KeyboardEvent, type PointerEvent, type ReactNode } from "react";

// MIN and MAX bound the first part's share of a split, in percent.
const MIN = 10;
const MAX = 90;

// stored reads a split's saved value from localStorage, or fallback.
function stored<T>(key: string, fallback: T, ok: (v: unknown) => v is T): T {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(key) ?? "null");
    return ok(v) ? v : fallback;
  } catch {
    return fallback;
  }
}

function save(key: string, v: unknown) {
  try {
    localStorage.setItem(key, JSON.stringify(v));
  } catch {
    // a browser that won't store keeps the split for the page only
  }
}

const isShare = (v: unknown): v is number => typeof v === "number" && v >= MIN && v <= MAX;
const isBool = (v: unknown): v is boolean => typeof v === "boolean";

// Split is a pane's space split in two, first over second, with a bar
// between them that the person drags (or moves with the arrow keys), and
// Hide, which folds the first away, or with fold "second" the second
// (the architecture book's stage page, "The shared panes").
// The browser keeps each split's share and Hide under its name, in
// localStorage "jam-split:<name>" and "jam-hide:<name>"; the server doesn't.
export function Split({ name, label, first, second, initial = 45, fold = "first" }: {
  name: string; label: string; first: ReactNode; second: ReactNode; initial?: number; fold?: "first" | "second";
}) {
  const shareKey = `jam-split:${name}`;
  const hideKey = `jam-hide:${name}`;
  const [share, setShare] = useState(() => stored(shareKey, initial, isShare));
  const [hidden, setHidden] = useState(() => stored(hideKey, false, isBool));
  const box = useRef<HTMLDivElement>(null);
  const drag = useRef(false);
  const set = (v: number) => {
    const s = Math.round(Math.min(MAX, Math.max(MIN, v)));
    setShare(s);
    return s;
  };
  const hide = (h: boolean) => {
    setHidden(h);
    save(hideKey, h);
  };
  const down = (e: PointerEvent<HTMLDivElement>) => {
    if (hidden || (e.target as HTMLElement).closest("button")) return;
    drag.current = true;
    e.currentTarget.setPointerCapture?.(e.pointerId);
  };
  const move = (e: PointerEvent<HTMLDivElement>) => {
    const r = box.current?.getBoundingClientRect();
    if (!drag.current || !r || r.height <= 0) return;
    set(((e.clientY - r.top) / r.height) * 100);
  };
  const up = () => {
    if (!drag.current) return;
    drag.current = false;
    save(shareKey, share);
  };
  const key = (e: KeyboardEvent<HTMLDivElement>) => {
    if (hidden || e.target !== e.currentTarget) return;
    const step = e.key === "ArrowUp" ? -5 : e.key === "ArrowDown" ? 5 : 0;
    if (!step) return;
    e.preventDefault();
    save(shareKey, set(share + step));
  };
  return (
    <div className="split" ref={box}>
      {!(hidden && fold === "first") && <div className={hidden ? "part first rest" : "part first"} style={hidden ? undefined : { flexBasis: `${share}%` }}>{first}</div>}
      <div className={hidden ? "split-bar folded" : "split-bar"} role="separator" aria-orientation="horizontal" aria-label={`Resize ${label}`}
        aria-valuemin={MIN} aria-valuemax={MAX} aria-valuenow={hidden ? 0 : share} tabIndex={hidden ? -1 : 0}
        onPointerDown={down} onPointerMove={move} onPointerUp={up} onPointerCancel={up} onKeyDown={key}>
        {hidden
          ? <button type="button" className="btn" onClick={() => hide(false)}>Show {label}</button>
          : <button type="button" className="btn" onClick={() => hide(true)} title={`Hide ${label}`}>Hide</button>}
        <span className="grip" aria-hidden />
      </div>
      {!(hidden && fold === "second") && <div className="part second">{second}</div>}
    </div>
  );
}
