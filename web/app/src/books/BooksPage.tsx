import { Group, Loader, Stack, Text, Title } from "@mantine/core";
import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useEffectEvent, useMemo, type ComponentProps } from "react";
import { useLocation, useParams } from "react-router";
import type { BookEntry, BookPage as BookPageT, BookRequest, BooksView } from "../api/types";
import { Problem } from "../Problem";
import { booksPath } from "../paths";
import { NotFound } from "../routes/NotFound";
import { fileUrl, useBookPage, useBookRequests, useBooks } from "./api";
import { BookPage } from "./BookPage";
import { BookSwitcher } from "./BookSwitcher";
import { EditPage } from "./edit/EditPage";
import { NewRequest } from "./edit/NewRequest";
import { PageMenu } from "./edit/PageMenu";
import { RequestPanel } from "./edit/RequestPanel";
import { draftFor, newPageDraft } from "./edit/session";
import { useEdit, type Edit } from "./edit/useEdit";
import { firstPage, listed, readNav } from "./nav";
import { PagePanel } from "./PagePanel";
import { PageTree, type NavItem } from "./PageTree";
import type { Point } from "./point";
import type { RenderContext } from "./render";
import { parseRequest } from "./render/model";
import { headings, parsePage } from "./render/tree";
import { isTree } from "./tree/api";
import { TreeView } from "./tree/TreeView";
import { applyVersion, GOAL, NEXT, type Applied } from "./version";
import { VersionSwitch } from "./VersionSwitch";
import { EmbedProvider, useEmbed, useGo, useWhere, type Embed } from "./where";
import "./books.css";

// BooksPage is a project's Books view (metafore/books/architecture/usage/jam/books-view.md):
// the book switcher and the page tree on the left, the version switch and the
// page rendered in the middle, and the page panel on the right. The route
// names the book and the page (p/<project>/books/<book>/<path>); ?v= names
// the version: Next (none), goal, or a request's id. In embed, as the status
// page's Board shows it, the view keeps where it is itself, and tells
// embed.onPoint the page it shows, and a change or a selection the viewer
// points at on it.
export default function BooksPage({ embed }: { embed?: Embed }) {
  return <EmbedProvider value={embed ?? null}><Books /></EmbedProvider>;
}

function Books() {
  const { project = "" } = useParams();
  const q = useBooks(project);
  const here = useLocation();
  if (q.isPending) return <Loader m="md" size="sm" />;
  if (!q.data) return q.error?.status === 404 ? <NotFound /> : <Problem error={q.error!} here={here.pathname + here.search} />;
  if (q.data.books.length === 0) {
    return (
      <Stack gap={4} m="md">
        <Title order={4}>Books</Title>
        <Text c="dimmed">{isTree(q.data) ? "This project has no books in Jam yet." : "This project has no books in Jam yet: an operator starts them with jam books put-book."}</Text>
      </Stack>
    );
  }
  return isTree(q.data) ? <TreeView key={project} project={project} view={q.data} /> : <View key={project} project={project} view={q.data} />;
}

