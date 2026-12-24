// safeUrl says whether a link's (decoded) URL is relative or http, https or
// mailto, as a browser reads it: ignoring tabs and newlines, and leading
// spaces and control characters. The marks view's render/blocks.ts re-exports it.
export function safeUrl(url: unknown): boolean {
  const u = String(url).replace(/[\t\n\r]/g, "").replace(/^[\x00-\x20]+/, "");
  return !/^[^/?#]*:/.test(u) || /^(https?|mailto):/i.test(u);
}
