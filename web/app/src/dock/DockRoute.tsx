import { useEffect, useRef } from "react";
import { useLocation, useNavigate } from "react-router";
import { useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import type { DockviewApi } from "dockview-react";
import { apiGet, type ApiError } from "../api/client";
import type { BoardInfo, SessionHead } from "../api/types";
import { bookAt, bookRoute, paramsOf, type BookParams } from "../books/parts";
import { headKey, useConversationHead, type ConversationHead } from "../conversation/useConversation";
import { useSessionHead } from "../session/useSession";
import { APP, boardPath, statusPath, workPath } from "../paths";
import { isTabKind, KIND_DEFS, parseTabId, tabId, type Part, type TabKind } from "./kinds";
import { PEEK } from "./open";
import { useStage, type StageValue } from "./context";
import type { TabParams } from "./tab";

export interface Where { pathname: string; search?: string; hash?: string }

const seg = (s: string | undefined) => {
  if (s === undefined || s === "") return undefined;
  try {
    return decodeURIComponent(s);
  } catch {
    return undefined;
  }
};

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
// floating windows, the location a map tab shows, which keeps its search,
// and the location a book tab shows (bookAt's params). board is a
// whiteboard's id, whose conversation the tab shows with the board in place
// of its messages.
export interface StageRef { kind: TabKind; param?: string; part?: Part; floats?: FloatRef[]; at?: string; params?: BookParams; board?: string }

const TAB_PARTS: Record<string, Part> = { thinking: "thinking", timeline: "timeline", previews: "previews", artifacts: "artifacts", status: "session-status" };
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
      const at = bookAt(pathname, search, hash);
      if (!at) return null;
      const item = q.get("item");
      return { kind: "book", param: at.param, params: at.params, ...(item ? { floats: [{ kind: "item", param: item }] } : {}) };
    }
  }
  return null;
}

// tabRoute is the address of the tab ref names: its location (at, or a
// book's bookRoute), else its kind's route, with its floating windows' and
// its part's search parameters. A map tab with no param is the stage's
// home: /app/user/.
export function tabRoute(ref: StageRef): string {
  if (ref.board) return boardPath(ref.board);
  const book = ref.kind === "book" && ref.param ? bookRoute(ref.param, ref.params ?? {}) : undefined;
  const base = ref.at ?? book ?? (ref.param ? KIND_DEFS[ref.kind].route(ref.param) : APP);
  const u = new URL(base, "http://x");
  for (const f of ref.floats ?? []) u.searchParams.set(f.kind, f.kind === "item" ? f.param : f.param.slice(f.param.indexOf("/") + 1));
  const tab = ref.part && partTab(ref.part);
  if (tab && (ref.kind === "conversation" || ref.kind === "session")) u.searchParams.set("tab", tab);
  return u.pathname + u.search + u.hash;
}

// isWorkList is whether pathname is the old Work tab's list,
// /app/user/work, which is the stage's home now.
const isWorkList = (pathname: string) => pathname === `${APP}work` || pathname === `${APP}work/`;

// tabRef is the ref of the open tab with params: its kind and param, the
// location a book or work tab shows, and the board a conversation tab
// shows in place of its messages. tabRoute(tabRef(params)) is the tab's
// address.
export function tabRef(p: TabParams): StageRef {
  const { kind, param } = p;
  if (kind === "conversation" && typeof p.board === "string" && p.board) return { kind, param, board: p.board };
  if (kind === "book") return { kind, param, params: paramsOf(p) };
  if (kind === "work" && p.books === "all") return { kind, param, at: `${workPath(param)}?books=all` };
  return { kind, param };
}

// namesTab is whether the location's ref names the open tab with params:
// /app/user/ names the map tab, whatever its project.
export function namesTab(ref: StageRef, p: TabParams): boolean {
  if (ref.kind !== p.kind) return false;
  if (ref.board) return p.board === ref.board;
  if (!ref.param) return ref.kind === "map";
  return ref.param === p.param && (ref.kind !== "conversation" || !p.board);
}

