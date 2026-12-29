// @vitest-environment node
import { describe, expect, it } from "vitest";
import { blobPath, boardPath, booksPagePath, booksPath, conversationPath, pageSlug, sameId, sessionPath, statusPath, workPath } from "./paths";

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

describe("a project's pages", () => {
  it("links to its status view and its Books view, a book, and a page by its id and title", () => {
    expect(statusPath("my app")).toBe("/app/user/p/my%20app/status");
    expect(booksPath("jam")).toBe("/app/user/p/jam/books");
    expect(booksPath("jam", "help")).toBe("/app/user/p/jam/books/help");
    expect(booksPath("jam", "architecture", "p7", "Signing in")).toBe("/app/user/p/jam/books/architecture/p7/signing-in");
    expect(booksPath("my app", "a b", "p#1", "  Books: the view (v2)!  ")).toBe("/app/user/p/my%20app/books/a%20b/p%231/books-the-view-v2");
    expect(booksPath("jam", "help", "p7")).toBe("/app/user/p/jam/books/help/p7");
  });

  it("slugs a title as the server does", () => {
    // The same cases as internal/jam's TestBookPageRoute.
    expect(pageSlug("Signing in")).toBe("signing-in");
    expect(pageSlug("Café — Ünïcode")).toBe("caf-n-code");
    expect(pageSlug("İstanbul")).toBe("stanbul");
    expect(pageSlug("?!")).toBe("");
  });

  it("builds a page-id route", () => {
    expect(booksPagePath("jam", "p7", "COV-1", "n12")).toBe("/app/user/p/jam/books/-/p7?v=COV-1#n12");
    expect(booksPagePath("jam", "p7")).toBe("/app/user/p/jam/books/-/p7");
  });
});

describe("workPath", () => {
  it("is the Work tab with the unit open, a GitHub key one escaped segment", () => {
    expect(workPath("ACME-42")).toBe("/app/user/work/ACME-42");
    expect(workPath("acme/web#12")).toBe("/app/user/work/acme%2Fweb%2312");
  });
});
