import { Group, Loader, Text } from "@mantine/core";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useEffectEvent, useMemo, type ReactNode } from "react";
import { useLocation, useNavigate, useSearchParams } from "react-router";
import type { TreePage } from "../../api/tree";
import type { TreeBook, TreeBookRequest, TreeBooksView, TreePageEntry, TreeRequestEntry } from "../../api/types";
import { Problem } from "../../Problem";
import { booksPagePath, booksPath, pageSlug } from "../../paths";
import { NotFound } from "../../routes/NotFound";
import { fileUrl } from "../api";
import { BookSwitcher } from "../BookSwitcher";
import { FolderMenu, PageMenu, type Moves } from "../edit/PageMenu";
import { PageDetails } from "../PagePanel";
import { PageSplit } from "../PageSplit";
import { PageTree, type NavItem, type TreeFrom, type TreeMoves } from "../PageTree";
import { VersionSwitch } from "../VersionSwitch";
import { GOAL, NEXT, useEmbed, useGo, useWhere } from "../where";
import { useTreeAlias, useTreePage, useTreeRequest } from "./api";
import { TreeEditPage } from "./TreeEditPage";
import { useTreeEdit, type NavPlace, type TreeEditing } from "./useTreeEdit";
import { canMove, firstPage, liveNav, navFolders, requestNav, treeNav, type NavSource, type NavTarget } from "./nav";
import { TreeDoc, type TreeContext, type TreePointAt } from "./TreeDoc";
import { TreeRequestPanel } from "./TreeRequestPanel";
import { Revert } from "./Revert";

