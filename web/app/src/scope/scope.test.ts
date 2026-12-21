// @vitest-environment node
import { describe, expect, it } from "vitest";
import type { ChannelRow, RailResponse, ScopeResponse } from "../api/types";
import { card } from "../test/card";
import { inScope, needsOutside, scoped, scopeLabel, statusProject } from "./scope";

const scope = (over: Partial<ScopeResponse> = {}): ScopeResponse => ({ common: true, hidden: [], projects: ["cove", "jam", "website"], ...over });
const row = (id: string, project: string, needsYou = false): ChannelRow => ({
  id, label: id, project, kind: "room", needsYou, phase: "", unread: 0, openAsks: 0, lastSeq: 1, selected: false, mission: "", session: "", ssh: false, sessionView: "",
});

describe("scopeLabel", () => {
  it("is All projects when nothing is cleared", () => {
    expect(scopeLabel(scope())).toBe("All projects");
  });
  it("names what's checked, Common first", () => {
    expect(scopeLabel(scope({ hidden: ["jam", "website"] }))).toBe("Common, cove");
    expect(scopeLabel(scope({ common: false }))).toBe("cove, jam, website");
    expect(scopeLabel(scope({ common: false, hidden: ["cove", "jam", "website"] }))).toBe("Nothing");
  });
});

describe("inScope", () => {
  it("takes an empty project as Common, and everything when there's no scope", () => {
    expect(inScope(scope({ common: false }), "")).toBe(false);
    expect(inScope(scope({ hidden: ["jam"] }), "jam")).toBe(false);
    expect(inScope(scope({ hidden: ["jam"] }), "cove")).toBe(true);
    expect(inScope(undefined, "jam")).toBe(true);
  });
});

describe("scoped and needsOutside", () => {
  const rail: RailResponse = {
    unreadTotal: 4,
    me: [row("chn_dm", ""), row("chn_jam", "jam", true), row("chn_cove", "cove")],
    work: [{ key: "JAM-1", title: "", log: "chn_jam", project: "jam", worker: { id: "ses_1", label: "j", state: "idle" }, state: "" }],
    agents: [{ session: "ses_c", project: "cove", ssh: false, card: card({ session: "ses_c" }) }],
    history: [row("chn_old", "jam", true)],
  };

  it("keeps the rows in scope, and leaves the History and counts whole", () => {
    const s = scoped(rail, scope({ common: false, hidden: ["cove"] }));
    expect(s.me.map((r) => r.id)).toEqual(["chn_jam"]);
    expect(s.work.map((w) => w.key)).toEqual(["JAM-1"]);
    expect(s.agents).toEqual([]);
    expect(s.history).toBe(rail.history);
    expect(s.unreadTotal).toBe(4);
  });

  it("names the projects out of scope with a row that needs you", () => {
    expect([...needsOutside(rail, scope({ hidden: ["jam"] }))]).toEqual(["jam"]);
    expect(needsOutside(rail, scope()).size).toBe(0);
    expect(needsOutside(undefined, scope({ hidden: ["jam"] })).size).toBe(0);
  });
});

describe("statusProject", () => {
  it("is the first of the member's projects in scope, else their first, else none", () => {
    expect(statusProject(["cove", "jam"], scope({ hidden: ["cove"] }))).toBe("jam");
    expect(statusProject(["cove", "jam"], scope({ hidden: ["cove", "jam"] }))).toBe("cove");
    expect(statusProject(["cove", "jam"], undefined)).toBe("cove");
    expect(statusProject([], scope())).toBe("");
  });
});
