import { Button, Group, Loader, SegmentedControl, Stack, Table, Text, UnstyledButton } from "@mantine/core";
import { useElementSize } from "@mantine/hooks";
import { useMemo, useRef, useState, type FocusEvent, type MouseEvent, type PointerEvent } from "react";
import {
  capped, fmtIdle, fmtSpan, hhmmss, idleGaps, markLeft, markTip, rows, scale, sortRows, tableRows, ticks, WINDOWS,
  type Bar, type Row, type Scale, type SortBy, type TimelineView, type WindowHours,
} from "./model";
import { useTimeline } from "./useTimeline";
import "./timeline.css";

// colorOf is a bar's legend color.
const colorOf = (r: Row, b: Bar) =>
  r.lane.kind === "status" ? b.span.state ?? "working" : b.span.error ? "error" : r.lane.kind;

const LEGEND: [string, string][] = [
  ["starting", "Starting"], ["working", "Working"], ["compacting", "Compacting"], ["idle", "Idle"], ["idle-subagent", "Idle, subagent working"],
  ["model", "Model"], ["tool", "Tool call"], ["error", "Failed call"], ["background", "Background task"], ["subagent", "Subagent"],
];
const MARK_LEGEND: [string, string][] = [["wake", "Wake"], ["command", "Command"], ["restart", "Restart"], ["gap", "Lost events"]];

// Span is a stretch of time, in ms since the epoch.
interface Span { from: number; to: number }
// A drag zooms in only across MIN_DRAG_PX or more, on MIN_ZOOM_MS or more:
// a wobble during a click doesn't.
const MIN_DRAG_PX = 4;
const MIN_ZOOM_MS = 1000;
// TABLE_PAGE is how many rows the Table shows at first, and Show more adds.
const TABLE_PAGE = 1000;

// clip is the zoomed stretch inside view's window; null when there's no
// zoom, or the window has moved past it.
function clip(view: TimelineView, zoom: Span | null): Span | null {
  if (!zoom) return null;
  const from = Math.max(Date.parse(view.since), zoom.from), to = Math.min(Date.parse(view.until), zoom.to);
  return to > from ? { from, to } : null;
}

// TimelineTab is the session pane's Timeline tab: the bar (window, Reset
// zoom, Compress idle, Table), then the session's lanes of spans on a time
// axis, with its marks and a legend, or the same bars as a table.
// live: the session runs, so the timeline grows (useTimeline).
export default function TimelineTab({ id, live }: { id: string; live: boolean }) {
  const [hours, setHours] = useState<WindowHours>(1);
  // The zoom is the session's it was made on: another session's view starts whole.
  const [zoomed, setZoomed] = useState<{ id: string; span: Span } | null>(null);
  const [compress, setCompress] = useState(false);
  const [table, setTable] = useState(false);
  const q = useTimeline(id, hours, live);
  const cap = useMemo(() => (q.data ? capped(q.data) : null), [q.data]);
  const zoom = cap && zoomed?.id === id ? clip(cap.view, zoomed.span) : null;
  const setZoom = (span: Span | null) => setZoomed(span && { id, span });
  return (
    <Stack gap="xs">
      <Group gap="xs">
        <SegmentedControl size="xs" aria-label="Window" value={String(hours)} onChange={(v) => { setHours(Number(v) as WindowHours); setZoom(null); }}
          data={WINDOWS.map((h) => ({ value: String(h), label: `${h} h` }))} />
        <Button size="compact-xs" variant="default" disabled={!zoom} onClick={() => setZoom(null)}>Reset zoom</Button>
        <Button size="compact-xs" variant={compress ? "light" : "subtle"} aria-pressed={compress} onClick={() => setCompress(!compress)}>Compress idle</Button>
        <Button size="compact-xs" variant={table ? "light" : "subtle"} aria-pressed={table} onClick={() => setTable(!table)}>Table</Button>
      </Group>
      {q.isPending
        ? <Loader size="sm" />
        : q.data === undefined
          ? <Text size="sm" c="red">{q.error?.message}</Text>
          : cap === null
            ? <Text size="sm" c="dimmed">No events in the last {hours} h, or this Jam doesn't record session events.</Text>
            : <>
                {(cap.view.truncated || cap.capped) && <Text size="sm" c="yellow.8" role="status">This window holds more than the timeline can draw (20,000 bars or 200,000 events): it shows the newest ones.</Text>}
                <Drawn view={cap.view} zoom={zoom} compress={compress} table={table} onZoom={setZoom} />
              </>}
    </Stack>
  );
}

// Drawn is the view over the zoomed stretch (clipped to the window), else
// the whole window, as lanes or as a table.
function Drawn({ view, zoom, compress, table, onZoom }: { view: TimelineView; zoom: Span | null; compress: boolean; table: boolean; onZoom: (s: Span) => void }) {
  const from = zoom?.from ?? Date.parse(view.since), to = zoom?.to ?? Date.parse(view.until);
  const sc = useMemo(() => scale(from, to, compress ? idleGaps(view, from, to) : []), [view, from, to, compress]);
  if (table) return <BarTable view={view} from={from} to={to} />;
  return <><Lanes view={view} sc={sc} onZoom={onZoom} /><Legend /></>;
}

