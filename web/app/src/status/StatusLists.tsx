import type { StatusTicket } from "../api/types";
import { MORNING, STATUS, statusOf } from "./statuses";

type Props = {
  tickets: StatusTicket[];
  onTicket: (t: StatusTicket) => void;
  onHover: (identifier: string) => void; // "" = none
  hidden?: boolean; // on the Board: kept, so its folds stay as they were
};

// StatusLists is the left HUD: the tickets by status, in the order of the
// morning. Planning and done start folded. A blocked or waiting row says,
// in its status's color, what it waits on, and hovering a row highlights its
// marker.
export function StatusLists({ tickets, onTicket, onHover, hidden }: Props) {
  return (
    <nav className="hud lists" aria-label="Work" hidden={hidden}>
      <div className="hdr">Work</div>
      {MORNING.map((st) => {
        const mine = tickets.filter((t) => statusOf(t) === st);
        return (
          <details key={st} className="grp" open={st !== "plan" && st !== "done"}>
            <summary>
              <span className="dot" style={{ background: STATUS[st].color }} />{STATUS[st].list}<span className="n">{mine.length}</span>
            </summary>
            <ul aria-label={STATUS[st].list}>
              {mine.map((t) => (
                <li key={t.identifier}>
                  <button type="button" className="row" onClick={() => onTicket(t)} onMouseEnter={() => onHover(t.identifier)}
                    onMouseLeave={() => onHover("")} onFocus={() => onHover(t.identifier)} onBlur={() => onHover("")}>
                    <span className="id">{t.identifier}</span>
                    <span className="t" title={t.title}>
                      {t.title}
                      {(st === "blocked" || st === "waiting") && t.waitsOn.length > 0 &&
                        <span className="why" style={{ color: STATUS[st].color }}>waits on {t.waitsOn.join(", ")}</span>}
                    </span>
                  </button>
                </li>
              ))}
            </ul>
          </details>
        );
      })}
    </nav>
  );
}
