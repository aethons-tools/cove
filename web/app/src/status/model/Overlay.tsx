import type { KeyboardEvent, MouseEvent } from "react";
import type { StatusDistrict } from "../../api/types";
import type { IsoMapProps, Marker } from "../IsoMap";
import { statusOf } from "../statuses";

// markerId is a marker's ticket or blocker identifier.
export const markerId = (m: Marker) => m.kind === "ticket" ? m.t.identifier : m.b.identifier;

// pinKey is a pin's key in Overlay's at: its screen point.
export const pinKey = (m: Marker) => `pin:${markerId(m)}`;

type Props = Pick<IsoMapProps, "hidden" | "selected" | "highlight" | "onDistrict" | "onMarker"> & {
  districts: StatusDistrict[];
  pins: { marker: Marker; district: string }[];
  at: Map<string, [number, number]>; // a district id, or pinKey, to its screen point in CSS pixels
};

const activate = (f: () => void) => ({
  onClick: (e: MouseEvent) => { e.stopPropagation(); f(); },
  onKeyDown: (e: KeyboardEvent) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); e.stopPropagation(); f(); } },
});

const place = (p: [number, number]) => ({ transform: `translate(${p[0]}px, ${p[1]}px)` });

// Overlay is the 3D map's labels and buttons: plain DOM over the canvas, at
// the screen points ModelMap projects through its camera. Each district's
// label is its button; each visible pin has an unseen button over it that
// takes the keyboard focus and shows the focus ring.
export function Overlay(p: Props) {
  return (
    <div className="overlay">
      {p.districts.map((d) => {
        const pins = p.pins.filter((q) => q.district === d.id && !(q.marker.kind === "ticket" && p.hidden.has(statusOf(q.marker.t))));
        const at = p.at.get(d.id);
        return (
          <div key={d.id} data-district={d.id} className={p.selected === d.id ? "district sel" : "district"}>
            {at && <button type="button" className={d.outside ? "lbl ext" : "lbl"} style={place(at)} {...activate(() => p.onDistrict(d))}
              aria-label={d.name}>{d.name}</button>}
            {pins.map(({ marker: m }) => {
              const pt = p.at.get(pinKey(m)), id = markerId(m);
              if (!pt) return null;
              const title = m.kind === "ticket" ? m.t.title : m.b.title;
              return <button key={pinKey(m)} type="button" data-marker={id} className={p.highlight === id ? "pin hl" : "pin"} style={place(pt)}
                title={`${id} · ${title}`} aria-label={m.kind === "ticket" ? `${id} ${title}` : `${id} ${title} (blocker)`}
                {...activate(() => p.onMarker(m))} />;
            })}
          </div>
        );
      })}
    </div>
  );
}