interface Tip { text: string; x: number; y: number }
// Sel is a drag across the axis, from a to b in percent of the axis, which
// starts at left and is width px wide.
interface Sel { a: number; b: number; left: number; width: number }

// Lanes draws the view on sc: one row per lane (a subagent's rows under it,
// folded by clicking its name), the time axis, the marks and idle gaps
// across the rows. One tooltip follows the pointer over the bars, marks and
// gaps (their data-tip), and shows under a bar or mark that has focus: they
// are tab stops, read by their aria-label. A drag across the axis zooms in
// (onZoom).
export function Lanes({ view, sc, onZoom }: { view: TimelineView; sc: Scale; onZoom?: (s: Span) => void }) {
  const [folded, setFolded] = useState<ReadonlySet<string>>(new Set());
  const [tip, setTip] = useState<Tip | null>(null);
  const [sel, setSel] = useState<Sel | null>(null);
  const box = useRef<HTMLDivElement>(null);
  const drawn = useMemo(() => rows(view, folded, sc), [view, folded, sc]);
  // A label about every 64px of the axis (6 before it's measured).
  const { ref: trackRef, width } = useElementSize();
  const most = width ? Math.max(2, Math.floor(width / 64)) : 6;
  const axis = useMemo(() => ticks(sc, most), [sc, most]);
  const fold = (lane: string) => setFolded((f) => {
    const next = new Set(f);
    if (!next.delete(lane)) next.add(lane);
    return next;
  });
  const over = (e: MouseEvent) => {
    const el = (e.target as HTMLElement).closest<HTMLElement>("[data-tip]");
    if (!el || !box.current) return setTip(null);
    const r = el.getBoundingClientRect(), b = box.current.getBoundingClientRect();
    setTip({ text: el.dataset.tip!, x: Math.max(0, e.clientX - b.left), y: r.bottom - b.top + 4 });
  };
  // A focused bar or mark has no pointer: its tooltip starts at its left edge.
  const focus = (e: FocusEvent) => {
    const el = e.target as HTMLElement;
    if (!el.dataset.tip || !box.current) return;
    const r = el.getBoundingClientRect(), b = box.current.getBoundingClientRect();
    setTip({ text: el.dataset.tip, x: Math.max(0, r.left - b.left), y: r.bottom - b.top + 4 });
  };
  // A drag across the axis: the pointer is captured, so it ends on the axis
  // wherever it's let go.
  const pct = (d: Sel, x: number) => Math.min(100, Math.max(0, ((x - d.left) / d.width) * 100));
  const down = (e: PointerEvent<HTMLDivElement>) => {
    const r = e.currentTarget.getBoundingClientRect();
    if (e.button !== 0 || !onZoom || r.width <= 0) return;
    e.preventDefault();
    e.currentTarget.setPointerCapture?.(e.pointerId);
    const d = { a: 0, b: 0, left: r.left, width: r.width };
    d.a = d.b = pct(d, e.clientX);
    setSel(d);
  };
  const move = (e: PointerEvent<HTMLDivElement>) => {
    if (sel) setSel({ ...sel, b: pct(sel, e.clientX) });
  };
  const up = (e: PointerEvent<HTMLDivElement>) => {
    if (!sel || !onZoom) return;
    setSel(null);
    const b = pct(sel, e.clientX);
    if ((Math.abs(b - sel.a) / 100) * sel.width < MIN_DRAG_PX) return;
    const from = sc.at(Math.min(sel.a, b)), to = sc.at(Math.max(sel.a, b));
    if (to - from >= MIN_ZOOM_MS) onZoom({ from, to });
  };
  return (
    <div className="tl" ref={box} role="group" aria-label="Timeline" onMouseOver={over} onMouseMove={over} onMouseLeave={() => setTip(null)}
      onFocus={focus} onBlur={() => setTip(null)}>
      <div className="tl-axis">
        <span className="tl-label" />
        <div className="tl-track" ref={trackRef} data-zoom={onZoom ? "" : undefined} title={onZoom ? "Drag to zoom in" : undefined} 
          onPointerDown={down} onPointerMove={move} onPointerUp={up} onPointerCancel={() => setSel(null)}>
          {axis.map((t) => <span key={t.left} className="tl-tick" style={{ left: `${t.left}%` }}>{t.label}</span>)}
          {sc.gaps.map((g) => <span key={g.from} className="tl-gaplabel" style={{ left: `${(sc.x(g.from) + sc.x(g.to)) / 2}%` }}>{fmtIdle(g.to - g.from)}</span>)}
        </div>
      </div>
      <div className="tl-grid">
        {drawn.map((r) => (
          <div key={r.lane.id} className="tl-row" role="group" aria-label={r.lane.label} data-lane={r.lane.kind}>
            <span className="tl-label" style={{ paddingLeft: r.depth * 12 }} title={`${r.lane.kind}: ${r.lane.label}`}>
              {r.folds
                ? <button type="button" aria-expanded={!folded.has(r.lane.id)} onClick={() => fold(r.lane.id)}>
                    {folded.has(r.lane.id) ? "▸" : "▾"} {r.lane.label}
                  </button>
                : r.lane.label}
            </span>
            <div className="tl-track">
              {r.bars.map((b, i) => (
                <span key={i} className="tl-bar" tabIndex={0} role="img" data-c={colorOf(r, b)} data-open={b.span.end ? undefined : ""}
                  style={{ left: `${b.left}%`, width: `${b.width}%` }} data-tip={`${b.tip}\n${b.when}`} aria-label={`${b.tip} (${b.when})`} />
              ))}
            </div>
          </div>
        ))}
        <div className="tl-marks">
          {sc.gaps.map((g) => {
            const text = `Idle · ${fmtSpan(g.to - g.from)} · from ${hhmmss(g.from)}`;
            return <span key={g.from} className="tl-gap" style={{ left: `${sc.x(g.from)}%`, width: `${sc.x(g.to) - sc.x(g.from)}%` }} data-tip={text} aria-label={text} />;
          })}
          {(view.marks ?? []).map((m, i) => {
            const left = markLeft(sc, m);
            if (left === null) return null;
            const text = markTip(m);
            return <span key={i} className="tl-mark" tabIndex={0} role="img" data-kind={m.kind} data-c={m.kind} style={{ left: `${left}%` }} data-tip={text} aria-label={text} />;
          })}
          {sel && <span className="tl-sel" style={{ left: `${Math.min(sel.a, sel.b)}%`, width: `${Math.abs(sel.b - sel.a)}%` }} />}
        </div>
      </div>
      {tip && <div className="tl-tip" role="tooltip" style={{ left: tip.x, top: tip.y }}>{tip.text}</div>}
    </div>
  );
}

