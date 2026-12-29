// @vitest-environment node
import { describe, expect, it } from "vitest";
import { panelsAt, pathOf, type PanelRef } from "./DockRoute";
import { KINDS, PANELS } from "./panels";

const at = (path: string) => {
  const u = new URL(path, "http://x");
  return panelsAt({ pathname: u.pathname, search: u.search });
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
    ["/app/user/p/jam/books/help/p1a/start?v=COV-3&item=COV-4", [
      { kind: "books", param: "jam", at: "/app/user/p/jam/books/help/p1a/start?v=COV-3" },
      { kind: "item", param: "COV-4" },
    ]],
  ])("%s", (path, want) => {
    expect(at(path)).toEqual(want);
  });

  it.each(["/app/user/new", "/app/user/boards/brd_1", "/app/user/nope", "/app/admin/", "/app/user/c/", "/app/user/p/jam/other"])(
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
