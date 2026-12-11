import type { ReactNode } from "react";
import type { CardState, SessionCard as Card } from "../../api/types";
import { AssistantMark } from "../../conversation/AssistantMark";
import { useNow, useStateHistory, WINDOW_MS, type Point } from "./history";
import "./card.css";

// SessionCard is a session's status card (docs/superpowers/specs/
// 2026-10-30-session-status-card-design.md): the agent icon and its context
// bar, name, state pill and count icons; the mission and focus; and a
// sparkline of its recent states. Compact is the rail's size.

// level is a state's height on the sparkline, 0 (bottom) to 4.
const level: Record<string, number> = { thinking: 4, working: 3, waiting: 2, idle: 1, sleeping: 0 };

// contextColor shades the context bar from green (low) through yellow to red.
export function contextColor(pct: number): string {
  const hue = Math.max(0, 120 - Math.max(0, pct - 30) * (120 / 60));
  return `hsl(${Math.round(hue)} 70% 45%)`;
}

// onName makes the name a control (the rail's: it opens the session view).
export function SessionCard({ card, compact = false, onName }: { card: Card; compact?: boolean; onName?: () => void }) {
  const points = useStateHistory(card);
  const now = useNow();
  const { used, window } = card.context;
  const pct = window > 0 ? Math.min(100, Math.round((used * 100) / window)) : 0;
  return (
    // The session's color is the card's left border (metafore/books/architecture/usage/jam/session-colors.md).
    <div className="sc" data-compact={compact || undefined} style={card.color ? { borderLeftColor: card.color } : undefined}>
      <div className="sc-top">
        {/* A robot silhouette until real agent icons. */}
        <div className="sc-icon" aria-hidden>
          <svg viewBox="0 0 24 24">
            <path d="M11 2.5a1 1 0 1 1 2 0V4h3.5A3.5 3.5 0 0 1 20 7.5v6a3.5 3.5 0 0 1-3.5 3.5h-9A3.5 3.5 0 0 1 4 13.5v-6A3.5 3.5 0 0 1 7.5 4H11V2.5zM9 8.5a1.5 1.5 0 1 0 0 3 1.5 1.5 0 0 0 0-3zm6 0a1.5 1.5 0 1 0 0 3 1.5 1.5 0 0 0 0-3zM2 9h1v4H2a1 1 0 0 1-1-1v-2a1 1 0 0 1 1-1zm19 0h1a1 1 0 0 1 1 1v2a1 1 0 0 1-1 1h-1V9zM7 18h10a2 2 0 0 1 2 2v2H5v-2a2 2 0 0 1 2-2z" />
          </svg>
        </div>
        {window > 0 && (
          <div className="sc-ctx" data-hot={pct >= 85 || undefined} title={`context ${pct}% full`}>
            <div className="sc-ctx-fill" style={{ height: `${pct}%`, background: contextColor(pct) }} />
          </div>
        )}
        <div className="sc-main">
          {onName
            ? (
              // A span, not a button: the rail row around it is itself a link or a button.
              <span className="sc-name" data-link role="button" tabIndex={0} title={card.name} aria-label={`Open ${card.name}'s session view`}
                onClick={(e) => { e.preventDefault(); e.stopPropagation(); onName(); }}
                onKeyDown={(e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); e.stopPropagation(); onName(); } }}>
                {card.name}
              </span>
            )
            : <div className="sc-name" title={card.name}>{card.name}</div>}
          <span className="sc-pill" data-state={card.state} title={card.tool ? `${card.pill}: ${card.tool}` : card.pill}>{card.pill}</span>
          <Counts c={card.counts} />
        </div>
      </div>
      {card.mission && <div className="sc-mission" title={card.mission}>{card.mission}</div>}
      {card.focus && (
        <div className="sc-focus" title={card.focus}>
          <span className="sc-focus-text">{card.focus}</span>
          {card.focus_by === "assistant" && <AssistantMark tip={`Set by ${card.name}'s assistant`} />}
        </div>
      )}
      <Sparkline points={points} now={Math.max(now, points.at(-1)!.at)} />
    </div>
  );
}

function Counts({ c }: { c: Card["counts"] }) {
  // [count, kind, one, many, icon]
  const items: [number, string, string, string, ReactNode][] = [
    [c.asks, "ask", "open ask", "open asks", <path key="a" d="M2 3.5h12v7H7l-3 3v-3H2zM8 5v2.5M8 9h.01" />],
    [c.alarms, "alarm", "alarm", "alarms", <path key="a" d="M8 4a5 5 0 1 0 0 10A5 5 0 0 0 8 4zM8 6.5V9l1.5 1.5M2.5 3.5l2-1.5M13.5 3.5l-2-1.5" />],
    [c.previews, "preview", "preview", "previews", <path key="p" d="M1 8s2.5-5 7-5 7 5 7 5-2.5 5-7 5-7-5-7-5zM8 6a2 2 0 1 0 0 4 2 2 0 0 0 0-4z" />],
    [c.processes, "process", "kept process", "kept processes", <path key="k" d="M2 2.5h12v11H2zM4 6l2 2-2 2M7.5 10.5h4" />],
    [c.subagents, "subagent", "subagent", "subagents", <rect key="s" x="2.5" y="2.5" width="11" height="11" rx="3" />],
  ];
  const shown = items.filter(([n]) => n > 0);
  if (shown.length === 0) return null;
  return (
    <div className="sc-counts">
      {shown.map(([n, kind, one, many, icon]) => (
        <span key={kind} className="sc-count" data-kind={kind} title={`${n} ${n === 1 ? one : many}`}>
          <svg viewBox="0 0 16 16" aria-hidden>{icon}</svg>
          {n}
        </span>
      ))}
    </div>
  );
}

const W = 400;
const H = 40;
const y = (s: CardState) => 4 + (4 - (level[s] ?? 1)) * ((H - 8) / 4);

// Sparkline is points as a step line over the last WINDOW_MS, each run in its
// state's colour, with a dashed mark at each init.
export function Sparkline({ points, now }: { points: Point[]; now: number }) {
  const from = now - WINDOW_MS;
  const x = (at: number) => Math.max(0, Math.min(W, ((at - from) / WINDOW_MS) * W));
  const runs = points.map((p, i) => {
    const x1 = x(p.at), x2 = x(points[i + 1]?.at ?? now);
    return { p, x1, x2 };
  });
  const last = points.at(-1);
  return (
    <svg className="sc-spark" viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" role="img"
      aria-label={last ? `recent states, now ${last.state}` : "recent states"}>
      {runs.map(({ p, x1, x2 }, i) => (
        <g key={i}>
          {i > 0 && <line className="sc-step" x1={x1} x2={x1} y1={y(points[i - 1]!.state)} y2={y(p.state)} />}
          <line className="sc-run" data-state={p.state} x1={x1} x2={x2} y1={y(p.state)} y2={y(p.state)} />
          {p.mark && <line className="sc-mark" x1={x1} x2={x1} y1={0} y2={H} />}
        </g>
      ))}
    </svg>
  );
}
