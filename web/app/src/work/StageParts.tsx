import { Anchor, Checkbox, Loader, Text } from "@mantine/core";
import { useQueryClient } from "@tanstack/react-query";
import type { DockviewApi } from "dockview-react";
import { lazy, Suspense, useCallback, useEffect, useMemo, useSyncExternalStore, type ReactNode } from "react";
import { Link, useLocation, useNavigate } from "react-router";
import type { WorkUnit } from "../api/types";
import { NEXT, routeOf, whereOf, type Where } from "../books/where";
import { Seen } from "../conversation/seen";
import { useDropPart } from "../dock/Inner";
import type { PartProps } from "../dock/kinds";
import { useStage } from "../dock/Stage";
import { useTab } from "../dock/tab";
import { ConversationPane } from "../panes/ConversationPane";
import { InDock, useWork, WorkItemPane } from "../panes/WorkItemPane";
import { booksPagePath, workPath } from "../paths";
import { usePartSeen } from "../session/stage";
import { itemFloat, withItem, withoutItem, type FloatProps } from "./float";
import { OPEN_SPEC, useWorkEdit } from "./edit";
import "../panes/look.css";
import "./tree/tree.css";
import "./dock.css";

// A work tab's parts on the stage, which parts.tsx loads (the architecture
// book's stage page, Tab kinds, The books part, and The floating work item):
// item, the work item pane without its work log; log, the work log; books,
// the books part; details, the details of the page books shows; and spec,
// the spec part, the spec panel of the spec books draws. They
// share the tab's params (tab.ts): page, the page the item's list of changes
// picked last, which books shows, with pick counting the picks so picking
// the same page again brings books back to it; at, where books and details
// are since (a Where); and books, "all" while Affected pages only is off. A
// work peek shows item, with log under it when the unit has a work log.
// Books and spec edit through the tab's edit session (edit.tsx) while they
// draw its spec's version. ItemFloat is the floating work item's dialog,
// which float.tsx defines.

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

// useHasPart says whether the part with id is open in the inner dock dock.
function useHasPart(dock: DockviewApi | undefined, id: string): boolean {
  const subscribe = useCallback((f: () => void) => {
    if (!dock) return () => {};
    const subs = [dock.onDidAddPanel(f), dock.onDidRemovePanel(f)];
    return () => { for (const s of subs) s.dispose(); };
  }, [dock]);
  return useSyncExternalStore(subscribe, () => !!dock?.getPanel(id));
}

