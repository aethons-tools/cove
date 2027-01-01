import type { WorkTreeRow } from "../../api/types";
import { unitStatus } from "../../panes/look";
import { MORNING, STATUS, type Status } from "../../status/statuses";

// The Work tab's tree, as the client shapes it from GET api/work (the
// architecture book's stage page, "The work tree"): searching, grouping,
// sorting, and folding are the client's.

export type Grouping = "state" | "project" | "none";
export type Sorting = "priority" | "key" | "changed";

export const GROUPINGS: { value: Grouping; label: string }[] = [
  { value: "state", label: "State" }, { value: "project", label: "Project" }, { value: "none", label: "None" },
];
export const SORTINGS: { value: Sorting; label: string }[] = [
  { value: "priority", label: "Priority" }, { value: "key", label: "Key" }, { value: "changed", label: "Last change" },
];

export const isGrouping = (v: unknown): v is Grouping => GROUPINGS.some((g) => g.value === v);
export const isSorting = (v: unknown): v is Sorting => SORTINGS.some((s) => s.value === v);

// Place is where a row shows, grouped by state: its status on the map, or
// canceled.
export type Place = Status | "canceled";

// STATES are the places in the tree's order, by state: the map's status
// lists' order and headings (status-view.md), but that Done holds every
// done unit, not only the last 48 hours', then Canceled.
const STATES: { id: Place; label: string }[] = [
  ...MORNING.map((s) => ({ id: s, label: s === "done" ? STATUS.done.meter : STATUS[s].list })),
  { id: "canceled", label: "Canceled" },
];

// CLOSED are the places GET api/work leaves out without closed=1: unfolding
// one asks for them.
export const CLOSED = new Set<string>(["done", "canceled"]);

// FOLDED are the places whose groups start folded, as the map's lists fold
// Done and Needs planning.
const FOLDED = new Set<string>(["done", "plan", "canceled"]);

// placeOf is where row shows by state: its mapStatus, else, for a unit its
// project's board doesn't list, where its status and lane put it
// (unitStatus), and canceled for a canceled unit.
export function placeOf(row: WorkTreeRow): Place {
  if (row.mapStatus && row.mapStatus in STATUS) return row.mapStatus as Status;
  return unitStatus(row.status, row.lane) ?? "canceled";
}

// placeColor is a place's color: its status's on the map; a canceled unit
// is dim.
export const placeColor = (place: string): string => place in STATUS ? STATUS[place as Status].color : "var(--dim)";

// Node is a row with the rows under it: its children in the same group.
export type Node = { row: WorkTreeRow; children: Node[] };

// Group is a heading of the tree and its rows; id "" is the one group of
// grouping none, which has no heading. closed marks Done and Canceled, and
// folded the groups that start folded.
export type Group = { id: string; label: string; nodes: Node[]; count: number; closed: boolean; folded: boolean };

// matches reports whether row's key or title holds query, in any case.
export function matches(row: WorkTreeRow, query: string): boolean {
  const q = query.trim().toLowerCase();
  return !q || row.key.toLowerCase().includes(q) || row.title.toLowerCase().includes(q);
}

// rank is a priority's place: urgent (1) first, low (4) last, then none (0).
const rank = (p: number) => (p > 0 ? p : 5);

const byKey = (a: WorkTreeRow, b: WorkTreeRow) => a.key.localeCompare(b.key, "en", { numeric: true });

// compare orders rows by sort: priority, then key; key; or the last change,
// newest first, then key.
export function compare(sort: Sorting): (a: WorkTreeRow, b: WorkTreeRow) => number {
  switch (sort) {
    case "key": return byKey;
    case "changed": return (a, b) => (a.changed < b.changed ? 1 : a.changed > b.changed ? -1 : byKey(a, b));
    default: return (a, b) => rank(a.priority) - rank(b.priority) || byKey(a, b);
  }
}

// nest is rows as trees: a child under its parent when its parent is among
// rows, else at the top; each level sorted. A row in a parent cycle goes at
// the top, so every row shows once.
export function nest(rows: WorkTreeRow[], sort: Sorting): Node[] {
  const keys = new Set(rows.map((r) => r.key));
  const under = new Map<string, WorkTreeRow[]>();
  const top: WorkTreeRow[] = [];
  for (const r of rows) {
    const p = r.parent?.key;
    if (p && p !== r.key && keys.has(p)) under.set(p, [...(under.get(p) ?? []), r]);
    else top.push(r);
  }
  const cmp = compare(sort);
  const seen = new Set<string>();
  const build = (rs: WorkTreeRow[]): Node[] => [...rs].sort(cmp).flatMap((r) => {
    if (seen.has(r.key)) return [];
    seen.add(r.key);
    return [{ row: r, children: build(under.get(r.key) ?? []) }];
  });
  const nodes = build(top);
  const left = rows.filter((r) => !seen.has(r.key));
  return left.length ? [...nodes, ...build(left)].sort((a, b) => cmp(a.row, b.row)) : nodes;
}

// groups is the tree of rows that match query, grouped and sorted. By state,
// rows group by their place (placeOf), in STATES' order; every place with a
// row shows, and Done and Canceled always do, so they can be unfolded.
export function groups(rows: WorkTreeRow[], group: Grouping, sort: Sorting, query = ""): Group[] {
  const shown = rows.filter((r) => matches(r, query));
  const byState = group === "state";
  const make = (id: string, label: string, rs: WorkTreeRow[]): Group =>
    ({ id, label, nodes: nest(rs, sort), count: rs.length, closed: byState && CLOSED.has(id), folded: byState && FOLDED.has(id) });
  if (group === "none") return [make("", "", shown)];
  const by = new Map<string, WorkTreeRow[]>();
  for (const r of shown) {
    const id = byState ? placeOf(r) : r.project;
    by.set(id, [...(by.get(id) ?? []), r]);
  }
  if (group === "project") return [...by.keys()].sort().map((p) => make(p, p, by.get(p)!));
  return STATES.filter((s) => by.has(s.id) || CLOSED.has(s.id)).map((s) => make(s.id, s.label, by.get(s.id) ?? []));
}

// placeText is text in a place's color, as placeColor.
export const placeText = (place: string): string => place in STATUS ? STATUS[place as Status].text : "var(--dim)";
