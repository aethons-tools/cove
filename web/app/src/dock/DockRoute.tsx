import { APP, booksPath, conversationPath, sessionPath, statusPath, workPath } from "../paths";
import { isKind, SESSION_TABS, type Kind } from "./panels";

// The address (the architecture book's member-tabs.md, The address): the
// routes stay the app's addresses, and DockRoute maps between a location and
// the dock's panels both ways, as the Panels table's "Opened by" column says.
// It's pure; the dock reads the location through it and opens the panels,
// and puts the active panel's route back.

// PanelRef names a panel: its kind and, for a kind with one panel per
// thing, its param. at is the location a books or map panel shows, which
// keeps its book and page or its search.
export interface PanelRef { kind: Kind; param?: string; at?: string }

export interface Where { pathname: string; search?: string }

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
// a route the dock doesn't hold (new, boards/…, an unknown path).
export function panelsAt({ pathname, search = "" }: Where): PanelRef[] {
  if (!pathname.startsWith(APP)) return [];
  const parts = pathname.slice(APP.length).split("/");
  if (parts[parts.length - 1] === "") parts.pop();
  const q = new URLSearchParams(search);
  const [head, a, b] = parts;
  const at = pathname + search;
  if (parts.length === 0) return [{ kind: "rail" }];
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
      const books: PanelRef = { kind: "books", param: project, at: pathname + (rest.size ? `?${rest}` : "") };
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
