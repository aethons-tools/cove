import { Checkbox, Loader, Tabs } from "@mantine/core";
import { useMediaQuery } from "@mantine/hooks";
import { useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useState, type ReactNode } from "react";
import { useLocation, useNavigate, useParams, useSearchParams } from "react-router";
import type { WorkUnit } from "../../api/types";
import { useBoot } from "../../BootContext";
import { useWork, WorkItemPane } from "../../panes/WorkItemPane";
import { inScope } from "../../scope/scope";
import { useScope } from "../../scope/useScope";
import { workTabPath } from "./api";
import { WorkTree } from "./WorkTree";
import "../../panes/look.css";
import "./tree.css";

// The book pane draws pages with unified and its plugins: a chunk of its
// own, loaded when a unit opens.
const BookPane = lazy(() => import("../../panes/BookPane").then((m) => ({ default: m.BookPane })));

// OPEN_SPEC are a spec's states while the books pane draws its version.
export const OPEN_SPEC = new Set(["draft", "proposed", "approved", "building"]);

// HIDE_BOOKS is where the browser keeps the books pane's Hide.
const HIDE_BOOKS = "jam-hide:work-books";

const storedHide = () => {
  try {
    return localStorage.getItem(HIDE_BOOKS) === "true";
  } catch {
    return false;
  }
};

type Narrow = "list" | "item" | "books";

// useTreeProjects is the projects the work tree holds: the member's in
// scope, undefined until the scope has loaded, as the title bar's dot has
// it, so the two share the tree. A scope that fails gives every project,
// where the dot shows none.
export function useTreeProjects(): string[] | undefined {
  const boot = useBoot();
  const { data: scope, isPending: scoping } = useScope();
  return scoping ? undefined : boot.projects.filter((p) => inScope(scope, p));
}

// WorkTab is the Work tab (/app/user/work, /app/user/work/<key>;
// member-tabs.md, "The Work tab"): the work tree of the member's projects in
// scope, the work item pane of the unit the route names, and the books pane
// of its project. Under (max-width: 900px) the three are the tabs List,
// Item, and Books; opening a unit shows Item, and a page from its list of
// changes shows Books.
export default function WorkTab() {
  const { key = "" } = useParams();
  const { search } = useLocation();
  const navigate = useNavigate();
  const client = useQueryClient();
  const narrow = useMediaQuery("(max-width: 900px)") ?? false;
  const projects = useTreeProjects();
  const [tab, setTab] = useState<Narrow>(key ? "item" : "list");
  // page is the page the item's list of changes picked, for that unit; n
  // counts the picks, so picking the same page again brings the pane back
  // to it.
  const [page, setPage] = useState<{ key: string; id: string; n: number }>();
  const [hidden, setHidden] = useState(storedHide);
  const hide = (h: boolean) => {
    setHidden(h);
    try {
      localStorage.setItem(HIDE_BOOKS, String(h));
    } catch {
      // a browser that won't store keeps it for the page only
    }
  };
  // A unit opened from the tree (or a link) shows Item.
  const [shown, setShown] = useState(key);
  if (shown !== key) {
    setShown(key);
    setTab(key ? "item" : "list");
  }
  // A picked page shows in the books pane, unfolding it.
  const onPage = (id: string) => {
    setPage({ key, id, n: (page?.n ?? 0) + 1 });
    setTab("books");
    if (hidden) hide(false);
  };
  const onCreated = (u: WorkUnit) => {
    void client.invalidateQueries({ queryKey: ["work"] });
    void navigate(workTabPath(u.key, search));
  };

  const list = <WorkTree projects={projects} selected={key || undefined} search={search} onCreated={onCreated} />;
  const item = key
    ? <WorkItemPane key={key} unitKey={key} mode="pane" onPage={onPage} />
    : <p className="dim wt-empty">Pick a work item from the list.</p>;
  const picked = page?.key === key ? page : undefined;
  const books = key
    ? <BooksSide key={key} unitKey={key} page={picked?.id} pick={picked?.n ?? 0} narrow={narrow} hidden={hidden && !narrow} hide={hide} />
    : null;

  if (narrow) {
    return (
      <Frame narrow>
        <Tabs value={tab} onChange={(v) => v && setTab(v as Narrow)} keepMounted={false}
          style={{ display: "flex", flexDirection: "column", flex: 1, minHeight: 0 }}>
          <Tabs.List grow>
            <Tabs.Tab value="list">List</Tabs.Tab>
            <Tabs.Tab value="item" disabled={!key}>Item</Tabs.Tab>
            <Tabs.Tab value="books" disabled={!key}>Books</Tabs.Tab>
          </Tabs.List>
          <Tabs.Panel value="list" className="wt-col" style={{ flex: 1, minHeight: 0 }}>{list}</Tabs.Panel>
          <Tabs.Panel value="item" className="wt-col" style={{ flex: 1, minHeight: 0 }}>{item}</Tabs.Panel>
          <Tabs.Panel value="books" className="wt-col" style={{ flex: 1, minHeight: 0 }}>{books}</Tabs.Panel>
        </Tabs>
      </Frame>
    );
  }
  return (
    <Frame>
      <div className="wt-col wt-list">{list}</div>
      <div className="wt-col wt-item">{item}</div>
      {books}
    </Frame>
  );
}

