import type { BookCheck, BookRequest, BooksView } from "../api/types";
import { order, place, type Left } from "./render/apply";
import { parseRequest, type Request } from "./render/model";
import { GOAL, NEXT } from "./where";

// Version is what the view shows: NEXT (the as-is text), GOAL (every open
// request applied), or a request's id (it and those in its after applied).
// The constants are where.tsx's, which the status page loads without the
// view's chunk.
export { GOAL, NEXT };

// Applied is a version's requests, applied: apply turns a text (a page's or a
// nav file's, its anchors in it) into the version's, marked; added is the
// pages and nav files the requests add or replace, by their paths under
// metafore/books/, with their text; removed, those they remove.
export type Applied = {
  applied: string[];
  left: Left[];
  titles: Map<string, string>;
  apply: (text: string) => string;
  added: Map<string, string>;
  removed: Set<string>;
};

// applyVersion works out version v from the project's open requests and those
// loaded (by id); undefined for NEXT, or while a request it needs is loading.
export function applyVersion(v: string, view: BooksView, loaded: Map<string, BookRequest>): Applied | undefined {
  if (v === NEXT) return;
  return applyRequests(v === GOAL ? view.requests.map((r) => r.id) : [v], view, loaded);
}

// applyRequests applies the requests ids names, and those in their after;
// undefined while a request it needs is loading.
export function applyRequests(ids: string[], view: BooksView, loaded: Map<string, BookRequest>): Applied | undefined {
  const requests = new Map<string, Request>();
  const states = new Map<string, BookCheck | undefined>();
  for (const e of view.requests) {
    const full = loaded.get(e.id);
    if (!full) return;
    const r = parseRequest(e.id, full.config);
    if (r) requests.set(e.id, r);
    states.set(e.id, e.state);
  }
  const { applied, left } = order(ids, requests, states);
  const added = new Map<string, string>();
  const removed = new Set<string>();
  for (const id of applied) {
    for (const f of loaded.get(id)!.files) {
      if (f.path.endsWith(".md")) {
        added.set(f.path, f.text ?? "");
        removed.delete(f.path);
      }
    }
    for (const p of requests.get(id)!.removes) {
      removed.add(p);
      added.delete(p);
    }
  }
  const apply = (text: string) => {
    for (const id of applied) if (text.includes(id)) text = place(text, requests.get(id)!);
    return text;
  };
  return { applied, left, titles: new Map(view.requests.map((r) => [r.id, r.title])), apply, added, removed };
}
