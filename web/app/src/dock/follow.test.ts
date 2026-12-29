// @vitest-environment node
import { describe, expect, it } from "vitest";
import { activated, closedIn, emptyFollow, leaderOf, opensWith, removed, reopened } from "./follow";

describe("follow", () => {
  it("a follower shows its leader's last active panel", () => {
    let f = activated(emptyFollow, "conversation:chn_a");
    f = activated(f, "rail");
    f = activated(f, "conversation:chn_b");
    f = activated(f, "work-item");
    expect(leaderOf(f, "session-info")).toBe("conversation:chn_b");
    expect(leaderOf(f, "work-log")).toBe("work-item");
    expect(leaderOf(f, "page-details")).toBeUndefined();
    expect(leaderOf(f, "rail")).toBeUndefined();
    f = activated(f, "conversation:chn_a");
    expect(leaderOf(f, "session-info")).toBe("conversation:chn_a");
  });

  it("the session's tabs follow a session or a conversation", () => {
    let f = activated(emptyFollow, "session:ses_a");
    expect(leaderOf(f, "thinking")).toBe("session:ses_a");
    f = activated(f, "conversation:chn_a");
    expect(leaderOf(f, "status")).toBe("conversation:chn_a");
  });

  it("a closed leader gives way to the one active before it", () => {
    let f = activated(activated(emptyFollow, "books:a"), "books:b");
    f = removed(f, "books:b", true);
    expect(leaderOf(f, "page-details")).toBe("books:a");
    f = removed(f, "books:a", false);
    expect(leaderOf(f, "page-details")).toBeUndefined();
  });

  it("a leader opens its followers on by default", () => {
    expect(opensWith(emptyFollow, "conversation")).toEqual(["session-info"]);
    expect(opensWith(emptyFollow, "work-item")).toEqual(["work-log", "work-books"]);
    expect(opensWith(emptyFollow, "books")).toEqual(["page-details"]);
    expect(opensWith(emptyFollow, "map")).toEqual(["status-lists", "agent-chats"]);
    expect(opensWith(emptyFollow, "session")).toEqual([]);
    expect(opensWith(emptyFollow, "rail")).toEqual([]);
  });

  it("a follower the person closed stays closed until reopened", () => {
    let f = removed(activated(emptyFollow, "work-log"), "work-log", true);
    expect(opensWith(f, "work-item")).toEqual(["work-books"]);
    expect(removed(f, "work-log", true)).toBe(f);
    f = reopened(f, "work-log");
    expect(opensWith(f, "work-item")).toEqual(["work-log", "work-books"]);
  });

  it("a follower the dock removed isn't closed", () => {
    expect(removed(activated(emptyFollow, "work-log"), "work-log", false).closed).toEqual([]);
  });

  it("closing a leader doesn't close it", () => {
    expect(removed(activated(emptyFollow, "map:jam"), "map:jam", true).closed).toEqual([]);
  });

  it("a restored layout shows which followers were closed", () => {
    expect(closedIn(["rail", "work-item", "work-books", "map:jam", "agent-chats"])).toEqual(["work-log", "status-lists"]);
    expect(closedIn(["rail", "session-info"])).toEqual([]);
  });
});
