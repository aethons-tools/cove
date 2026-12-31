import { Loader } from "@mantine/core";
import { lazy, Suspense, useCallback } from "react";
import { useInRouterContext, useLocation, useNavigate } from "react-router";
import type { PartProps } from "../dock/kinds";
import { splitBook, useTab, type TabParams } from "../dock/tab";
import { APP, booksPath } from "../paths";
import { useBooks } from "./api";
import { NEXT, whereOf } from "./where";

// A book's parts of a stage tab (the architecture book's stage page, Tab
// kinds and The shared panes): toc, page, and details, each a BookPane of
// one part. The three share one location, the tab's params (BookParams), so
// a click in toc shows the page in page and its details in details. The
// book's routes set those params (bookAt), and the tab's location is a route
// again (bookRoute). The Books view loads with the first part drawn, which
// keeps it out of the stage's chunk.

const BookPane = lazy(() => import("../panes/BookPane").then((m) => ({ default: m.BookPane })));

// BookParams are a book tab's location in its params: book, a book's folder
// when the tab's param names none, or "-" for a route by a page's id alone;
// page, the rest of the page's route (its id and slug); spec, the version
// shown (?v=), none for Next; and hash, the node its page scrolls to.
export interface BookParams { book?: string; page?: string; spec?: string; hash?: string }

const str = (v: unknown) => (typeof v === "string" && v !== "" ? v : undefined);

// paramsOf is the location a book tab's params hold, empty fields left out.
export function paramsOf(p: Partial<TabParams>): BookParams {
  const out: BookParams = {};
  for (const k of ["book", "page", "spec", "hash"] as const) {
    const v = str(p[k]);
    if (v) out[k] = v;
  }
  return out;
}

// bookAt is the book tab a Books route opens, and the location it sets in
// the tab's params; null for a location that isn't a Books route. A route
// that names no book, or a page by its id alone, opens the project's tab.
export function bookAt(pathname: string, search = "", hash = ""): { param: string; params: BookParams } | null {
  if (!pathname.startsWith(`${APP}p/`)) return null;
  const [enc] = pathname.slice(APP.length + 2).split("/");
  let project: string;
  try {
    project = decodeURIComponent(enc ?? "");
  } catch {
    return null;
  }
  const w = project ? whereOf(project, pathname + search + hash) : undefined;
  if (!w) return null;
  const named = w.book && w.book !== "-" ? w.book : undefined;
  return {
    param: named ? `${project}/${named}` : project,
    params: paramsOf({ book: named ? undefined : w.book, page: w.path, spec: w.version === NEXT ? undefined : w.version, hash: w.hash }),
  };
}

// bookRoute is the Books route of a book tab's param at the location its
// params hold.
export function bookRoute(param: string, params: BookParams): string {
  const { project, book: named } = splitBook(param);
  const book = params.book ?? named;
  const path = book && params.page ? `/${params.page.split("/").map(encodeURIComponent).join("/")}` : "";
  return booksPath(project, book) + path + (params.spec ? `?v=${encodeURIComponent(params.spec)}` : "") + (params.hash ?? "");
}

// useBookName is the name of the book a book tab of param shows: its own,
// or for a tab that names none, the one its params hold, once the view has
// found it; undefined until the project's books load.
export function useBookName(param: string, params: Partial<TabParams>): string | undefined {
  const { project, book } = splitBook(param);
  const shown = paramsOf(params).book;
  const folder = book ?? (shown !== "-" ? shown : undefined);
  const { data } = useBooks(folder ? project : "", { poll: false });
  const b = data?.books.find((b) => b.folder === folder);
  return b && (b.title || b.name || b.folder);
}

// isTabsRoute is whether pathname is a route of the book tab of param at
// the location at: of its book, or for a tab that names none, of its
// project's books, of the book it shows (at.book; none or "-" before the
// view has found it).
export function isTabsRoute(param: string, at: BookParams, pathname: string): boolean {
  const b = bookAt(pathname);
  if (!b) return false;
  const { project, book } = splitBook(param);
  if (book) return b.param === param;
  const there = splitBook(b.param);
  return there.project === project && (there.book ?? b.params.book) === at.book;
}

// withItem is to with ?item=item, the unit open in the floating work item.
const withItem = (to: string, item: string | null) => {
  if (!item) return to;
  const u = new URL(to, "http://app.invalid");
  u.searchParams.set("item", item);
  return u.pathname + u.search + u.hash;
};

// BookTabPart is one part of the book tab of param. A link to a page of its
// book moves the tab's location, and the address with it, keeping ?item=;
// a link to another book, or anywhere else, goes to its route, which opens
// its own tab. The address moves only while it is the tab's own (the tab is
// in front: dockview keeps a tab behind another drawn) and never from a
// peek. The view's own rewrite of the tab's page to another book's (replace)
// opens that book from a tab in front, and sets this tab back to its book's
// start. A unit or a spec in the details opens the floating work item, by
// ?item= on the tab's route; in a peek, a unit links to its card on the map
// instead. The district opens the map tab there.
function BookTabPart({ param, peek, part }: PartProps & { part: "toc" | "page" | "details" }) {
  const { params, setParams } = useTab();
  const navigate = useNavigate();
  const here = useLocation();
  const { project, book: named } = splitBook(param);
  const at = paramsOf(params);
  const route = bookRoute(param, at);
  // ?item= stays while the address is one of the project's Books routes.
  const item = whereOf(project, here.pathname) ? new URLSearchParams(here.search).get("item") : null;
  const front = !peek && (isTabsRoute(param, at, here.pathname) || here.pathname === route.split(/[?#]/)[0]);
  const go = useCallback((to: string, opts: { replace?: boolean } = {}) => {
    const w = whereOf(project, to);
    if (!w || (named && w.book && w.book !== "-" && w.book !== named)) {
      if (opts.replace) setParams({ book: undefined, page: undefined, hash: undefined });
      if (!opts.replace || front) void navigate(to, { replace: !!opts.replace });
      return;
    }
    setParams({ book: w.book === named ? undefined : w.book, page: w.path || undefined, spec: w.version === NEXT ? undefined : w.version, hash: w.hash || undefined });
    if (front) void navigate(withItem(to, item), { replace: true });
  }, [project, named, navigate, setParams, front, item]);
  const onItem = useCallback((key: string) => void navigate(withItem(route, key)), [navigate, route]);
  return (
    <div className="books-tab-part">
      <Suspense fallback={<Loader m="md" size="sm" />}>
        <BookPane project={project} book={at.book ?? named} page={at.page} spec={at.spec} hash={at.hash} part={part} go={go} onItem={peek ? undefined : onItem} />
      </Suspense>
    </div>
  );
}

// The app's stage is always under its router; the stage's own tests aren't.
const partOf = (part: "toc" | "page" | "details") => function BookPart(props: PartProps) {
  return useInRouterContext() ? <BookTabPart {...props} part={part} /> : null;
};

export const TocPart = partOf("toc");
export const PagePart = partOf("page");
export const DetailsPart = partOf("details");
