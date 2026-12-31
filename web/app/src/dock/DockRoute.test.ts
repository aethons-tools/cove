// @vitest-environment node
import { describe, expect, it } from "vitest";
import { fullRef, isShortId, namesTab, tabAt, tabRoute, type StageRef } from "./DockRoute";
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
    ["/app/user/p/jam/books", { kind: "book", param: "jam", params: {} }],
    ["/app/user/p/jam/books/-/p1a", { kind: "book", param: "jam", params: { book: "-", page: "p1a" } }],
    ["/app/user/p/jam/books/help/p1a/start?v=COV-3#n2b", { kind: "book", param: "jam/help", params: { page: "p1a/start", spec: "COV-3", hash: "#n2b" } }],
    ["/app/user/p/jam/books/help/p1a/start?v=COV-3&item=COV-4", {
      kind: "book", param: "jam/help", params: { page: "p1a/start", spec: "COV-3" }, floats: [{ kind: "item", param: "COV-4" }],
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
    [{ kind: "book", param: "jam/help", params: { page: "p1a", spec: "COV-3", hash: "#n2b" }, floats: [{ kind: "item", param: "COV-4" }] },
      "/app/user/p/jam/books/help/p1a?v=COV-3&item=COV-4#n2b"],
    [{ kind: "book", param: "jam", params: { book: "help", page: "p1a/start" } }, "/app/user/p/jam/books/help/p1a/start"],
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
      { kind: "book", param: "jam/help", params: { page: "p1a/start" }, floats: [{ kind: "item", param: "COV-4" }] },
      { kind: "work", param: "acme/app#12" },
    ];
    expect(new Set(refs.map((r) => r.kind))).toEqual(new Set(TAB_KINDS));
    for (const ref of refs) expect(tabAtPath(tabRoute(ref))).toEqual(ref);
  });
});

describe("fullRef", () => {
  const full = (kind: string, short: string) => (short === "chn_aa0042" || short === "ses_aa0003" ? `${kind}-full` : undefined);

  it("reads a short id as written", () => {
    expect(isShortId("chn_aa0042")).toBe(true);
    expect(isShortId("CHN_AB1234")).toBe(true);
    expect(isShortId("ses_aaa0001")).toBe(true);
    expect(isShortId("chn_01m4bc9ffp1qfb6n7etm099k4k")).toBe(false);
    expect(isShortId("j.editor")).toBe(false);
    expect(isShortId("COV-1")).toBe(false);
  });

  it("keys a conversation or session tab by the full id of the short id its route names", () => {
    expect(fullRef({ kind: "conversation", param: "chn_aa0042", part: "thinking" }, full))
      .toEqual({ kind: "conversation", param: "conversation-full", part: "thinking" });
    expect(fullRef({ kind: "session", param: "ses_aa0003" }, full)).toEqual({ kind: "session", param: "session-full" });
  });

  it("opens nothing until the full id is known", () => {
    expect(fullRef({ kind: "conversation", param: "chn_aa0099" }, full)).toBeNull();
  });

  it("leaves a full id, another kind, and no ref as they are", () => {
    const refs: StageRef[] = [
      { kind: "conversation", param: "chn_01m4bc9ffp1qfb6n7etm099k4k" },
      { kind: "work", param: "COV-1" },
      { kind: "conversation", board: "brd_aa0007" },
      { kind: "map" },
    ];
    for (const ref of refs) expect(fullRef(ref, full)).toBe(ref);
    expect(fullRef(null, full)).toBeNull();
  });

  it("makes a short id's route name the tab of the full id", () => {
    const at = fullRef(tabAt({ pathname: "/app/user/c/chn_aa0042" }), full)!;
    expect(namesTab(at, { kind: "conversation", param: "conversation-full" })).toBe(true);
  });
});
