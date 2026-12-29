// Fails when an area's initial JS exceeds its budget gzipped
// (docs/superpowers/specs/2026-10-26-jam-spa-design.md §5,
// 2026-10-28-admin-spa-design.md §1): each area's is the entry module plus
// its modulepreloads, as index.html loads them, plus the area's start chunk
// (src/start.tsx, src/admin/start.tsx) and that chunk's static imports. The
// user area's budget is 400 KB, the admin area's 350 KB. Lazy chunks don't
// count.
import { readFileSync, rmSync } from "node:fs";
import { gzipSync } from "node:zlib";
import { join } from "node:path";

const dir = process.argv[2] ?? "dist";
const html = readFileSync(join(dir, "index.html"), "utf8");
const srcs = [...html.matchAll(/<(?:script[^>]+src|link[^>]+rel="modulepreload"[^>]+href)="\/app\/(assets\/[^"]+\.js)"/g)].map((m) => m[1]);
if (srcs.length === 0) throw new Error("size-budget: no scripts found in index.html");
const manifest = JSON.parse(readFileSync(join(dir, ".vite", "manifest.json"), "utf8"));
// staticFiles is a chunk's file and those of its static imports, transitively.
const staticFiles = (key, out = new Set()) => {
  const c = manifest[key];
  if (!c || out.has(c.file)) return out;
  out.add(c.file);
  for (const i of c.imports ?? []) staticFiles(i, out);
  return out;
};
const startKey = (src) => {
  const key = Object.keys(manifest).find((k) => manifest[k].src === src);
  if (!key) throw new Error(`size-budget: no ${src} chunk in the manifest`);
  return key;
};
const size = (files) => [...files].reduce((n, f) => n + gzipSync(readFileSync(join(dir, f))).length, 0);
let failed = false;
for (const [area, src, kb] of [["user", "src/start.tsx", 400], ["admin", "src/admin/start.tsx", 350]]) {
  const total = size(new Set([...srcs, ...staticFiles(startKey(src))]));
  console.log(`size-budget: ${area} initial JS ${(total / 1024).toFixed(1)} KB gzipped (budget ${kb} KB)`);
  if (total > kb * 1024) failed = true;
}
// The manifest is a build input to this check only: never embedded.
rmSync(join(dir, ".vite"), { recursive: true, force: true });
if (failed) {
  console.error("size-budget: over budget — lazy-load the new code (React.lazy) or drop a dependency");
  process.exit(1);
}
