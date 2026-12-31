import { afterEach, describe, expect, it, vi } from "vitest";
import type { DockviewApi, SerializedDockview } from "dockview-react";
import {
  clampFlyout, FLYOUT_WIDTH_KEY, loadFlyoutWidth, saveFlyoutWidth,
  fitBox, floatAt, floatBoxes, FLOATS_KEY, FLOATS_MAX, saveFloat,
  kindLayoutKey, kindSaver, LAYOUT_KEY, loadKind, loadStage, resetLayout, restoreFrom, saveAt, saver, stageSaver, withoutPeek,
} from "./layout";

const layout = { grid: { root: { type: "branch", data: [] }, height: 1, width: 1, orientation: "HORIZONTAL" }, panels: {} } as unknown as SerializedDockview;

afterEach(() => {
  localStorage.clear();
  vi.useRealTimers();
});

describe("the floating windows' boxes", () => {
  const box = { x: 10, y: 20, width: 300, height: 400 };

  it("saves a box and a layout for each window, each keeping the other", () => {
    saveFloat("item:COV-1", { box }, 1);
    saveFloat("work:COV-2", { layout }, 2);
    saveFloat("work:COV-2", { box }, 3);
    expect(floatAt("item:COV-1")).toEqual({ box, at: 1 });
    expect(floatAt("work:COV-2")).toEqual({ box, layout, at: 3 });
    expect(floatAt("ticket:jam/COV-3")).toBeNull();
    expect(JSON.parse(localStorage.getItem(FLOATS_KEY)!)).toEqual({
      v: 1, floats: { "item:COV-1": { box, at: 1 }, "work:COV-2": { box, layout, at: 3 } },
    });
  });

  it("keeps the 100 most recently saved", () => {
    for (let i = 0; i < FLOATS_MAX; i++) saveFloat(`item:COV-${i}`, { box }, 1000 + i);
    // Saving the oldest again makes it the newest.
    saveFloat("item:COV-0", { box }, 5000);
    saveFloat("item:COV-new", { box }, 5001);
    const floats = JSON.parse(localStorage.getItem(FLOATS_KEY)!).floats;
    expect(Object.keys(floats)).toHaveLength(FLOATS_MAX);
    expect(floats["item:COV-1"]).toBeUndefined();
    expect(floats["item:COV-0"].at).toBe(5000);
    expect(floats["item:COV-new"]).toBeDefined();
  });

  it("reads none from a bad stored value, and drops what it can't read", () => {
    for (const bad of ["{", "null", "[]", JSON.stringify({ v: 2, floats: { "item:COV-1": { box, at: 1 } } }), JSON.stringify({ v: 1, floats: "x" })]) {
      localStorage.setItem(FLOATS_KEY, bad);
      expect(floatAt("item:COV-1")).toBeNull();
    }
    localStorage.setItem(FLOATS_KEY, JSON.stringify({ v: 1, floats: {
      "item:COV-1": { box: { x: 1, y: 2, width: "wide", height: 3 }, at: 1 },
      "item:COV-2": { box: { ...box, width: 0 }, layout, at: 2 },
      "item:COV-3": 7,
    } }));
    expect(floatAt("item:COV-1")).toBeNull();
    expect(floatAt("item:COV-2")).toEqual({ layout, at: 2 });
    expect(floatAt("item:COV-3")).toBeNull();
    // Saving over a bad value starts afresh.
    localStorage.setItem(FLOATS_KEY, "{");
    saveFloat("item:COV-4", { box }, 4);
    expect(floatAt("item:COV-4")).toEqual({ box, at: 4 });
  });

  it("saves nothing, without throwing, when storage refuses", () => {
    const set = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("full"); });
    expect(() => saveFloat("item:COV-1", { box })).not.toThrow();
    set.mockRestore();
    expect(floatAt("item:COV-1")).toBeNull();
  });

  it("fits a box inside a smaller stage, moving it, then shrinking it", () => {
    const stage = { width: 800, height: 600 };
    expect(fitBox(box, stage)).toEqual(box);
    expect(fitBox({ x: 700, y: 500, width: 300, height: 400 }, stage)).toEqual({ x: 500, y: 200, width: 300, height: 400 });
    expect(fitBox({ x: -50, y: -10, width: 300, height: 400 }, stage)).toEqual({ x: 0, y: 0, width: 300, height: 400 });
    expect(fitBox({ x: 100, y: 100, width: 1000, height: 900 }, stage)).toEqual({ x: 0, y: 0, width: 800, height: 600 });
    // A stage not yet sized fits nothing.
    expect(fitBox({ x: 700, y: 500, width: 300, height: 400 }, { width: 0, height: 0 })).toEqual({ x: 700, y: 500, width: 300, height: 400 });
  });

  it("reads each floating panel's box from a stage layout, whatever its anchors", () => {
    const l = {
      ...layout,
      floatingGroups: [
        { data: { views: ["peek"] }, position: { left: 10, top: 20, width: 300, height: 400 } },
        { data: { views: ["item:COV-1"] }, position: { right: 50, bottom: 60, width: 200, height: 100 } },
        { grid: { root: { type: "branch", data: [{ type: "leaf", data: { views: ["ticket:jam/COV-3"] } }] } }, position: { left: 0, top: 0, width: 100, height: 100 } },
      ],
    } as unknown as SerializedDockview;
    const boxes = floatBoxes(l, { width: 1000, height: 800 });
    expect(boxes.get("peek")).toEqual({ x: 10, y: 20, width: 300, height: 400 });
    expect(boxes.get("item:COV-1")).toEqual({ x: 750, y: 640, width: 200, height: 100 });
    expect(boxes.get("ticket:jam/COV-3")).toEqual({ x: 0, y: 0, width: 100, height: 100 });
  });
});