const COLUMNS: [SortBy, string][] = [["lane", "Lane"], ["start", "Start"], ["duration", "Duration"]];

// BarTable lists the bars that cross [from, to], one row each, sorted by
// the column header last clicked (again to reverse); start at first. It
// shows TABLE_PAGE rows, and Show more adds as many.
function BarTable({ view, from, to }: { view: TimelineView; from: number; to: number }) {
  const [sort, setSort] = useState<{ by: SortBy; desc: boolean }>({ by: "start", desc: false });
  const [shown, setShown] = useState(TABLE_PAGE);
  const list = useMemo(() => sortRows(tableRows(view, from, to), sort.by, sort.desc), [view, from, to, sort]);
  return (
    <>
    <Table className="tl-table" verticalSpacing={2} fz="xs" aria-label="Timeline bars" stickyHeader>
      <Table.Thead>
        <Table.Tr>
          {COLUMNS.map(([by, label]) => (
            <Table.Th key={by} aria-sort={sort.by === by ? (sort.desc ? "descending" : "ascending") : "none"}>
              <UnstyledButton fz="xs" fw={600} onClick={() => setSort({ by, desc: sort.by === by && !sort.desc })}>
                {label} <span aria-hidden>{sort.by === by ? (sort.desc ? "▾" : "▴") : ""}</span>
              </UnstyledButton>
            </Table.Th>
          ))}
          <Table.Th>What</Table.Th>
        </Table.Tr>
      </Table.Thead>
      <Table.Tbody>
        {list.slice(0, shown).map((r) => (
          <Table.Tr key={r.key} data-error={r.error ? "" : undefined}>
            <Table.Td>{r.lane}</Table.Td>
            <Table.Td>{hhmmss(r.start)}</Table.Td>
            <Table.Td>{fmtSpan(r.dur)}{r.open ? " so far" : ""}</Table.Td>
            <Table.Td>{r.what}{r.error ? " (failed)" : ""}</Table.Td>
          </Table.Tr>
        ))}
      </Table.Tbody>
    </Table>
    {list.length > shown && (
      <Group gap="xs">
        <Text size="xs" c="dimmed">Showing {shown.toLocaleString("en")} of {list.length.toLocaleString("en")} bars.</Text>
        <Button size="compact-xs" variant="subtle" onClick={() => setShown(shown + TABLE_PAGE)}>Show more</Button>
      </Group>
    )}
    </>
  );
}

function Legend() {
  return (
    <div className="tl tl-legend" aria-label="Legend">
      {LEGEND.map(([c, label]) => <span key={c} className="tl-key" data-c={c}><i />{label}</span>)}
      {MARK_LEGEND.map(([c, label]) => <span key={c} className="tl-key" data-c={c} data-mark=""><i />{label}</span>)}
    </div>
  );
}
