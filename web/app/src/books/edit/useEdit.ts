import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useMemo, useRef, useState } from "react";
import type { BookEditOp, BookRequest } from "../../api/types";
import { editRequest, RequestRefused } from "../api";
import type { PageEditorHandle } from "./PageEditor";
import { changed, newSession, ops, refusedAt, type Draft, type EditSession, type Refused } from "./session";

// Edit is an edit of a request in the Books view, while one is going on:
// the session, the page editor's handle, and the moves on it (books-view.md,
// "Editing"). Save sends the pages changed in one edit; Write after, Add
// page, and Remove page send them with their own op, and go on editing the
// request as it is then.
export type Edit = ReturnType<typeof useEdit>;

export function useEdit(project: string) {
  const qc = useQueryClient();
  const [session, setSession] = useState<EditSession | null>(null);
  // gen counts the sessions: a page editor is keyed by it, so a new session
  // loads each page afresh.
  const [gen, setGen] = useState(0);
  const [, setTick] = useState(0);
  const [saving, setSaving] = useState(false);
  const [refused, setRefused] = useState<Refused>();
  const [conflict, setConflict] = useState<string>();
  const handle = useRef<PageEditorHandle>(null);
  const open = useRef<string | undefined>(undefined); // the page in the editor, by its path under metafore/books/

  const end = useCallback((s: EditSession | null) => {
    for (const f of s?.files.values() ?? []) URL.revokeObjectURL(f.url);
  }, []);
  const start = useCallback((r: BookRequest) => {
    setSession((s) => {
      end(s);
      return newSession(r);
    });
    setGen((g) => g + 1);
    setRefused(undefined);
    setConflict(undefined);
  }, [end]);
  const cancel = useCallback(() => {
    setSession((s) => {
      end(s);
      return null;
    });
    setRefused(undefined);
    setConflict(undefined);
  }, [end]);

  // draft is page's draft, made by make the first time the page is opened.
  const draft = useCallback((page: string, make: () => Draft | undefined): Draft | undefined => {
    if (!session) return;
    let d = session.drafts.get(page);
    if (!d) {
      d = make();
      if (d) session.drafts.set(page, d);
    }
    return d;
  }, [session]);
  const loaded = useCallback((page: string, markdown: string) => {
    const d = session?.drafts.get(page);
    if (!d) return;
    open.current = page;
    if (d.loaded === undefined) d.loaded = d.text = markdown;
    setTick((t) => t + 1);
  }, [session]);
  const edited = useCallback((page: string, markdown: string) => {
    const d = session?.drafts.get(page);
    if (!d || d.text === markdown) return;
    d.text = markdown;
    setRefused((r) => (r?.page === page || !r?.page ? undefined : r));
    setTick((t) => t + 1);
  }, [session]);

  // send sends the pages changed and the images added, then extra, in one
  // edit; it answers the request as it is then, or undefined when Jam
  // refused it, which shows.
  const send = useCallback(async (extra: BookEditOp[]): Promise<BookRequest | undefined> => {
    if (!session) return;
    const d = open.current ? session.drafts.get(open.current) : undefined;
    if (d && handle.current) d.text = handle.current.markdown();
    const sent = [...ops(session), ...extra];
    if (!sent.length) return;
    setSaving(true);
    try {
      const r = await editRequest(project, session.id, session.version, sent);
      qc.setQueryData(["books", project, "request", r.id], r);
      await qc.invalidateQueries({ queryKey: ["books", project] });
      return r;
    } catch (e) {
      if (e instanceof RequestRefused && e.status === 409 && e.version !== undefined) setConflict(e.message);
      else if (e instanceof Error) setRefused(refusedAt(e.message, sent));
    } finally {
      setSaving(false);
    }
  }, [session, project, qc]);

  const save = useCallback(async () => {
    if (await send([])) cancel();
  }, [send, cancel]);
  const again = useCallback(async (extra: BookEditOp[]) => {
    const r = await send(extra);
    if (r) start(r);
    return r;
  }, [send, start]);
  const writeAfter = useCallback((req: string) => again([{ op: "fields", after: [...(session?.after ?? []), req] }]), [again, session]);
  const addPage = useCallback((path: string, title: string) => again([{ op: "add-page", path, text: `# ${title}\n` }]), [again]);
  const removePage = useCallback((path: string) => again([{ op: "remove-page", path }]), [again]);
  // reload drops the changes and edits the request as Jam has it now.
  const reload = useCallback(async () => {
    if (!session) return;
    await qc.invalidateQueries({ queryKey: ["books", project] });
    const r = qc.getQueryData<BookRequest>(["books", project, "request", session.id]);
    if (r) start(r);
  }, [session, qc, project, start]);

  const dirty = !!session && ([...session.drafts.values()].some(changed) || session.files.size > 0);
  return useMemo(() => ({
    session, gen, handle, saving, refused, conflict, dirty,
    start, cancel, draft, loaded, edited, save, writeAfter, addPage, removePage, reload,
  }), [session, gen, saving, refused, conflict, dirty, start, cancel, draft, loaded, edited, save, writeAfter, addPage, removePage, reload]);
}