// TreeView is a project's Books view on the block model: the book switcher and
// the page tree on the left, the version switch and the page drawn from its
// tree in the middle, and under the page the spec panel while a request is
// shown, else with details the page's details, whose units and specs call
// onItem (PageDetails). With affectedOnly, the tree lists only the pages the request shown
// changes (true), or the pages listed. bar is more of the version switch's
// row, and split names the pane's split (PageSplit). The route names the
// book and the page by its id, then its title as a slug, which is only for
// people to read (p/<project>/books/<book>/<id>/<slug>); a route by the path
// the page had (books/<book>/<path>), which the server finds by
// book_page_aliases, or by its id alone (books/-/<id>) is rewritten to it.
// ?v= names the version: Next (none), goal, or a request's id; the view's
// routes keep ?item= (BookPane). The page tree names pages by id too.
// part draws one piece of the view, as a book tab's parts do (the
// architecture book's stage page, Tab kinds): the book switcher and the page
// tree (toc), the version switch and the page, over the spec panel while a
// request is shown (page), the page's details (details), or the spec panel
// alone (spec, a work tab's spec part); all, the default, draws the table of
// contents and the page together. specPanel false leaves the spec panel out
// from under the page (a work tab's books part while its spec part is open).
// edit is the request's edit session when it's kept outside the view, as a
// work tab shares one between its books and spec parts; without it, the view
// keeps its own.
export function TreeView({ project, view, details, affectedOnly, onItem, bar, split, part = "all", specPanel = true, edit: shared }: {
  project: string; view: TreeBooksView; details?: boolean; affectedOnly?: boolean | string[]; onItem?: (key: string) => void; bar?: ReactNode; split: string;
  part?: BookPart; specPanel?: boolean; edit?: TreeEditing;
}): ReactNode {
  const { book: bookParam, path: splat, version, hash } = useWhere();
  const navigate = useGo();
  const qc = useQueryClient();
  const here = useLocation();
  const redirect = useNavigate();
  const embed = useEmbed();
  // ?item= is the unit open in the floating work item dialog, on the Books
  // view's routes: the view's own routes keep it, so the dialog stays open.
  const [search] = useSearchParams();
  const item = embed ? "" : search.get("item") ?? "";
  const shown = view.requests.find((r) => r.id === version);
  // The requests the version applies: all for Goal, the one for a request.
  const applied = useMemo(() => (version === GOAL ? view.requests : version === NEXT ? [] : shown ? [shown] : []), [version, view.requests, shown]);
  const known = useMemo(() => dedupe([...view.pages, ...view.requests.flatMap((r) => r.added)]), [view]);
  const inVersion = useMemo(() => dedupe([...view.pages, ...applied.flatMap((r) => r.added)]), [view.pages, applied]);
  // The request shown, in full, and its edit session: both outlive the page.
  const full = useTreeRequest(project, shown?.id ?? "", !!shown);
  const own = useTreeEdit(project, full.data);
  const edit = shared ?? own;
  const editing = !!shown && edit.session?.id === shown.id;
  const marks = useMemo(() => {
    const m = new Map<string, "new" | "old">();
    for (const r of applied) {
      for (const p of r.added) m.set(p.id, "new");
      for (const c of r.changes) if (c.kind === "removed-page") m.set(c.page, "old");
    }
    return m;
  }, [applied]);

  // The page a URL names: by id in the route's book, the route's first
  // segment, the slug after it ignored; else by the path it had in the book,
  // which the server finds by book_page_aliases; else by id in another book.
  // Then a page the version shows goes before one only another version has.
  const byID = (id: string, book?: string) => {
    const is = (p: TreePageEntry) => p.id === id && (!book || p.book === book);
    return inVersion.find(is) ?? known.find(is);
  };
  const segs = splat.split("/");
  const idSeg = bookParam && bookParam !== "-" && splat && segs.length <= 2 ? segs[0]! : "";
  const byRoute = bookParam === "-" ? byID(splat) : idSeg ? byID(idSeg, bookParam) : undefined;
  const oldPath = bookParam && bookParam !== "-" && splat && !byRoute ? splat : "";
  const alias = useTreeAlias(project, bookParam ?? "", oldPath);
  const routed = byRoute ?? (oldPath && alias.data ? byID(alias.data.page) : undefined)
    ?? (idSeg && alias.error?.status === 404 ? byID(idSeg) : undefined);
  const query = (v: string, h: string) => {
    const params = new URLSearchParams();
    if (v !== NEXT) params.set("v", v);
    if (item) params.set("item", item);
    return (params.size ? `?${params}` : "") + h;
  };
  // pageTo is a page's route: by its id and title.
  const pageTo = (p: TreePageEntry, v = version, h = "") => booksPath(project, p.book, p.id, p.title) + query(v, h);
  // to is the route of the page id, or of the book b's first page for none.
  const to = (b: string, id: string, v = version) => {
    const p = id ? byID(id) : undefined;
    return p ? pageTo(p, v) : booksPath(project, b) + query(v, "");
  };
  // Any other route to the page, or one with a stale slug, gives way to its
  // own, keeping ?v=, ?item= and #.
  const canonical = routed && (bookParam !== routed.book || splat !== [routed.id, pageSlug(routed.title)].filter(Boolean).join("/"))
    ? pageTo(routed, version, hash) : undefined;
  const canonize = useEffectEvent((url: string) => (embed ? embed.go(url, { replace: true }) : void redirect(url, { replace: true })));
  useEffect(() => {
    if (canonical) canonize(canonical);
  }, [canonical]);
  if (bookParam === "-" && !routed) return <NotFound />;
  if (oldPath && alias.isPending) return <Loader m="md" size="sm" />;
  if (oldPath && !routed) return alias.error && alias.error.status !== 404 ? <Problem error={alias.error} here={here.pathname + here.search} /> : <NotFound />;
  if (canonical) return <Loader m="md" size="sm" />;

  const only = affectedOnly === true
    ? shown && new Set([...shown.changes.map((c) => c.page), ...shown.added.map((p) => p.id)])
    : affectedOnly ? new Set(affectedOnly) : undefined;
  // With no book named, the view opens the first book, or with affectedOnly
  // the first book that has a page listed.
  const book = bookParam ? view.books.find((b) => b.folder === bookParam)
    : (only && view.books.find((b) => inVersion.some((p) => p.book === b.folder && only.has(p.id)))) || view.books[0];
  if (!book) return <NotFound />;
  // The nav shown is the request's, when it changes it, else the book's.
  const navEdit = shown && full.data?.id === shown.id ? requestNav(full.data.edits, book.folder) : undefined;
  const nav = navEdit ? navEdit.nav ?? [] : book.nav;
  const all = treeNav(book, inVersion, marks, nav);
  const navs = only ? all.navs.map((items) => onlyPages(items, only)) : all.navs;
  const other = only ? onlyPages(all.other, only) : all.other;
  const open = routed ? routed.id : navs.map(firstPage).find(Boolean) ?? other[0]?.page ?? "";
  const entry = inVersion.find((p) => p.id === open);
  // The nav edits the tree sends list only the pages in the version: not those
  // the request removes.
  const live = new Set(inVersion.filter((p) => p.book === book.folder && marks.get(p.id) !== "old").map((p) => p.id));
  // Add page adds a page to the book, which opens by its id; it goes last in
  // the book's nav, or in the folder at (into) by a nav edit.
  const addPage = async (t: string, into?: NavPlace) => {
    if (edit.saving) return;
    const added = await edit.addPage(book.folder, t, into);
    if (added?.page) navigate(booksPath(project, book.folder, added.page, t) + query(version, ""));
  };
  // A move changes only the nav: an entry of it moves, or a page from Other
  // pages is listed in it.
  const shownNav = { nav, live, ...(navEdit?.base && { base: navEdit.base }) };
  const sourceOf = (f: TreeFrom): NavSource => ("at" in f ? f : { entry: { page: f.page } });
  const fits = (f: TreeFrom, to: NavTarget) => {
    const src = sourceOf(f);
    return !!src && canMove(src, to);
  };
  // A tree edit while an edit saves (a move, Save, Add page, Remove page or
  // New folder) would be written against the version before it: it is
  // ignored, and the menus offer none.
  const move = async (f: TreeFrom, to: NavTarget) => {
    const src = sourceOf(f);
    if (src && !edit.saving) await edit.moveEntry(book.folder, shownNav, src, to);
  };
  const allFolders = navFolders(navs.flat());
  const movesOf = (m: TreeMoves): Moves | undefined => edit.saving ? undefined : ({
    ...(m.up && { up: () => void move(m.from, m.up!) }),
    ...(m.down && { down: () => void move(m.from, m.down!) }),
    to: (at) => void move(m.from, { parent: at }),
    folders: allFolders.filter((f) => fits(m.from, { parent: f.at })),
  });
  const menu = editing
    ? (id: string, title: string, m: TreeMoves) => (
      <PageMenu page={id} title={title} moves={movesOf(m)} busy={edit.saving}
        onAdd={(t) => addPage(t)}
        onRemove={async (rid) => {
          if (edit.saving) return;
          // A nav edit of the request's would name the page: it goes too,
          // when the nav lists it. Pages the nav lists that aren't live go
          // whenever a nav edit is sent, so they don't count as a change.
          const unlisted = navEdit && liveNav(nav, (x) => x !== rid && live.has(x));
          const changed = unlisted && JSON.stringify(unlisted) !== JSON.stringify(liveNav(nav, (x) => live.has(x)));
          await edit.removePage(rid, changed ? [{ op: "nav", book: book.folder, nav: unlisted, ...(navEdit.base && { base: navEdit.base }) }] : []);
        }} />
    )
    : undefined;
  // A folder's menu, or with at [] the book's.
  const folderMenu = (label: string, at: number[], icon?: string, moves?: Moves) => {
    const into = { ...shownNav, at };
    return (
      <FolderMenu label={label} icon={icon} moves={moves} busy={edit.saving}
        onFolder={async (t) => edit.saving ? undefined : edit.addFolder(book.folder, t, into)}
        onAdd={(t) => addPage(t, into)} />
    );
  };
  // The panel of the request shown: once the request lands or is removed,
  // the edit ends and the view goes to Next.
  const panel = shown && (
    <SpecPanel project={project} entry={shown} request={full.data} edit={edit} pages={inVersion} pageTo={pageTo} onMoved={(r) => {
      qc.setQueryData(["books", project, "request", r.id], r);
      void qc.invalidateQueries({ queryKey: ["books", project] });
      edit.rebase(r);
      if (r.lifecycle === "applied" || r.lifecycle === "removed") {
        edit.cancel();
        navigate(entry ? pageTo(entry, NEXT) : to(book.folder, "", NEXT));
      }
    }} />
  );
  if (part === "spec") {
    return panel ? <div className="books-spec">{panel}</div> : <Text c="dimmed" size="sm" m="md">No spec is shown.</Text>;
  }
  if (part === "details") {
    return entry
      ? <Details key={entry.id} project={project} view={view} entry={entry} version={version} here={here.pathname + here.search} pageTo={pageTo} onItem={onItem} />
      : <Text c="dimmed" size="sm" m="md">Open a page to see its details.</Text>;
  }
  const side = (
    <div className="books-side">
      <BookSwitcher books={view.books} book={book.folder} onBook={(b) => navigate(to(b, ""))} />
      <PageTree navs={navs} other={other} open={open} href={(id) => to(book.folder, id)} menu={menu}
        folderMenu={editing ? (item, m) => folderMenu(`Folder menu: ${item.title}`, item.at ?? [], undefined, movesOf(m)) : undefined}
        top={editing && folderMenu(`Book menu: ${book.title}`, [], "+")}
        onMove={editing ? (f, to) => void move(f, to) : undefined} canMove={fits} />
    </div>
  );
  const main = (
    <div className="books-main">
      <Group gap="sm" className="book-bar">
        <VersionSwitch version={version} disabled={editing} onVersion={(v) => navigate(routed ? pageTo(routed, v) : to(book.folder, "", v))} />
        {bar}
      </Group>
      {entry
        ? <Page key={entry.id} project={project} view={view} book={book} entry={entry} version={version} shown={shown} panel={specPanel ? panel : undefined} edit={edit} pages={inVersion} here={here.pathname + here.search} pageTo={pageTo}
          details={part === "all" && details} onItem={onItem} split={split} />
        : only && !open
          // With affectedOnly, a spec that changes no page, or no page given,
          // lists none; nor does a book that has none of them.
          ? <Text c="dimmed" m="md">{only.size > 0 ? "None of these pages are in this book." : affectedOnly === true ? "This spec changes no pages yet." : "No pages to show."}</Text>
          : <NotFound />}
    </div>
  );
  return <div className={part === "all" ? "books-view" : "books-view books-part"}>{part !== "page" && side}{part !== "toc" && main}</div>;
}

