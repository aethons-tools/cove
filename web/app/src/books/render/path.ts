// The posix path helpers the tree view uses (node:path's posix, which the
// browser lacks): a page's folder, a relative path joined to it, and whether a
// link leaves the page's book.

// dirname is p's folder, "." for a path with none.
export function dirname(p: string): string {
  const i = p.lastIndexOf("/");
  return i < 0 ? "." : i === 0 ? "/" : p.slice(0, i);
}

// join joins a folder and a relative path, and normalizes the result: no "."
// segments, and each ".." takes the segment before it; one that can't stays
// at the start.
export function join(dir: string, p: string): string {
  const out: string[] = [];
  for (const s of `${dir}/${p}`.split("/")) {
    if (s === "" || s === ".") continue;
    if (s === ".." && out.length && out.at(-1) !== "..") out.pop();
    else out.push(s);
  }
  return out.join("/") || ".";
}

// external says whether url is not relative to the page: a scheme, `//host`,
// or `/path`.
export const external = (url: string) => /^([a-z][a-z0-9+.-]*:|\/)/i.test(url);

// resolve returns the book path that relative path p from page names, or
// undefined when it leaves the book.
export function resolve(page: string, p: string): string | undefined {
  let decoded = p;
  try { decoded = decodeURI(p); } catch { /* as written */ }
  const target = join(dirname(page), decoded);
  if (target.startsWith("../") || target === "..") return;
  return target;
}

// slug is a title as a file or folder name.
export const slug = (t: string) => t.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "");
