// The Timeline tab's data (GET api/sessions/{id}/timeline, the architecture
// book's session-view page, Timeline): sessionview.TimelineView, which tygo
// doesn't generate, and what the tab derives from it to draw. The server
// derives the spans; this only places them.

export type LaneKind = "status" | "model" | "tool" | "background" | "subagent";
export type StatusState = "starting" | "working" | "compacting" | "idle" | "idle-subagent";
export type MarkKind = "wake" | "command" | "restart" | "gap";

export interface TimelineLane { id: string; kind: LaneKind; label: string; parent: string }
export interface TimelineSpan {
  lane: string; start: string; end: string | null; state?: StatusState; label?: string; error?: boolean; stream: string; seq: number;
}
export interface TimelineMark { at: string; kind: MarkKind; label: string }
// Go's nil slices come as null.
export interface TimelineView {
  since: string; until: string; lanes: TimelineLane[] | null; spans: TimelineSpan[] | null; marks: TimelineMark[] | null; truncated: boolean;
}

export const WINDOWS = [1, 6, 24] as const;
export type WindowHours = (typeof WINDOWS)[number];

export const STATE_LABEL: Record<StatusState, string> = {
  starting: "Starting", working: "Working", compacting: "Compacting", idle: "Idle", "idle-subagent": "Idle, subagent working",
};
export const MARK_LABEL: Record<MarkKind, string> = { wake: "Woken", command: "Command", restart: "Restarted", gap: "Lost events" };

// fmtSpan is a span's length: 0.4 s, 12.4 s, 3 min 2 s, 1 h 5 min.
export function fmtSpan(ms: number): string {
  const v = Math.max(0, ms);
  if (v < 60_000) return `${(v / 1000).toFixed(1)} s`;
  const s = Math.floor(v / 1000);
  if (s < 3600) return `${Math.floor(s / 60)} min ${s % 60} s`;
  return `${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} min`;
}

// hhmmss and hhmm are a local time of day.
export const hhmmss = (ms: number) => new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
export const hhmm = (ms: number) => new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false });

// Bar is a span placed on its lane: left and width in percent of the window.
export interface Bar { span: TimelineSpan; left: number; width: number; tip: string; when: string }
// Row is one lane as drawn: depth under subagents, whether it folds
// (a subagent with rows under it), and its bars.
export interface Row { lane: TimelineLane; depth: number; folds: boolean; bars: Bar[] }

// tipOf is a span's tooltip's first line, for example
// `Bash · 12.4 s · git fetch origin`; an open span's length is so far.
export function tipOf(lane: TimelineLane, s: TimelineSpan, untilMs: number): string {
  const start = Date.parse(s.start);
  const end = s.end ? Date.parse(s.end) : untilMs;
  const dur = fmtSpan(end - start) + (s.end ? "" : " so far");
  const what = lane.kind === "status" && s.state ? STATE_LABEL[s.state] : lane.label;
  const parts = [what, dur];
  if (s.label && s.label !== lane.label) parts.push(s.label);
  if (s.error) parts.push("failed");
  return parts.join(" · ");
}

// rows places view's spans on its lanes, in the server's drawing order,
// leaving out the lanes under a folded subagent.
export function rows(view: TimelineView, folded: ReadonlySet<string>): Row[] {
  const since = Date.parse(view.since), until = Date.parse(view.until);
  const range = Math.max(1, until - since);
  const lanes = view.lanes ?? [];
  const byId = new Map(lanes.map((l) => [l.id, l]));
  const children = new Set(lanes.map((l) => l.parent).filter(Boolean));
  const ancestors = (l: TimelineLane): string[] => {
    const out: string[] = [];
    for (let p = byId.get(l.parent); p && !out.includes(p.id); p = byId.get(p.parent)) out.push(p.id);
    return out;
  };
  const bars = new Map<string, Bar[]>();
  for (const s of view.spans ?? []) {
    const lane = byId.get(s.lane);
    if (!lane) continue;
    const start = Date.parse(s.start);
    const a = Math.max(since, start), b = Math.min(until, s.end ? Date.parse(s.end) : until);
    if (b < a) continue;
    const bar: Bar = {
      span: s, left: ((a - since) / range) * 100, width: ((b - a) / range) * 100,
      tip: tipOf(lane, s, until), when: `from ${hhmmss(start)}${s.end ? "" : ", still open"}`,
    };
    const list = bars.get(s.lane);
    if (list) list.push(bar);
    else bars.set(s.lane, [bar]);
  }
  const out: Row[] = [];
  for (const l of lanes) {
    const up = ancestors(l);
    if (up.some((id) => folded.has(id))) continue;
    out.push({ lane: l, depth: up.length, folds: l.kind === "subagent" && children.has(l.id), bars: bars.get(l.id) ?? [] });
  }
  return out;
}

// Tick is a time axis label at left percent of the window.
export interface Tick { left: number; label: string }
const STEPS_MIN = [1, 2, 5, 10, 15, 30, 60, 120, 180, 360];

// ticks labels the window's axis with at most max round times.
export function ticks(sinceIso: string, untilIso: string, max = 8): Tick[] {
  const since = Date.parse(sinceIso), until = Date.parse(untilIso);
  const range = until - since;
  if (!(range > 0)) return [];
  const step = (STEPS_MIN.find((m) => range / (m * 60_000) <= max) ?? 360) * 60_000;
  // Round to the local clock's step, not UTC's (a zone off by half an hour).
  const off = new Date(since).getTimezoneOffset() * 60_000;
  const out: Tick[] = [];
  for (let t = Math.ceil((since - off) / step) * step + off; t <= until; t += step) {
    out.push({ left: ((t - since) / range) * 100, label: hhmm(t) });
  }
  return out;
}

// markTip is a mark's tooltip: what it was, and when.
export function markTip(m: TimelineMark): string {
  const what = m.label ? `${MARK_LABEL[m.kind]} — ${m.label}` : MARK_LABEL[m.kind];
  return `${what} · ${hhmmss(Date.parse(m.at))}`;
}

// markLeft is a mark's place in percent of the window; null outside it.
export function markLeft(view: TimelineView, m: TimelineMark): number | null {
  const since = Date.parse(view.since), until = Date.parse(view.until), at = Date.parse(m.at);
  if (at < since || at > until || until <= since) return null;
  return ((at - since) / (until - since)) * 100;
}
