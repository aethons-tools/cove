import { Link } from "react-router";
import { FloatWindow } from "../FloatWindow";
import type { StatusDistrict, StatusPage, StatusTicket } from "../api/types";
import { STATUS, statusOf, URGENT } from "./statuses";

// PageLink is a book page: a link to its route in the Books view, or plain
// text when no page in the project's books has its id.
export function PageLink({ p }: { p: StatusPage }) {
  const text = p.title || p.id;
  return p.url ? <Link to={p.url} title={p.id}>{text}</Link> : <span title={p.id}>{text}</span>;
}

// pagesOf is every page the tickets name, each once.
export function pagesOf(tickets: StatusTicket[]): StatusPage[] {
  const seen = new Map<string, StatusPage>();
  for (const t of tickets) for (const p of t.pages) if (!seen.has(p.id)) seen.set(p.id, p);
  return [...seen.values()];
}

type Props = { d: StatusDistrict; tickets: StatusTicket[]; onTicket: (t: StatusTicket) => void };

// DrillWindow is a district's window: its tickets by status, and the book
// pages they touch.
export function DrillWindow({ onClose, ...props }: Props & { onClose: () => void }) {
  return (
    <FloatWindow title={props.d.name} at={{ x: 310, y: 120 }} onClose={onClose}>
      <DistrictBody {...props} />
    </FloatWindow>
  );
}

// DistrictBody is what a district's window shows, in its floating window or
// its floating group on the stage.
export function DistrictBody({ d, tickets, onTicket }: Props) {
  const mine = tickets.filter((t) => t.district === d.id);
  const pages = pagesOf(mine);
  return (
    <>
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
        ? <ul className="pages">{pages.map((p) => <li key={p.id}><PageLink p={p} /></li>)}</ul>
        : <i className="dim">none</i>}
    </>
  );
}