describe("the saved layouts", () => {
  it("resets by removing the key, each kind's, the floating windows', and the flyout's width", () => {
    saveAt(LAYOUT_KEY, layout);
    saveAt(kindLayoutKey("work"), layout);
    saveAt(kindLayoutKey("map"), layout);
    saveFloat("item:COV-1", { box: { x: 0, y: 0, width: 1, height: 1 } });
    saveFlyoutWidth(400);
    localStorage.setItem("jam-pane:last", "kept");
    localStorage.setItem("jam-docker", "kept");
    resetLayout();
    expect(localStorage.getItem(LAYOUT_KEY)).toBeNull();
    expect(localStorage.getItem("jam-dock:work")).toBeNull();
    expect(localStorage.getItem("jam-dock:map")).toBeNull();
    expect(localStorage.getItem(FLOATS_KEY)).toBeNull();
    expect(localStorage.getItem(FLYOUT_WIDTH_KEY)).toBeNull();
    expect(loadFlyoutWidth()).toBe(340);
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
    const s = saver(get, (l) => saveAt(LAYOUT_KEY, l));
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

  it("drops a save asked for before a reset", () => {
    vi.useFakeTimers();
    const save = vi.fn();
    const s = saver(() => layout, save);
    s.schedule();
    resetLayout();
    s.flush();
    expect(save).not.toHaveBeenCalled();
    s.schedule();
    resetLayout();
    vi.advanceTimersByTime(1000);
    expect(save).not.toHaveBeenCalled();
    // Asked again after the reset, it saves.
    s.schedule();
    vi.advanceTimersByTime(500);
    expect(save).toHaveBeenCalledTimes(1);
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

describe("the flyout's width", () => {
  it("clamps from 240 pixels to half the window's width", () => {
    expect(clampFlyout(100, 1200)).toBe(240);
    expect(clampFlyout(400, 1200)).toBe(400);
    expect(clampFlyout(700, 1200)).toBe(600);
  });

  it("loads what's saved, clamped, and 340 pixels when nothing readable is", () => {
    expect(loadFlyoutWidth(1200)).toBe(340);
    saveFlyoutWidth(420);
    expect(localStorage.getItem(FLYOUT_WIDTH_KEY)).toBe("420");
    expect(loadFlyoutWidth(1200)).toBe(420);
    expect(loadFlyoutWidth(600)).toBe(300);
    localStorage.setItem(FLYOUT_WIDTH_KEY, "10");
    expect(loadFlyoutWidth(1200)).toBe(240);
    for (const junk of ["wide", "\"420\"", "null", "{}", "true"]) {
      localStorage.setItem(FLYOUT_WIDTH_KEY, junk);
      expect(loadFlyoutWidth(1200)).toBe(340);
    }
  });

  it("loads 340 pixels and saves nothing when storage refuses", () => {
    const get = vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new Error("denied"); });
    const set = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("denied"); });
    expect(loadFlyoutWidth(1200)).toBe(340);
    expect(() => saveFlyoutWidth(400)).not.toThrow();
    get.mockRestore();
    set.mockRestore();
  });
});
