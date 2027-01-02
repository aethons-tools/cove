import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useMemo, useRef, useState } from "react";
import type { RefObject } from "react";
import type { TreeEdit, TreeNode, TreePage } from "../../api/tree";
import type { BookEditOp, BookFinding, BookRequestEdit, TreeBookPage, TreeBookRequest, TreeNavEntry } from "../../api/types";
import { RequestRefused } from "../api";
import { editTreeRequest, treePageQuery } from "./api";
import type { TreeEditorHandle } from "./editor/TreeEditor";
import { sameTree, walkTree } from "./model";
import { liveNav, movedNav, placeOf, withEntry, type NavSource, type NavTarget } from "./nav";

// The edit session of a request on a tree project (books-view.md, "Editing"):
// the goal pages opened so far, each as the editor gives it back, the images
// added, and the request's version read when the edit began. Save sends the
// pages changed whole, with their ids, and Jam diffs them against the
// request's base. It is useEdit's counterpart on trees.

// TreeDraft is a goal page in the editor: page as loaded, loaded (its doc as
// the editor first gave it back), doc (as the editor gives it back now), and
// base (the page without the request, its change marks' reference; none for
// a page the request adds).
export type TreeDraft = { page: TreePage; loaded: TreeNode; doc: TreeNode; base?: TreeNode };

// AddedFile is an image added from the toolbar: its bytes in base64, and a
// URL the editor shows it from until it is saved.
export type AddedFile = { data: string; url: string };

export type TreeSession = {
  id: string;
  version: number;
  after: string[];
  drafts: Map<string, TreeDraft>; // by page id
  files: Map<string, AddedFile>; // by path under the books
  keep: Set<string>; // page ids kept as shown, which settles their stale edits
  // writeAfter is the after the next Save writes, when Jam refused writing
  // it alone for the stale edits it makes, with that refusal's message and
  // findings: the goal pages load against it.
  writeAfter?: WriteAfter;
};

// WriteAfter is an after to write with the pages, and why Jam refused it alone.
export type WriteAfter = { after: string[]; message: string; findings: BookFinding[] };

// TreeRefused is a refused Save, placed where the editor shows it: the page
// and the node of the refusal's first finding that names them.
export type TreeRefused = { message: string; page?: string; node?: string };

export const STALE = "Some of this request's changes no longer apply: drop them or keep their pages as shown, then save again.";

export const newTreeSession = (r: TreeBookRequest, writeAfter?: WriteAfter): TreeSession =>
  ({ id: r.id, version: r.version, after: r.after, drafts: new Map(), files: new Map(), keep: new Set(), ...(writeAfter && { writeAfter }) });

// treeImagePath is where an image added to a book goes: under its images/, by
// its name made safe, kept apart from those taken; and the src a page links
// it by.
export function treeImagePath(book: string, name: string, taken: (path: string) => boolean): { path: string; src: string } {
  const safe = name.toLowerCase().replace(/[^a-z0-9._-]+/g, "-").replace(/^[-.]+/, "") || "image.png";
  const dot = safe.lastIndexOf(".");
  const [stem, ext] = dot > 0 ? [safe.slice(0, dot), safe.slice(dot)] : [safe, ""];
  let file = safe;
  for (let n = 2; taken(`${book}/images/${file}`); n++) file = `${stem}-${n}${ext}`;
  return { path: `${book}/images/${file}`, src: `images/${file}` };
}

// addedPages is the ids of the pages a request's add-page edits add.
export const addedPages = (r?: TreeBookRequest): Set<string> =>
  new Set((r?.edits ?? []).filter((e) => e.op === "add-page" && e.page).map((e) => e.page!));

