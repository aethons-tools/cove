import { afterEach, describe, expect, it, vi } from "vitest";
import type { DockviewApi, SerializedDockview } from "dockview-react";
import {
  kindLayoutKey, kindSaver, LAYOUT_KEY, loadKind, loadLayout, loadStage, resetLayout, restoreFrom, restoreLayout, saveAt, saveLayout, saver,
  stageSaver, withoutPeek,
} from "./layout";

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

  it("resets by removing the key and each kind's", () => {
    saveLayout(layout);
    saveAt(kindLayoutKey("work"), layout);
    saveAt(kindLayoutKey("map"), layout);
    localStorage.setItem("jam-pane:last", "kept");
    localStorage.setItem("jam-docker", "kept");
    resetLayout();
    expect(localStorage.getItem(LAYOUT_KEY)).toBeNull();
    expect(localStorage.getItem("jam-dock:work")).toBeNull();
    expect(localStorage.getItem("jam-dock:map")).toBeNull();
    expect(localStorage.getItem("jam-pane:last")).toBe("kept");
    expect(localStorage.getItem("jam-docker")).toBe("kept");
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

describe("the stage's saved layouts", () => {
  it("saves and loads the stage's and each kind's as {v: 2, layout}", () => {
    saveAt(LAYOUT_KEY, layout);
    saveAt(kindLayoutKey("work"), layout);
    expect(JSON.parse(localStorage.getItem("jam-dock")!)).toEqual({ v: 2, layout });
    expect(JSON.parse(localStorage.getItem("jam-dock:work")!)).toEqual({ v: 2, layout });
    expect(loadStage()).toEqual(layout);
    expect(loadKind("work")).toEqual(layout);
    expect(loadKind("book")).toBeNull();
    // The old dock's v1 isn't the stage's.
    expect(loadLayout()).toBeNull();
  });

  it.each([
    ["missing", null],
    ["unparsable", "{nope"],
    ["another version", JSON.stringify({ v: 1, layout })],
    ["no layout", JSON.stringify({ v: 2 })],
    ["not an object", "42"],
  ])("loads nothing from a %s value", (_, value) => {
    if (value !== null) {
      localStorage.setItem(LAYOUT_KEY, value);
      localStorage.setItem(kindLayoutKey("work"), value);
    }
    expect(loadStage()).toBeNull();
    expect(loadKind("work")).toBeNull();
  });

  it("falls back to the default on a bad value or one fromJSON refuses", () => {
    const api = { fromJSON: vi.fn(() => { throw new Error("refused"); }), clear: vi.fn() };
    const fallback = vi.fn();
    expect(restoreFrom(api as unknown as DockviewApi, null, fallback)).toBe(false);
    expect(restoreFrom(api as unknown as DockviewApi, layout, fallback)).toBe(false);
    expect(api.clear).toHaveBeenCalledTimes(1);
    expect(fallback).toHaveBeenCalledTimes(2);
  });

  it("saves each at most once every 500 ms", () => {
    vi.useFakeTimers();
    const item = { ...layout, panels: { item: { id: "item", contentComponent: "item" } } } as unknown as SerializedDockview;
    const s = kindSaver("work", () => item);
    s.schedule();
    vi.advanceTimersByTime(499);
    expect(localStorage.getItem("jam-dock:work")).toBeNull();
    vi.advanceTimersByTime(1);
    expect(loadKind("work")).toEqual(item);
  });

  it("doesn't save an arrangement with no parts", () => {
    vi.useFakeTimers();
    const s = kindSaver("work", () => layout);
    s.schedule();
    s.flush();
    expect(localStorage.getItem("jam-dock:work")).toBeNull();
  });

  it("doesn't save a peek's arrangement", () => {
    vi.useFakeTimers();
    const s = kindSaver("work", () => layout, true);
    s.schedule();
    s.flush();
    vi.advanceTimersByTime(1000);
    expect(localStorage.getItem("jam-dock:work")).toBeNull();
  });

  it("saves the stage without its peek", () => {
    vi.useFakeTimers();
    const tab = { id: "work:COV-1", contentComponent: "tab", params: { kind: "work", param: "COV-1" } };
    const peek = { id: "peek", contentComponent: "tab", params: { kind: "work", param: "COV-2", peek: true } };
    const withPeek = {
      ...layout,
      panels: { "work:COV-1": tab, peek },
      activeGroup: "2",
      floatingGroups: [{ data: { id: "2", views: ["peek"], activeView: "peek" }, position: { top: 0, left: 0, width: 1, height: 1 } }],
    } as unknown as SerializedDockview;
    expect(withoutPeek(withPeek, "peek")).toEqual({ ...layout, panels: { "work:COV-1": tab }, floatingGroups: [] });
    expect(withoutPeek(layout, "peek")).toBe(layout);
    const s = stageSaver(() => withPeek, "peek");
    s.schedule();
    s.flush();
    expect(Object.keys(loadStage()!.panels)).toEqual(["work:COV-1"]);
  });
});
