// model.ts: what the Books view needs to apply a request in the browser:
// finding the request marks in a page's text (books-requests.md, "Marks"),
// and reading a request.yml. What a request is, and whether it
// applies (its Check state), is Jam's (internal/books/anchors): the view only
// marks what a request changes.
import YAML from "yaml";
import { parsePage, type MdNode } from "./tree";

// The marks' forms, by node type.
const FORMS: Record<string, Mark["form"]> = { containerDirective: "container", textDirective: "inline" };

// Mark is a request mark in a text (books-requests.md, "Marks"): an mf-del
// holds as-is text the request removes, an mf-ins text it adds. start and
// end are its offsets; inner is the span of what it holds (null when it
// holds nothing); within lists the indexes, among the marks found with it,
// of the marks that hold it.
export type Mark = {
  req: string;
  kind: "del" | "ins";
  form: "container" | "inline";
  start: number;
  end: number;
  inner: { start: number; end: number } | null;
  line: number;
  within: number[];
};

// findMarks returns the request marks in text (a page, or a new page), in
// source order. A malformed mf- directive isn't one.
export function findMarks(text: string): Mark[] {
  const marks: Mark[] = [];
  const go = (node: MdNode, within: number[]) => {
    let inside = within;
    if ((node.name === "mf-del" || node.name === "mf-ins") && FORMS[node.type]) {
      const mark = toMark(node, within);
      if (mark) {
        marks.push(mark);
        inside = [...within, marks.length - 1];
      }
    }
    for (const child of node.children ?? []) go(child, inside);
  };
  go(parsePage(text), []);
  return marks;
}

// toMark returns a directive's mark, or undefined when it isn't one.
function toMark(node: MdNode, within: number[]): Mark | undefined {
  const req = node.attributes?.req;
  if (!req || !node.position) return;
  const { start, end } = node.position;
  const body = (node.children ?? []).filter((c) => node.type === "textDirective" || !c.data?.directiveLabel);
  const inner = body.length ? { start: body[0]!.position!.start.offset!, end: body.at(-1)!.position!.end.offset! } : null;
  return { req, kind: node.name === "mf-del" ? "del" : "ins", form: FORMS[node.type]!, start: start.offset!, end: end.offset!, inner, line: start.line, within };
}

// Request is a request.yml, read: its title and changelog, its after, and
// the pages it removes (by their paths under metafore/books/). The text it
// changes is in its marks.
export type Request = {
  id: string;
  title: string;
  changelog: string;
  after: string[];
  removes: Set<string>;
};

// parseRequest reads a request.yml's text; undefined when it isn't a YAML
// mapping. Jam's import has checked its fields (its state's errors).
export function parseRequest(id: string, text: string): Request | undefined {
  let yml: unknown;
  try {
    yml = YAML.parse(text);
  } catch {
    return;
  }
  if (!isMapping(yml)) return;
  const after = Array.isArray(yml.after) ? yml.after.filter((a): a is string => typeof a === "string" && a !== "") : [];
  const removes = new Set(isMapping(yml.removes) ? Object.keys(yml.removes) : []);
  const str = (v: unknown) => (typeof v === "string" ? v : "");
  return { id, title: str(yml.title), changelog: str(yml.changelog), after, removes };
}

const isMapping = (v: unknown): v is Record<string, unknown> => v !== null && typeof v === "object" && !Array.isArray(v);

// strip returns text with the marks of request req taken out: an mf-ins
// goes with what it holds, and an mf-del keeps it. It is the text without
// that request's changes; other requests' marks stay.
export function strip(text: string, req: string): string {
  const cuts: [number, number][] = [];
  for (const m of findMarks(text)) {
    if (m.req !== req) continue;
    if (m.kind === "del" && m.inner) cuts.push([m.start, m.inner.start], [m.inner.end, m.end]);
    else cuts.push([m.start, m.end]);
  }
  cuts.sort((x, y) => x[0] - y[0]);
  let out = "";
  let at = 0;
  for (const [from, to] of cuts) {
    if (from > at) out += text.slice(at, from);
    at = Math.max(at, to);
  }
  return out + text.slice(at);
}
