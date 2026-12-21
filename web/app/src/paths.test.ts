// @vitest-environment node
import { describe, expect, it } from "vitest";
import { blobPath, boardPath, conversationPath, sameId, sessionPath } from "./paths";

describe("links by short id", () => {
  it("links by the short id, else the full id", () => {
    expect(conversationPath("chn_01j9q3eeeeeeeeeeeeeeeeeeee", "chn_aa0042")).toBe("/app/user/c/chn_aa0042");
    expect(conversationPath("chn_01j9q3eeeeeeeeeeeeeeeeeeee")).toBe("/app/user/c/chn_01j9q3eeeeeeeeeeeeeeeeeeee");
    expect(conversationPath("legacy:alice/bob", "")).toBe("/app/user/c/legacy%3Aalice%2Fbob");
    expect(sessionPath("ses_01j9q3ffffffffffffffffffff", "ses_aa1032")).toBe("/app/user/s/ses_aa1032");
    expect(boardPath("brd_01j9q3gggggggggggggggggggg", "brd_aa0007")).toBe("/app/user/boards/brd_aa0007");
    expect(blobPath("blb_01j9q3hhhhhhhhhhhhhhhhhhhh", "blb_aa1032")).toBe("/app/user/blobs/blb_aa1032");
  });

  it("matches a route's full or short id, the short one in any case", () => {
    const id = "chn_01j9q3eeeeeeeeeeeeeeeeeeee";
    expect(sameId(id, id, "chn_aa0042")).toBe(true);
    expect(sameId("chn_aa0042", id, "chn_aa0042")).toBe(true);
    expect(sameId("CHN_AA0042", id, "chn_aa0042")).toBe(true);
    expect(sameId("chn_aa0043", id, "chn_aa0042")).toBe(false);
    expect(sameId("chn_aa0042", id)).toBe(false);
    expect(sameId(undefined, id, "chn_aa0042")).toBe(false);
    expect(sameId("", "", "")).toBe(false);
  });
});
