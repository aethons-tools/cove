import { Loader, Text } from "@mantine/core";
import { lazy, Suspense, useCallback, useMemo, useSyncExternalStore } from "react";
import { useInRouterContext, useNavigate } from "react-router";
import type { IDockviewPanel } from "dockview-react";
import { useDock } from "../dock/Dock";
import { panelId, type PanelProps } from "../dock/panels";
import { booksPath } from "../paths";
import { leaderOf } from "../dock/follow";
import { DetailsOut, outOf } from "./out";
import { EmbedProvider, NEXT, whereOf, type Embed } from "./where";

// The Books view's panels in the dock (dock.tsx), loaded when the first of
// them opens.

// The Books view renders pages with unified and its plugins: BooksPage's
// chunk, loaded when a books panel opens (routes/Books.tsx).
const BooksView = lazy(() => import("./BooksPage").then((m) => ({ default: m.BooksView })));

const noSubscribe = () => () => {};
const none = () => null;

// useOut is the dock's page details: the id of the books panel they follow
// (the dock's follow state), the page-details panel's element, and the
// dock's Out.
function useOut() {
  const { api, follow } = useDock();
  const out = api ? outOf(api) : undefined;
  const target = useSyncExternalStore(out?.subscribe ?? noSubscribe, out?.get ?? none);
  return [{ leader: leaderOf(follow, "page-details"), target }, out] as const;
}

// useAt is the location the books panel shows: its params' at (DockRoute's
// PanelRef.at), which open and the panel's own links update.
function useAt(panel: IDockviewPanel | undefined): string | undefined {
  const subscribe = useCallback((fn: () => void) => {
    const d = panel?.api.onDidParametersChange(fn);
    return () => d?.dispose();
  }, [panel]);
  return useSyncExternalStore(subscribe, () => (panel?.params as { at?: string } | undefined)?.at);
}

// BooksPanel is the books panel of the project param: the Books view, which
// keeps where it is in the panel's at. A link in it to another of the
// project's Books routes moves the panel there, and the address with it
// while the panel is active; any other link opens its route. A unit or a
// spec in the page details opens an item panel over it.
export function BooksPanel({ param }: PanelProps) {
  // The app's dock is always under its router; the dock's own tests aren't.
  return useInRouterContext() ? <Books project={param ?? ""} /> : null;
}

function Books({ project }: { project: string }) {
  const { api, open } = useDock();
  const id = panelId("books", project);
  const panel = api?.getPanel(id);
  const at = useAt(panel);
  const navigate = useNavigate();
  const [out] = useOut();
  const embed = useMemo<Embed>(() => ({
    where: whereOf(project, at ?? booksPath(project)) ?? { path: "", version: NEXT, hash: "" },
    go: (to) => {
      if (!panel || !whereOf(project, to)) {
        void navigate(to);
        return;
      }
      panel.api.updateParameters({ ...(panel.params ?? {}), at: to });
      if (api?.activePanel?.id === id) void navigate(to, { replace: true });
    },
  }), [project, at, panel, api, id, navigate]);
  const details = useMemo(() => ({ target: out.leader === id ? out.target : null }), [out.leader, out.target, id]);
  const onItem = useCallback((key: string) => open("item", key), [open]);
  return (
    <div className="books-dock">
      <EmbedProvider value={embed}>
        <DetailsOut.Provider value={details}>
          <Suspense fallback={<Loader m="md" size="sm" />}>
            <BooksView project={project} onItem={onItem} />
          </Suspense>
        </DetailsOut.Provider>
      </EmbedProvider>
    </div>
  );
}

// PageDetailsPanel is the page-details panel: the element the leading books
// panel's page details are portaled into; with no books panel open, what to
// open.
export function PageDetailsPanel() {
  const [out, o] = useOut();
  const ref = useCallback((el: HTMLDivElement | null) => {
    if (!o) return;
    o.setTarget(el);
    return () => o.setTarget(null);
  }, [o]);
  return (
    <div className="books-dock-details">
      {!out.leader && <Text size="sm" c="dimmed" m="md">Open a page in Books to see its details.</Text>}
      <div ref={ref} />
    </div>
  );
}