// tabPatch is what the location sets in its tab's params: a book's page
// (bookAt), a conversation's board. A key set to undefined is dropped.
function tabPatch(ref: StageRef): Record<string, unknown> {
  if (ref.kind === "conversation") return { board: ref.board };
  if (ref.kind === "book" && ref.params) {
    const { book, page, spec, hash } = ref.params;
    return { book, page, spec, hash };
  }
  return {};
}

// isShortId is whether s reads as a short id (the architecture book's ids
// page): a kind's prefix, _, letters, and four digits, such as chn_aa0042.
export const isShortId = (s: string) => /^[a-z]{3}_[a-z]{2,}[0-9]{4}$/i.test(s);

// FullId is the full id of a conversation's or a session's short id, once
// known; undefined while it isn't.
export type FullId = (kind: TabKind, short: string) => string | undefined;

// fullRef is ref with the full id of its conversation or session in place
// of the short id its route named it by, so the tab is the one a full id
// opens; null while the full id isn't known.
export function fullRef(ref: StageRef | null, full: FullId): StageRef | null {
  if (!ref?.param || (ref.kind !== "conversation" && ref.kind !== "session") || !isShortId(ref.param)) return ref;
  const id = full(ref.kind, ref.param);
  return id ? { ...ref, param: id } : null;
}

// cachedFullId is the full id a conversation's or a session's head, as
// useFullId fetched it, gives a short id.
const cachedFullId = (client: QueryClient): FullId => (kind, short) => kind === "conversation"
  ? client.getQueryData<ConversationHead>(headKey(short))?.id
  : client.getQueryData<SessionHead>(["session", short])?.id;

// useFullId fetches the head of the conversation or session ref names by a
// short id, whose full id fullRef reads; a head that fails to load (one
// that isn't the person's) leaves the id as written, and its tab says so.
function useFullId(ref: StageRef | null): FullId {
  const short = !!ref?.param && isShortId(ref.param) ? ref.param : undefined;
  const c = useConversationHead(ref?.kind === "conversation" ? short : undefined);
  const s = useSessionHead(ref?.kind === "session" && short ? short : null);
  return (kind) => {
    const q = kind === "conversation" ? c : s;
    return q.data?.id ?? (q.isError ? short : undefined);
  };
}

// writtenRef is the ref a location names by a short id, as written, when
// the stage holds a tab of it (one a layout saved before the stage keyed
// tabs by full id may hold), which the location brings forward; else ref.
export function writtenRef(api: Pick<DockviewApi, "getPanel">, named: StageRef | null, ref: StageRef | null): StageRef | null {
  return named?.param && named.param !== ref?.param && api.getPanel(tabId(named.kind, named.param)) ? named : ref;
}

// openRef opens the location's ref on the stage: its tab (the map tab, of
// home when there's none, for /app/user/; the board's channel's for a
// board), with the location in its params, and its floating windows.
export function openRef(s: StageValue, api: DockviewApi, ref: StageRef, o: { home?: string; channel?: string }): void {
  const param = ref.board ? o.channel : ref.param;
  if (ref.kind === "map" && !param) {
    const map = api.panels.find((p) => parseTabId(p.id)?.kind === "map");
    if (map) map.api.setActive();
    else if (o.home) s.open("map", o.home);
    return;
  }
  if (!param) return;
  s.open(ref.kind, param, "tab");
  const tab = api.getPanel(tabId(ref.kind, param));
  const patch = tabPatch(ref);
  const now = (tab?.params ?? {}) as Record<string, unknown>;
  if (tab && Object.entries(patch).some(([k, v]) => now[k] !== v)) tab.api.updateParameters(patch);
  for (const f of ref.floats ?? []) s.float(f.kind, f.param);
}

