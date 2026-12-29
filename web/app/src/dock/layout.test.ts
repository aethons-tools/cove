import { afterEach, describe, expect, it, vi } from "vitest";
import type { DockviewApi, SerializedDockview } from "dockview-react";
import { LAYOUT_KEY, loadLayout, resetLayout, restoreLayout, saveLayout, saver } from "./layout";

const layout = { grid: { root: { type: "branch", data: [] }, height: 1, width: 1, orientation: "HORIZONTAL" }, panels: {} } as unknown as SerializedDockview;

afterEach(() => {
  localStorage.clear();
  vi.useRealTimers();
});

describe("the saved layout", () => {
  it("saves and loads {v: 1, layout}", () => {
    saveLayout(layout);
    expect(JSON.parse(localStorage.getItem(LAYOUT_KEY)!)).toEqual({ v: 1, layout });
    expect(loadLayout()).toEqual(layout);
  });

  it.each([
    ["missing", null],
    ["unparsable", "{nope"],
    ["another version", JSON.stringify({ v: 2, layout })],
    ["no layout", JSON.stringify({ v: 1 })],
    ["not an object", "42"],
  ])("loads nothing from a %s value", (_, value) => {
    if (value !== null) localStorage.setItem(LAYOUT_KEY, value);
    expect(loadLayout()).toBeNull();
  });

  it("resets by removing the key", () => {
    saveLayout(layout);
    localStorage.setItem("jam-pane:last", "kept");
    resetLayout();
    expect(localStorage.getItem(LAYOUT_KEY)).toBeNull();
    expect(localStorage.getItem("jam-pane:last")).toBe("kept");
  });

  it("resets without throwing when storage refuses", () => {
    const remove = vi.spyOn(Storage.prototype, "removeItem").mockImplementation(() => { throw new Error("denied"); });
    expect(() => resetLayout()).not.toThrow();
    remove.mockRestore();
  });

  it("saves at most once every 500 ms", () => {
    vi.useFakeTimers();
    let n = 0;
    const get = vi.fn(() => ({ ...layout, n: ++n }) as unknown as SerializedDockview);
    const s = saver(get);
    s.schedule();
    s.schedule();
    vi.advanceTimersByTime(499);
    expect(get).not.toHaveBeenCalled();
    s.schedule();
    vi.advanceTimersByTime(1);
    expect(get).toHaveBeenCalledTimes(1);
    expect(JSON.parse(localStorage.getItem(LAYOUT_KEY)!).layout.n).toBe(1);
    s.schedule();
    s.flush();
    expect(get).toHaveBeenCalledTimes(2);
    s.schedule();
    s.cancel();
    vi.advanceTimersByTime(1000);
    expect(get).toHaveBeenCalledTimes(2);
  });

  it("restores the saved layout, else the fallback", () => {
    const api = { fromJSON: vi.fn(), clear: vi.fn() };
    const fallback = vi.fn();
    expect(restoreLayout(api as unknown as DockviewApi, fallback)).toBe(false);
    expect(fallback).toHaveBeenCalledTimes(1);
    saveLayout(layout);
    expect(restoreLayout(api as unknown as DockviewApi, fallback)).toBe(true);
    expect(api.fromJSON).toHaveBeenCalledWith(layout);
    expect(fallback).toHaveBeenCalledTimes(1);
    api.fromJSON.mockImplementation(() => { throw new Error("refused"); });
    expect(restoreLayout(api as unknown as DockviewApi, fallback)).toBe(false);
    expect(api.clear).toHaveBeenCalled();
    expect(fallback).toHaveBeenCalledTimes(2);
  });
});
