import { describe, expect, it } from "vitest";
import {
  capped, fmtIdle, fmtSpan, idleGaps, markLeft, MAX_BARS, rows, scale, sortRows, tableRows, ticks, tipOf, windowScale,
  type TimelineLane, type TimelineSpan, type TimelineView,
} from "./model";

const lane = (id: string, kind: TimelineLane["kind"], label: string, parent = ""): TimelineLane => ({ id, kind, label, parent });
const at = (min: number, sec = 0) => new Date(Date.UTC(2027, 0, 2, 10, min, 0, sec * 1000)).toISOString();
const ms = (min: number, sec = 0) => Date.parse(at(min, sec));
const span = (l: string, a: number, b: number | null, over: Partial<TimelineSpan> = {}): TimelineSpan =>
  ({ lane: l, start: at(a), end: b === null ? null : at(b), stream: "s", seq: 1, ...over });
const view = (over: Partial<TimelineView> = {}): TimelineView => ({
  since: at(0), until: at(60), lanes: [], spans: [], marks: [], truncated: false, ...over,
});

describe("the timeline model", () => {
  it("formats a span's length", () => {
    expect(fmtSpan(400)).toBe("0.4 s");
    expect(fmtSpan(12_400)).toBe("12.4 s");
    expect(fmtSpan(182_000)).toBe("3 min 2 s");
    expect(fmtSpan(3_900_000)).toBe("1 h 5 min");
  });

  it("says what a bar was and how long it took", () => {
    const bash = lane("t1", "tool", "Bash");
    expect(tipOf(bash, { lane: "t1", start: at(1), end: at(1, 12.4), label: "git fetch origin", stream: "s", seq: 1 }, 0))
      .toBe("Bash · 12.4 s · git fetch origin");
    expect(tipOf(bash, { lane: "t1", start: at(1), end: at(1, 1), label: "false", error: true, stream: "s", seq: 2 }, 0))
      .toBe("Bash · 1.0 s · false · failed");
    expect(tipOf(lane("status", "status", "Status"), { lane: "status", start: at(1), end: null, state: "working", stream: "s", seq: 3 }, Date.parse(at(4))))
      .toBe("Working · 3 min 0 s so far");
  });

  it("places spans in the window, clipping those that cross its edges", () => {
    const v = view({
      lanes: [lane("status", "status", "Status"), lane("t1", "tool", "Bash")],
      spans: [
        { lane: "status", start: at(-10), end: at(15), state: "working", stream: "s", seq: 1 },
        { lane: "t1", start: at(30), end: null, stream: "s", seq: 2 },
      ],
    });
    const [status, bash] = rows(v, new Set());
    expect(status!.bars[0]).toMatchObject({ left: 0, width: 25 });
    expect(bash!.bars[0]).toMatchObject({ left: 50, width: 50 });
    expect(bash!.bars[0]!.when).toMatch(/still open$/);
  });

  it("puts a subagent's lanes under it, and leaves them out when it's folded", () => {
    const v = view({ lanes: [lane("status", "status", "Status"), lane("a1", "subagent", "review"), lane("a1/t", "tool", "Read", "a1")] });
    expect(rows(v, new Set()).map((r) => [r.lane.id, r.depth, r.folds])).toEqual([["status", 0, false], ["a1", 0, true], ["a1/t", 1, false]]);
    expect(rows(v, new Set(["a1"])).map((r) => r.lane.id)).toEqual(["status", "a1"]);
  });

  it("takes Go's null slices as empty", () => {
    expect(rows(view({ lanes: null, spans: null, marks: null }), new Set())).toEqual([]);
  });

  it("labels the axis with round times, at most 8", () => {
    const t = ticks(scale(ms(0, 30), ms(60, 30)));
    expect(t.length).toBeGreaterThan(3);
    expect(t.length).toBeLessThanOrEqual(8);
    expect(ticks(scale(ms(0), ms(0)))).toEqual([]);
    // Zoomed in to 40 s, the labels have seconds.
    expect(ticks(scale(ms(5), ms(5, 40)))[0]!.label).toMatch(/^\d\d:\d\d:\d\d$/);
  });

  it("places a mark in the window, and none outside it", () => {
    expect(markLeft(windowScale(view()), { at: at(45), kind: "wake", label: "" })).toBe(75);
    expect(markLeft(windowScale(view()), { at: at(61), kind: "wake", label: "" })).toBeNull();
    expect(markLeft(scale(ms(40), ms(50)), { at: at(45), kind: "wake", label: "" })).toBe(50);
  });

  it("places a zoomed-in stretch across the width, leaving out spans outside it", () => {
    const v = view({
      lanes: [lane("t1", "tool", "Bash")],
      spans: [span("t1", 5, 10), span("t1", 20, 30), span("t1", 35, 40)],
    });
    const sc = scale(ms(15), ms(35));
    expect(sc.at(0)).toBe(ms(15));
    expect(sc.at(50)).toBe(ms(25));
    const [bash] = rows(v, new Set(), sc);
    expect(bash!.bars.map((b) => [b.left, b.width])).toEqual([[25, 50], [100, 0]]);
  });

  it("finds idle stretches longer than a minute that nothing but idle covers", () => {
    const v = view({
      lanes: [lane("status", "status", "Status"), lane("t1", "tool", "Bash"), lane("bg", "background", "shell")],
      spans: [
        span("status", 0, 10, { state: "working" }),
        span("status", 10, 30, { state: "idle" }),
        span("status", 30, 31, { state: "working" }),
        span("status", 31, 31.5, { state: "idle" }),
        span("status", 31.5, 40, { state: "working" }),
        span("status", 40, 60, { state: "idle-subagent" }),
        span("t1", 12, 13),
      ],
    });
    // Idle 10–12 and 13–30; 31–31.5 is too short, idle-subagent is busy.
    expect(idleGaps(v, ms(0), ms(60))).toEqual([{ from: ms(10), to: ms(12) }, { from: ms(13), to: ms(30) }]);
    // Empty time counts as idle, and a background task as busy.
    expect(idleGaps(view({ lanes: v.lanes, spans: [span("bg", 20, 25)] }), ms(0), ms(60)))
      .toEqual([{ from: ms(0), to: ms(20) }, { from: ms(25), to: ms(60) }]);
  });

  it("shrinks each idle stretch to a narrow gap, so the rest fills the width", () => {
    // 0–10 busy, 10–50 idle, 50–60 busy: each busy stretch gets 49%.
    const sc = scale(ms(0), ms(60), [{ from: ms(10), to: ms(50) }]);
    expect(sc.x(ms(0))).toBe(0);
    expect(sc.x(ms(10))).toBeCloseTo(49);
    expect(sc.x(ms(30))).toBeCloseTo(50);
    expect(sc.x(ms(50))).toBeCloseTo(51);
    expect(sc.x(ms(60))).toBeCloseTo(100);
    expect(sc.at(24.5)).toBeCloseTo(ms(5), -1);
    expect(sc.at(75.5)).toBeCloseTo(ms(55), -1);
    // No label inside the gap.
    expect(ticks(sc, 20).every((t) => t.left <= 49.01 || t.left >= 50.99)).toBe(true);
    expect(fmtIdle(40 * 60_000)).toBe("40 min");
    expect(fmtIdle(65 * 60_000)).toBe("1 h 5 min");
    expect(fmtIdle(60 * 60_000)).toBe("1 h");
    expect(fmtIdle(61_000)).toBe("1 min");
    expect(fmtIdle(100_000)).toBe("2 min");
  });

  it("keeps the gaps to half the width however many there are", () => {
    const gaps = Array.from({ length: 50 }, (_, i) => ({ from: ms(i, 10), to: ms(i, 20) }));
    const sc = scale(ms(0), ms(50), gaps);
    expect(gaps.reduce((n, g) => n + sc.x(g.to) - sc.x(g.from), 0)).toBeCloseTo(50);
  });

  it("draws at most 20,000 bars, the newest", () => {
    const spans = Array.from({ length: MAX_BARS + 5 }, (_, i) => span("t1", 0, 1, { start: new Date(ms(0) + i).toISOString(), seq: i }));
    const c = capped(view({ spans: spans.reverse() }));
    expect(c.capped).toBe(true);
    expect(c.view.spans).toHaveLength(MAX_BARS);
    expect(Math.min(...c.view.spans!.map((s) => s.seq))).toBe(5);
    expect(capped(view()).capped).toBe(false);
  });

  it("lists the bars for the table, sortable by lane, start, or duration", () => {
    const v = view({
      lanes: [lane("status", "status", "Status"), lane("a1", "subagent", "review"), lane("a1/t", "tool", "Read", "a1")],
      spans: [
        span("a1/t", 5, 6, { label: "main.go" }),
        span("status", 10, 30, { state: "working" }),
        span("a1", 2, 20),
        span("status", 70, 80, { state: "idle" }),
      ],
    });
    const rs = tableRows(v, ms(0), ms(60));
    expect(rs.map((r) => [r.lane, r.what])).toEqual([["review › Read", "main.go"], ["Status", "Working"], ["review", ""]]);
    const lanes = (by: Parameters<typeof sortRows>[1], desc = false) => sortRows(rs, by, desc).map((r) => r.lane);
    expect(lanes("start")).toEqual(["review", "review › Read", "Status"]);
    expect(lanes("lane")).toEqual(["Status", "review", "review › Read"]);
    expect(lanes("duration")).toEqual(["review › Read", "review", "Status"]);
    expect(lanes("duration", true)).toEqual(["Status", "review", "review › Read"]);
  });
});
