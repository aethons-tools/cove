import { Group, Loader } from "@mantine/core";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useEffectEvent, useMemo, useState, type ReactNode } from "react";
import { useLocation, useNavigate } from "react-router";
import type { TreeBook, TreeBookRequest, TreeBooksView, TreePageEntry, TreeRequestEntry } from "../../api/types";
import { Problem } from "../../Problem";
import { booksPagePath, booksPath, pageSlug } from "../../paths";
import { NotFound } from "../../routes/NotFound";
import { fileUrl } from "../api";
import { dirname } from "../render/path";
import { BookSwitcher } from "../BookSwitcher";
import { FolderMenu, PageMenu, type Moves } from "../edit/PageMenu";
import { PagePanel } from "../PagePanel";
import { PageTree, type NavItem, type TreeFrom, type TreeMoves } from "../PageTree";
import { VersionSwitch } from "../VersionSwitch";
import { GOAL, NEXT, useEmbed, useGo, useWhere } from "../where";
import { useTreeAlias, useTreePage, useTreeRequest } from "./api";
import { TreeEditPage } from "./TreeEditPage";
import { newPath, useTreeEdit, type NavPlace, type TreeEditing } from "./useTreeEdit";
import { canMove, firstPath, liveNav, navFolders, requestNav, treeNav, type NavSource, type NavTarget } from "./nav";
import { TreeDoc, type TreeContext, type TreePointAt } from "./TreeDoc";
import { TreeRequestPanel } from "./TreeRequestPanel";
import { Revert } from "./Revert";

