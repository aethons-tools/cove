import { useMemo, useState, type KeyboardEvent, type WheelEvent } from "react";
import type { StatusBlocker, StatusDistrict, StatusTicket } from "../api/types";
import { BLOCKER_COLOR, STATUS, statusOf, URGENT, type Status } from "./statuses";
import { bounds, box, markerSlots, points, project, shade, UNPLACED } from "./iso";

// Marker is one thing standing on a district: a ticket, or an outside
// blocker drawn on the district whose teams name its team.
export type Marker = { kind: "ticket"; t: StatusTicket } | { kind: "blocker"; b: StatusBlocker };

export type IsoMapProps = {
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

// colorOf is a district's colour: Jam's own parts one, the books another,
// outside systems grey, and the lot darker still.
function colorOf(d: StatusDistrict): string {
  if (d.id === UNPLACED) return "#3c3746";
  if (d.outside) return "#6b6680";
  return /book/i.test(d.id) ? "#ffe07a" : "#e98aa0";
}

// mid is the centre of district d's top face, on screen.
const mid = (d: StatusDistrict) => project(box(d).x + box(d).w / 2, box(d).y + box(d).d / 2, box(d).h);

// MARGIN is the room around the map, in pixels, for labels and pins.
const MARGIN = 60;
const ZOOM = 1.9;

const activate = (f: () => void) => ({
  onClick: (e: { stopPropagation: () => void }) => { e.stopPropagation(); f(); },
  onKeyDown: (e: KeyboardEvent) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); e.stopPropagation(); f(); } },
});

