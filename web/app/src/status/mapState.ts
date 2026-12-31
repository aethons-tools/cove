import { useSyncExternalStore } from "react";
import type { Point } from "../books/point";
import type { Status } from "./statuses";

// MapState is what the viewer has done on a project's status view: the
// statuses hidden, the row hovered, what they point at on the map and in the
// Books view, the open chat and its draft, the Map | Board switch, and the
// district window and card on screen. The parts of the view share one store:
// the narrow page keeps its own, and the stage's parts and windows of a
// project share that project's (storeOf).
export interface MapState {
  hidden: Set<Status>;
  hover: string; // a row's identifier ("" = none)
  target: Target;
  tab: string; // the open chat's session ("" = the first)
  draft: string;
  onBoard: boolean;
  boardSeen: boolean; // the Books view once shown stays mounted
  boardPoint: Point | null; // what the viewer last pointed at in the Books view
  drillId: string; // the district outlined, with its window ("" = none)
  card: Open; // the narrow page's card
}

// Open is the card on screen, by identifier: it shows the live ticket.
export type Open = { kind: "ticket" | "blocker"; id: string } | null;
// Target is what the viewer last clicked on the map, by identifier: the chats
// point at its live ticket or district.
export type Target = { kind: "ticket" | "blocker" | "district"; id: string } | null;

export interface MapStore {
  get(): MapState;
  set(next: Partial<MapState> | ((s: MapState) => Partial<MapState>)): void;
  subscribe(fn: () => void): () => void;
}

const initial = (): MapState => ({
  hidden: new Set(), hover: "", target: null, tab: "", draft: "", onBoard: false, boardSeen: false, boardPoint: null, drillId: "", card: null,
});

export function createMapStore(init: Partial<MapState> = {}): MapStore {
  let state: MapState = { ...initial(), ...init };
  const subs = new Set<() => void>();
  return {
    get: () => state,
    set(next) {
      const part = typeof next === "function" ? next(state) : next;
      if ((Object.keys(part) as (keyof MapState)[]).every((k) => part[k] === state[k])) return;
      state = { ...state, ...part };
      for (const fn of subs) fn();
    },
    subscribe(fn) {
      subs.add(fn);
      return () => subs.delete(fn);
    },
  };
}

// fromSearch is the state a status route's ?district= and ?ticket= open:
// the district's window and the ticket's card, pointing at the ticket, else
// the district (the Books view's page panel links so).
export function fromSearch(search: URLSearchParams): Partial<MapState> {
  const ticket = search.get("ticket");
  const district = search.get("district") ?? "";
  return {
    drillId: district,
    card: ticket ? { kind: "ticket", id: ticket } : null,
    target: ticket ? { kind: "ticket", id: ticket } : district ? { kind: "district", id: district } : null,
  };
}

const stores = new Map<string, MapStore>();

// storeOf is the store a project's parts and windows on the stage share.
export function storeOf(project: string): MapStore {
  let s = stores.get(project);
  if (!s) stores.set(project, (s = createMapStore()));
  return s;
}

// forgetStores drops the dock's stores (for tests).
export const forgetStores = () => stores.clear();

export const useMapState = (store: MapStore): MapState => useSyncExternalStore(store.subscribe, store.get);