// Frame is the tab's box: the page under the title bar, in the panes' look.
function Frame({ narrow, children }: { narrow?: boolean; children: ReactNode }) {
  return (
    <div className={narrow ? "jam-look jam-pane work-tab narrow" : "jam-look jam-pane work-tab"} data-mantine-color-scheme="dark"
      style={{ height: "calc(100dvh - var(--app-shell-header-height, 0px) - 2 * var(--app-shell-padding, 0px))" }}>
      {children}
    </div>
  );
}

// BooksSide is the books pane (member-tabs.md, "The books pane"): a
// BookPane of the unit's project, in its spec's version while the spec is
// open, at page when the item's list of changes picked one. Affected pages
// only, on at first, limits its table of contents to the pages the spec
// changes, or with no open spec to the pages the unit names; the route keeps
// ?books=all while it's off. pick counts the pages picked, so each pick
// starts the pane at page. Hide (hide) folds it away, which the browser
// keeps; on a narrow screen, its tab is how it hides. In the dock (docked),
// the panel's × closes it, with no Hide, and the pane keeps Affected pages
// only itself, the address being its leader's.
export function BooksSide({ unitKey, page, pick, narrow = false, hidden = false, hide, docked = false }: {
  unitKey: string; page?: string; pick: number; narrow?: boolean; hidden?: boolean; hide?: (h: boolean) => void; docked?: boolean;
}) {
  const q = useWork(unitKey);
  const [params, setParams] = useSearchParams();
  const [allHere, setAllHere] = useState(false);
  const all = docked ? allHere : params.get("books") === "all";
  const setAll = docked ? setAllHere : (on: boolean) => setParams((s) => {
    const next = new URLSearchParams(s);
    if (on) next.set("books", "all");
    else next.delete("books");
    return next;
  }, { replace: true });
  if (hidden) {
    return (
      <section className="wt-col wt-books folded" aria-label="Books">
        <button type="button" className="btn wt-unfold" onClick={() => hide?.(false)}>Show books</button>
      </section>
    );
  }
  let body: ReactNode;
  const u = q.data;
  if (!u) body = q.isPending ? <Loader m="md" size="sm" /> : null;
  else {
    const spec = u.spec && OPEN_SPEC.has(u.spec.state) ? u.spec.id : undefined;
    const named = u.pages.map((p) => p.id);
    const affectedOnly = all ? false : spec ? true : named;
    // With no page picked and no spec, it opens at the first page the unit
    // names, else the first book's start ("" places the pane all the same).
    const at = page ?? (spec ? undefined : named[0]);
    body = (
      <Suspense fallback={<Loader m="md" size="sm" />}>
        <BookPane key={pick} project={u.project} spec={spec} page={at} book={at || spec ? undefined : ""} affectedOnly={affectedOnly} />
      </Suspense>
    );
  }
  return (
    <section className="wt-col wt-books" aria-label="Books">
      <header className="topbar">
        <b>Books</b>
        <Checkbox size="xs" label="Affected pages only" checked={!all} onChange={(e) => setAll(!e.currentTarget.checked)} />
        <span className="sp" />
        {!narrow && hide && <button type="button" className="btn" onClick={() => hide(true)} title="Hide the books">Hide</button>}
      </header>
      <div className="wt-book">{body}</div>
    </section>
  );
}
