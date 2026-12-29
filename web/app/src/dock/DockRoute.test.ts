// @vitest-environment node
import { describe, expect, it } from "vitest";
import type { DockviewApi } from "dockview-react";
import { addressOf, panelsAt, pathOf, routeOf, tabOf, tabPanel, type PanelRef } from "./DockRoute";
import type { Follow } from "./follow";
import { KINDS, PANELS } from "./panels";

const at = (path: string) => {
  const u = new URL(path, "http://x");
  return panelsAt({ pathname: u.pathname, search: u.search, hash: u.hash });
};

describe("panelsAt", () => {
  it.each<[string, PanelRef[]]>([
    ["/app/user/", [{ kind: "rail" }]],
    ["/app/user/c/chn_aa01", [{ kind: "conversation", param: "chn_aa01" }]],
    ["/app/user/c/chn_aa01?tab=thinking", [{ kind: "conversation", param: "chn_aa01" }, { kind: "thinking" }]],
    ["/app/user/s/ses_aa01?tab=previews", [{ kind: "session", param: "ses_aa01" }, { kind: "previews" }]],
    ["/app/user/s/ses_aa01?tab=artifacts", [{ kind: "session", param: "ses_aa01" }, { kind: "artifacts" }]],
    ["/app/user/s/ses_aa01?tab=status", [{ kind: "session", param: "ses_aa01" }, { kind: "status" }]],
    ["/app/user/s/ses_aa01?tab=rail", [{ kind: "session", param: "ses_aa01" }]],
    ["/app/user/work", [{ kind: "work-tree" }]],
    ["/app/user/work/COV-1", [{ kind: "work-item", param: "COV-1" }]],
    ["/app/user/work/acme%2Fapp%2312", [{ kind: "work-item", param: "acme/app#12" }]],
    ["/app/user/w/COV-1", [{ kind: "work-item", param: "COV-1" }]],
    ["/app/user/p/jam/status", [{ kind: "map", param: "jam", at: "/app/user/p/jam/status" }]],
    ["/app/user/p/jam", [{ kind: "map", param: "jam", at: "/app/user/p/jam/status" }]],
    ["/app/user/p/jam/status?district=d1&ticket=COV-2", [
      { kind: "map", param: "jam", at: "/app/user/p/jam/status?district=d1&ticket=COV-2" },
      { kind: "district", param: "jam/d1" },
      { kind: "ticket", param: "jam/COV-2" },
    ]],
    ["/app/user/p/jam/books", [{ kind: "books", param: "jam", at: "/app/user/p/jam/books" }]],
    ["/app/user/p/jam/books/help/p1a/start?v=COV-3#n2b", [{ kind: "books", param: "jam", at: "/app/user/p/jam/books/help/p1a/start?v=COV-3#n2b" }]],
    ["/app/user/c/chn_aa01#m12", [{ kind: "conversation", param: "chn_aa01" }]],
    ["/app/user/p/jam/books/help/p1a/start?v=COV-3&item=COV-4", [
      { kind: "books", param: "jam", at: "/app/user/p/jam/books/help/p1a/start?v=COV-3" },
      { kind: "item", param: "COV-4" },
    ]],
  ])("%s", (path, want) => {
    expect(at(path)).toEqual(want);
  });

  it.each(["/app/user/new", "/app/user/boards/brd_1", "/app/user/nope", "/app/admin/", "/app/user/c/", "/app/user/p/jam/other",
    "/app/user/?c=chn_aa01", "/app/user/?board=brd_1"])(
    "%s opens no panel", (path) => {
      expect(at(path)).toEqual([]);
    });
});

