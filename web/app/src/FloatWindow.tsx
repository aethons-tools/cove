import { useRef, useState, type PointerEvent, type ReactNode } from "react";
import { CloseIcon } from "./icons";

// FloatWindow is a window floating over a view (the status view's map, the
// Books view's page, the floating work item dialog), dragged by its title
// bar, as the donuts workbench's are; a button or link in the bar is
// clicked, not dragged. The last one touched is on top.
export function FloatWindow({ title, at, className, onClose, children }: {
  title: ReactNode; at: { x: number; y: number }; className?: string; onClose: () => void; children: ReactNode;
}) {
  const [pos, setPos] = useState(at);
  const [z, setZ] = useState(() => ++top);
  const drag = useRef<{ dx: number; dy: number } | null>(null);
  const down = (e: PointerEvent<HTMLDivElement>) => {
    if ((e.target as HTMLElement).closest("button, a")) return;
    drag.current = { dx: e.clientX - pos.x, dy: e.clientY - pos.y };
    e.currentTarget.setPointerCapture?.(e.pointerId);
  };
  const move = (e: PointerEvent<HTMLDivElement>) => {
    if (drag.current) setPos({ x: e.clientX - drag.current.dx, y: e.clientY - drag.current.dy });
  };
  return (
    <section className={className ? `win ${className}` : "win"} role="dialog" aria-label={typeof title === "string" ? title : undefined} style={{ left: pos.x, top: pos.y, zIndex: z }}
      onPointerDown={() => setZ(++top)}>
      <div className="bar" onPointerDown={down} onPointerMove={move} onPointerUp={() => { drag.current = null; }}>
        {title}
        <button type="button" className="x" aria-label="Close" title="Close" onClick={onClose}><CloseIcon size={20} style={{ display: "block" }} /></button>
      </div>
      <div className="body">{children}</div>
    </section>
  );
}

// top is the highest window's z-index so far.
let top = 10;
