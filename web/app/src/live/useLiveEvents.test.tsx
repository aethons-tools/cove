import { afterEach, describe, expect, it, vi } from "vitest";
import { act, render, waitFor } from "@testing-library/react";
import { focusManager, QueryClient, QueryClientProvider, useQueries, useQuery } from "@tanstack/react-query";
import { LIVE_GAP, setLiveSource, sharedLive, useLiveChanged, useLiveEvents } from "./useLiveEvents";

class FakeEventSource {
  static last: FakeEventSource | undefined;
  listeners: Record<string, (() => void)[]> = {};
  closed = false;
  constructor(public url: string) { FakeEventSource.last = this; }
  addEventListener(ev: string, fn: () => void) { (this.listeners[ev] ??= []).push(fn); }
  close() { this.closed = true; }
  emit(ev: string) { this.listeners[ev]?.forEach((fn) => fn()); }
}

function Probe() { useLiveEvents(); return null; }

function mount() {
  const client = new QueryClient();
  const spy = vi.spyOn(client, "invalidateQueries");
  const r = render(<QueryClientProvider client={client}><Probe /></QueryClientProvider>);
  return { spy, ...r };
}

afterEach(() => { setLiveSource(); vi.unstubAllGlobals(); vi.useRealTimers(); FakeEventSource.last = undefined; });
// gap lets the refetch gap pass, so the next signal's round starts at once.
const gap = () => vi.advanceTimersByTime(LIVE_GAP);