// saveBody is what Save sends: each page changed or kept, whole, an add-file
// for each image a draft still shows, and the after to write, if any.
// undefined when there is nothing to send.
export function saveBody(s: TreeSession): BookRequestEdit | undefined {
  const pages: TreePage[] = [];
  for (const [id, d] of s.drafts) if (s.keep.has(id) || !sameTree(d.doc, d.loaded)) pages.push({ ...d.page, doc: d.doc });
  const edits = [];
  if (s.files.size) {
    const used = new Set<string>();
    for (const d of s.drafts.values()) {
      walkTree(d.doc, (n) => {
        if (n.type === "image" && typeof n.attrs?.src === "string") used.add(`${d.page.book}/${n.attrs.src}`);
      });
    }
    for (const [path, f] of s.files) if (used.has(path)) edits.push({ op: "add-file", path, data: f.data });
  }
  if (!pages.length && !edits.length && !s.writeAfter) return;
  const ops: BookEditOp[] = s.writeAfter ? [{ op: "fields", after: s.writeAfter.after }] : [];
  return { version: s.version, ops, ...(pages.length > 0 && { pages }), ...(edits.length > 0 && { edits }) };
}

// refusedAt places a refusal: the first finding that names a page or a node.
function refusedAt(e: RequestRefused): TreeRefused {
  const out: TreeRefused = { message: e.message };
  const page = e.findings.find((f) => f.page)?.page;
  const node = e.findings.find((f) => f.node)?.node;
  if (page) out.page = page;
  if (node) out.node = node;
  return out;
}

// NavPlace is where New folder or Add page puts an entry: at, a place in nav,
// the book's nav shown, with base, the hash of the nav edit it comes from, if
// any; live has the ids of the pages in the request's version.
export type NavPlace = { nav: TreeNavEntry[]; at: number[]; live: Set<string>; base?: string };

// navEdit is the nav edit that adds entry at the place: the book's whole nav,
// with the entries of pages not in the version (but page) taken out.
export function navEdit(book: string, p: NavPlace, entry: TreeNavEntry, page?: string): TreeEdit {
  const nav = liveNav(withEntry(p.nav, p.at, entry), (id) => id === page || p.live.has(id));
  return { op: "nav", book, nav, ...(p.base && { base: p.base }) };
}

// moveEdit is the nav edit that moves from to to in the nav shown (p): the
// book's whole nav, with the entries of pages not in the version taken out;
// undefined when the move can't go there or changes nothing, once those are
// out (a page the request removes moves nowhere).
export function moveEdit(book: string, p: Omit<NavPlace, "at">, from: NavSource, to: NavTarget): TreeEdit | undefined {
  const live = (id: string) => p.live.has(id);
  const moved = movedNav(p.nav, from, to);
  const nav = moved && liveNav(moved, live);
  if (!nav || JSON.stringify(nav) === JSON.stringify(liveNav(p.nav, live))) return;
  return { op: "nav", book, nav, ...(p.base && { base: p.base }) };
}

// draftOf is the draft of a goal page.
export const draftOf = (p: TreeBookPage): TreeDraft | undefined =>
  p.goal && { page: p.goal, loaded: p.goal.doc, doc: p.goal.doc, ...(p.base && { base: p.base.doc }) };

// TreeEditing is an edit of a request in the Books view, while one is going
// on (TreeEdit is the generated edit op).
export type TreeEditing = ReturnType<typeof useTreeEdit>;

