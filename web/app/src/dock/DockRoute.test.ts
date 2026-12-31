// @vitest-environment node
import { describe, expect, it } from "vitest";
import { tabAt, tabRoute, type StageRef } from "./DockRoute";
import { TAB_KINDS } from "./kinds";

const tabAtPath = (path: string) => {
  const u = new URL(path, "http://x");
  return tabAt({ pathname: u.pathname, search: u.search, hash: u.hash });
};

describe("tabAt", () => {
  it.each<[string, StageRef]>([
    ["/app/user/", { kind: "map" }],
    ["/app/user/work", { kind: "map" }],
    ["/app/user/p/jam", { kind: "map", param: "jam", at: "/app/user/p/jam/status" }],
    ["/app/user/p/jam/status", { kind: "map", param: "jam", at: "/app/user/p/jam/status" }],
    ["/app/user/p/jam/status?district=d1&ticket=COV-2", {
      kind: "map", param: "jam", at: "/app/user/p/jam/status?district=d1&ticket=COV-2",
      floats: [{ kind: "district", param: "jam/d1" }, { kind: "ticket", param: "jam/COV-2" }],
    }],
    ["/app/user/p/jam/status#n4", { kind: "map", param: "jam", at: "/app/user/p/jam/status#n4" }],
    ["/app/user/c/chn_aa01", { kind: "conversation", param: "chn_aa01" }],
    ["/app/user/c/chn_aa01#m12", { kind: "conversation", param: "chn_aa01" }],
    ["/app/user/c/chn_aa01?tab=thinking", { kind: "conversation", param: "chn_aa01", part: "thinking" }],
    ["/app/user/c/chn_aa01?tab=status", { kind: "conversation", param: "chn_aa01", part: "session-status" }],
    ["/app/user/s/ses_aa01?tab=previews", { kind: "session", param: "ses_aa01", part: "previews" }],
    ["/app/user/s/ses_aa01?tab=artifacts", { kind: "session", param: "ses_aa01", part: "artifacts" }],
    ["/app/user/s/ses_aa01?tab=rail", { kind: "session", param: "ses_aa01" }],
    ["/app/user/boards/brd_aa01", { kind: "conversation", board: "brd_aa01" }],
    ["/app/user/work/COV-1", { kind: "work", param: "COV-1" }],
    ["/app/user/work/acme%2Fapp%2312", { kind: "work", param: "acme/app#12" }],
    ["/app/user/w/COV-1", { kind: "work", param: "COV-1" }],
    ["/app/user/p/jam/books", { kind: "book", param: "jam", at: "/app/user/p/jam/books" }],
    ["/app/user/p/jam/books/-/p1a", { kind: "book", param: "jam", at: "/app/user/p/jam/books/-/p1a" }],
    ["/app/user/p/jam/books/help/p1a/start?v=COV-3#n2b", { kind: "book", param: "jam/help", at: "/app/user/p/jam/books/help/p1a/start?v=COV-3#n2b" }],
    ["/app/user/p/jam/books/help/p1a/start?v=COV-3&item=COV-4", {
      kind: "book", param: "jam/help", at: "/app/user/p/jam/books/help/p1a/start?v=COV-3", floats: [{ kind: "item", param: "COV-4" }],
    }],
  ])("%s", (path, want) => {
    expect(tabAtPath(path)).toEqual(want);
  });

  it.each(["/app/user/new", "/app/user/nope", "/app/admin/", "/app/user/c/", "/app/user/p/jam/other", "/app/user/?c=chn_aa01", "/app/user/?board=brd_1"])(
    "%s opens no tab", (path) => {
      expect(tabAtPath(path)).toBeNull();
    });
});

describe("tabRoute", () => {
  it.each<[StageRef, string]>([
    [{ kind: "map" }, "/app/user/"],
    [{ kind: "map", param: "jam" }, "/app/user/p/jam/status"],
    [{ kind: "map", param: "jam", floats: [{ kind: "ticket", param: "jam/COV-2" }] }, "/app/user/p/jam/status?ticket=COV-2"],
    [{ kind: "conversation", param: "chn_aa01" }, "/app/user/c/chn_aa01"],
    [{ kind: "conversation", param: "chn_aa01", part: "session-status" }, "/app/user/c/chn_aa01?tab=status"],
    [{ kind: "conversation", board: "brd_aa01" }, "/app/user/boards/brd_aa01"],
    [{ kind: "session", param: "ses_aa01", part: "thinking" }, "/app/user/s/ses_aa01?tab=thinking"],
    [{ kind: "session", param: "ses_aa01", part: "activity" }, "/app/user/s/ses_aa01"],
    [{ kind: "book", param: "jam/help" }, "/app/user/p/jam/books/help"],
    [{ kind: "book", param: "jam" }, "/app/user/p/jam/books"],
    [{ kind: "book", param: "jam/help", at: "/app/user/p/jam/books/help/p1a?v=COV-3#n2b", floats: [{ kind: "item", param: "COV-4" }] },
      "/app/user/p/jam/books/help/p1a?v=COV-3&item=COV-4#n2b"],
    [{ kind: "work", param: "acme/app#12" }, "/app/user/work/acme%2Fapp%2312"],
  ])("%o", (ref, want) => {
    expect(tabRoute(ref)).toBe(want);
  });

  it("round-trips every kind", () => {
    const refs: StageRef[] = [
      { kind: "map" },
      { kind: "map", param: "jam", at: "/app/user/p/jam/status?district=d1", floats: [{ kind: "district", param: "jam/d1" }] },
      { kind: "conversation", param: "chn_aa01", part: "previews" },
      { kind: "conversation", board: "brd_aa01" },
      { kind: "session", param: "ses_aa01", part: "session-status" },
      { kind: "book", param: "jam/help", at: "/app/user/p/jam/books/help/p1a/start", floats: [{ kind: "item", param: "COV-4" }] },
      { kind: "work", param: "acme/app#12" },
    ];
    expect(new Set(refs.map((r) => r.kind))).toEqual(new Set(TAB_KINDS));
    for (const ref of refs) expect(tabAtPath(tabRoute(ref))).toEqual(ref);
  });
});
