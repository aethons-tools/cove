// session.ts: an edit of a request in the Books view (books-view.md,
// "Editing"): the pages changed so far, each as the page editor gives it
// back, the images added, and the request's version read when the edit
// began; and what Save sends: one `page` op for each page changed, with an
// `add-file` op for each image a page links, in one `edit` (books-lifecycle.md, "Editing a
// whole page").
import type { BookEditOp, BookRequest, BooksView } from "../../api/types";
import { unmark } from "../render/apply";
import { parseRequest, strip } from "../render/model";
import { dirname, join } from "../render/path";
import { parsePage, walk } from "../render/tree";
import { applyRequests } from "../version";
import { splitFront } from "./markdown";

// Draft is a page in the editor: its front matter (not shown), the body the
// editor gave back when it loaded the page (loaded, "" until it has) and
// gives back now (text), and the base its change marks compare it with (the
// page without the request; undefined for a page the request adds, which is
// new whole).
export type Draft = { front: string; loaded?: string; text: string; base?: string };

// AddedFile is an image added from the toolbar: its bytes in base64, and a
// URL the editor shows it from until it is saved.
export type AddedFile = { data: string; url: string };

export type EditSession = {
  id: string;
  version: number;
  after: string[];
  drafts: Map<string, Draft>; // by the page's path under metafore/books/
  files: Map<string, AddedFile>; // by path under metafore/books/
};

// Refused is a refused Save, placed where the editor shows it: its page, and
// the request anchor (another request's) it names, when it names one.
export type Refused = { message: string; page?: string; anchor?: { req: string; slot: string } };

export function newSession(r: BookRequest): EditSession {
  return { id: r.id, version: r.version, after: parseRequest(r.id, r.config)?.after ?? [], drafts: new Map(), files: new Map() };
}

// draftFor is page text's draft for request id: the page with the request
// applied, as `book_read` gives it, and, as the base of its change marks,
// the page with only the requests in its after applied; undefined while a
// request it needs is loading.
export function draftFor(text: string, id: string, view: BooksView, loaded: Map<string, BookRequest>): Draft | undefined {
  const r = loaded.get(id);
  const withIt = applyRequests([id], view, loaded);
  const after = applyRequests(r ? parseRequest(id, r.config)?.after ?? [] : [], view, loaded);
  if (!withIt || !after) return;
  const { front, body } = splitFront(unmark(withIt.apply(text)));
  return { front, text: body, base: splitFront(strip(unmark(after.apply(text)), id)).body };
}

// newPageDraft is the draft of a page the request adds: its text, whole.
export function newPageDraft(text: string): Draft {
  const { front, body } = splitFront(text);
  return { front, text: body };
}

// changed says whether a draft differs from the page as the editor loaded it.
export const changed = (d: Draft) => d.loaded !== undefined && d.text !== d.loaded;

// ops is what Save sends: a page op for each page changed, then an add-file
// op for each image added that a draft still links: one deleted from its
// page again is left out.
export function ops(s: EditSession): BookEditOp[] {
  const out: BookEditOp[] = [];
  for (const [page, d] of s.drafts) if (changed(d)) out.push({ op: "page", page, text: d.front + d.text.replace(/\n*$/, "\n") });
  if (!s.files.size) return out;
  const used = linked(s.drafts);
  for (const [path, f] of s.files) if (used.has(path)) out.push({ op: "add-file", path, data: f.data });
  return out;
}

// unsaved says whether Save has something to send.
export const unsaved = (s: EditSession) => ops(s).length > 0;

// linked is the paths under metafore/books/ of the images the drafts link,
// by an image or a definition (an image reference's).
function linked(drafts: Map<string, Draft>): Set<string> {
  const out = new Set<string>();
  for (const [page, d] of drafts) {
    walk(parsePage(d.text), (n) => {
      if ((n.type !== "image" && n.type !== "definition") || !n.url) return;
      const p = resolveSrc(page, n.url);
      if (p !== undefined) out.add(p);
    });
  }
  return out;
}

// refusedAt places a refusal of ops: the op it names ("op 2 (page): …") is
// its page, and an anchor it names ("…in COV-7's anchor for slot 3…", "…holds
// COV-7's change for slot 3…") the block that holds it.
export function refusedAt(message: string, sent: BookEditOp[]): Refused {
  const out: Refused = { message };
  const op = /\bop (\d+) \(/.exec(message);
  const page = op ? sent[Number(op[1]) - 1]?.page : undefined;
  if (page) out.page = page;
  const anchor = /\b([\w.-]+)'s (?:anchor for|change for) slot ([\w.-]+)/.exec(message);
  if (anchor) out.anchor = { req: anchor[1]!, slot: anchor[2]! };
  return out;
}

// relative is the path from folder from to path to, both in one book.
export function relative(from: string, to: string): string {
  const a = from === "." ? [] : from.split("/");
  const b = to.split("/");
  let i = 0;
  while (i < a.length && i < b.length - 1 && a[i] === b[i]) i++;
  return [...a.slice(i).map(() => ".."), ...b.slice(i)].join("/");
}

// imagePath is where an image added to page (its path in book) goes: under
// the book's images/, by its name made safe, kept apart from those taken;
// and the src the page links it by.
export function imagePath(book: string, page: string, name: string, taken: (path: string) => boolean): { path: string; src: string } {
  const safe = name.toLowerCase().replace(/[^a-z0-9._-]+/g, "-").replace(/^[-.]+/, "") || "image.png";
  const dot = safe.lastIndexOf(".");
  const [stem, ext] = dot > 0 ? [safe.slice(0, dot), safe.slice(dot)] : [safe, ""];
  let file = safe;
  for (let n = 2; taken(`${book}/images/${file}`); n++) file = `${stem}-${n}${ext}`;
  return { path: `${book}/images/${file}`, src: relative(dirname(page), `images/${file}`) };
}

// resolveSrc is the path in its book of an image page (its path in the book)
// links by src; undefined for one on the web.
export function resolveSrc(page: string, src: string): string | undefined {
  if (/^([a-z][a-z0-9+.-]*:|\/)/i.test(src)) return;
  return join(dirname(page), src.split("#")[0]!);
}
