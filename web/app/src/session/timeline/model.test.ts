import { describe, expect, it } from "vitest";
import { fmtSpan, markLeft, rows, ticks, tipOf, type TimelineLane, type TimelineView } from "./model";

const lane = (id: string, kind: TimelineLane["kind"], label: string, parent = ""): TimelineLane => ({ id, kind, label, parent });
const at = (min: number, sec = 0) => new Date(Date.UTC(2027, 0, 2, 10, min, 0, sec * 1000)).toISOString();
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
    const t = ticks(at(0, 30), at(60, 30));
    expect(t.length).toBeGreaterThan(3);
    expect(t.length).toBeLessThanOrEqual(8);
    expect(ticks(at(0), at(0))).toEqual([]);
  });

  it("places a mark in the window, and none outside it", () => {
    expect(markLeft(view(), { at: at(45), kind: "wake", label: "" })).toBe(75);
    expect(markLeft(view(), { at: at(61), kind: "wake", label: "" })).toBeNull();
  });
});
