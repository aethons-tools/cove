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

// MAX_BARS is the most bars the tab draws: past it, the newest (the page's
// 20,000, as the server caps its answer).
export const MAX_BARS = 20_000;
// IDLE_MIN_MS is the shortest idle stretch Compress idle shortens.
export const IDLE_MIN_MS = 60_000;

// capped is view with at most MAX_BARS spans, the newest by start, and
// whether it left any out.
export function capped(view: TimelineView): { view: TimelineView; capped: boolean } {
  const spans = view.spans ?? [];
  if (spans.length <= MAX_BARS) return { view, capped: false };
  const newest = [...spans].sort((a, b) => Date.parse(a.start) - Date.parse(b.start)).slice(-MAX_BARS);
  return { view: { ...view, spans: newest }, capped: true };
}

// Gap is an idle stretch Compress idle shortens, in ms since the epoch.
export interface Gap { from: number; to: number }

// idleGaps is each stretch of [from, to] longer than IDLE_MIN_MS that no
// span covers but the status lane's idle ones (idle while a subagent works
// isn't idle).
export function idleGaps(view: TimelineView, from: number, to: number): Gap[] {
  const lanes = new Map((view.lanes ?? []).map((l) => [l.id, l]));
  const busy: [number, number][] = [];
  for (const s of view.spans ?? []) {
    const lane = lanes.get(s.lane);
    if (!lane || (lane.kind === "status" && s.state === "idle")) continue;
    const a = Math.max(from, Date.parse(s.start)), b = Math.min(to, s.end ? Date.parse(s.end) : to);
    if (b >= a) busy.push([a, b]);
  }
  busy.sort((x, y) => x[0] - y[0]);
  const out: Gap[] = [];
  let at = from;
  for (const [a, b] of [...busy, [to, to] as [number, number]]) {
    if (a - at > IDLE_MIN_MS) out.push({ from: at, to: a });
    at = Math.max(at, b);
  }
  return out;
}

// Scale places times on the drawn width: x is a time's place in percent
// (clamped to [from, to]), at the time at a place. Each gap takes a narrow
// share of the width, so the rest gets more.
export interface Scale { from: number; to: number; gaps: Gap[]; x: (ms: number) => number; at: (pct: number) => number }

// GAP_SHARE is the width a gap takes: 2%, and all of them at most half.
const GAP_SHARE = 0.02;

// scale places [from, to] on the width, with gaps (sorted, inside it, apart)
// shortened; none means a linear scale.
export function scale(from: number, to: number, gaps: Gap[] = []): Scale {
  const range = Math.max(1, to - from);
  const idle = gaps.reduce((n, g) => n + g.to - g.from, 0);
  const share = gaps.length && range > idle ? Math.min(GAP_SHARE, 0.5 / gaps.length) : 0;
  if (!share) {
    return {
      from, to, gaps: [],
      x: (ms) => ((Math.min(to, Math.max(from, ms)) - from) / range) * 100,
      at: (pct) => from + (Math.min(100, Math.max(0, pct)) / 100) * range,
    };
  }
  // Pieces of real time [a, b] drawn over [va, vb] of total, gaps as g each.
  const total = (range - idle) / (1 - share * gaps.length), g = share * total;
  const pieces: { a: number; b: number; va: number; vb: number }[] = [];
  let a = from, va = 0;
  for (const gap of gaps) {
    pieces.push({ a, b: gap.from, va, vb: va + gap.from - a });
    va += gap.from - a;
    pieces.push({ a: gap.from, b: gap.to, va, vb: va + g });
    va += g;
    a = gap.to;
  }
  pieces.push({ a, b: to, va, vb: total });
  return {
    from, to, gaps,
    x: (ms) => {
      const t = Math.min(to, Math.max(from, ms));
      const p = pieces.find((q) => t <= q.b) ?? pieces[pieces.length - 1]!;
      const v = p.b > p.a ? p.va + ((t - p.a) / (p.b - p.a)) * (p.vb - p.va) : p.va;
      return (v / total) * 100;
    },
    at: (pct) => {
      const v = (Math.min(100, Math.max(0, pct)) / 100) * total;
      const p = pieces.find((q) => v <= q.vb) ?? pieces[pieces.length - 1]!;
      return p.vb > p.va ? p.a + ((v - p.va) / (p.vb - p.va)) * (p.b - p.a) : p.a;
    },
  };
}

// windowScale is view's whole window, linear.
export const windowScale = (view: TimelineView) => scale(Date.parse(view.since), Date.parse(view.until));

// Bar is a span placed on its lane: left and width in percent of the scale.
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

// ancestorsOf is a lane's subagents, innermost first.
function ancestorsOf(byId: Map<string, TimelineLane>, l: TimelineLane): string[] {
  const out: string[] = [];
  for (let p = byId.get(l.parent); p && !out.includes(p.id); p = byId.get(p.parent)) out.push(p.id);
  return out;
}