// markersOf is each district's markers: its outside blockers, then its
// tickets in URGENT order. A ticket on a district the map lacks stands on
// the lot.
export function markersOf(p: Pick<IsoMapProps, "districts" | "tickets" | "outside">): Map<string, Marker[]> {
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

// IsoMap is the project's map in isometric view, as the mockup draws it:
// the links as dashed lines, the districts as blocks drawn back to front,
// each with its markers on its top face, and the labels on a layer above.
// Clicking a district zooms onto it; clicking the ground zooms back out;
// the wheel zooms.
export function IsoMap(p: IsoMapProps) {
  const [zoom, setZoom] = useState(1);
  const byId = useMemo(() => new Map(p.districts.map((d) => [d.id, d])), [p.districts]);
  const b = bounds(p.districts);
  const corners = [project(b.x0, b.y0), project(b.x1, b.y0), project(b.x1, b.y1), project(b.x0, b.y1)];
  const left = Math.min(...corners.map((c) => c[0])) - MARGIN, right = Math.max(...corners.map((c) => c[0])) + MARGIN;
  const top = Math.min(...corners.map((c) => c[1])) - MARGIN * 1.5, bottom = Math.max(...corners.map((c) => c[1])) + MARGIN;
  const cx = (left + right) / 2, cy = (top + bottom) / 2;
  // The camera scales about the view's centre, onto the selected district.
  const sel = byId.get(p.selected);
  const [fx, fy]: [number, number] = sel ? mid(sel) : [cx, cy];
  const s = sel ? ZOOM * zoom : zoom;
  const camera = `translate(${cx}px, ${cy}px) scale(${s}) translate(${-fx}px, ${-fy}px)`;

  const own = p.districts.filter((d) => !d.outside);
  const markers = markersOf(p);
  const onWheel = (e: WheelEvent) => setZoom((z) => Math.max(0.6, Math.min(3, z * (e.deltaY < 0 ? 1.12 : 0.9))));

  return (
    <svg className="iso" viewBox={`${left} ${top} ${right - left} ${bottom - top}`} role="group" aria-label={`${p.title} map`}
      onClick={() => { setZoom(1); p.onGround(); }} onWheel={onWheel}>
      <g className="camera" style={{ transform: camera }}>
        <polygon points={points([project(b.x0 - 0.8, b.y0 - 0.8), project(b.x1 + 0.8, b.y0 - 0.8), project(b.x1 + 0.8, b.y1 + 0.8), project(b.x0 - 0.8, b.y1 + 0.8)])}
          fill="#211b25" stroke="#2c2531" />
        {own.length > 0 && <Region ds={own} title={p.title} />}
        <g>
          {p.links.map(([a, z]) => {
            const da = byId.get(a ?? ""), dz = byId.get(z ?? "");
            if (!da || !dz) return null;
            const [px, py] = mid(da), [qx, qy] = mid(dz);
            return <path key={`${a}-${z}`} className="edge" d={`M${px},${py} Q${(px + qx) / 2},${Math.min(py, qy) - 40} ${qx},${qy}`} />;
          })}
        </g>
        {[...p.districts].sort((a, z) => (box(a).x + box(a).y) - (box(z).x + box(z).y)).map((d) => (
          <District key={d.id} d={d} selected={d.id === p.selected} markers={markers.get(d.id) ?? []} hidden={p.hidden}
            highlight={p.highlight} onDistrict={p.onDistrict} onMarker={p.onMarker} />
        ))}
        <g className="labels">
          {p.districts.map((d) => {
            const { x, y, d: dd, h } = box(d);
            const [lx, ly] = project(x + 0.15, y + dd - 0.2, h);
            return <text key={d.id} x={lx} y={ly + 4} className={d.outside ? "lbl ext" : "lbl"}>{d.name}</text>;
          })}
        </g>
      </g>
    </svg>
  );
}

// Region is the dashed ground under the project's own districts, named.
function Region({ ds, title }: { ds: StatusDistrict[]; title: string }) {
  const b = bounds(ds);
  const [lx, ly] = project(b.x0 - 0.2, b.y1 - 0.2);
  return (
    <g>
      <polygon points={points([project(b.x0 - 0.4, b.y0 - 0.4), project(b.x1 + 0.4, b.y0 - 0.4), project(b.x1 + 0.4, b.y1 + 0.4), project(b.x0 - 0.4, b.y1 + 0.4)])}
        fill="#2a2030" stroke="#4a3a50" strokeDasharray="6 4" />
      <text x={lx - 6} y={ly + 22} className="lbl ext">{title}</text>
    </g>
  );
}

type DistrictProps = Pick<IsoMapProps, "hidden" | "highlight" | "onDistrict" | "onMarker"> & { d: StatusDistrict; selected: boolean; markers: Marker[] };

// District is one block: its two visible sides, its top, and its markers.
function District({ d, selected, markers, hidden, highlight, onDistrict, onMarker }: DistrictProps) {
  const { x, y, w, d: dd, h } = box(d);
  const c = colorOf(d);
  const slots = markerSlots(d, markers.length);
  return (
    <g className={selected ? "district sel" : "district"} data-district={d.id}>
      <g role="button" tabIndex={0} aria-label={d.name} {...activate(() => onDistrict(d))}>
        <polygon points={points([project(x, y + dd), project(x + w, y + dd), project(x + w, y + dd, h), project(x, y + dd, h)])} fill={shade(c, 0.55)} />
        <polygon points={points([project(x + w, y), project(x + w, y + dd), project(x + w, y + dd, h), project(x + w, y, h)])} fill={shade(c, 0.75)} />
        <polygon className="top" points={points([project(x, y, h), project(x + w, y, h), project(x + w, y + dd, h), project(x, y + dd, h)])} fill={c} />
      </g>
      {markers.map((m, i) => {
        const [sx, sy] = project(slots[i]!.x, slots[i]!.y, h);
        return <Pin key={m.kind + (m.kind === "ticket" ? m.t.identifier : m.b.identifier)} m={m} x={sx} y={sy}
          hidden={m.kind === "ticket" && hidden.has(statusOf(m.t))} highlight={highlight} onMarker={onMarker} />;
      })}
    </g>
  );
}

// Pin is one marker: a pin, or a small dot for a done ticket. In-progress
// pins pulse.
function Pin({ m, x, y, hidden, highlight, onMarker }: { m: Marker; x: number; y: number; hidden: boolean; highlight: string; onMarker: (m: Marker) => void }) {
  if (hidden) return null;
  const id = m.kind === "ticket" ? m.t.identifier : m.b.identifier;
  const title = m.kind === "ticket" ? m.t.title : m.b.title;
  const st = m.kind === "ticket" ? statusOf(m.t) : "blocker";
  const done = st === "done", top = done ? -4 : -16;
  const fill = st === "blocker" ? BLOCKER_COLOR : STATUS[st].color;
  return (
    <g className={`pin ${st}${highlight === id ? " hl" : ""}`} transform={`translate(${x},${y})`} role="button" tabIndex={0}
      aria-label={m.kind === "ticket" ? `${id} ${title}` : `${id} ${title} (blocker)`} data-marker={id} {...activate(() => onMarker(m))}>
      {!done && <line x1={0} y1={0} x2={0} y2={-14} stroke="#0009" strokeWidth={2} />}
      <circle className="halo" cx={0} cy={top} r={10} fill="none" stroke="#fff" strokeWidth={2} />
      <circle className="core" cx={0} cy={top} r={done ? 3.5 : 5.5} opacity={done ? 0.8 : 1} fill={fill} stroke="#0008" />
      <title>{`${id} · ${title}`}</title>
    </g>
  );
}
