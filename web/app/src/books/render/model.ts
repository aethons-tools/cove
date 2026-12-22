// model.ts: the part of the book build's requests/model.js the Books view
// needs to apply a request in the browser: finding the request anchors in a
// page's text, and reading a request.yml. What a request is, and whether it
// applies (its Check state), is Jam's (internal/books/anchors): the view only
// marks what a request changes.
import YAML from "yaml";
import { parsePage, type MdNode } from "./tree";

// The anchors, by node type and name, and the change each one makes.
const KINDS: Record<string, Record<string, Anchor["kind"]>> = {
  containerDirective: { "mf-change": "change", "mf-delete": "delete" },
  leafDirective: { "mf-insert": "insert" },
  textDirective: { "mf-change": "change", "mf-insert": "insert" },
};
const FORMS: Record<string, Anchor["form"]> = { containerDirective: "container", leafDirective: "leaf", textDirective: "inline" };

// Anchor is a request anchor in a text: start and end are its offsets; inner
// is the span of what it encloses (null for an insert, or a change or delete
// that encloses nothing).
export type Anchor = {
  req: string;
  id: string;
  kind: "change" | "insert" | "delete";
  form: "container" | "leaf" | "inline";
  start: number;
  end: number;
  inner: { start: number; end: number } | null;
  line: number;
};

// findAnchors returns the request anchors in text (a page, or a slot's text),
// in source order. A malformed mf- directive isn't one.
export function findAnchors(text: string): Anchor[] {
  const anchors: Anchor[] = [];
  const go = (node: MdNode) => {
    if (node.name?.startsWith("mf-") && FORMS[node.type]) {
      const anchor = toAnchor(node);
      if (anchor) anchors.push(anchor);
    }
    for (const child of node.children ?? []) go(child);
  };
  go(parsePage(text));
  return anchors;
}

// toAnchor returns a directive's anchor, or undefined when it isn't one.
function toAnchor(node: MdNode): Anchor | undefined {
  const form = FORMS[node.type]!;
  const kind = KINDS[node.type]![node.name!];
  const { req, id } = node.attributes ?? {};
  if (!kind || !req || !id || !node.position) return;
  const { start, end } = node.position;
  const body = kind === "insert" ? [] : (node.children ?? []).filter((c) => !c.data?.directiveLabel);
  const inner = body.length ? { start: body[0]!.position!.start.offset!, end: body.at(-1)!.position!.end.offset! } : null;
  return { req, id, kind, form, start: start.offset!, end: end.offset!, inner, line: start.line };
}

// Request is a request.yml, read: its title and changelog, its after, the
// pages it removes (by their paths under metafore/books/), and its slots'
// text.
export type Request = {
  id: string;
  title: string;
  changelog: string;
  after: string[];
  removes: Set<string>;
  slots: Map<string, { text?: string }>;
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
  const slots = new Map<string, { text?: string }>();
  for (const [slot, value] of Object.entries(isMapping(yml.slots) ? yml.slots : {})) {
    if (isMapping(value)) slots.set(slot, { text: typeof value.text === "string" ? value.text : undefined });
  }
  const str = (v: unknown) => (typeof v === "string" ? v : "");
  return { id, title: str(yml.title), changelog: str(yml.changelog), after, removes, slots };
}

const isMapping = (v: unknown): v is Record<string, unknown> => v !== null && typeof v === "object" && !Array.isArray(v);

// strip returns text with the anchors of request req stripped, copied from
// the book build's requests/model.js: a change or delete keeps what it
// encloses, and an insert goes. It is the text without that request's
// changes; other requests' anchors stay.
export function strip(text: string, req: string): string {
  const cuts: [number, number][] = [];
  for (const a of findAnchors(text)) {
    if (a.req !== req) continue;
    if (a.inner) cuts.push([a.start, a.inner.start], [a.inner.end, a.end]);
    else cuts.push([a.start, a.end]);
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
