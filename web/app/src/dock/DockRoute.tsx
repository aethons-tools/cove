import { useCallback, useEffect, useRef, useSyncExternalStore } from "react";
import { useLocation, useNavigate } from "react-router";
import type { DockviewApi } from "dockview-react";
import { APP, boardPath, booksPath, conversationPath, sessionPath, statusPath, workPath } from "../paths";
import { useDock, type DockValue } from "./Dock";
import { leaderOf, type Follow } from "./follow";
import { isKind, PANELS, panelId, parsePanelId, SESSION_TABS, type Kind, type Tab } from "./panels";
import { KIND_DEFS, type Part, type TabKind } from "./kinds";

// The address (the architecture book's member-tabs.md, The address): the
// routes stay the app's addresses, and DockRoute maps between a location and
// the dock's panels both ways, as the Panels table's "Opened by" column says.
// panelsAt and pathOf are pure; the DockRoute component reads the location
// through them and opens the panels, and puts the active panel's route back.

// PanelRef names a panel: its kind and, for a kind with one panel per
// thing, its param. at is the location a books or map panel shows, which
// keeps its book and page or its search.
export interface PanelRef { kind: Kind; param?: string; at?: string }

export interface Where { pathname: string; search?: string; hash?: string }

const seg = (s: string | undefined) => {
  if (s === undefined || s === "") return undefined;
  try {
    return decodeURIComponent(s);
  } catch {
    return undefined;
  }
};

// panelsAt is the panels the location opens: its route's panel first, then
// those its search names (?tab= on a conversation or session route, ?item=
// on a Books route, ?district= and ?ticket= on a map route). It's empty for
// a route the dock doesn't hold (new, boards/…, an unknown path, an old
// Inbox link).
export function panelsAt({ pathname, search = "", hash = "" }: Where): PanelRef[] {
  if (!pathname.startsWith(APP)) return [];
  const parts = pathname.slice(APP.length).split("/");
  if (parts[parts.length - 1] === "") parts.pop();
  const q = new URLSearchParams(search);
  const [head, a, b] = parts;
  const at = pathname + search;
  // An old Inbox link (?c=, ?board=) is Home's, which redirects it.
  if (parts.length === 0) return q.has("c") || q.has("board") ? [] : [{ kind: "rail" }];
  if ((head === "c" || head === "s") && parts.length === 2 && seg(a)) {
    const main: PanelRef = { kind: head === "c" ? "conversation" : "session", param: seg(a) };
    const tab = q.get("tab");
    return isKind(tab) && SESSION_TABS.includes(tab) ? [main, { kind: tab }] : [main];
  }
  if (head === "work" && parts.length === 1) return [{ kind: "work-tree" }];
  if ((head === "work" || head === "w") && parts.length === 2 && seg(a)) return [{ kind: "work-item", param: seg(a) }];
  if (head === "p" && seg(a)) {
    const project = seg(a)!;
    if (parts.length === 2 || (parts.length === 3 && b === "status")) {
      const refs: PanelRef[] = [{ kind: "map", param: project, at: parts.length === 2 ? statusPath(project) : at }];
      const district = q.get("district");
      const ticket = q.get("ticket");
      if (district) refs.push({ kind: "district", param: `${project}/${district}` });
      if (ticket) refs.push({ kind: "ticket", param: `${project}/${ticket}` });
      return refs;
    }
    if (b === "books") {
      const item = q.get("item");
      const rest = new URLSearchParams(q);
      rest.delete("item");
      // A books panel keeps the hash, the node its page scrolls to.
      const books: PanelRef = { kind: "books", param: project, at: pathname + (rest.size ? `?${rest}` : "") + hash };
      return item ? [books, { kind: "item", param: item }] : [books];
    }
  }
  return [];
}

// pathOf is the route of the panel ref: the address the dock shows while it
// is active. A follower has none, and leaves the address as its leader's:
// null. A floating item, district or ticket is its leader's route with its
// search parameter; leader is that route (the books panel's location for an
// item, the map's for a district or ticket).
export function pathOf(ref: PanelRef, leader?: string): string | null {
  const p = ref.param;
  switch (ref.kind) {
    case "rail": return APP;
    case "conversation": return p ? conversationPath(p) : null;
    case "session": return p ? sessionPath(p) : null;
    case "work-tree": return `${APP}work`;
    case "work-item": return p ? workPath(p) : null;
    case "books": return ref.at ?? (p ? booksPath(p) : null);
    case "map": return ref.at ?? (p ? statusPath(p) : null);
    case "item": return p && leader ? withParam(leader, "item", p) : null;
    case "district":
    case "ticket": {
      const i = p?.indexOf("/") ?? -1;
      if (!p || i <= 0 || i === p.length - 1) return null;
      return withParam(leader ?? statusPath(p.slice(0, i)), ref.kind, p.slice(i + 1));
    }
    default: return null;
  }
}

