import { followers, parsePanelId, PANELS, type Kind } from "./panels";

// The follow rule (the architecture book's member-tabs.md, Panels): a
// follower shows the thing of its leader, the panel of the leader's kinds
// that was active last; a leader's route opens its followers that are on by
// default, except one the person closed, which stays closed until they open
// it from +. Follow is pure: the dock keeps one and feeds it the panels'
// events.

export interface Follow {
  // recent holds the ids of the open panels that have been active, the last
  // active first.
  recent: string[];
  // closed holds the followers the person closed.
  closed: Kind[];
}

export const emptyFollow: Follow = { recent: [], closed: [] };

// activated notes that the panel with id became active.
export function activated(f: Follow, id: string): Follow {
  if (f.recent[0] === id) return f;
  return { ...f, recent: [id, ...f.recent.filter((r) => r !== id)] };
}

// removed notes that the panel with id left the dock; byPerson, that the
// person closed it, which keeps a follower closed.
export function removed(f: Follow, id: string, byPerson: boolean): Follow {
  const kind = parsePanelId(id)?.kind;
  const closed = byPerson && kind && PANELS[kind].leaders && !f.closed.includes(kind) ? [...f.closed, kind] : f.closed;
  const recent = f.recent.filter((r) => r !== id);
  return recent.length === f.recent.length && closed === f.closed ? f : { recent, closed };
}

// reopened notes that the person opened kind again (from +).
export const reopened = (f: Follow, kind: Kind): Follow =>
  f.closed.includes(kind) ? { ...f, closed: f.closed.filter((k) => k !== kind) } : f;

// leaderOf is the id of the panel kind follows: the last active open panel
// of its leaders' kinds; undefined when it follows none, or none is open.
export function leaderOf(f: Follow, kind: Kind): string | undefined {
  const leaders = PANELS[kind].leaders;
  if (!leaders) return undefined;
  return f.recent.find((id) => {
    const k = parsePanelId(id)?.kind;
    return k !== undefined && leaders.includes(k);
  });
}

// opensWith is the followers that opening a panel of kind opens: those on
// by default, less those the person closed.
export const opensWith = (f: Follow, kind: Kind): Kind[] =>
  followers(kind).filter((k) => PANELS[k].on && !f.closed.includes(k));

// closedIn is the followers a restored layout of panel ids shows the person
// closed: on by default, a leader's panel open, and theirs not.
export function closedIn(ids: string[]): Kind[] {
  const kinds = new Set(ids.map((id) => parsePanelId(id)?.kind).filter((k) => k !== undefined));
  return [...kinds].flatMap((k) => followers(k)).filter((k, i, all) => PANELS[k].on && !kinds.has(k) && all.indexOf(k) === i);
}
