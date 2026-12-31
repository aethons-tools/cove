import type { ReactNode } from "react";
import { Link } from "react-router";
import type { StatusBlocker, StatusTicket } from "../api/types";
import { ChangeList, changeHref } from "../books/ChangeList";
import { trackerName } from "../panes/tracker";
import { FloatWindow } from "../FloatWindow";
import { PageLink } from "./DrillWindow";
import { BLOCKER_COLOR, STATUS, statusOf } from "./statuses";

const at = () => ({ x: Math.max(320, window.innerWidth - 320 - 460), y: 120 });

// TicketCard is a ticket's card: its title, state, district, owner and lane,
// what it waits on (each with its state), its book pages and labels, and the
// way to its page (or its tracker's, before its project's cutover) and (when
// there is an editor, onAsk) to the editor. The view offers no action on a
// blocker.
export function TicketCard({ onClose, ...props }: TicketProps & { onClose: () => void }) {
  return (
    <FloatWindow title={props.t.identifier} at={at()} onClose={onClose}>
      <TicketBody {...props} />
    </FloatWindow>
  );
}

type TicketProps = { t: StatusTicket; district: string; onAsk?: (t: StatusTicket) => void };

// TicketBody is what a ticket's card shows, in its floating window or its
// floating group on the stage.
export function TicketBody({ t, district, onAsk }: TicketProps) {
  const st = statusOf(t);
  // A done ticket waits on nothing, whatever its blockers' states.
  const open = st === "done" ? [] : t.blockers.filter((b) => !b.satisfied);
  // The other reasons: those that name no blocker drawn below.
  const reasons = t.waitsOn.filter((w) => !open.some((b) => w.startsWith(`${b.identifier} `)));
  return (
    <>
      <div className="ttl">{t.title}</div>
      <span className="chip" style={{ borderColor: STATUS[st].color }}>{STATUS[st].meter}</span>
      <span className="chip">{t.state}</span> <span className="chip">{district}</span>
      <div className="kv">Owner</div>
      <div>{t.owner || "—"}</div>
      {/* A tracker-backed ticket has no lane until its project's cutover: its tracker queues it. */}
      {(t.lane || t.own) && (
        <>
          <div className="kv">Lane</div>
          <div>{t.lane || <i className="dim">none: nobody picks it up</i>}</div>
        </>
      )}
      {(open.length > 0 || t.waitsOn.length > 0) && (
        <>
          <div className="kv">Waits on</div>
          {open.map((b) => <BlockerLine key={b.identifier} b={b} />)}
          {reasons.length > 0 && <ul className="waits">{reasons.map((w) => <li key={w}>{w}</li>)}</ul>}
        </>
      )}
      <div className="kv">Book pages</div>
      {t.pages.length > 0
        ? <ul className="pages">{t.pages.map((p) => <li key={p.id}><PageLink p={p} /></li>)}</ul>
        : <i className="dim">none: this ticket isn't placed in a book</i>}
      {t.changes.length > 0 && (
        <>
          <div className="kv">Changes</div>
          <ChangeList changes={t.changes} href={(c) => changeHref(t.specUrl, c)} label="Changes" />
        </>
      )}
      <div className="kv">Labels</div>
      {t.labels.length > 0 ? t.labels.map((l) => <span key={l} className="chip">{l}</span>) : "—"}
      <div className="acts">
        {t.url && <OpenLink url={t.url} className="btn" />}
        {onAsk && <button type="button" onClick={() => onAsk(t)}>Ask the editor</button>}
      </div>
    </>
  );
}

// BlockerLine is one blocker and its state.
function BlockerLine({ b }: { b: StatusBlocker }) {
  const text = <><b>{b.identifier}</b> {b.title}</>;
  return (
    <div className="blocker">
      {b.url ? <OpenLink url={b.url}>{text}</OpenLink> : text} <span className="chip">{b.state}</span>
    </div>
  );
}

// BlockerCard is an outside blocker's card: what it is, its state, and the
// tickets it blocks.
export function BlockerCard({ onClose, ...props }: BlockerProps & { onClose: () => void }) {
  return (
    <FloatWindow title={props.b.identifier} at={at()} onClose={onClose}>
      <BlockerBody {...props} />
    </FloatWindow>
  );
}

type BlockerProps = { b: StatusBlocker; district: string; blocks: StatusTicket[]; onTicket: (t: StatusTicket) => void };

// BlockerBody is what an outside blocker's card shows.
export function BlockerBody({ b, district, blocks, onTicket }: BlockerProps) {
  return (
    <>
      <div className="ttl">{b.title || b.identifier}</div>
      <span className="chip" style={{ borderColor: BLOCKER_COLOR }}>Blocker</span>
      <span className="chip">{b.state}</span> <span className="chip">{district}</span>
      <div className="kv">Blocks</div>
      {blocks.map((t) => (
        <button type="button" key={t.identifier} className="row" onClick={() => onTicket(t)}>
          <span className="id">{t.identifier}</span><span className="t">{t.title}</span>
        </button>
      ))}
      {b.url && <div className="acts"><OpenLink url={b.url} className="btn" /></div>}
    </>
  );
}

// OpenLink links to a unit: its page in the Jam app (a path), or a
// tracker-backed unit's issue in its tracker, in a new tab. Without
// children it reads Open, or Open in <tracker>.
function OpenLink({ url, className, children }: { url: string; className?: string; children?: ReactNode }) {
  if (url.startsWith("/")) return <Link className={className} to={url}>{children ?? "Open"}</Link>;
  return <a className={className} href={url} target="_blank" rel="noreferrer">{children ?? `Open in ${trackerName(url)}`}</a>;
}
