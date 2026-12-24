import { Group, Loader } from "@mantine/core";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useEffectEvent, useMemo, type ReactNode } from "react";
import { useLocation, useNavigate } from "react-router";
import type { TreeBook, TreeBookRequest, TreeBooksView, TreePageEntry, TreeRequestEntry } from "../../api/types";
import { Problem } from "../../Problem";
import { booksPagePath, booksPath } from "../../paths";
import { NotFound } from "../../routes/NotFound";
import { fileUrl } from "../api";
import { BookSwitcher } from "../BookSwitcher";
import { PagePanel } from "../PagePanel";
import { PageTree } from "../PageTree";
import { VersionSwitch } from "../VersionSwitch";
import { GOAL, NEXT, useEmbed, useGo, useWhere } from "../where";
import { useTreePage, useTreeRequest } from "./api";
import { firstPath, treeNav } from "./nav";
import { TreeDoc, type TreeContext, type TreePointAt } from "./TreeDoc";
import { TreeRequestPanel } from "./TreeRequestPanel";

// TreeView is a project's Books view on the block model: the book switcher and
// the page tree on the left, the version switch and the page drawn from its
// tree in the middle, and the page's panel on the right. The route names the
// book and the page's path (p/<project>/books/<book>/<path>), or the page's id
// (books/-/<id>), which is rewritten to its path. ?v= names the version: Next
// (none), goal, or a request's id.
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
  const marks = useMemo(() => {
    const m = new Map<string, "new" | "old">();
    for (const r of applied) {
      for (const p of r.added) m.set(p.id, "new");
      for (const c of r.changes) if (c.kind === "removed-page") m.set(c.page, "old");
    }
    return m;
  }, [applied]);

  // A route by page id gives way to the page's own path, keeping ?v= and #.
  const byID = bookParam === "-" ? known.find((p) => p.id === splat) : undefined;
  const to = (b: string, path: string, v = version, h = "") =>
    booksPath(project, b, path.replace(/\.md$/, "")) + (v !== NEXT ? `?v=${encodeURIComponent(v)}` : "") + h;
  const canonical = byID && to(byID.book, byID.path, version, hash);
  const canonize = useEffectEvent((url: string) => (embed ? embed.go(url) : void redirect(url, { replace: true })));
  useEffect(() => {
    if (canonical) canonize(canonical);
  }, [canonical]);
  if (bookParam === "-") return byID ? <Loader m="md" size="sm" /> : <NotFound />;

  const book = bookParam ? view.books.find((b) => b.folder === bookParam) : view.books[0];
  if (!book) return <NotFound />;
  const { navs, other } = treeNav(book, inVersion, marks);
  const path = splat ? `${splat.replace(/\.md$/, "")}.md` : navs.map(firstPath).find(Boolean) ?? other[0]?.path ?? "";
  const entry = inVersion.find((p) => p.book === book.folder && p.path === path);
  return (
    <div className="books-view">
      <div className="books-side">
        <BookSwitcher books={view.books} book={book.folder} onBook={(b) => navigate(to(b, ""))} />
        <PageTree navs={navs} other={other} open={path} href={(p) => to(book.folder, p)} />
      </div>
      <div className="books-main">
        <Group gap="sm" className="book-bar">
          <VersionSwitch version={version} requests={view.requests} onVersion={(v) => navigate(to(book.folder, splat, v))} />
        </Group>
        {entry
          ? <Page key={entry.id} project={project} view={view} book={book} entry={entry} version={version} shown={shown} pages={inVersion} here={here.pathname + here.search} to={to} />
          : <NotFound />}
      </div>
    </div>
  );
}

const dedupe = (pages: TreePageEntry[]) => [...new Map(pages.map((p) => [p.id, p])).values()];

// Page is the open page in the version shown, with its panel.
function Page({ project, view, book, entry, version, shown, pages, here, to }: {
  project: string; view: TreeBooksView; book: TreeBook; entry: TreePageEntry; version: string; shown?: TreeRequestEntry;
  pages: TreePageEntry[]; here: string; to: (b: string, path: string, v?: string, hash?: string) => string;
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
      return p && to(p.book, p.path, undefined, node ? `#${node}` : "");
    },
    pageTitle: (id) => pages.find((e) => e.id === id)?.title,
    fileUrl: (src) => fileUrl(project, book.folder, src),
    titles: new Map(view.requests.map((r) => [r.id, r.title])),
  }), [pages, to, project, book.folder, view.requests]);
  if (q.isPending) return <Loader m="md" size="sm" />;
  if (!q.data) return q.error?.status === 404 ? <NotFound /> : <Problem error={q.error!} here={here} />;
  const { page, overlay } = q.data;
  return (
    <div className="books-page">
      <TreeDoc page={version === NEXT ? page : overlay ?? page} context={context} pointAt={pointAt} />
      {shown
        ? <SpecPanel project={project} entry={shown} onMoved={(r) => {
          qc.setQueryData(["books", project, "request", r.id], r);
          void qc.invalidateQueries({ queryKey: ["books", project] });
          if (r.lifecycle === "applied" || r.lifecycle === "removed") navigate(to(book.folder, entry.path, NEXT));
        }} />
        : <PagePanel project={project} label={page.label} requests={view.requests.filter((r) => r.changes.some((c) => c.page === page.id))}
          requestHref={(id) => to(book.folder, entry.path, id)} />}
    </div>
  );
}

// SpecPanel is the panel of the request shown: its title at once, then the
// request in full. Its edit session comes with the editor (Task 9).
function SpecPanel({ project, entry, onMoved }: { project: string; entry: TreeRequestEntry; onMoved: (r: TreeBookRequest) => void }) {
  const q = useTreeRequest(project, entry.id, true);
  if (!q.data) return <aside className="book-panel" aria-label="Spec">{entry.id}: {entry.title}{q.isPending && <Loader size="xs" ml="xs" />}</aside>;
  return (
    <TreeRequestPanel project={project} request={q.data} edit={null} onMoved={onMoved}
      href={(c) => (c.page ? booksPagePath(project, c.page, q.data.id, c.node) : undefined)} />
  );
}