function View({ project, view }: { project: string; view: BooksView }) {
  const { book: bookParam, path: splat, version } = useWhere();
  const navigate = useGo();
  const qc = useQueryClient();
  const book = bookParam ? view.books.find((b) => b.folder === bookParam) : view.books[0];
  const ids = useMemo(() => view.requests.map((r) => r.id), [view.requests]);
  const shown = version !== NEXT && version !== GOAL && !ids.includes(version) ? [...ids, version] : ids;
  const { loaded, error: failed } = useBookRequests(project, shown, version !== NEXT);
  const applied = useMemo(() => applyVersion(version, view, loaded), [version, view, loaded]);
  const edit = useEdit(project);
  const editing = edit.session !== null && edit.session.id === version;
  const to = useCallback((b: string, path: string, v = version, hash = "") =>
    booksPath(project, b, path.replace(/\.md$/, "")) + (v !== NEXT ? `?v=${encodeURIComponent(v)}` : "") + hash, [project, version]);
  if (!book) return <NotFound />;
  const loading = version !== NEXT && !applied && !failed;
  const menu = editing
    ? (path: string, title: string) => (
      <PageMenu path={path} title={title}
        onAdd={async (p, t) => { if (await edit.addPage(`${book.folder}/${p}`, t)) navigate(to(book.folder, p)); }}
        onRemove={(p) => edit.removePage(`${book.folder}/${p}`)} />
    )
    : undefined;
  return (
    <div className="books-view">
      <div className="books-side">
        <BookSwitcher books={view.books} book={book.folder} onBook={(b) => navigate(to(b, ""))} />
        <Tree book={book} applied={applied} splat={splat} href={(p) => to(book.folder, p)} menu={menu} />
      </div>
      <div className="books-main">
        <Group gap="sm" className="book-bar">
          <VersionSwitch version={version} requests={view.requests} left={applied?.left ?? []} disabled={editing}
            onVersion={(v) => navigate(to(book.folder, splat, v))} />
          {!editing && (
            <NewRequest project={project} onCreated={(r) => {
              qc.setQueryData(["books", project, "request", r.id], r);
              void qc.invalidateQueries({ queryKey: ["books", project] });
              navigate(to(book.folder, splat, r.id));
            }} />
          )}
        </Group>
        {failed
          ? <Problem error={failed} here={to(book.folder, splat)} />
          : loading
            ? <Loader m="md" size="sm" />
            : <Page project={project} view={view} book={book} splat={splat} version={version} applied={applied} loaded={loaded} edit={edit} to={to} />}
      </div>
    </div>
  );
}

// pagesOf is the book's pages, by path, with their titles, in the version
// shown: the pages its requests add are in, those they remove still listed.
function pagesOf(book: BookEntry, applied?: Applied): Map<string, string> {
  const pages = new Map(book.pages.map((p) => [p.path, p.title]));
  for (const [p, text] of applied?.added ?? []) {
    const path = inBook(book, p);
    if (path && !path.endsWith("/nav.md") && path !== "nav.md" && !pages.has(path)) pages.set(path, headings(parsePage(text)).title ?? "");
  }
  return pages;
}

// inBook is the path in book of p, a path under metafore/books/; undefined
// for another book's.
const inBook = (book: BookEntry, p: string) => (p.startsWith(`${book.folder}/`) ? p.slice(book.folder.length + 1) : undefined);

// navsOf is the book's nav, in the version shown, and the pages it doesn't
// list.
function navsOf(book: BookEntry, applied?: Applied): { navs: NavItem[][]; other: NavItem[] } {
  const pages = pagesOf(book, applied);
  const removed = (p: string) => applied?.removed.has(`${book.folder}/${p}`);
  const added = (p: string) => !book.pages.some((e) => e.path === p);
  const mark = (items: NavItem[]): NavItem[] => items.map((i) => ({
    ...i,
    items: mark(i.items),
    ...(i.path && removed(i.path) ? { mark: "old" as const } : i.path && added(i.path) ? { mark: "new" as const } : {}),
  }));
  const navs = book.nav.map((n) => mark(readNav(applied ? applied.apply(n.text) : n.text, n.path, pages)));
  const seen = new Set<string>();
  for (const items of navs) listed(items, seen);
  const other = mark([...pages].filter(([p]) => !seen.has(p)).sort(([a], [b]) => (a < b ? -1 : 1)).map(([path, title]) => ({ title: title || path, path, items: [] })));
  return { navs, other };
}

// openPath is the page the route names (with .md), else the book's start
// page: the first its nav lists, else its first.
function openPath(book: BookEntry, navs: NavItem[][], splat: string): string {
  if (splat) return `${splat.replace(/\.md$/, "")}.md`;
  for (const items of navs) {
    const p = firstPage(items);
    if (p) return p;
  }
  return book.pages[0]?.path ?? "";
}

function Tree({ book, applied, splat, href, menu }: {
  book: BookEntry; applied?: Applied; splat: string; href: (path: string) => string; menu?: ComponentProps<typeof PageTree>["menu"];
}) {
  const { navs, other } = useMemo(() => navsOf(book, applied), [book, applied]);
  return <PageTree navs={navs} other={other} open={openPath(book, navs, splat)} href={href} menu={menu} />;
}

type To = (book: string, path: string, v?: string, hash?: string) => string;

