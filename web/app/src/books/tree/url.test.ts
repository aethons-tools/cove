// @vitest-environment node
import { describe, expect, it } from "vitest";
import { safeUrl } from "./url";

describe("safeUrl", () => {
  it.each(["a.md", "/x/y", "#frag", "https://x.org/a", "HTTP://x", "mailto:a@b.c", "x/y:z", "?q=a:b"])("passes %j", (u) => expect(safeUrl(u)).toBe(true));
  it.each(["javascript:alert(1)", " javascript:alert(1)", "java\tscript:alert(1)", "\x01javascript:x", "data:text/html,x", "vbscript:x"])("refuses %j", (u) => expect(safeUrl(u)).toBe(false));
});