describe("pathOf", () => {
  it.each<[PanelRef, string | undefined, string | null]>([
    [{ kind: "rail" }, undefined, "/app/user/"],
    [{ kind: "conversation", param: "chn_aa01" }, undefined, "/app/user/c/chn_aa01"],
    [{ kind: "session", param: "ses_aa01" }, undefined, "/app/user/s/ses_aa01"],
    [{ kind: "work-tree" }, undefined, "/app/user/work"],
    [{ kind: "work-item", param: "acme/app#12" }, undefined, "/app/user/work/acme%2Fapp%2312"],
    [{ kind: "books", param: "jam" }, undefined, "/app/user/p/jam/books"],
    [{ kind: "books", param: "jam", at: "/app/user/p/jam/books/help/p1a/start" }, undefined, "/app/user/p/jam/books/help/p1a/start"],
    [{ kind: "map", param: "jam" }, undefined, "/app/user/p/jam/status"],
    [{ kind: "item", param: "COV-4" }, "/app/user/p/jam/books/help?v=COV-3", "/app/user/p/jam/books/help?v=COV-3&item=COV-4"],
    [{ kind: "item", param: "COV-4" }, undefined, null],
    [{ kind: "district", param: "jam/d1" }, undefined, "/app/user/p/jam/status?district=d1"],
    [{ kind: "ticket", param: "jam/COV-2" }, "/app/user/p/jam/status?district=d1", "/app/user/p/jam/status?district=d1&ticket=COV-2"],
    [{ kind: "ticket", param: "jam" }, undefined, null],
    [{ kind: "conversation" }, undefined, null],
  ])("%o", (ref, leader, want) => {
    expect(pathOf(ref, leader)).toBe(want);
  });

  it("a follower has no route", () => {
    for (const k of KINDS.filter((k) => PANELS[k].leaders && !PANELS[k].param)) expect(pathOf({ kind: k })).toBeNull();
  });

  it("round-trips every kind with a route", () => {
    const refs: PanelRef[] = [
      { kind: "rail" }, { kind: "conversation", param: "chn_aa01" }, { kind: "session", param: "ses_aa01" },
      { kind: "work-tree" }, { kind: "work-item", param: "acme/app#12" },
      { kind: "books", param: "jam", at: "/app/user/p/jam/books/help" }, { kind: "map", param: "jam", at: "/app/user/p/jam/status" },
    ];
    for (const ref of refs) expect(at(pathOf(ref)!)).toEqual([ref]);
    expect(at(pathOf({ kind: "item", param: "COV-4" }, "/app/user/p/jam/books")!)[1]).toEqual({ kind: "item", param: "COV-4" });
    expect(at(pathOf({ kind: "district", param: "jam/d1" })!)[1]).toEqual({ kind: "district", param: "jam/d1" });
    expect(at(pathOf({ kind: "ticket", param: "jam/COV-2" })!)[1]).toEqual({ kind: "ticket", param: "jam/COV-2" });
  });
});

// fakeApi is a dock with the panels of ids, each with its params.
const fakeApi = (panels: Record<string, { at?: string; param?: string }>) => {
  const list = Object.entries(panels).map(([id, params]) => ({ id, params }));
  return { panels: list, getPanel: (id: string) => list.find((p) => p.id === id) } as unknown as DockviewApi;
};
const follow = (...recent: string[]): Follow => ({ recent, closed: [] });

describe("routeOf", () => {
  const api = fakeApi({
    rail: {}, "session-info": {}, "conversation:chn_a": { param: "chn_a" },
    "books:jam": { param: "jam", at: "/app/user/p/jam/books/help/p1a?v=COV-3" }, "item:COV-4": { param: "COV-4" },
    "map:jam": { param: "jam", at: "/app/user/p/jam/status?district=d1" }, "ticket:jam/COV-2": { param: "jam/COV-2" },
  });

  it("is a panel's route, with its at", () => {
    expect(routeOf(api, follow(), "conversation:chn_a")).toBe("/app/user/c/chn_a");
    expect(routeOf(api, follow(), "books:jam")).toBe("/app/user/p/jam/books/help/p1a?v=COV-3");
  });

  it("is null for a follower, whose address is its leader's", () => {
    expect(routeOf(api, follow("conversation:chn_a"), "session-info")).toBeNull();
    expect(addressOf(api, follow("conversation:chn_a"), "session-info")).toBe("/app/user/c/chn_a");
    expect(addressOf(api, follow(), "session-info")).toBeNull();
  });

  it("puts a floating panel on its leader's route", () => {
    expect(routeOf(api, follow("books:jam"), "item:COV-4")).toBe("/app/user/p/jam/books/help/p1a?v=COV-3&item=COV-4");
    expect(routeOf(api, follow(), "item:COV-4")).toBeNull();
    expect(routeOf(api, follow(), "ticket:jam/COV-2")).toBe("/app/user/p/jam/status?district=d1&ticket=COV-2");
  });
});

describe("tabPanel", () => {
  const api = fakeApi({ rail: {}, "conversation:chn_a": {}, "work-tree": {}, "work-item": { param: "COV-1" } });

  it("is the tab's panel that was active last", () => {
    expect(tabPanel(api, follow("work-tree", "conversation:chn_a", "work-item"), "work")).toBe("work-tree");
    expect(tabPanel(api, follow("work-item", "work-tree"), "work")).toBe("work-item");
  });

  it("is an open panel of the tab when none has been active, and undefined when none is open", () => {
    expect(tabPanel(api, follow("gone:x"), "comms")).toBe("rail");
    expect(tabPanel(api, follow(), "map")).toBeUndefined();
  });

  it("knows each kind's tab", () => {
    expect([tabOf("map:jam"), tabOf("item:COV-1"), tabOf("work-log"), tabOf("session-info"), tabOf("nope"), tabOf(undefined)])
      .toEqual(["map", "books", "work", "comms", undefined, undefined]);
  });
});