const boardChannelKey = (id: string | undefined) => ["board", id, "channel"];

// useBoardChannel is the channel of the whiteboard id (none: no board),
// and whether it failed to load (the board isn't the person's to read). Its
// query is its own: BoardPage, which shows a failed one, refetches the
// board's as it mounts, which would draw the stage again.
export function useBoardChannel(id: string | undefined): { channel?: string; failed: boolean } {
  const q = useQuery<BoardInfo, ApiError>({
    queryKey: boardChannelKey(id), queryFn: () => apiGet<BoardInfo>(`boards/${encodeURIComponent(id!)}`), enabled: !!id, staleTime: Infinity,
  });
  return { channel: q.data?.channel, failed: !!id && q.isError };
}

// DockRoute keeps the stage and the address together (the stage page, The
// address): a location opens its thing in a tab, and when the active tab
// changes, its route replaces the location, unless the location names it
// already. Its own replace opens nothing, so it doesn't take the focus
// back from the tab the person picked; a peek, a floating window, or a tab
// that turns active under a page the stage doesn't hold leaves the address
// as it is. /app/user/work is /app/user/. epoch, when it
// changes, opens the location's thing again (after Reset layout).
export function DockRoute({ home, epoch = 0 }: { home?: string; epoch?: number }) {
  const stage = useStage();
  const { api } = stage;
  const { pathname, search, hash } = useLocation();
  const navigate = useNavigate();
  const here = pathname + search + hash;
  const client = useQueryClient();
  const named = tabAt({ pathname, search, hash });
  const ref = fullRef(named, useFullId(named));
  const opened = ref?.param;
  const { channel } = useBoardChannel(ref?.board);
  const ours = useRef<string | null>(null);
  const now = useRef(here);
  useEffect(() => { now.current = here; }, [here]);
  const latest = useRef({ stage, named, ref, home, channel });
  useEffect(() => { latest.current = { stage, named, ref, home, channel }; });
  useEffect(() => {
    if (isWorkList(pathname)) void navigate(APP + search + hash, { replace: true });
  }, [pathname, search, hash, navigate]);
  useEffect(() => {
    const { stage, home, channel } = latest.current;
    const ref = api && writtenRef(api, latest.current.named, latest.current.ref);
    if (!api || !ref || isWorkList(pathname)) return;
    if (ours.current === here) return;
    ours.current = null;
    openRef(stage, api, ref, { home, channel });
  }, [api, here, pathname, home, channel, epoch, opened]);
  useEffect(() => { ours.current = null; }, [epoch]);
  useEffect(() => {
    if (!api) return;
    const sub = api.onDidActivePanelChange(({ panel: p }) => {
      if (!p || p.id === PEEK) return;
      // Once the stage has settled: a move removes a tab and adds it back.
      queueMicrotask(() => {
        if (api.activePanel?.id !== p.id) return;
        const params = p.params as TabParams | undefined;
        if (!params || !isTabKind(params.kind) || params.peek) return;
        const u = new URL(now.current, "http://x");
        const written = tabAt({ pathname: u.pathname, search: u.search, hash: u.hash });
        const at = fullRef(written, cachedFullId(client));
        // Under a page the stage doesn't hold, the stage is hidden: the
        // address is the page's.
        if (!at || namesTab(at, params) || (written && namesTab(written, params))) return;
        // A board's tab is its channel's, which opens once the board
        // loads: a tab that turns active before then (the map, as the
        // stage lays out) isn't a pick, and a board that fails to load is
        // a page.
        if (at.board && !client.getQueryData<BoardInfo>(boardChannelKey(at.board))?.channel) return;
        const to = tabRoute(tabRef(params));
        // The address is to from here on, though the location renders it
        // later: a tab the person picks before then compares with it.
        ours.current = to;
        now.current = to;
        void navigate(to, { replace: true });
      });
    });
    return () => sub.dispose();
  }, [api, navigate, client]);
  return null;
}