// rows places view's spans that cross sc on their lanes, in the server's
// drawing order, leaving out the lanes under a folded subagent.
export function rows(view: TimelineView, folded: ReadonlySet<string>, sc: Scale = windowScale(view)): Row[] {
  const until = Date.parse(view.until);
  const lanes = view.lanes ?? [];
  const byId = new Map(lanes.map((l) => [l.id, l]));
  const children = new Set(lanes.map((l) => l.parent).filter(Boolean));
  const bars = new Map<string, Bar[]>();
  for (const s of view.spans ?? []) {
    const lane = byId.get(s.lane);
    if (!lane) continue;
    const start = Date.parse(s.start);
    const a = Math.max(sc.from, start), b = Math.min(sc.to, s.end ? Date.parse(s.end) : until);
    if (b < a) continue;
    const left = sc.x(a);
    const bar: Bar = {
      span: s, left, width: sc.x(b) - left,
      tip: tipOf(lane, s, until), when: `from ${hhmmss(start)}${s.end ? "" : ", still open"}`,
    };
    const list = bars.get(s.lane);
    if (list) list.push(bar);
    else bars.set(s.lane, [bar]);
  }
  const out: Row[] = [];
  for (const l of lanes) {
    const up = ancestorsOf(byId, l);
    if (up.some((id) => folded.has(id))) continue;
    out.push({ lane: l, depth: up.length, folds: l.kind === "subagent" && children.has(l.id), bars: bars.get(l.id) ?? [] });
  }
  return out;
}

// Tick is a time axis label at left percent of the scale.
export interface Tick { left: number; label: string }
const STEPS_S = [1, 2, 5, 10, 15, 30, 60, 120, 300, 600, 900, 1800, 3600, 7200, 10800, 21600];

// ticks labels sc's axis with at most max round times, none inside a gap.
export function ticks(sc: Scale, max = 8): Tick[] {
  const { from, to, gaps } = sc;
  if (!(to > from)) return [];
  // The time the width shows, as if it were all like the stretches between gaps.
  const idle = gaps.reduce((n, g) => n + g.to - g.from, 0), gapPct = gaps.reduce((n, g) => n + sc.x(g.to) - sc.x(g.from), 0);
  const shown = (to - from - idle) / Math.max(0.01, 1 - gapPct / 100);
  const step = (STEPS_S.find((s) => shown / (s * 1000) <= max) ?? 21600) * 1000;
  const label = step < 60_000 ? hhmmss : hhmm;
  // Round to the local clock's step, not UTC's (a zone off by half an hour).
  const off = new Date(from).getTimezoneOffset() * 60_000;
  const out: Tick[] = [];
  for (let t = Math.ceil((from - off) / step) * step + off; t <= to; t += step) {
    if (gaps.some((g) => t > g.from && t < g.to)) continue;
    const left = sc.x(t);
    // Gaps bring ticks on either side close: keep them a label apart.
    if (out.length && left - out[out.length - 1]!.left < 60 / max) continue;
    out.push({ left, label: label(t) });
  }
  return out;
}

// fmtIdle is a gap's label, to the nearest minute: 12 min, 1 h, 1 h 5 min.
export function fmtIdle(ms: number): string {
  const m = Math.round(ms / 60_000);
  if (m < 60) return `${m} min`;
  return m % 60 ? `${Math.floor(m / 60)} h ${m % 60} min` : `${m / 60} h`;
}

// markTip is a mark's tooltip: what it was, and when.
export function markTip(m: TimelineMark): string {
  const what = m.label ? `${MARK_LABEL[m.kind]} — ${m.label}` : MARK_LABEL[m.kind];
  return `${what} · ${hhmmss(Date.parse(m.at))}`;
}

// markLeft is a mark's place in percent of sc; null outside it.
export function markLeft(sc: Scale, m: TimelineMark): number | null {
  const at = Date.parse(m.at);
  if (at < sc.from || at > sc.to || sc.to <= sc.from) return null;
  return sc.x(at);
}

// TableRow is a bar as the Table lists it: its lane (under its subagents),
// when it started, and how long it took (so far, when open).
export interface TableRow { key: string; lane: string; order: number; start: number; dur: number; what: string; error: boolean; open: boolean }
export type SortBy = "lane" | "start" | "duration";

// tableRows is the spans that cross [from, to], as the Table lists them.
export function tableRows(view: TimelineView, from: number, to: number): TableRow[] {
  const until = Date.parse(view.until);
  const lanes = view.lanes ?? [];
  const byId = new Map(lanes.map((l) => [l.id, l]));
  const order = new Map(lanes.map((l, i) => [l.id, i]));
  const out: TableRow[] = [];
  (view.spans ?? []).forEach((s, i) => {
    const lane = byId.get(s.lane);
    if (!lane) return;
    const start = Date.parse(s.start), end = s.end ? Date.parse(s.end) : until;
    if (end < from || start > to) return;
    const path = [...ancestorsOf(byId, lane).reverse().map((id) => byId.get(id)!.label), lane.label].join(" › ");
    out.push({
      key: `${i}`, lane: path, order: order.get(lane.id)!, start, dur: end - start,
      what: lane.kind === "status" && s.state ? STATE_LABEL[s.state] : s.label && s.label !== lane.label ? s.label : "",
      error: !!s.error, open: !s.end,
    });
  });
  return out;
}

// sortRows sorts rows by a column, ties by start; desc reverses the column.
export function sortRows(rs: TableRow[], by: SortBy, desc: boolean): TableRow[] {
  const col = (r: TableRow) => (by === "lane" ? r.order : by === "start" ? r.start : r.dur);
  return [...rs].sort((a, b) => (col(a) - col(b)) * (desc ? -1 : 1) || a.start - b.start);
}