const withParam = (path: string, name: string, value: string) => {
  const u = new URL(path, "http://x");
  u.searchParams.set(name, value);
  return u.pathname + u.search;
};

// openAt opens the panels the location names (panelsAt).
export function openAt(open: DockValue["open"], where: Where): void {
  for (const r of panelsAt(where)) open(r.kind, r.param, r.at ? { at: r.at } : undefined);
}

const atOf = (api: DockviewApi, id: string | undefined) =>
  id ? (api.getPanel(id)?.params as { at?: string } | undefined)?.at : undefined;

// routeOf is the route of the open panel with id: pathOf its ref with its
// params' at, an item's leader being the books panel it follows, and a
// district's or ticket's the map of its project. null for a follower, or a
// panel of no kind.
export function routeOf(api: DockviewApi, f: Follow, id: string): string | null {
  const ref = parsePanelId(id);
  if (!ref) return null;
  const at = atOf(api, id);
  let leader: string | undefined;
  if (ref.kind === "item") {
    const books = leaderOf(f, "item");
    leader = books ? routeOf(api, f, books) ?? undefined : undefined;
  } else if (ref.kind === "district" || ref.kind === "ticket") {
    const project = ref.param?.split("/")[0];
    leader = project ? atOf(api, panelId("map", project)) : undefined;
  }
  return pathOf({ ...ref, ...(at ? { at } : {}) }, leader);
}

// addressOf is the address the dock shows while the panel with id is
// active: its route, or a follower's leader's (a follower leaves the
// address as its leader's); null when neither has one.
export function addressOf(api: DockviewApi, f: Follow, id: string): string | null {
  const route = routeOf(api, f, id);
  if (route) return route;
  const kind = parsePanelId(id)?.kind;
  const leader = kind && PANELS[kind].leaders ? leaderOf(f, kind) : undefined;
  return leader ? routeOf(api, f, leader) : null;
}

const noHash = (path: string) => path.split("#")[0];

// tabOf is the member tab that holds the panel with id.
export const tabOf = (id: string | undefined): Tab | undefined => {
  const ref = id ? parsePanelId(id) : null;
  return ref ? PANELS[ref.kind].tab : undefined;
};

// tabPanel is the id of tab's open panel that was active last, else of any
// of its open panels; undefined while none is open.
export function tabPanel(api: DockviewApi, f: Follow, tab: string): string | undefined {
  return f.recent.find((id) => tabOf(id) === tab && api.getPanel(id)) ?? api.panels.find((p) => tabOf(p.id) === tab)?.id;
}

// DockRoute keeps the dock and the address together: a location opens its
// panels, and the active panel's route replaces the location. Its own
// replace opens nothing, so a panel the location names doesn't take the
// focus back from the one the person picked.
export function DockRoute() {
  const { api, open, follow } = useDock();
  const { pathname, search, hash } = useLocation();
  const navigate = useNavigate();
  const here = pathname + search + hash;
  const ours = useRef<string | null>(null);
  const now = useRef({ here, follow });
  useEffect(() => { now.current = { here, follow }; }, [here, follow]);
  useEffect(() => {
    if (ours.current === here) return;
    ours.current = null;
    openAt(open, { pathname, search, hash });
  }, [here, pathname, search, hash, open]);
  useEffect(() => {
    if (!api) return;
    const sub = api.onDidActivePanelChange(({ panel: p }) => {
      if (!p) return;
      // Once the dock has settled: a move removes a panel and adds it back.
      queueMicrotask(() => {
        if (api.activePanel?.id !== p.id) return;
        // The location's hash (a message, a page's node) isn't a panel's.
        const to = addressOf(api, now.current.follow, p.id);
        if (!to || noHash(to) === noHash(now.current.here)) return;
        ours.current = to;
        void navigate(to, { replace: true });
      });
    });
    return () => sub.dispose();
  }, [api, navigate]);
  return null;
}