describe("useLiveEvents", () => {
  it("maps changed and presence to invalidations, and closes on unmount", () => {
    vi.useFakeTimers();
    vi.stubGlobal("EventSource", FakeEventSource);
    const { spy, unmount } = mount();
    const es = FakeEventSource.last!;
    expect(es.url).toBe("/app/user/events");
    es.emit("changed");
    expect(spy.mock.calls.map((c) => c[0]?.queryKey)).toEqual([["rail"], ["conversation"], ["presence"], ["session"], ["work"], ["status"], ["scope"]]);
    spy.mockClear();
    gap();
    es.emit("presence");
    expect(spy.mock.calls.map((c) => c[0]?.queryKey)).toEqual([["rail"], ["presence"], ["session"]]);
    unmount();
    expect(es.closed).toBe(true);
  });

  it("catches up after a reconnect (changes may have been missed), not on the first open", () => {
    vi.stubGlobal("EventSource", FakeEventSource);
    const { spy } = mount();
    const es = FakeEventSource.last!;
    es.emit("open");
    expect(spy).not.toHaveBeenCalled();
    es.emit("open");
    expect(spy.mock.calls.map((c) => c[0]?.queryKey)).toEqual([["rail"], ["conversation"], ["presence"], ["session"], ["work"], ["status"], ["scope"], ["books"]]);
  });

  it("maps books without a project (data 1) to every project's books and status queries", () => {
    let emit: (e: string, d: string) => void = () => {};
    setLiveSource((on) => { emit = on; return () => {}; });
    const { spy } = mount();
    emit("books", "1");
    expect(spy.mock.calls.map((c) => c[0]?.queryKey)).toEqual([["books"], ["status"]]);
  });

  it("maps books naming a project to only that project's books and status queries", async () => {
    let emit: (e: string, d: string) => void = () => {};
    setLiveSource((on) => { emit = on; return () => {}; });
    const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
    const keys = [["books", "proj"], ["books", "proj", "tree-page", "p1", "next"], ["status", "proj"], ["books", "other"], ["status", "other"], ["rail"]];
    const fetches = keys.map(() => vi.fn(() => Promise.resolve(1)));
    function Queries() {
      useQueries({ queries: keys.map((queryKey, i) => ({ queryKey, queryFn: fetches[i] })) });
      useLiveEvents();
      return null;
    }
    render(<QueryClientProvider client={client}><Queries /></QueryClientProvider>);
    await waitFor(() => fetches.forEach((f) => expect(f).toHaveBeenCalledTimes(1)));
    emit("books", "proj");
    await waitFor(() => fetches.slice(0, 3).forEach((f) => expect(f).toHaveBeenCalledTimes(2)));
    await new Promise((r) => setTimeout(r, 10));
    fetches.slice(3).forEach((f) => expect(f).toHaveBeenCalledTimes(1));
  });

  it("a whole books round covers a project's in the same round", () => {
    vi.useFakeTimers();
    let emit: (e: string, d: string) => void = () => {};
    setLiveSource((on) => { emit = on; return () => {}; });
    const { spy } = mount();
    emit("presence", "");
    spy.mockClear();
    emit("books", "proj");
    emit("books", "1");
    gap();
    expect(spy.mock.calls.map((c) => c[0]?.queryKey)).toEqual([["books"], ["status"]]);
  });

  it("does nothing without EventSource (the 30 s poll covers it)", () => {
    vi.stubGlobal("EventSource", undefined);
    expect(() => mount()).not.toThrow();
  });

  it("a presence push spares the Artifacts and Timeline tabs", () => {
    vi.stubGlobal("EventSource", FakeEventSource);
    const { spy } = mount();
    FakeEventSource.last!.emit("presence");
    const keep = spy.mock.calls[2]![0]!.predicate as unknown as (q: { queryKey: unknown[] }) => boolean;
    expect(keep({ queryKey: ["session", "ses_1"] })).toBe(true);
    expect(keep({ queryKey: ["session", "ses_1", "pane", "status"] })).toBe(true);
    expect(keep({ queryKey: ["session", "ses_1", "pane", "artifacts"] })).toBe(false);
    expect(keep({ queryKey: ["session", "ses_1", "timeline", 1] })).toBe(false);
  });

  it("re-dispatches board signals as jam-board window events", () => {
    vi.stubGlobal("EventSource", FakeEventSource);
    mount();
    const got: string[] = [];
    const on = (e: Event) => got.push((e as CustomEvent<string>).detail);
    window.addEventListener("jam-board", on);
    FakeEventSource.last!.listeners.board?.forEach((fn) => (fn as unknown as (e: MessageEvent) => void)(new MessageEvent("board", { data: "brd_1" })));
    window.removeEventListener("jam-board", on);
    expect(got).toEqual(["brd_1"]);
  });

  it("folds a burst of signals into one round per gap: the first at once, the rest at the gap's end", () => {
    vi.useFakeTimers();
    let emit: (e: string, d: string) => void = () => {};
    setLiveSource((on) => { emit = on; return () => {}; });
    const { spy, unmount } = mount();
    const keys = () => spy.mock.calls.map((c) => c[0]?.queryKey);
    emit("presence", "");
    expect(keys()).toEqual([["rail"], ["presence"], ["session"]]);
    spy.mockClear();
    for (let i = 0; i < 8; i++) emit("presence", "");
    emit("changed", "");
    expect(spy).not.toHaveBeenCalled();
    vi.advanceTimersByTime(LIVE_GAP);
    // One round: changed's (every session query covers a status change's).
    expect(keys()).toEqual([["rail"], ["presence"], ["conversation"], ["session"], ["work"], ["status"], ["scope"]]);
    expect(spy.mock.calls[3]![0]!.predicate).toBeUndefined();
    spy.mockClear();
    emit("presence", "");
    unmount();
    vi.advanceTimersByTime(LIVE_GAP);
    expect(spy).not.toHaveBeenCalled();
  });

  it("a hidden tab marks the queries stale and refetches none; they refetch when it is shown", async () => {
    let emit: (e: string, d: string) => void = () => {};
    setLiveSource((on) => { emit = on; return () => {}; });
    const fetches = vi.fn(() => Promise.resolve(1));
    const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
    const spy = vi.spyOn(client, "invalidateQueries");
    function Rail() { useQuery({ queryKey: ["rail"], queryFn: fetches }); useLiveEvents(); return null; }
    render(<QueryClientProvider client={client}><Rail /></QueryClientProvider>);
    await waitFor(() => expect(fetches).toHaveBeenCalledTimes(1));
    const hidden = vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
    focusManager.setFocused(false);
    emit("changed", "");
    expect(spy.mock.calls.length).toBeGreaterThan(0);
    expect(spy.mock.calls.every((c) => c[0]?.refetchType === "none")).toBe(true);
    await new Promise((r) => setTimeout(r, 10));
    expect(fetches).toHaveBeenCalledTimes(1);
    hidden.mockRestore();
    act(() => focusManager.setFocused(true));
    await waitFor(() => expect(fetches).toHaveBeenCalledTimes(2));
    focusManager.setFocused(undefined);
  });

  it("a custom source drives the same invalidations", () => {
    vi.useFakeTimers();
    let emit: (e: string, d: string) => void = () => {};
    const unsub = vi.fn();
    setLiveSource((on) => { emit = on; return unsub; });
    const { spy, unmount } = mount();
    const keys = () => spy.mock.calls.map((c) => c[0]?.queryKey);
    const changedSet = [["rail"], ["conversation"], ["presence"], ["session"], ["work"], ["status"], ["scope"]];
    emit("open", "");
    expect(spy).not.toHaveBeenCalled();
    emit("changed", "");
    expect(keys()).toEqual(changedSet);
    spy.mockClear();
    gap();
    emit("presence", "");
    expect(keys()).toEqual([["rail"], ["presence"], ["session"]]);
    spy.mockClear();
    gap();
    emit("open", "");
    expect(keys()).toEqual([...changedSet, ["books"]]);
    const got: string[] = [];
    const on = (e: Event) => got.push((e as CustomEvent<string>).detail);
    window.addEventListener("jam-board", on);
    emit("board", "brd_9");
    window.removeEventListener("jam-board", on);
    expect(got).toEqual(["brd_9"]);
    unmount();
    expect(unsub).toHaveBeenCalledTimes(1);
  });
});

function ChangedProbe({ fn, enabled }: { fn: () => void; enabled: boolean }) { useLiveChanged(fn, enabled); return null; }

