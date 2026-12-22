// apply.ts: a page's text with requests applied in memory, marked, copied
// from the book build's requests/overlay.js (without places: the Books view
// maps a click to a slot by the marker's slot, and a line to the page as
// shown with point.ts's linesOf). The marked text keeps what each request
// changed in view, as directives overlay.ts renders:
//   ::overlay{req=… slot=… kind=new} … ::overlay-end       blocks a request put in place
//   ::overlay{req=… slot=… kind=changed} … ::overlay-end   blocks a change put in place
//   ::overlay{req=… slot=… kind=old} … ::overlay-end       blocks a request removes
//   :overlay[…]{req=… slot=…}                             text a request put in a line
//   :overlay[…]{req=… slot=… kind=changed}                text a change put in a line
// kind=changed is the view's: the team site's Goal marks a change's text in
// orange, and an insert's in green.
import type { BookCheck } from "../../api/types";
import { findAnchors, type Request } from "./model";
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

// place returns text with request r's anchors replaced, marked: a change's
// or an insert's by its slot's text, and a delete's by what it encloses,
// marked as removed.
export function place(text: string, r: Request): string {
  const anchors = findAnchors(text).filter((a) => a.req === r.id).sort((x, y) => y.start - x.start);
  for (const a of anchors) {
    const slot = r.slots.get(a.id);
    const lead = text.slice(text.lastIndexOf("\n", a.start - 1) + 1, a.start);
    // The prefix of the anchor's container (a list item, a quote) for each
    // line after the first.
    const prefix = /^[\s>*+\-\d.)]*$/.test(lead) ? lead.replace(/[^\s>]/g, " ") : "";
    const attrs = `req=${quote(r.id)} slot=${quote(a.id)}`;
    const kind = a.kind === "change" ? "changed" : "new";
    const slotText = (slot?.text ?? "").replace(/\s+$/, "");
    let by = "";
    if (a.form === "inline") {
      by = inline(slotText, a.kind === "change" ? `${attrs} kind=changed` : attrs);
    } else if (a.kind === "delete") {
      // The enclosed blocks keep their place and their indentation.
      const source = text.slice(a.start, a.end);
      const open = source.indexOf("\n");
      const close = /\n[ \t>]*:{3,}[ \t]*$/.exec(source);
      by = `::overlay{${attrs} kind=old}`;
      if (open >= 0) by += text.slice(a.start + open, close ? a.start + close.index : a.end);
      by += `\n${prefix}::overlay-end`;
    } else {
      // A blank line ends the slot text's last block (raw HTML runs to one)
      // before the end marker.
      const lines = slotText.split("\n").map((l, i) => (i ? (l ? prefix : prefix.trimEnd()) + l : l));
      by = `::overlay{${attrs} kind=${kind}}\n${prefix}${lines.join("\n")}\n${prefix.trimEnd()}\n${prefix}::overlay-end`;
    }
    text = text.slice(0, a.start) + by + text.slice(a.end);
  }
  return text;
}

// quote returns a directive's attribute value, quoted unless it needs not be.
const quote = (v: string) => /^[\w.-]+$/.test(v) ? v : `"${v.replace(/"/g, "&quot;")}"`;

// inline returns text, put in a line by a request (attrs naming it), marked:
// as one :overlay[…]{attrs}, with label's escapes, or, when a code span's
// brackets can't be balanced in one label, as one around each stretch
// between the code spans that hold a bracket, which stay outside, unmarked.
function inline(text: string, attrs: string): string {
  const mark = (s: string) => (s ? `:overlay[${label(s)}]{${attrs}}` : "");
  if (label(text) !== undefined) return mark(text);
  let out = "";
  let at = 0;
  for (const [start, end] of codeSpans(text)) {
    if (!/[[\]]/.test(text.slice(start, end))) continue;
    out += mark(text.slice(at, start)) + text.slice(start, end);
    at = end;
  }
  return out + mark(text.slice(at));
}

// label returns text fit for a directive's label, whose end is the first ]
// that no [ before it partners, counting every bracket that no backslash
// escapes, in a code span too: a bracket with no partner, and a trailing
// backslash, written as a character reference (&#91; &#93; &#92;);
// undefined when a bracket with no partner is in a code span, where an
// escape would show.
function label(text: string): string | undefined {
  const spans = codeSpans(text);
  const refs = new Set<number>();
  const open: { i: number; code: boolean }[] = [];
  for (let i = 0, s = 0; i < text.length; i++) {
    while (s < spans.length && spans[s]![1] <= i) s++;
    const code = s < spans.length && spans[s]![0] <= i;
    if (text[i] === "\\") {
      if (i === text.length - 1) refs.add(i);
      else if ("[]\\".includes(text[i + 1]!)) i++;
    } else if (text[i] === "[") open.push({ i, code });
    else if (text[i] === "]") {
      if (open.length) open.pop();
      else if (code) return undefined;
      else refs.add(i);
    }
  }
  for (const o of open) {
    if (o.code) return undefined;
    refs.add(o.i);
  }
  let out = "";
  let at = 0;
  for (const i of [...refs].sort((x, y) => x - y)) {
    out += `${text.slice(at, i)}&#${text.charCodeAt(i)};`;
    at = i + 1;
  }
  return out + text.slice(at);
}

// codeSpans returns the [start, end) of each code span in text, backticks
// and all.
function codeSpans(text: string): [number, number][] {
  const spans: [number, number][] = [];
  for (let i = 0; i < text.length; i++) {
    if (text[i] === "\\") i++;
    else if (text[i] === "`") {
      let n = 1;
      while (text[i + n] === "`") n++;
      const close = new RegExp(`(?<!\`)\`{${n}}(?!\`)`, "g");
      close.lastIndex = i + n;
      const m = close.exec(text);
      if (m) {
        spans.push([i, m.index + n]);
        i = m.index + n - 1;
      } else i += n - 1;
    }
  }
  return spans;
}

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
