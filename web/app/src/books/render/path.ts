// The posix path helpers the plugins use (node:path's posix, which the
// browser lacks): a page's folder, and a relative path joined to it.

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
