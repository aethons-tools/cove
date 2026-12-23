// The status view's map, as the page hands it over: its props, and the
// markers standing on each district. model/ModelMap.tsx draws it.
import type { StatusBlocker, StatusDistrict, StatusTicket } from "../api/types";
import { statusOf, URGENT, type Status } from "./statuses";
import { UNPLACED } from "./iso";

// Marker is one thing standing on a district: a ticket, or an outside
// blocker drawn on the district whose teams name its team.
export type Marker = { kind: "ticket"; t: StatusTicket } | { kind: "blocker"; b: StatusBlocker };

export type MapProps = {
  title: string;
  districts: StatusDistrict[]; // the map's, with the Not on any page lot
  links: string[][];
  tickets: StatusTicket[];
  outside: StatusBlocker[];
  hidden: Set<Status>;
  selected: string; // the drilled-in district ("" = none)
  highlight: string; // the identifier whose marker is highlighted
  onDistrict: (d: StatusDistrict) => void;
  onMarker: (m: Marker) => void;
  onGround: () => void;
};

// markersOf is each district's markers: its outside blockers, then its
// tickets in URGENT order. A ticket on a district the map lacks stands on
// the lot.
export function markersOf(p: Pick<MapProps, "districts" | "tickets" | "outside">): Map<string, Marker[]> {
  const ids = new Set(p.districts.map((d) => d.id));
  const markers = new Map<string, Marker[]>();
  for (const bl of p.outside) if (ids.has(bl.district)) markers.set(bl.district, [...(markers.get(bl.district) ?? []), { kind: "blocker", b: bl }]);
  for (const st of URGENT) {
    for (const t of p.tickets) {
      if (statusOf(t) !== st) continue;
      const at = ids.has(t.district) ? t.district : UNPLACED;
      markers.set(at, [...(markers.get(at) ?? []), { kind: "ticket", t }]);
    }
  }
  return markers;
}
