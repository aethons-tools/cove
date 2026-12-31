import { Checkbox, Loader } from "@mantine/core";
import { useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useCallback, useEffect, useSyncExternalStore, type ReactNode } from "react";
import { useLocation, useNavigate } from "react-router";
import type { WorkUnit } from "../api/types";
import { Seen } from "../conversation/seen";
import { tabId, type PartProps } from "../dock/kinds";
import { PEEK } from "../dock/open";
import { useStage } from "../dock/Stage";
import { useTab } from "../dock/tab";
import { InDock, useWork, WorkItemPane } from "../panes/WorkItemPane";
import { booksPagePath, workPath } from "../paths";
import { itemFloat, withItem, withoutItem, type FloatProps } from "./float";
import { OPEN_SPEC } from "./tree/WorkTab";
import "../panes/look.css";
import "./tree/tree.css";
import "./dock.css";

// A work tab's parts on the stage, which parts.tsx loads (the architecture book's stage page, Tab
// kinds, The books part, and The floating work item): item, the work item
// pane over its work log, and books, the books part. They share the tab's
// params (tab.ts): page, the page the item's list of changes picked last,
// which books shows, with pick counting the picks so picking the same page
// again brings books back to it; and books, "all" while Affected pages only
// is off. A work peek shows item alone. ItemFloat is the floating work
// item's dialog, which float.tsx defines.

// The book pane draws pages with unified and its plugins: a chunk of its
// own, loaded when a books part opens.
const BookPane = lazy(() => import("../panes/BookPane").then((m) => ({ default: m.BookPane })));

// usePanelSeen says whether the stage panel with id is on screen; with no
// stage or no such panel yet, it is.
function usePanelSeen(id: string): boolean {
  const { api } = useStage();
  const subscribe = useCallback((f: () => void) => {
    if (!api) return () => {};
    const subs = [api.onDidLayoutChange(f), api.onDidActivePanelChange(f), api.onDidAddPanel(f), api.onDidRemovePanel(f)];
    return () => { for (const s of subs) s.dispose(); };
  }, [api]);
  return useSyncExternalStore(subscribe, () => (api ? api.getPanel(id)?.api.isVisible ?? true : true));
}

// useOpenPage is what a page the item's list of changes picks does outside
// a tab's books part: it opens the page in its book's tab, in the unit's
// spec's version while the spec is open, the floating work item kept open
// on the book's route (keep).
function useOpenPage(key: string, keep: boolean): (id: string) => void {
  const client = useQueryClient();
  const navigate = useNavigate();
  return (id: string) => {
    const u = client.getQueryData<WorkUnit>(["work", key]);
    if (!u) return;
    const to = booksPagePath(u.project, id, u.spec && OPEN_SPEC.has(u.spec.state) ? u.spec.id : undefined);
    void navigate(keep ? withItem(to, key) : to);
  };
}

// ItemPart is the work item pane of the unit param names, over its work
// log. In a tab, a page its list of changes picks shows in the books part;
// in a peek, in the page's book.
export function ItemPart({ kind, param, peek }: PartProps) {
  const { params, setParams } = useTab();
  const seen = usePanelSeen(peek ? PEEK : tabId(kind, param));
  const openPage = useOpenPage(param, false);
  const onPage = peek ? openPage : (id: string) => setParams({ page: id, pick: (Number(params.pick) || 0) + 1 });
  return <Seen value={seen}><WorkItemPane key={param} unitKey={param} mode="pane" onPage={onPage} /></Seen>;
}