export function useTreeEdit(project: string, request?: TreeBookRequest) {
  const qc = useQueryClient();
  const [session, setSession] = useState<TreeSession | null>(null);
  // gen counts the sessions: an editor is keyed by it, so a new session
  // loads each page afresh.
  const [gen, setGen] = useState(0);
  const [, setTick] = useState(0);
  const [saving, setSaving] = useState(false);
  const [refused, setRefused] = useState<TreeRefused>();
  const [conflict, setConflict] = useState<string>();
  const handle = useRef<TreeEditorHandle>(null);
  const open = useRef<string | undefined>(undefined); // the page in the editor, by id

  const end = useCallback((s: TreeSession | null) => {
    for (const f of s?.files.values() ?? []) URL.revokeObjectURL(f.url);
  }, []);
  const begin = useCallback((s: TreeSession) => {
    setSession((old) => {
      end(old);
      return s;
    });
    setGen((g) => g + 1);
    setRefused(undefined);
    setConflict(undefined);
  }, [end]);
  // start edits r; with writeAfter, written after those ids (TreeSession).
  const start = useCallback((r: TreeBookRequest, writeAfter?: WriteAfter) => begin(newTreeSession(r, writeAfter)), [begin]);
  const cancel = useCallback(() => {
    setSession((s) => {
      end(s);
      return null;
    });
    setRefused(undefined);
    setConflict(undefined);
  }, [end]);

  // draft is a page's draft, made by make the first time the page is opened.
  const draft = useCallback((pageID: string, make: () => TreeDraft | undefined): TreeDraft | undefined => {
    if (!session) return;
    open.current = pageID;
    let d = session.drafts.get(pageID);
    if (!d) {
      d = make();
      if (d) session.drafts.set(pageID, d);
    }
    return d;
  }, [session]);
  const edited = useCallback((pageID: string, doc: TreeNode) => {
    const d = session?.drafts.get(pageID);
    if (!d || d.doc === doc) return;
    d.doc = doc;
    setRefused((r) => (r?.page === pageID || !r?.page ? undefined : r));
    setTick((t) => t + 1);
  }, [session]);

  // send sends the pages changed and the images added of session s, with ops
  // and edits, in one edit; it answers the request as it is then, or
  // undefined when Jam refused it, which shows.
  const send = useCallback(async (ops: BookEditOp[], edits: TreeEdit[] = [], s = session): Promise<TreeBookRequest | undefined> => {
    if (!s) return;
    const d = open.current ? s.drafts.get(open.current) : undefined;
    if (d && handle.current) {
      const now = handle.current.doc();
      if (!sameTree(now, d.doc)) d.doc = now;
    }
    const body = saveBody(s);
    if (!body && !ops.length && !edits.length) return;
    const all = [...(body?.edits ?? []), ...edits];
    setSaving(true);
    try {
      const r = await editTreeRequest(project, s.id, { version: s.version, ...body, ops: [...(body?.ops ?? []), ...ops], ...(all.length > 0 && { edits: all }) });
      qc.setQueryData(["books", project, "request", r.id], r);
      await qc.invalidateQueries({ queryKey: ["books", project] });
      return r;
    } catch (e) {
      if (e instanceof RequestRefused && e.status === 409 && e.version !== undefined) setConflict(e.message);
      else if (e instanceof RequestRefused && e.status === 409 && e.findings.some((f) => f.code === "stale")) {
        setRefused({ message: STALE });
        await qc.invalidateQueries({ queryKey: ["books", project] });
      } else if (e instanceof RequestRefused) setRefused(refusedAt(e));
      else if (e instanceof Error) setRefused({ message: e.message });
    } finally {
      setSaving(false);
    }
  }, [session, project, qc]);

  const save = useCallback(async () => {
    if (await send([])) cancel();
  }, [send, cancel]);
  const again = useCallback(async (ops: BookEditOp[], edits: TreeEdit[] = []) => {
    const r = await send(ops, edits);
    if (r) start(r);
    return r;
  }, [send, start]);
  const writeAfter = useCallback((id: string) => again([{ op: "fields", after: [...(session?.writeAfter?.after ?? session?.after ?? []), id] }]), [again, session]);
  // addPage adds a page titled title to the book (its folder); removePage
  // removes a page by its id. Both go through the ops: the server gives the
  // page its id and its heading's. The new page is the add-page whose page
  // the request didn't add before. It goes in the folder at (into), by a nav
  // edit sent once it has its id, or else last in the book's nav when the
  // request lands; a refused nav edit shows over the request with the page
  // added. addPage answers the request as it is then and the new page's id,
  // which it leaves out when the nav edit was refused.
  const addPage = useCallback(async (book: string, title: string, into?: NavPlace) => {
    const before = addedPages(session ? qc.getQueryData<TreeBookRequest>(["books", project, "request", session.id]) ?? request : request);
    const r = await send([{ op: "add-page", book, text: `# ${title}\n` }]);
    if (!r) return;
    const page = [...addedPages(r)].find((id) => !before.has(id));
    if (!into || !page) {
      start(r);
      return { request: r, page };
    }
    const s = newTreeSession(r);
    begin(s);
    const listed = await send([], [navEdit(book, into, { page }, page)], s);
    if (!listed) return { request: r }; // the refusal shows where it is
    start(listed);
    return { request: listed, page };
  }, [send, start, begin, session, qc, project, request]);
  // addFolder adds a heading titled title last in the folder at (in), by the
  // nav edit: the book's whole nav. It answers the request as it is then and
  // the heading's place in the nav sent, or undefined when Jam refused it.
  const addFolder = useCallback(async (book: string, title: string, into: NavPlace) => {
    const heading = { title };
    const e = navEdit(book, into, heading);
    const r = await again([], [e]);
    return r && { request: r, at: placeOf(e.nav ?? [], heading) ?? [] };
  }, [again]);
  // moveEntry moves an entry of the nav shown (in), or lists a page it
  // doesn't, by the nav edit: the book's whole nav. A page's path stays. A
  // move that can't go there or changes nothing sends nothing.
  const moveEntry = useCallback(async (book: string, into: Omit<NavPlace, "at">, from: NavSource, to: NavTarget) => {
    const e = moveEdit(book, into, from, to);
    return e && again([], [e]);
  }, [again]);
  // removePage sends edits with the op: the nav edit, when the request has
  // one, without the page.
  const removePage = useCallback((pageID: string, edits: TreeEdit[] = []) => again([{ op: "remove-page", page: pageID }], edits), [again]);

  // keepPage keeps a page as shown: it is sent whole on the next Save, which
  // settles its stale edits. It starts the edit if there is none.
  const keepPage = useCallback(async (pageID: string) => {
    let s = session;
    if (!s) {
      if (!request) return;
      s = newTreeSession(request);
      begin(s);
    }
    if (!s.drafts.has(pageID)) {
      let p: TreeBookPage;
      try {
        p = await qc.fetchQuery(treePageQuery(project, pageID, s.id, s.writeAfter?.after));
      } catch (e) {
        // The page didn't load: say so where the editor shows refusals.
        setRefused({ message: e instanceof Error ? e.message : "The page didn't load." });
        return;
      }
      const d = draftOf(p);
      if (!d) return;
      if (!s.drafts.has(pageID)) s.drafts.set(pageID, d);
    }
    s.keep.add(pageID);
    setRefused(undefined);
    setTick((t) => t + 1);
  }, [session, request, begin, qc, project]);

  // rebase takes the request as Jam has it after a change made beside the
  // edit (Drop this change): its version, and its after.
  const rebase = useCallback((r: TreeBookRequest) => {
    setSession((s) => (s && s.id === r.id ? { ...s, version: r.version, after: r.after } : s));
    setRefused(undefined);
  }, []);

  // reload drops the changes and edits the request as Jam has it now.
  const reload = useCallback(async () => {
    if (!session) return;
    await qc.invalidateQueries({ queryKey: ["books", project] });
    const r = qc.getQueryData<TreeBookRequest>(["books", project, "request", session.id]);
    if (r) start(r);
  }, [session, qc, project, start]);

  const dirty = !!session && saveBody(session) !== undefined;
  return useMemo(() => ({
    session, gen, handle: handle as RefObject<TreeEditorHandle | null>, saving, refused, conflict, dirty,
    start, cancel, draft, edited, save, addPage, addFolder, moveEntry, removePage, writeAfter, keepPage, rebase, reload,
  }), [session, gen, saving, refused, conflict, dirty, start, cancel, draft, edited, save, addPage, addFolder, moveEntry, removePage, writeAfter, keepPage, rebase, reload]);
}
