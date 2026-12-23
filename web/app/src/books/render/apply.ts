// apply.ts: a page's text with requests applied in memory, marked, as Jam's
// OverlayMarks applies them (internal/books/anchors/markoverlay.go), and
// the book build's requests/overlay.js marks them (the Books view maps a
// click to a request by the marker's req, and a line to the page as shown
// with point.ts's linesOf). The marked text keeps what each request changed
// in view, as directives overlay.ts renders:
//   ::overlay{req=… kind=new} … ::overlay-end       blocks a request adds
//   ::overlay{req=… kind=changed} … ::overlay-end   blocks a change puts in place
//   ::overlay{req=… kind=old} … ::overlay-end       blocks a request removes
//   :overlay[…]{req=…}                             text a request adds in a line
//   :overlay[…]{req=… kind=changed}                text a change puts in a line
// kind=changed is the view's: the team site's Goal marks a change's text in
// orange, and an insert's in green.
import type { BookCheck } from "../../api/types";
import { findMarks, type Mark, type Request } from "./model";
import { parsePage, walk } from "./tree";

// Left is a request the view leaves out, and why: it has errors, conflicts,
// isn't after the requests it must be, follows one left out, or its after
// goes round.
export type Left = { req: string; reason: "errors" | "conflict" | "not-after" | "after" | "cycle" | "unknown" };

// order returns the requests ids names, with those in their after, in the
// order to apply them (each after the ones its after names), and those it
// leaves out, as protophor's Overlay does from each request's Check state.
export function order(ids: string[], requests: Map<string, Request>, states: Map<string, BookCheck | undefined>): { applied: string[]; left: Left[] } {
  const left: Left[] = [];
  const chosen = new Set<string>();
  const choose = (id: string) => {
    if (chosen.has(id) || left.some((l) => l.req === id)) return;
    const r = requests.get(id);
    if (!r) return void left.push({ req: id, reason: "unknown" });
    chosen.add(id);
    // An after entry that has landed isn't there, and isn't chosen.
    for (const a of r.after) if (requests.has(a)) choose(a);
  };
  for (const id of ids) choose(id);
  const out = new Set(left.map((l) => l.req));
  for (const id of [...chosen].sort()) {
    const s = states.get(id);
    if (!s) continue;
    if (s.errors) left.push({ req: id, reason: "errors" });
    else if (s.conflicts.length) left.push({ req: id, reason: "conflict" });
    else if (s.notAfter.length) left.push({ req: id, reason: "not-after" });
    else continue;
    out.add(id);
  }
  // A request after one left out is left out, and so on.
  for (let more = true; more;) {
    more = false;
    for (const id of [...chosen].sort()) {
      if (out.has(id) || !requests.get(id)!.after.some((a) => out.has(a))) continue;
      left.push({ req: id, reason: "after" });
      out.add(id);
      more = true;
    }
  }
  const applied: string[] = [];
  const todo = new Set([...chosen].filter((id) => !out.has(id)).sort());
  for (let more = true; more;) {
    more = false;
    for (const id of todo) {
      if (requests.get(id)!.after.some((b) => todo.has(b))) continue;
      applied.push(id);
      todo.delete(id);
      more = true;
      break;
    }
  }
  for (const id of todo) left.push({ req: id, reason: "cycle" });
  return { applied, left };
}

// place returns text with request r's marks settled, marked: an mf-ins by
// what it holds, marked as new (changed, for a change: an mf-del right
// before it), and an mf-del on its own by what it holds, marked as removed;
// the mf-del of a change goes, and so does an mf-del in a line. The other
// requests' marks stay as they are.
export function place(text: string, r: Request): string {
  const marks = findMarks(text);
  const places: { del?: Mark; ins?: Mark }[] = [];
  const paired = new Set<number>();
  marks.forEach((m, i) => {
    // A mark inside one of its own request's is the outer one's to place.
    if (m.req !== r.id || paired.has(i) || m.within.some((w) => marks[w]!.req === r.id)) return;
    if (m.kind === "ins") return void places.push({ ins: m });
    const k = pairedIns(text, marks, i);
    if (k >= 0) paired.add(k);
    places.push({ del: m, ins: k >= 0 ? marks[k] : undefined });
  });
  const attrs = `req=${quote(r.id)}`;
  for (const { del, ins } of places.reverse()) {
    const start = (del ?? ins)!.start;
    const end = (ins ?? del)!.end;
    const lead = text.slice(text.lastIndexOf("\n", start - 1) + 1, start);
    // The prefix of the mark's container (a list item, a quote) for each
    // line after the first.
    const prefix = /^[\s>*+\-\d.)]*$/.test(lead) ? lead.replace(/[^\s>]/g, " ") : "";
    const kind = del ? "changed" : "new";
    let by = "";
    if (ins?.form === "inline") {
      // The mark's label is already fit for a directive's.
      const label = ins.inner ? text.slice(ins.inner.start, ins.inner.end) : "";
      by = label ? `:overlay[${label}]{${del ? `${attrs} kind=changed` : attrs}}` : "";
    } else if (ins) {
      // A blank line ends the text's last block (raw HTML runs to one)
      // before the end marker.
      const added = content(text, ins, prefix).replace(/\s+$/, "");
      const lines = added.split("\n").map((l, i) => (i ? (l ? prefix : prefix.trimEnd()) + l : l));
      by = `::overlay{${attrs} kind=${kind}}\n${prefix}${lines.join("\n")}\n${prefix.trimEnd()}\n${prefix}::overlay-end`;
    } else if (del!.form === "container") {
      // The blocks it removes keep their place and their indentation.
      const source = text.slice(start, end);
      const open = source.indexOf("\n");
      const close = /\n[ \t>]*:{3,}[ \t]*$/.exec(source);
      by = `::overlay{${attrs} kind=old}`;
      if (open >= 0) by += text.slice(start + open, close ? start + close.index : end);
      by += `\n${prefix}::overlay-end`;
    }
    // unmark takes the end marker's line and the blank line before it: a
    // blank line keeps the blocks after a mark written with none apart from
    // them.
    if (by.endsWith("::overlay-end") && /^\r?\n[ \t>]*[^\s>]/.test(text.slice(end))) by += `\n${prefix.trimEnd()}`;
    text = text.slice(0, start) + by + text.slice(end);
  }
  return text;
}