// usePanelSeen says whether the panel with id is on screen: in front of its
// group, with the dock drawn (the location is one the dock holds).
export function usePanelSeen(id: string): boolean {
  const { api } = useDock();
  const { pathname, search } = useLocation();
  const shown = panelsAt({ pathname, search }).length > 0;
  const subscribe = useCallback((f: () => void) => {
    if (!api) return () => {};
    // A move removes the panel and adds it back: each change asks again.
    const subs = [api.onDidLayoutChange(f), api.onDidActivePanelChange(f), api.onDidAddPanel(f), api.onDidRemovePanel(f)];
    return () => { for (const s of subs) s.dispose(); };
  }, [api]);
  const visible = useSyncExternalStore(subscribe, () => api?.getPanel(id)?.api.isVisible ?? false);
  return shown && visible;
}

// The stage's address (the architecture book's stage page, The address): a
// location names one thing to open in a tab, with the parts and floating
// windows its search names, and a tab's route is its address back. tabAt
// and tabRoute are the two directions, pure.

// FloatRef is a floating window a route's search names: ?item= on a book
// route, ?district= and ?ticket= on a map route. A district's or ticket's
// param is <project>/<id>.
export interface FloatRef { kind: "item" | "district" | "ticket"; param: string }

// StageRef is what a location opens: a tab of kind for param (a map with
// none is the home project's), the part its ?tab= brings forward, its
// floating windows, and the location a map or book tab shows, which keeps
// its page and search. board is a whiteboard's id, whose conversation the
// tab shows with the board in place of its messages.
export interface StageRef { kind: TabKind; param?: string; part?: Part; floats?: FloatRef[]; at?: string; board?: string }

const TAB_PARTS: Record<string, Part> = { thinking: "thinking", previews: "previews", artifacts: "artifacts", status: "session-status" };
const partTab = (part: Part) => Object.keys(TAB_PARTS).find((k) => TAB_PARTS[k] === part);

// tabAt is the tab the location opens; null for a route the stage doesn't
// hold (new, an unknown path, an old Inbox link, which Home redirects).
export function tabAt({ pathname, search = "", hash = "" }: Where): StageRef | null {
  if (!pathname.startsWith(APP)) return null;
  const parts = pathname.slice(APP.length).split("/");
  if (parts[parts.length - 1] === "") parts.pop();
  const q = new URLSearchParams(search);
  const [head, a, b] = parts;
  if (parts.length === 0) return q.has("c") || q.has("board") ? null : { kind: "map" };
  // /app/user/work redirects to /app/user/.
  if (head === "work" && parts.length === 1) return { kind: "map" };
  if ((head === "c" || head === "s") && parts.length === 2 && seg(a)) {
    const part = TAB_PARTS[q.get("tab") ?? ""];
    return { kind: head === "c" ? "conversation" : "session", param: seg(a), ...(part ? { part } : {}) };
  }
  if (head === "boards" && parts.length === 2 && seg(a)) return { kind: "conversation", board: seg(a) };
  if ((head === "work" || head === "w") && parts.length === 2 && seg(a)) return { kind: "work", param: seg(a) };
  if (head === "p" && seg(a)) {
    const project = seg(a)!;
    if (parts.length === 2 || (parts.length === 3 && b === "status")) {
      const floats: FloatRef[] = [];
      for (const kind of ["district", "ticket"] as const) {
        const id = q.get(kind);
        if (id) floats.push({ kind, param: `${project}/${id}` });
      }
      return { kind: "map", param: project, at: statusPath(project) + (q.size ? `?${q}` : "") + hash, ...(floats.length ? { floats } : {}) };
    }
    if (b === "books") {
      const item = q.get("item");
      const rest = new URLSearchParams(q);
      rest.delete("item");
      // books/-/<id> names no book: the book tab finds it.
      const book = seg(parts[3]);
      const param = book && book !== "-" ? `${project}/${book}` : project;
      return {
        kind: "book", param, at: pathname + (rest.size ? `?${rest}` : "") + hash,
        ...(item ? { floats: [{ kind: "item", param: item }] } : {}),
      };
    }
  }
  return null;
}

// tabRoute is the address of the tab ref names: its location (at), else its
// kind's route, with its floating windows' and its part's search
// parameters. A map tab with no param is the stage's home: /app/user/.
export function tabRoute(ref: StageRef): string {
  if (ref.board) return boardPath(ref.board);
  const base = ref.at ?? (ref.param ? KIND_DEFS[ref.kind].route(ref.param) : APP);
  const u = new URL(base, "http://x");
  for (const f of ref.floats ?? []) u.searchParams.set(f.kind, f.kind === "item" ? f.param : f.param.slice(f.param.indexOf("/") + 1));
  const tab = ref.part && partTab(ref.part);
  if (tab && (ref.kind === "conversation" || ref.kind === "session")) u.searchParams.set("tab", tab);
  return u.pathname + u.search + u.hash;
}
