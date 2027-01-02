import { createContext, useContext, type ComponentProps, type MouseEvent } from "react";
import { Link, useLocation, useNavigate, useParams, useSearchParams } from "react-router";
import { APP, booksPath } from "../paths";
import type { Point } from "./point";

// NEXT and GOAL name the versions that are no request.
export const NEXT = "next";
export const GOAL = "goal";

// Where is the page the Books view shows: the book's folder (undefined for
// the first book), the rest of its route (the page's id and slug, or an old
// route's path in the book; "" for its start page), the version (?v=), and
// the #fragment.
export type Where = { book?: string; path: string; version: string; hash: string };

// Embed is the Books view shown in another page, as the status page's
// Board shows it (the architecture book's status-page.md, "Board"): it
// keeps where it is itself, in where, and go is where its links and moves
// go, in place of the app's routes; onPoint hears what the viewer points
// at. The view's own rewrite of a route to the page's (a stale slug, an old
// path, a page by its id alone) calls go with replace.
export type Embed = { where: Where; go: (to: string, opts?: { replace?: boolean }) => void; onPoint?: (p: Point) => void };

const EmbedContext = createContext<Embed | null>(null);

export const EmbedProvider = EmbedContext.Provider;

// useEmbed is the Embed the Books view is shown in; null on its own routes.
export const useEmbed = () => useContext(EmbedContext);

// useWhere is the page the Books view shows: its route's, or its Embed's.
export function useWhere(): Where {
  const embed = useEmbed();
  const { book, "*": path = "" } = useParams();
  const [search] = useSearchParams();
  const { hash } = useLocation();
  return embed?.where ?? { book, path, version: search.get("v") || NEXT, hash };
}

// useGo is where the Books view moves to a URL: the app's route, or its
// Embed's go.
export function useGo(): (to: string) => void {
  const embed = useEmbed();
  const navigate = useNavigate();
  return embed?.go ?? ((to) => void navigate(to));
}

// whereOf is the page a URL in the Books view of project names; undefined
// for a URL that isn't one.
export function whereOf(project: string, to: string): Where | undefined {
  const url = new URL(to, "http://app.invalid");
  const root = `${APP}p/${encodeURIComponent(project)}/books`;
  if (url.pathname !== root && !url.pathname.startsWith(`${root}/`)) return;
  const [book, ...rest] = url.pathname.slice(root.length + 1).split("/").map(decodeURIComponent);
  return { book: book || undefined, path: rest.join("/"), version: url.searchParams.get("v") || NEXT, hash: url.hash };
}

// routeOf is the Books view's route of where, in project's books;
// whereOf's inverse.
export const routeOf = (project: string, w: Where) =>
  booksPath(project, w.book) + (w.book && w.path ? `/${w.path.split("/").map(encodeURIComponent).join("/")}` : "") +
  (w.version !== NEXT ? `?v=${encodeURIComponent(w.version)}` : "") + w.hash;

// BooksLink is a link in the Books view: a route's Link, whose plain click,
// in an Embed, goes to its go instead, so a middle click or a copied link
// still opens the route.
export function BooksLink({ onClick, ...props }: ComponentProps<typeof Link> & { to: string }) {
  const embed = useEmbed();
  const click = (e: MouseEvent<HTMLAnchorElement>) => {
    onClick?.(e);
    if (!embed || e.defaultPrevented || e.button !== 0 || e.metaKey || e.altKey || e.ctrlKey || e.shiftKey || props.target) return;
    e.preventDefault();
    embed.go(props.to);
  };
  return <Link {...props} onClick={click} />;
}