// pairedIns returns the index of the mf-ins that makes a change with the
// mf-del marks[d]: the next mark after it, of its request, form and place,
// with nothing between them but, for a container, line breaks,
// indentation and block quote markers; -1 when there's none.
function pairedIns(text: string, marks: Mark[], d: number): number {
  const del = marks[d]!;
  const i = marks.findIndex((m, k) => k > d && m.start >= del.end);
  const ins = marks[i];
  if (!ins || ins.kind !== "ins" || ins.req !== del.req || ins.form !== del.form || ins.within.join() !== del.within.join()) return -1;
  const gap = text.slice(del.end, ins.start);
  return (ins.form === "inline" ? gap === "" : /^[\s>]*$/.test(gap)) ? i : -1;
}

// content returns what container mark m holds, its lines without the
// indentation and block quote markers of its line, prefix.
function content(text: string, m: Mark, prefix: string): string {
  if (!m.inner) return "";
  return text.slice(m.inner.start, m.inner.end).split("\n").map((l, i) => {
    if (i === 0) return l;
    if (l.startsWith(prefix)) return l.slice(prefix.length);
    return l.trimEnd() === prefix.trimEnd() ? "" : l;
  }).join("\n");
}

// quote returns a directive's attribute value, quoted unless it needs not be.
const quote = (v: string) => /^[\w.-]+$/.test(v) ? v : `"${v.replace(/"/g, "&quot;")}"`;

// unmark returns marked text without its markers, copied from the book
// build's requests/overlay.js: the blocks marked removed go, and the text
// marked new stays, with the character references label writes (&#91; &#93;
// &#92;) turned back. It is the text with the requests applied, as
// `book_read` gives it: the page editor's.
export function unmark(text: string): string {
  if (!text.includes(":overlay")) return text;
  const cuts: [number, number, string?][] = [];
  const refs = new Map<number, RegExpMatchArray>();
  const open: { start: number; end: number; kind?: string | null }[] = [];
  walk(parsePage(text), (node) => {
    const start = node.position?.start.offset ?? 0;
    const end = node.position?.end.offset ?? 0;
    if (node.type === "textDirective" && node.name === "overlay") {
      const kids = (node.children ?? []).filter((c) => c.position);
      if (!kids.length) cuts.push([start, end]);
      else cuts.push([start, kids[0]!.position!.start.offset!], [kids.at(-1)!.position!.end.offset!, end]);
      walk(node, (t) => {
        if (t.type !== "text") return;
        const from = t.position!.start.offset!;
        for (const m of text.slice(from, t.position!.end.offset).matchAll(/&#(9[123]);/g)) refs.set(from + m.index, m);
      });
    } else if (node.type === "leafDirective" && node.name === "overlay") {
      open.push({ start, end, kind: node.attributes?.kind });
    } else if (node.type === "leafDirective" && node.name === "overlay-end") {
      const o = open.pop();
      if (o?.kind === "old") cuts.push([o.start, end]);
      else {
        if (o) cuts.push([o.start, o.end]);
        // The blank line place puts before the end marker goes with it.
        const line = text.lastIndexOf("\n", start - 1);
        const blank = text.lastIndexOf("\n", line - 1);
        const lead = text.slice(line + 1, start);
        const from = line > 0 && text.slice(blank + 1, line) === lead.trimEnd() ? blank : start;
        cuts.push([from, end]);
      }
    }
  });
  for (const [at, m] of refs) cuts.push([at, at + m[0].length, String.fromCharCode(Number(m[1]))]);
  cuts.sort((x, y) => x[0] - y[0]);
  let out = "";
  let at = 0;
  for (const [from, to, put = ""] of cuts) {
    if (from > at) out += text.slice(at, from);
    if (from >= at) out += put;
    at = Math.max(at, to);
  }
  return out + text.slice(at);
}