// TreeView is a project's Books view on the block model: the book switcher and
// the page tree on the left, the version switch and the page drawn from its
// tree in the middle, and the page's panel on the right. The route names the
// book and the page by its id, then its title as a slug, which is only for
// people to read (p/<project>/books/<book>/<id>/<slug>); a route by the path
// the page had (books/<book>/<path>), which the server finds by
// book_page_aliases, or by its id alone (books/-/<id>) is rewritten to it. ?v= names the version: Next (none), goal, or a request's id.
export function TreeView({ project, view }: { project: string; view: TreeBooksView }): ReactNode {
  const { book: bookParam, path: splat, version, hash } = useWhere();
  const navigate = useGo();
  const here = useLocation();
  const redirect = useNavigate();
  const embed = useEmbed();
  const shown = view.requests.find((r) => r.id === version);
  // The requests the version applies: all for Goal, the one for a request.
  const applied = useMemo(() => (version === GOAL ? view.requests : version === NEXT ? [] : shown ? [shown] : []), [version, view.requests, shown]);
  const known = useMemo(() => dedupe([...view.pages, ...view.requests.flatMap((r) => r.added)]), [view]);
  const inVersion = useMemo(() => dedupe([...view.pages, ...applied.flatMap((r) => r.added)]), [view.pages, applied]);
  // The request shown, in full, and its edit session: both outlive the page.
  const full = useTreeRequest(project, shown?.id ?? "", !!shown);
  const edit = useTreeEdit(project, full.data);
  const editing = !!shown && edit.session?.id === shown.id;
  // The folder names New folder picks, by book, request and place in the
  // nav: a folder with no page yet goes by its name, not its title's slug.
  const [names, setNames] = useState(new Map<string, string>());
  const marks = useMemo(() => {
    const m = new Map<string, "new" | "old">();
    for (const r of applied) {
      for (const p of r.added) m.set(p.id, "new");
      for (const c of r.changes) if (c.kind === "removed-page") m.set(c.page, "old");
    }
    return m;
  }, [applied]);

  // The page a URL names: by id, the route's first segment, the slug after it
  // ignored; else by the path it had in the book, which the server finds by
  // book_page_aliases. Then a page the version shows goes before one only
  // another version has.
  const byPath = (b: string, path: string) => {
    const md = `${path.replace(/\.md$/, "")}.md`;
    return inVersion.find((p) => p.book === b && p.path === md) ?? known.find((p) => p.book === b && p.path === md);
  };
  const byID = (id: string) => inVersion.find((p) => p.id === id) ?? known.find((p) => p.id === id);
  const segs = splat.split("/");
  const byRoute = bookParam === "-" ? byID(splat) : bookParam && splat && segs.length <= 2 ? byID(segs[0]!) : undefined;
  const oldPath = bookParam && bookParam !== "-" && splat && !byRoute ? splat : "";
  const alias = useTreeAlias(project, bookParam ?? "", oldPath);
  const routed = byRoute ?? (oldPath && alias.data ? byID(alias.data.page) : undefined);
  const query = (v: string, h: string) => (v !== NEXT ? `?v=${encodeURIComponent(v)}` : "") + h;
  // pageTo is a page's route: by its id and title.
  const pageTo = (p: TreePageEntry, v = version, h = "") => booksPath(project, p.book, p.id, p.title) + query(v, h);
  // to is the route of the page at path in the book b; by its path, which
  // opens by the aliases, while the view doesn't know it.
  const to = (b: string, path: string, v = version, h = "") => {
    const p = path ? byPath(b, path) : undefined;
    if (p) return pageTo(p, v, h);
    const segs = path.replace(/\.md$/, "").split("/").filter(Boolean);
    return booksPath(project, b) + segs.map((s) => `/${encodeURIComponent(s)}`).join("") + query(v, h);
  };
  // Any other route to the page, or one with a stale slug, gives way to its
  // own, keeping ?v= and #.
  const canonical = routed && (bookParam !== routed.book || splat !== [routed.id, pageSlug(routed.title)].filter(Boolean).join("/"))
    ? pageTo(routed, version, hash) : undefined;
  const canonize = useEffectEvent((url: string) => (embed ? embed.go(url) : void redirect(url, { replace: true })));
  useEffect(() => {
    if (canonical) canonize(canonical);
  }, [canonical]);
  if (bookParam === "-" && !routed) return <NotFound />;
  if (oldPath && alias.isPending) return <Loader m="md" size="sm" />;
  if (oldPath && !routed) return <NotFound />;
  if (canonical) return <Loader m="md" size="sm" />;

  const book = bookParam ? view.books.find((b) => b.folder === bookParam) : view.books[0];
  if (!book) return <NotFound />;
  // The nav shown is the request's, when it changes it, else the book's.
  const navEdit = shown && full.data?.id === shown.id ? requestNav(full.data.edits, book.folder) : undefined;
  const nav = navEdit ? navEdit.nav ?? [] : book.nav;
  const named = (place: string) => `${book.folder}:${shown?.id ?? ""}:${place}`;
  const { navs, other } = treeNav(book, inVersion, marks, nav, (place) => names.get(named(place)));
  const path = routed ? routed.path : splat ? `${splat.replace(/\.md$/, "")}.md` : navs.map(firstPath).find(Boolean) ?? other[0]?.path ?? "";
  const entry = routed ? inVersion.find((p) => p.id === routed.id) : inVersion.find((p) => p.book === book.folder && p.path === path);
  // The nav edits the tree sends list only the pages in the version: not those
  // the request removes.
  const live = new Set(inVersion.filter((p) => p.book === book.folder && marks.get(p.id) !== "old").map((p) => p.id));
  // The paths taken in the book, in the version shown with the pages the
  // request adds: New folder and Add page pick a path none of them has.
  const paths = inVersion.filter((p) => p.book === book.folder).map((p) => p.path);
  const folders = new Set(navs.flat().flatMap(foldersIn));
  const pagePath = (folder: string, title: string) => newPath(folder, title, ".md", (np) => paths.includes(np));
  const folderPath = (folder: string, title: string) =>
    newPath(folder, title, "", (f) => folders.has(f) || paths.some((np) => np.startsWith(`${f}/`)));
  const addPage = async (folder: string, t: string, into?: NavPlace) => {
    const np = pagePath(folder, t);
    // The new page opens by its id: an old path route goes by the aliases,
    // which have none of a page added since.
    const r = await edit.addPage(book.folder, np, t, into);
    const id = r?.edits.find((e) => e.op === "add-page" && e.book === book.folder && e.path === np)?.page;
    if (id) navigate(booksPath(project, book.folder, id, t) + query(version, ""));
  };
  // A move changes only the nav: an entry of it moves, or a page from Other
  // pages is listed in it. The empty folders' names go by place, which a
  // move changes: they are forgotten.
  const shownNav = { nav, live, ...(navEdit?.base && { base: navEdit.base }) };
  const sourceOf = (f: TreeFrom): NavSource | undefined => {
    if ("at" in f) return f;
    const id = inVersion.find((x) => x.book === book.folder && x.path === f.path)?.id;
    return id ? { entry: { page: id } } : undefined;
  };
  const fits = (f: TreeFrom, to: NavTarget) => {
    const src = sourceOf(f);
    return !!src && canMove(src, to);
  };
  const move = async (f: TreeFrom, to: NavTarget) => {
    const src = sourceOf(f);
    if (!src || !(await edit.moveEntry(book.folder, shownNav, src, to))) return;
    const mine = named("");
    setNames((m) => new Map([...m].filter(([k]) => !k.startsWith(mine))));
  };
  const allFolders = navFolders(navs.flat());
  const movesOf = (m: TreeMoves): Moves => ({
    ...(m.up && { up: () => void move(m.from, m.up!) }),
    ...(m.down && { down: () => void move(m.from, m.down!) }),
    to: (at) => void move(m.from, { parent: at }),
    folders: allFolders.filter((f) => fits(m.from, { parent: f.at })),
  });
  const menu = editing
    ? (p: string, title: string, m: TreeMoves) => (
      <PageMenu path={p} title={title} moves={movesOf(m)}
        onAdd={(t) => addPage(dirname(p) === "." ? "" : dirname(p), t)}
        onRemove={async (rp) => {
          const e = inVersion.find((x) => x.book === book.folder && x.path === rp);
          // A nav edit of the request's would name the page: it goes too.
          const unlisted = navEdit && liveNav(nav, (id) => id !== e?.id && live.has(id));
          if (e) await edit.removePage(e.id, unlisted ? [{ op: "nav", book: book.folder, nav: unlisted, ...(navEdit.base && { base: navEdit.base }) }] : []);
        }} />
    )
    : undefined;
  // A folder's menu, or with at [] and folder "" the book's.
  const folderMenu = (label: string, at: number[], folder: string, icon?: string, moves?: Moves) => {
    const into = { ...shownNav, at };
    return (
      <FolderMenu label={label} icon={icon} moves={moves}
        onFolder={async (t) => {
          const f = folderPath(folder, t);
          const added = await edit.addFolder(book.folder, t, into);
          if (added) setNames((m) => new Map(m).set(named(added.at.join(".")), f));
        }}
        onAdd={(t) => addPage(folder, t, into)} />
    );
  };
  return (
    <div className="books-view">
      <div className="books-side">
        <BookSwitcher books={view.books} book={book.folder} onBook={(b) => navigate(to(b, ""))} />
        <PageTree navs={navs} other={other} open={path} href={(p) => to(book.folder, p)} menu={menu}
          folderMenu={editing ? (item, m) => folderMenu(`Folder menu: ${item.title}`, item.at ?? [], item.folder ?? "", undefined, movesOf(m)) : undefined}
          top={editing && folderMenu(`Book menu: ${book.title}`, [], "", "+")}
          onMove={editing ? (f, to) => void move(f, to) : undefined} canMove={fits} />
      </div>
      <div className="books-main">
        <Group gap="sm" className="book-bar">
          <VersionSwitch version={version} requests={view.requests} disabled={editing} onVersion={(v) => navigate(routed ? pageTo(routed, v) : to(book.folder, splat, v))} />
        </Group>
        {entry
          ? <Page key={entry.id} project={project} view={view} book={book} entry={entry} version={version} shown={shown} request={full.data} edit={edit} pages={inVersion} here={here.pathname + here.search} pageTo={pageTo} />
          : <NotFound />}
      </div>
    </div>
  );
}