// BookPart is the piece of the Books view a TreeView draws.
export type BookPart = "toc" | "page" | "details" | "spec" | "all";

const dedupe = (pages: TreePageEntry[]) => [...new Map(pages.map((p) => [p.id, p])).values()];

// onlyPages is the items that list a page in only, and the headings over them.
function onlyPages(items: NavItem[], only: Set<string>): NavItem[] {
  return items.flatMap((i) => {
    const under = onlyPages(i.items, only);
    return (i.page && only.has(i.page)) || under.length ? [{ ...i, items: under }] : [];
  });
}

// Page is the open page in the version shown, over the spec panel (panel,
// when it's drawn here), or with details its details.
function Page({ project, view, book, entry, version, shown, panel, edit, pages, here, pageTo, details, onItem, split }: {
  project: string; view: TreeBooksView; book: TreeBook; entry: TreePageEntry; version: string; shown?: TreeRequestEntry;
  panel?: ReactNode; edit: TreeEditing;
  pages: TreePageEntry[]; here: string; pageTo: (p: TreePageEntry, v?: string, hash?: string) => string;
  details?: boolean; onItem?: (key: string) => void; split: string;
}) {
  const q = useTreePage(project, entry.id, version);
  const onPoint = useEmbed()?.onPoint;
  const key = entry.id;
  const pointPage = useEffectEvent(() => onPoint?.({ request: shown?.id, page: key }));
  useEffect(() => pointPage(), [shown?.id, key]);
  const pointAt = useMemo(() => onPoint && ((at: TreePointAt) => onPoint({ request: shown?.id, ...at, page: key })), [onPoint, shown?.id, key]);
  const context = useMemo((): TreeContext => ({
    pageHref: (id, node) => {
      const p = pages.find((e) => e.id === id);
      return p && pageTo(p, undefined, node ? `#${node}` : "");
    },
    pageTitle: (id) => pages.find((e) => e.id === id)?.title,
    fileUrl: (src) => fileUrl(project, book.folder, src),
    titles: new Map(view.requests.map((r) => [r.id, r.title])),
  }), [pages, pageTo, project, book.folder, view.requests]);
  if (q.isPending) return <Loader m="md" size="sm" />;
  if (!q.data) return q.error?.status === 404 ? <NotFound /> : <Problem error={q.error!} here={here} />;
  const { page, overlay } = q.data;
  if (shown && edit.session?.id === shown.id) {
    return <TreeEditPage project={project} request={shown.id} entry={entry} edit={edit} pages={pages} context={context} here={here} panel={panel} split={split} />;
  }
  const drawn = version === NEXT ? page : overlay ?? page;
  const under = shown ? panel : (details && detailsOf(project, view, entry, drawn, pageTo, onItem));
  return (
    <PageSplit split={split} under={under || undefined}
      page={<TreeDoc page={drawn} context={context} pointAt={pointAt} actions={(at) => <Revert project={project} at={at} />} />} />
  );
}