// useSharedEdit is the tab's edit session for a pane drawing version: only
// while that's the session's spec; otherwise the pane keeps its own.
function useSharedEdit(version: string | undefined) {
  const shared = useWorkEdit();
  return shared?.spec && shared.spec === version ? shared.edit : undefined;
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

// ItemPart is the work item pane of the unit param names, without its work
// log (the log part). In a tab, a page its list of changes picks shows in
// the books part, and its details in details; in a peek, in the page's book.
export function ItemPart({ param, peek }: PartProps) {
  const { params, setParams } = useTab();
  const openPage = useOpenPage(param, false);
  const onPage = peek ? openPage : (id: string) => setParams({ page: id, pick: (Number(params.pick) || 0) + 1, at: undefined });
  return <WorkItemPane key={param} unitKey={param} mode="pane" onPage={onPage} log={false} />;
}

// LogPart is the work log of the unit param names, with no header of its
// own: its actions are in the item's. It marks the log read only while it's
// on screen. A unit with no work log yet says so; in a peek, the part
// closes instead, and the peek's + no longer offers it.
export function LogPart({ param, peek, dock }: PartProps) {
  const q = useWork(param);
  const seen = usePartSeen(dock, "log");
  const drop = useDropPart();
  const u = q.data;
  const none = !!u && !u.log;
  useEffect(() => {
    if (!peek || !none) return;
    drop("log");
    dock?.getPanel("log")?.api.close();
  }, [peek, none, dock, drop]);
  let body: ReactNode;
  if (!u) body = q.isPending ? <Loader m="md" size="sm" /> : null;
  else if (!u.log) body = <Text c="dimmed" size="sm" p="md">No work log yet.</Text>;
  else body = <ConversationPane channel={u.log} h="100%" frame={(_c, log) => log} />;
  return (
    <Seen value={seen}>
      <div className="jam-look jam-pane work-pane" data-mantine-color-scheme="dark">
        <section aria-label="Work log" style={{ display: "flex", flexDirection: "column", flex: 1, minHeight: 0 }}>{body}</section>
      </div>
    </Seen>
  );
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

// HeldWhere is a place held in a work tab's params: where, and of, the
// unit's open spec it was held under ("" for none).
type HeldWhere = Where & { of: string };

// useBooksPlace is where a work tab's books and details parts are: the
// unit's project, its spec while the spec is open (whose version they
// draw), Affected pages only's pages, and the place they show, held in the
// tab's params (at) once a link moves it, else the page the item's list of
// changes picked; go moves it, and a link out of the project's books goes
// to its route. A held place keeps the open spec it was held under (of),
// and is dropped once the unit's open spec is another, so the parts draw
// the new spec's version (or, with none, the books as they are). With no
// page picked and no spec, they open at the first page the unit names,
// else the first book's start.
function useBooksPlace(param: string) {
  const { params, setParams } = useTab();
  const q = useWork(param);
  const navigate = useNavigate();
  const u = q.data;
  const project = u?.project ?? "";
  const spec = u?.spec && OPEN_SPEC.has(u.spec.state) ? u.spec.id : undefined;
  const go = useCallback((to: string) => {
    const w = whereOf(project, to);
    if (w) setParams({ at: { ...w, of: spec ?? "" } satisfies HeldWhere });
    else void navigate(to);
  }, [project, spec, setParams, navigate]);
  const place = useMemo(() => {
    if (!u) return undefined;
    const named = u.pages.map((p) => p.id);
    const affectedOnly = params.books === "all" ? false : spec ? true : named;
    const held = params.at as HeldWhere | undefined;
    if (held && typeof held === "object" && held.of === (spec ?? "")) {
      const where: Where = { book: held.book, path: held.path, version: held.version, hash: held.hash };
      return { project, spec, affectedOnly, where };
    }
    const picked = typeof params.page === "string" ? params.page : undefined;
    const at = picked ?? (spec ? undefined : named[0]);
    // A page by its id alone is in book "-"; "" places it at the first book's start.
    const book = at ? "-" : spec ? undefined : "";
    return { project, spec, affectedOnly, where: { book, path: at ?? "", version: spec ?? NEXT, hash: "" } satisfies Where };
  }, [u, project, spec, params.books, params.at, params.page]);
  return { q, place, go, pick: Number(params.pick) || 0 };
}

// BooksPart is the books part (The books part): a BookPane of the unit's
// project with its table of contents and page, in its spec's version while
// the spec is open, at the page the item's list of changes picked, its
// details in the details part. Affected pages only, on at first, limits the
// table of contents to the pages the spec changes, or with no open spec to
// the pages the unit names; while it's off, the tab's route keeps
// ?books=all. Open in Books opens the page's book in a tab. While the tab's
// spec part is open, the pane draws no spec panel under its page.
export function BooksPart({ param, dock }: PartProps) {
  const { params, setParams } = useTab();
  const { q, place, go, pick } = useBooksPlace(param);
  const specOpen = useHasPart(dock, "spec");
  const edit = useSharedEdit(place?.where.version);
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
  if (!place) body = q.isPending ? <Loader m="md" size="sm" /> : null;
  else {
    const { where } = place;
    body = (
      <Suspense fallback={<Loader m="md" size="sm" />}>
        <BookPane key={pick} project={place.project} spec={where.version === NEXT ? undefined : where.version} book={where.book} page={where.path}
          hash={where.hash} affectedOnly={place.affectedOnly} specPanel={!specOpen} edit={edit} go={go} />
      </Suspense>
    );
  }
  return (
    <div className="jam-look jam-pane work-tab work-dock" data-mantine-color-scheme="dark">
      <section className="wt-col wt-books" aria-label="Books">
        <header className="topbar">
          <b>Books</b>
          <Checkbox size="xs" label="Affected pages only" checked={!all} onChange={(e) => setAll(!e.currentTarget.checked)} />
          {place && <Anchor component={Link} to={routeOf(place.project, place.where)} size="xs" ml="auto">Open in Books</Anchor>}
        </header>
        <div className="wt-book">{body}</div>
      </section>
    </div>
  );
}

// WorkDetailsPart is a work tab's details part: the page details of the
// page its books part shows. A unit or a spec in them opens in the
// floating work item, over the stage.
export function WorkDetailsPart({ param }: PartProps) {
  const stage = useStage();
  const onItem = useCallback((key: string) => stage.float("item", key), [stage]);
  const { q, place, go, pick } = useBooksPlace(param);
  let body: ReactNode;
  if (!place) body = q.isPending ? <Loader m="md" size="sm" /> : null;
  else {
    const { where } = place;
    body = (
      <Suspense fallback={<Loader m="md" size="sm" />}>
        <BookPane key={pick} project={place.project} spec={where.version === NEXT ? undefined : where.version} book={where.book} page={where.path}
          hash={where.hash} affectedOnly={place.affectedOnly} part="details" go={go} onItem={onItem} />
      </Suspense>
    );
  }
  return (
    <div className="jam-look jam-pane work-tab work-dock" data-mantine-color-scheme="dark">
      <section className="wt-col wt-books" aria-label="Details">
        <div className="wt-book">{body}</div>
      </section>
    </div>
  );
}

// WorkSpecPart is a work tab's spec part (The spec part): the spec panel of
// the spec whose version its books part draws, editing through the tab's
// edit session, so Edit makes the page in books editable. A unit with no
// open spec says so.
export function WorkSpecPart({ param }: PartProps) {
  const { q, place, go, pick } = useBooksPlace(param);
  const edit = useSharedEdit(place?.where.version);
  let body: ReactNode;
  if (!place) body = q.isPending ? <Loader m="md" size="sm" /> : null;
  else if (!place.spec) body = <Text c="dimmed" size="sm" p="md">This work item has no open spec.</Text>;
  else {
    const { where } = place;
    body = (
      <Suspense fallback={<Loader m="md" size="sm" />}>
        <BookPane key={pick} project={place.project} spec={where.version === NEXT ? undefined : where.version} book={where.book} page={where.path}
          hash={where.hash} affectedOnly={place.affectedOnly} part="spec" edit={edit} go={go} />
      </Suspense>
    );
  }
  return (
    <div className="jam-look jam-pane work-tab work-dock" data-mantine-color-scheme="dark">
      <section className="wt-col wt-books" aria-label="Spec">
        <div className="wt-book">{body}</div>
      </section>
    </div>
  );
}