// foldersIn is the folders of a nav item and those under it.
const foldersIn = (item: NavItem): string[] => [...(item.folder ? [item.folder] : []), ...item.items.flatMap(foldersIn)];

const dedupe = (pages: TreePageEntry[]) => [...new Map(pages.map((p) => [p.id, p])).values()];

// Page is the open page in the version shown, with its panel.
function Page({ project, view, book, entry, version, shown, request, edit, pages, here, pageTo }: {
  project: string; view: TreeBooksView; book: TreeBook; entry: TreePageEntry; version: string; shown?: TreeRequestEntry;
  request?: TreeBookRequest; edit: TreeEditing;
  pages: TreePageEntry[]; here: string; pageTo: (p: TreePageEntry, v?: string, hash?: string) => string;
}) {
  const q = useTreePage(project, entry.id, version);
  const qc = useQueryClient();
  const navigate = useGo();
  const onPoint = useEmbed()?.onPoint;
  const key = `${book.folder}/${entry.path}`;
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
  const panel = shown && (
    <SpecPanel project={project} entry={shown} request={request} edit={edit} pages={pages} pageTo={pageTo} onMoved={(r) => {
      qc.setQueryData(["books", project, "request", r.id], r);
      void qc.invalidateQueries({ queryKey: ["books", project] });
      edit.rebase(r);
      if (r.lifecycle === "applied" || r.lifecycle === "removed") {
        edit.cancel();
        navigate(pageTo(entry, NEXT));
      }
    }} />
  );
  if (shown && edit.session?.id === shown.id) {
    return <TreeEditPage project={project} request={shown.id} entry={entry} edit={edit} pages={pages} context={context} here={here} panel={panel} />;
  }
  return (
    <div className="books-page">
      <TreeDoc page={version === NEXT ? page : overlay ?? page} context={context} pointAt={pointAt} actions={(at) => <Revert project={project} at={at} />} />
      {panel
        ? panel
        : <PagePanel project={project} page={page.id} navs={view.books.map((b) => b.nav)} label={page.label} requests={view.requests.filter((r) => r.changes.some((c) => c.page === page.id))}
          requestHref={(id) => pageTo(entry, id)} />}
    </div>
  );
}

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
