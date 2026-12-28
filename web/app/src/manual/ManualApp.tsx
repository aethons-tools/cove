import { useQuery } from "@tanstack/react-query";
import { useEffect, useMemo, type ReactNode } from "react";
import { createBrowserRouter, Navigate, RouterProvider, useLocation, useParams, type RouteObject } from "react-router";
import type { TreePage } from "../api/tree";
import type { PublicBookExport } from "../api/types";
import { pageSlug } from "../paths";
import { PageTree } from "../books/PageTree";
import { firstPage, treeNav } from "../books/tree/nav";
import { TreeDoc, type TreeContext } from "../books/tree/TreeDoc";
import { Problem } from "../Problem";
import { ApiError } from "../api/client";
import "../books/books.css";
import "./manual.css";

const BASE = "/app/manual";
// ROUTER_BASE has the slash a link to the start page ends in: a router prints
// that page's link as its basename, so "/app/manual" would give /app/manual#n2.
const ROUTER_BASE = BASE + "/";

// load fetches the manual's book once.
function useManual() {
  return useQuery({
    queryKey: ["manual", "book"],
    staleTime: Infinity,
    queryFn: async (): Promise<PublicBookExport> => {
      const res = await fetch(`${BASE}/book.json`);
      if (!res.ok) throw new ApiError(res.status, "unavailable", res.statusText);
      return (await res.json()) as PublicBookExport;
    },
  });
}

// pageRoute is a page's route under the manual: its id, then its title's
// slug, only for people to read (books-view.md's routes).
const pageRoute = (p: { id: string; title: string }) => {
  const slug = pageSlug(p.title);
  return slug ? `/${p.id}/${slug}` : `/${p.id}`;
};

// Manual is the book's page with the route's id, or its start page, with its
// nav beside it. The export's pages have no path: PageTree names pages by
// id, and TreeDoc gets "" as a page's path for relative links to files,
// which name them from the book's root.
function Manual({ brand }: { brand?: string }): ReactNode {
  const { pageID = "", slug = "", "*": rest = "" } = useParams();
  const { hash } = useLocation();
  const { data, error } = useManual();
  const model = useMemo(() => {
    if (!data) return undefined;
    const book = data.book.folder;
    const pages = data.pages.map((p): TreePage => ({ ...p, book, path: "", label: "" }));
    const entries = pages.map((p) => ({ id: p.id, book, path: p.id, label: "", title: p.title }));
    const { navs, other } = treeNav({ ...data.book, label: "" }, entries, new Map());
    const start = firstPage(navs.flat()) ?? entries[0]?.id;
    const byID = new Map(pages.map((p) => [p.id, p]));
    const hrefOf = (id: string) => {
      const p = byID.get(id);
      return !p || id === start ? "/" : pageRoute(p);
    };
    const context: TreeContext = {
      pageHref: (id, node) => (byID.has(id) ? hrefOf(id) + (node ? `#${node}` : "") : undefined),
      pageTitle: (id) => byID.get(id)?.title,
      fileUrl: (src) => `${BASE}/files/${src.split("/").map(encodeURIComponent).join("/")}`,
      titles: new Map(),
    };
    return { navs, other, start, hrefOf, context, byID };
  }, [data]);
  const page = rest ? undefined : model?.byID.get(pageID || (model.start ?? ""));
  useEffect(() => {
    if (data && page) document.title = `${page.title} · ${data.book.title}`;
  }, [data, page]);
  if (error) return <Problem error={error instanceof ApiError ? error : new ApiError(0, "unavailable", String(error))} here={location.pathname} />;
  if (!data || !model) return null;
  if (page && pageID && slug !== pageSlug(page.title)) return <Navigate replace to={pageRoute(page) + hash} />;
  return (
    <div className="manual">
      <div>
        {brand && <div className="manual-brand">{brand}</div>}
        <PageTree navs={model.navs} other={model.other} open={page?.id ?? ""} href={model.hrefOf} />
      </div>
      {page ? <TreeDoc page={page} context={model.context} /> : <p>No such page in the manual.</p>}
    </div>
  );
}

// manualRoutes are the manual's routes, under the basename /app/manual: the
// start page at /, any page at its id and its title's slug, which a wrong or
// missing slug is replaced with.
const routes = (brand?: string): RouteObject[] => [
  { path: "/", element: <Manual brand={brand} /> },
  { path: "/:pageID/:slug?", element: <Manual brand={brand} /> },
  { path: "/*", element: <Manual brand={brand} /> },
];
export const manualRoutes = routes();

// ManualApp is the manual: the help book's pages, read-only. router is the
// test's (a memory router); the app's is the browser's.
export function ManualApp({ router, brand }: { router?: ReturnType<typeof createBrowserRouter>; brand?: string }): ReactNode {
  const r = useMemo(
    () => router ?? createBrowserRouter(routes(brand), { basename: ROUTER_BASE }),
    [router, brand],
  );
  return <RouterProvider router={r} />;
}
