import { useRef, useState, type PointerEvent, type ReactNode } from "react";
import { Link } from "react-router";
import type { StatusDistrict, StatusPage, StatusTicket } from "../api/types";
import { STATUS, statusOf, URGENT } from "./statuses";

// FloatWindow is a window floating over the map, dragged by its title bar,
// as the donuts workbench's are; the last one touched is on top.
export function FloatWindow({ title, at, onClose, children }: { title: ReactNode; at: { x: number; y: number }; onClose: () => void; children: ReactNode }) {
  const [pos, setPos] = useState(at);
  const [z, setZ] = useState(() => ++top);
  const drag = useRef<{ dx: number; dy: number } | null>(null);
  const down = (e: PointerEvent<HTMLDivElement>) => {
    if ((e.target as HTMLElement).closest("button")) return;
    drag.current = { dx: e.clientX - pos.x, dy: e.clientY - pos.y };
    e.currentTarget.setPointerCapture?.(e.pointerId);
  };
  const move = (e: PointerEvent<HTMLDivElement>) => {
    if (drag.current) setPos({ x: e.clientX - drag.current.dx, y: e.clientY - drag.current.dy });
  };
  return (
    <section className="win" role="dialog" aria-label={typeof title === "string" ? title : undefined} style={{ left: pos.x, top: pos.y, zIndex: z }}
      onPointerDown={() => setZ(++top)}>
      <div className="bar" onPointerDown={down} onPointerMove={move} onPointerUp={() => { drag.current = null; }}>
        {title}
        <button type="button" className="x" aria-label="Close" onClick={onClose}>×</button>
      </div>
      <div className="body">{children}</div>
    </section>
  );
}

// top is the highest window's z-index so far.
let top = 10;

// PageLink is a book page: a link to its route in the Books view, or plain
// text when no page in the project's books has its label.
export function PageLink({ p }: { p: StatusPage }) {
  const text = p.title || p.label;
  return p.url ? <Link to={p.url} title={p.label}>{text}</Link> : <span title={p.label}>{text}</span>;
}

// pagesOf is every page the tickets name, each once.
export function pagesOf(tickets: StatusTicket[]): StatusPage[] {
  const seen = new Map<string, StatusPage>();
  for (const t of tickets) for (const p of t.pages) if (!seen.has(p.label)) seen.set(p.label, p);
  return [...seen.values()];
}

// DrillWindow is a district's window: its tickets by status, and the book
// pages they touch.
export function DrillWindow({ d, tickets, onTicket, onClose }: { d: StatusDistrict; tickets: StatusTicket[]; onTicket: (t: StatusTicket) => void; onClose: () => void }) {
  const mine = tickets.filter((t) => t.district === d.id);
  const pages = pagesOf(mine);
  return (
    <FloatWindow title={d.name} at={{ x: 310, y: 120 }} onClose={onClose}>
      {mine.length === 0 && <i className="dim">No work here.</i>}
      {URGENT.map((st) => {
        const s = mine.filter((t) => statusOf(t) === st);
        if (s.length === 0) return null;
        return (
          <div key={st}>
            <div className="kv"><span className="dot" style={{ background: STATUS[st].color }} /> {STATUS[st].list} · {s.length}</div>
            {s.map((t) => (
              <button type="button" key={t.identifier} className="row" onClick={() => onTicket(t)}>
                <span className="id">{t.identifier}</span><span className="t">{t.title}</span>
              </button>
            ))}
          </div>
        );
      })}
      <div className="kv">Book pages this work touches</div>
      {pages.length > 0
        ? <ul className="pages">{pages.map((p) => <li key={p.label}><PageLink p={p} /></li>)}</ul>
        : <i className="dim">none</i>}
    </FloatWindow>
  );
}