// ItemFloat is the floating work item: the work item pane in its dialog
// mode, its work log included, with Open in tab, which opens the unit in a
// work tab, and Close (so does Escape, from inside it, but not while a
// menu, a select's list, or the Edit form is open). While it's open, a
// book's route carries ?item=<key>, so a link or a reload opens it again;
// the book's own routes drop it, and it puts it back, but not over another
// unit's ?item=. A page its list of changes picks opens in its book, the
// floating work item kept open.
export function ItemFloat({ param: unitKey, close: closeFloat }: FloatProps) {
  const stage = useStage();
  const { pathname, search, hash } = useLocation();
  const navigate = useNavigate();
  const seen = usePanelSeen(itemFloat.id(unitKey));
  const onPage = useOpenPage(unitKey, true);
  useEffect(() => {
    const to = withItem(pathname + search, unitKey);
    if (to !== pathname + search) void navigate(to + hash, { replace: true });
  }, [pathname, search, hash, unitKey, navigate]);
  const close = () => {
    const to = withoutItem(pathname + search, unitKey);
    if (to !== pathname + search) void navigate(to + hash, { replace: true });
    closeFloat();
  };
  const open = () => {
    close();
    stage.open("work", unitKey, "tab");
  };
  return (
    <Seen value={seen}>
      <InDock.Provider value>
        <WorkItemPane key={unitKey} unitKey={unitKey} mode="dialog" onClose={close} onOpen={open} onPage={onPage} />
      </InDock.Provider>
    </Seen>
  );
}

// BooksPart is the books part (The books part): a BookPane of the unit's
// project with its table of contents, page, and details, in its spec's
// version while the spec is open, at the page the item's list of changes
// picked. Affected pages only, on at first, limits the table of contents to
// the pages the spec changes, or with no open spec to the pages the unit
// names; while it's off, the tab's route keeps ?books=all. Open in Books
// opens the page's book in a tab. A unit or a spec in the details opens
// in the floating work item, over the stage.
export function BooksPart({ param }: PartProps) {
  const { params, setParams } = useTab();
  const stage = useStage();
  const onItem = useCallback((key: string) => stage.float("item", key), [stage]);
  const q = useWork(param);
  const { pathname, search } = useLocation();
  const navigate = useNavigate();
  const route = pathname === workPath(param);
  const all = params.books === "all";
  // A route with ?books=all opens the tab with Affected pages only off.
  useEffect(() => {
    if (route && params.books === undefined && new URLSearchParams(search).get("books") === "all") setParams({ books: "all" });
    // Only as the part opens: afterwards the checkbox has it.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const setAll = (on: boolean) => {
    setParams({ books: on ? "all" : undefined });
    if (!route) return;
    const next = new URLSearchParams(search);
    if (on) next.set("books", "all");
    else next.delete("books");
    void navigate(pathname + (next.size ? `?${next}` : ""), { replace: true });
  };
  let body: ReactNode;
  const u = q.data;
  if (!u) body = q.isPending ? <Loader m="md" size="sm" /> : null;
  else {
    const spec = u.spec && OPEN_SPEC.has(u.spec.state) ? u.spec.id : undefined;
    const named = u.pages.map((p) => p.id);
    const affectedOnly = all ? false : spec ? true : named;
    const picked = typeof params.page === "string" ? params.page : undefined;
    // With no page picked and no spec, it opens at the first page the unit
    // names, else the first book's start ("" places the pane all the same).
    const at = picked ?? (spec ? undefined : named[0]);
    body = (
      <Suspense fallback={<Loader m="md" size="sm" />}>
        <BookPane key={Number(params.pick) || 0} project={u.project} spec={spec} page={at} book={at || spec ? undefined : ""}
          affectedOnly={affectedOnly} details onItem={onItem} />
      </Suspense>
    );
  }
  return (
    <div className="jam-look jam-pane work-tab work-dock" data-mantine-color-scheme="dark">
      <section className="wt-col wt-books" aria-label="Books">
        <header className="topbar">
          <b>Books</b>
          <Checkbox size="xs" label="Affected pages only" checked={!all} onChange={(e) => setAll(!e.currentTarget.checked)} />
        </header>
        <div className="wt-book">{body}</div>
      </section>
    </div>
  );
}
