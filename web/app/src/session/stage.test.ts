import { describe, expect, it } from "vitest";
import { pickedSession, routePart } from "./stage";

describe("pickedSession", () => {
  it("is the one picked while it's still in the conversation", () => {
    expect(pickedSession(["a", "b"], "", "b")).toBe("b");
    expect(pickedSession(["a", "b"], "h", "h")).toBe("h");
    expect(pickedSession(["a", "b"], "", "gone")).toBe("a");
  });

  it("is the agent of a DM, else the first card, else none", () => {
    expect(pickedSession(["a", "h"], "h")).toBe("h");
    expect(pickedSession([], "h")).toBe("h");
    expect(pickedSession(["a", "b"], "")).toBe("a");
    expect(pickedSession([], "")).toBeNull();
  });
});

describe("routePart", () => {
  it("is the part ?tab= names on the tab's own route", () => {
    expect(routePart("/app/user/c/chn_1", "?tab=thinking", "conversation", "chn_1")).toBe("thinking");
    expect(routePart("/app/user/c/chn_1", "?tab=status", "conversation", "chn_1")).toBe("session-status");
    expect(routePart("/app/user/s/ses%3A1/", "?tab=previews", "session", "ses:1")).toBe("previews");
  });

  it("is none on another route, kind, or tab", () => {
    expect(routePart("/app/user/c/chn_2", "?tab=thinking", "conversation", "chn_1")).toBeNull();
    expect(routePart("/app/user/s/chn_1", "?tab=thinking", "conversation", "chn_1")).toBeNull();
    expect(routePart("/app/user/c/chn_1", "?tab=nope", "conversation", "chn_1")).toBeNull();
    expect(routePart("/app/user/c/chn_1", "", "conversation", "chn_1")).toBeNull();
    expect(routePart("/app/user/work/K-1", "?tab=thinking", "work", "K-1")).toBeNull();
  });
});
