import { afterEach, describe, expect, it, vi } from "vitest";
import { render } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { setLiveSource, useLiveChanged, useLiveEvents } from "./useLiveEvents";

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

afterEach(() => { setLiveSource(); vi.unstubAllGlobals(); FakeEventSource.last = undefined; });

describe("useLiveEvents", () => {
  it("maps changed and presence to invalidations, and closes on unmount", () => {
    vi.stubGlobal("EventSource", FakeEventSource);
    const { spy, unmount } = mount();
    const es = FakeEventSource.last!;
    expect(es.url).toBe("/app/user/events");
    es.emit("changed");
    expect(spy.mock.calls.map((c) => c[0]?.queryKey)).toEqual([["rail"], ["conversation"], ["presence"], ["session"], ["work"], ["status"], ["scope"]]);
    spy.mockClear();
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
    expect(spy.mock.calls.map((c) => c[0]?.queryKey)).toEqual([["rail"], ["conversation"], ["presence"], ["session"], ["work"], ["status"], ["scope"], ["books"], ["status"]]);
  });

  it("maps books to the Books view's queries and the status view, which draws the map", () => {
    vi.stubGlobal("EventSource", FakeEventSource);
    const { spy } = mount();
    FakeEventSource.last!.emit("books");
    expect(spy.mock.calls.map((c) => c[0]?.queryKey)).toEqual([["books"], ["status"]]);
  });

  it("does nothing without EventSource (the 30 s poll covers it)", () => {
    vi.stubGlobal("EventSource", undefined);
    expect(() => mount()).not.toThrow();
  });

  it("a presence push spares the Artifacts tab", () => {
    vi.stubGlobal("EventSource", FakeEventSource);
    const { spy } = mount();
    FakeEventSource.last!.emit("presence");
    const keep = spy.mock.calls[2]![0]!.predicate as unknown as (q: { queryKey: unknown[] }) => boolean;
    expect(keep({ queryKey: ["session", "ses_1"] })).toBe(true);
    expect(keep({ queryKey: ["session", "ses_1", "pane", "status"] })).toBe(true);
    expect(keep({ queryKey: ["session", "ses_1", "pane", "artifacts"] })).toBe(false);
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

  it("a custom source drives the same invalidations", () => {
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
    emit("presence", "");
    expect(keys()).toEqual([["rail"], ["presence"], ["session"]]);
    spy.mockClear();
    emit("open", "");
    expect(keys()).toEqual([...changedSet, ["books"], ["status"]]);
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
