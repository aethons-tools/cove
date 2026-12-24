import { useQuery } from "@tanstack/react-query";
import { useEffect, useMemo, type ReactNode } from "react";
import { createBrowserRouter, RouterProvider, useParams, type RouteObject } from "react-router";
import type { PublicBookExport } from "../api/types";
import { PageTree } from "../books/PageTree";
import { firstPath, treeNav } from "../books/tree/nav";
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

const routePath = (path: string) => path.replace(/\.md$/, "");

// Manual is the book's page at the route's path, with its nav beside it.
function Manual({ brand }: { brand?: string }): ReactNode {
  const { "*": path = "" } = useParams();
  const { data, error } = useManual();
  const model = useMemo(() => {
    if (!data) return undefined;
    const entries = data.pages.map((p) => ({ id: p.id, book: p.book, path: p.path, label: p.label, title: p.title }));
    const { navs, other } = treeNav(data.book, entries, new Map());
    const start = firstPath(navs.flat()) ?? entries[0]?.path;
    const byID = new Map(data.pages.map((p) => [p.id, p]));
    const hrefOf = (p: string) => (p === start ? "/" : `/${routePath(p)}`);
    const context: TreeContext = {
      pageHref: (id, node) => {
        const p = byID.get(id);
        return p ? hrefOf(p.path) + (node ? `#${node}` : "") : undefined;
      },
      pageTitle: (id) => byID.get(id)?.title,
      fileUrl: (src) => `${BASE}/files/${src.split("/").map(encodeURIComponent).join("/")}`,
      titles: new Map(),
    };
    return { navs, other, start, hrefOf, context, pages: data.pages };
  }, [data]);
  const page = model && (path === "" ? model.pages.find((p) => p.path === model.start) : model.pages.find((p) => routePath(p.path) === path));
  useEffect(() => {
    if (data && page) document.title = `${page.title} · ${data.book.title}`;
  }, [data, page]);
  if (error) return <Problem error={error instanceof ApiError ? error : new ApiError(0, "unavailable", String(error))} here={location.pathname} />;
  if (!data || !model) return null;
  return (
    <div className="manual">
      <div>
        {brand && <div className="manual-brand">{brand}</div>}
        <PageTree navs={model.navs} other={model.other} open={page?.path ?? ""} href={model.hrefOf} />
      </div>
      {page ? <TreeDoc page={page} context={model.context} /> : <p>No such page in the manual.</p>}
    </div>
  );
}

// manualRoutes are the manual's routes, under the basename /app/manual: the
// start page at /, any other page by its path in the book.
export const manualRoutes: RouteObject[] = [
  { path: "/", element: <Manual /> },
  { path: "/*", element: <Manual /> },
];

// ManualApp is the manual: the help book's pages, read-only. router is the
// test's (a memory router); the app's is the browser's.
export function ManualApp({ router, brand }: { router?: ReturnType<typeof createBrowserRouter>; brand?: string }): ReactNode {
  const r = useMemo(
    () => router ?? createBrowserRouter([{ path: "/", element: <Manual brand={brand} /> }, { path: "/*", element: <Manual brand={brand} /> }], { basename: ROUTER_BASE }),
    [router, brand],
  );
  return <RouterProvider router={r} />;
}