// Page is the open page in the version shown, and its panel: the page
// panel, or, while a request is shown, the request panel. A page a request
// adds shows all in green; one it removes, struck through in red. While the
// request shown is edited, the page is in the page editor.
function Page({ project, view, book, splat, version, applied, loaded, edit, to }: {
  project: string; view: BooksView; book: BookEntry; splat: string; version: string; applied?: Applied;
  loaded: Map<string, BookRequest>; edit: Edit; to: To;
}) {
  const here = useLocation();
  const navigate = useGo();
  const qc = useQueryClient();
  const onPoint = useEmbed()?.onPoint;
  const pages = useMemo(() => pagesOf(book, applied), [book, applied]);
  const navs = useMemo(() => navsOf(book, applied).navs, [book, applied]);
  const path = openPath(book, navs, splat);
  const imported = book.pages.some((p) => p.path === path);
  const q = useBookPage(project, book.folder, imported ? path : "");
  const context = useMemo((): RenderContext => ({
    path,
    pages,
    pageUrl: (p, hash) => to(book.folder, p, undefined, hash),
    fileUrl: (p) => fileUrl(project, book.folder, p),
    overlay: applied ? { titles: applied.titles } : undefined,
  }), [path, pages, to, book.folder, project, applied]);
  const requests = useMemo(() => new Map([...loaded].flatMap(([id, r]) => {
    const parsed = parseRequest(id, r.config);
    return parsed ? [[id, parsed] as const] : [];
  })), [loaded]);
  const key = `${book.folder}/${path}`;
  const added = applied?.added.get(key);
  const request = version !== NEXT && version !== GOAL ? loaded.get(version) : undefined;
  // The page shown is what the viewer points at until they point at a
  // change or a selection on it.
  const shownIn = version !== NEXT && version !== GOAL ? version : undefined;
  const pointPage = useEffectEvent(() => onPoint?.({ request: shownIn, page: key }));
  useEffect(() => pointPage(), [shownIn, key]);
  const pointAt = useMemo(() => onPoint && ((at: Omit<Point, "page">) => onPoint({ request: shownIn, ...at, page: key })), [onPoint, shownIn, key]);
  const editing = !!request && edit.session?.id === request.id;
  const panel = (label: string, page?: BookPageT) => request
    ? (
      <RequestPanel project={project} request={request} entry={view.requests.find((r) => r.id === request.id)} edit={edit}
        pageHref={(p) => {
          const b = view.books.find((x) => p.startsWith(`${x.folder}/`));
          return b ? to(b.folder, p.slice(b.folder.length + 1)) : undefined;
        }}
        onMoved={(r) => {
          qc.setQueryData(["books", project, "request", r.id], r);
          void qc.invalidateQueries({ queryKey: ["books", project] });
          if (r.lifecycle === "applied" || r.lifecycle === "removed") navigate(to(book.folder, path, NEXT));
        }} />
    )
    : <PagePanel project={project} label={label} requests={page?.requests ?? []} revisions={page?.revisions ?? []} requestHref={(id) => to(book.folder, path, id)} />;
  if (!imported && added === undefined) return <NotFound />;
  if (imported && q.isPending) return <Loader m="md" size="sm" />;
  if (imported && !q.data) return q.error?.status === 404 ? <NotFound /> : <Problem error={q.error!} here={here.pathname + here.search} />;
  const page = q.data;
  const removed = applied?.removed.has(key);
  if (editing && !removed) {
    const adds = request.files.some((f) => f.path === key);
    return (
      <EditPage project={project} book={book} path={path} edit={edit} adds={adds || !imported} render={context} requests={requests} titles={applied?.titles ?? new Map()}
        make={() => (adds || !page ? newPageDraft(added ?? "") : draftFor(page.text, request.id, view, loaded))}
        panel={panel(page?.label ?? "", page)} />
    );
  }
  const text = !page ? added! : !applied ? page.asIs : added ?? applied.apply(page.text);
  return (
    <div className="books-page">
      <BookPage text={text} context={context} mark={!page ? "new" : removed ? "old" : undefined} pointAt={pointAt} />
      {panel(page?.label ?? "", page)}
    </div>
  );
}
