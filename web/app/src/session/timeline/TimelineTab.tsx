import { Group, Loader, SegmentedControl, Stack, Text } from "@mantine/core";
import { useElementSize } from "@mantine/hooks";
import { useMemo, useRef, useState, type MouseEvent } from "react";
import { markLeft, markTip, rows, ticks, WINDOWS, type Bar, type Row, type TimelineView, type WindowHours } from "./model";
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

// TimelineTab is the session pane's Timeline tab: the window picker, then
// the session's lanes of spans on a time axis, with its marks and a legend.
// live: the session runs, so the timeline grows (useTimeline).
export default function TimelineTab({ id, live }: { id: string; live: boolean }) {
  const [hours, setHours] = useState<WindowHours>(1);
  const q = useTimeline(id, hours, live);
  return (
    <Stack gap="xs">
      <Group gap="xs">
        <SegmentedControl size="xs" aria-label="Window" value={String(hours)} onChange={(v) => setHours(Number(v) as WindowHours)}
          data={WINDOWS.map((h) => ({ value: String(h), label: `${h} h` }))} />
      </Group>
      {q.isPending
        ? <Loader size="sm" />
        : q.data === undefined
          ? <Text size="sm" c="red">{q.error?.message}</Text>
          : q.data === null
            ? <Text size="sm" c="dimmed">No events in the last {hours} h, or this Jam doesn't record session events.</Text>
            : <>
                {q.data.truncated && <Text size="sm" c="yellow.8" role="status">This window holds more than 20,000 bars: the timeline shows the newest ones.</Text>}
                <Lanes view={q.data} />
                <Legend />
              </>}
    </Stack>
  );
}

interface Tip { text: string; x: number; y: number }

// Lanes draws the view: one row per lane (a subagent's rows under it, folded
// by clicking its name), the time axis, and the marks across the rows. One
// tooltip follows the pointer over the bars and marks (their data-tip).
export function Lanes({ view }: { view: TimelineView }) {
  const [folded, setFolded] = useState<ReadonlySet<string>>(new Set());
  const [tip, setTip] = useState<Tip | null>(null);
  const box = useRef<HTMLDivElement>(null);
  const drawn = useMemo(() => rows(view, folded), [view, folded]);
  // A label about every 64px of the axis (6 before it's measured).
  const { ref: trackRef, width } = useElementSize();
  const most = width ? Math.max(2, Math.floor(width / 64)) : 6;
  const axis = useMemo(() => ticks(view.since, view.until, most), [view.since, view.until, most]);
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
  return (
    <div className="tl" ref={box} role="group" aria-label="Timeline" onMouseOver={over} onMouseMove={over} onMouseLeave={() => setTip(null)}>
      <div className="tl-axis">
        <span className="tl-label" />
        <div className="tl-track" ref={trackRef}>{axis.map((t) => <span key={t.left} className="tl-tick" style={{ left: `${t.left}%` }}>{t.label}</span>)}</div>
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
              {r.bars.map((b) => (
                <span key={`${b.span.stream}:${b.span.seq}:${b.span.start}`} className="tl-bar" data-c={colorOf(r, b)} data-open={b.span.end ? undefined : ""}
                  style={{ left: `${b.left}%`, width: `${b.width}%` }} data-tip={`${b.tip}\n${b.when}`} aria-label={`${b.tip} (${b.when})`} />
              ))}
            </div>
          </div>
        ))}
        <div className="tl-marks">
          {(view.marks ?? []).map((m, i) => {
            const left = markLeft(view, m);
            if (left === null) return null;
            const text = markTip(m);
            return <span key={i} className="tl-mark" data-kind={m.kind} data-c={m.kind} style={{ left: `${left}%` }} data-tip={text} aria-label={text} />;
          })}
        </div>
      </div>
      {tip && <div className="tl-tip" role="tooltip" style={{ left: tip.x, top: tip.y }}>{tip.text}</div>}
    </div>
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