describe("useLiveChanged", () => {
  it("calls back on changed and on a reconnect, not on the first open", () => {
    let emit: (event: string, data: string) => void = () => {};
    setLiveSource((on) => { emit = on; return () => {}; });
    const fn = vi.fn();
    render(<ChangedProbe fn={fn} enabled />);
    emit("open", "");
    emit("presence", "");
    expect(fn).not.toHaveBeenCalled();
    emit("changed", "");
    emit("open", "");
    expect(fn).toHaveBeenCalledTimes(2);
  });

  it("listens to nothing when disabled", () => {
    const source = vi.fn(() => () => {});
    setLiveSource(source);
    render(<ChangedProbe fn={() => {}} enabled={false} />);
    expect(source).not.toHaveBeenCalled();
  });
});

// fakeLocks is an exclusive Web Lock per name, as navigator.locks grants it:
// waiters in turn, each until its callback's promise settles; an abort
// drops a waiter; ifAvailable, a lock held or waited for is null at once.
function fakeLocks() {
  type Waiter = { cb: (lock: object | null) => unknown; done: () => void };
  const queue: Waiter[] = [];
  let held = false;
  const next = () => {
    const w = held ? undefined : queue.shift();
    if (!w) return;
    held = true;
    void Promise.resolve(w.cb({})).then(() => { held = false; w.done(); next(); });
  };
  return {
    request: ((_name: string, opts: { signal?: AbortSignal; ifAvailable?: boolean }, cb: (lock: object | null) => unknown) => new Promise<void>((resolve, reject) => {
      if (opts.ifAvailable && (held || queue.length > 0)) { void Promise.resolve().then(() => cb(null)).then(() => resolve()); return; }
      const w: Waiter = { cb, done: resolve };
      opts.signal?.addEventListener("abort", () => {
        const i = queue.indexOf(w);
        if (i >= 0) { queue.splice(i, 1); reject(new DOMException("aborted", "AbortError")); }
      });
      queue.push(w);
      queueMicrotask(next);
    })) as unknown as LockManager["request"],
  };
}

describe("sharedLive", () => {
  it("a tab that joins a running stream catches up on its hand-off and on its reconnects", async () => {
    const streams: ((e: string, d: string) => void)[] = [];
    const live = sharedLive((on) => { streams.push(on); return () => {}; }, fakeLocks(), (n) => new BroadcastChannel(n));
    const a: string[] = [];
    const offA = live((e) => a.push(e));
    await waitFor(() => expect(streams).toHaveLength(1));
    streams[0]!("open", "");
    setLiveSource(live);
    const { spy } = mount(); // B: joins after A's open
    await new Promise((r) => setTimeout(r, 10));
    expect(spy).not.toHaveBeenCalled();
    streams[0]!("open", ""); // A's stream reconnects
    await waitFor(() => expect(spy.mock.calls.map((c) => c[0]?.queryKey)).toContainEqual(["books"]));
    spy.mockClear();
    offA();
    await waitFor(() => expect(streams).toHaveLength(2));
    await new Promise((r) => setTimeout(r, LIVE_GAP)); // past B's refetch gap
    streams[1]!("open", ""); // the stream handed to B
    expect(spy.mock.calls.map((c) => c[0]?.queryKey)).toContainEqual(["books"]);
  });

  it("opens one stream for every tab, passes its events to all, and hands it on when its tab goes", async () => {
    const streams: { emit: (e: string, d: string) => void; closed: boolean }[] = [];
    const open = (on: (e: string, d: string) => void) => {
      const s = { emit: on, closed: false };
      streams.push(s);
      return () => { s.closed = true; };
    };
    const live = sharedLive(open, fakeLocks(), (n) => new BroadcastChannel(n));
    const a: string[] = [], b: string[] = [], c: string[] = [];
    const offA = live((e, d) => a.push(`${e}:${d}`));
    const offB = live((e, d) => b.push(`${e}:${d}`));
    const offC = live((e, d) => c.push(`${e}:${d}`));
    await waitFor(() => expect(streams).toHaveLength(1));
    streams[0]!.emit("changed", "");
    streams[0]!.emit("board", "brd_1");
    // B and C joined a held stream: each heard an open of its own.
    await waitFor(() => expect(b).toEqual(["open:", "changed:", "board:brd_1"]));
    expect(a).toEqual(["changed:", "board:brd_1"]);
    await waitFor(() => expect(c).toEqual(["open:", "changed:", "board:brd_1"]));
    offA();
    expect(streams[0]!.closed).toBe(true);
    await waitFor(() => expect(streams).toHaveLength(2));
    streams[1]!.emit("open", "");
    await waitFor(() => expect(b.concat(c).filter((x) => x === "open:")).toHaveLength(4));
    expect(a).toHaveLength(2); // gone: hears nothing more
    offB(); offC();
    expect(streams[1]!.closed).toBe(true);
    await new Promise((r) => setTimeout(r, 10));
    expect(streams).toHaveLength(2);
  });
});