// Details is the open page's details in the version shown, alone: a book
// tab's details part.
function Details({ project, view, entry, version, here, pageTo, onItem }: {
  project: string; view: TreeBooksView; entry: TreePageEntry; version: string; here: string;
  pageTo: (p: TreePageEntry, v?: string, hash?: string) => string; onItem?: (key: string) => void;
}) {
  const q = useTreePage(project, entry.id, version);
  if (q.isPending) return <Loader m="md" size="sm" />;
  if (!q.data) return q.error?.status === 404 ? <NotFound /> : <Problem error={q.error!} here={here} />;
  const { page, overlay } = q.data;
  return detailsOf(project, view, entry, version === NEXT ? page : overlay ?? page, pageTo, onItem);
}

// detailsOf is the page details of entry, drawn as drawn: its front matter
// is the version's.
const detailsOf = (project: string, view: TreeBooksView, entry: TreePageEntry, drawn: TreePage,
  pageTo: (p: TreePageEntry, v?: string, hash?: string) => string, onItem?: (key: string) => void) => (
  <PageDetails project={project} page={entry.id} front={drawn.front ?? []} navs={view.books.map((b) => b.nav)}
    requests={view.requests.filter((r) => r.changes.some((c) => c.page === entry.id))} onItem={onItem} requestHref={(id) => pageTo(entry, id)} />
);

// SpecPanel is the panel of the request shown: its title at once, then the
// request in full. Its links go to a page in pages by its route, and to
// another by its id alone.
function SpecPanel({ project, entry, request, edit, pages, pageTo, onMoved }: {
  project: string; entry: TreeRequestEntry; request?: TreeBookRequest; edit: TreeEditing;
  pages: TreePageEntry[]; pageTo: (p: TreePageEntry, v?: string, hash?: string) => string; onMoved: (r: TreeBookRequest) => void;
}) {
  if (!request) return <aside className="book-panel" aria-label="Spec">{entry.id}: {entry.title}<Loader size="xs" ml="xs" /></aside>;
  return (
    <TreeRequestPanel project={project} request={request} edit={edit} onMoved={onMoved}
      pageHref={(id, node) => {
        const p = pages.find((e) => e.id === id);
        return p ? pageTo(p, request.id, node ? `#${encodeURIComponent(node)}` : "") : booksPagePath(project, id, request.id, node);
      }} />
  );
}
