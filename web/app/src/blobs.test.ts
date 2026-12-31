// @vitest-environment node
import { describe, expect, it } from "vitest";
import { blobUrl, boardThumbUrl } from "./blobs";

describe("blob URLs", () => {
  it("are the user area's paths, the id escaped", () => {
    expect(blobUrl("blb_1")).toBe("/app/user/blobs/blb_1");
    expect(boardThumbUrl("brd 1")).toBe("/app/user/boards/brd%201/thumb.png");
  });
});
